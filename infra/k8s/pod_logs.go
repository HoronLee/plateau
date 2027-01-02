package k8s

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	defaultPodLogMaxBytes    = 8 << 20 // 8 MiB
	defaultPodLogBatchLines  = 64
	defaultPodLogFlushWindow = 80 * time.Millisecond
	defaultPodLogPingWindow  = 20 * time.Second
)

// PodLogStreamOptions configures batched container log streaming via Kubernetes pods/log.
type PodLogStreamOptions struct {
	Namespace   string
	PodName     string
	Container   string
	Follow      bool
	Previous    bool
	TailLines   int64
	Timestamps  bool
	MaxBytes    int64
	BatchLines  int
	FlushWindow time.Duration
	PingWindow  time.Duration
}

// PodLogChunk represents a flushed batch of container log lines.
type PodLogChunk struct {
	Lines     []string
	Truncated bool
}

// StreamPodLogs streams container stdout/stderr from Kubernetes pods/log in bounded line/time batches.
func StreamPodLogs(
	ctx context.Context,
	client kubernetes.Interface,
	opts PodLogStreamOptions,
	onPing func() error,
	emit func(PodLogChunk) error,
) (sent bool, truncated bool, err error) {
	if client == nil {
		return false, false, fmt.Errorf("k8s: pod log client is nil")
	}
	if emit == nil {
		return false, false, fmt.Errorf("k8s: pod log emit callback is nil")
	}
	if onPing == nil {
		onPing = func() error { return nil }
	}

	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultPodLogMaxBytes
	}
	batchLines := opts.BatchLines
	if batchLines <= 0 {
		batchLines = defaultPodLogBatchLines
	}
	flushWindow := opts.FlushWindow
	if flushWindow <= 0 {
		flushWindow = defaultPodLogFlushWindow
	}
	pingWindow := opts.PingWindow
	if pingWindow <= 0 {
		pingWindow = defaultPodLogPingWindow
	}

	podOpts := &corev1.PodLogOptions{
		Container:  opts.Container,
		Follow:     opts.Follow,
		Previous:   opts.Previous,
		Timestamps: opts.Timestamps,
	}
	if opts.TailLines > 0 {
		tl := opts.TailLines
		podOpts.TailLines = &tl
	}

	rc, openErr := client.CoreV1().Pods(opts.Namespace).GetLogs(opts.PodName, podOpts).Stream(ctx)
	if openErr != nil {
		if ctx.Err() != nil {
			return false, false, ctx.Err()
		}
		return false, false, openErr
	}
	defer func() { _ = rc.Close() }()

	type lineEvent struct {
		line string
		err  error
	}

	lineCh := make(chan lineEvent, batchLines)
	go func() {
		defer close(lineCh)
		reader := bufio.NewReaderSize(rc, 32*1024)
		for {
			line, readErr := ReadLineUnbounded(reader)
			if line != "" || readErr == nil {
				select {
				case lineCh <- lineEvent{line: line}:
				case <-ctx.Done():
					return
				}
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					select {
					case lineCh <- lineEvent{err: readErr}:
					case <-ctx.Done():
					}
				}
				return
			}
		}
	}()

	flushTicker := time.NewTicker(flushWindow)
	defer flushTicker.Stop()
	pingTicker := time.NewTicker(pingWindow)
	defer pingTicker.Stop()

	batch := make([]string, 0, batchLines)
	var totalBytes int64
	flush := func(isTruncated bool) error {
		if len(batch) == 0 && !isTruncated {
			return nil
		}
		chunk := PodLogChunk{
			Lines:     slices.Clone(batch),
			Truncated: isTruncated,
		}
		batch = batch[:0]
		sent = true
		return emit(chunk)
	}

	for {
		select {
		case <-ctx.Done():
			_ = rc.Close()
			return sent, truncated, ctx.Err()
		case <-flushTicker.C:
			if err := flush(false); err != nil {
				_ = rc.Close()
				return sent, truncated, err
			}
		case <-pingTicker.C:
			if err := onPing(); err != nil {
				_ = rc.Close()
				return sent, truncated, err
			}
		case ev, ok := <-lineCh:
			if !ok {
				return sent, truncated, flush(false)
			}
			if ev.err != nil {
				if err := flush(false); err != nil {
					return sent, truncated, err
				}
				if ctx.Err() != nil {
					return sent, truncated, ctx.Err()
				}
				return sent, truncated, ev.err
			}
			totalBytes += int64(len(ev.line)) + 1
			if totalBytes > maxBytes {
				truncated = true
				_ = rc.Close()
				return sent, truncated, flush(true)
			}
			batch = append(batch, ev.line)
			if len(batch) >= batchLines {
				if err := flush(false); err != nil {
					_ = rc.Close()
					return sent, truncated, err
				}
			}
		}
	}
}

// ReadLineUnbounded reads one newline-delimited log line without bufio.Scanner's 64 KiB token limit.
func ReadLineUnbounded(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if errors.Is(err, io.EOF) && line == "" {
		return "", io.EOF
	}
	return line, err
}
