package k8s

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestStreamPodLogsBatchesLongLinesPreviousAndTruncation(t *testing.T) {
	longLine := strings.Repeat("x", 90*1024) // > 64 KiB bufio.Scanner limit
	var lastQuery atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/pdod-demo-prod/pods/web-0/log" {
			http.NotFound(w, r)
			return
		}
		lastQuery.Store(r.URL.Query())
		w.Header().Set("Content-Type", "text/plain")
		if r.URL.Query().Get("previous") == "true" {
			_, _ = w.Write([]byte("panic: nil pointer\nexit status 2\n"))
			return
		}
		_, _ = w.Write([]byte("line-1\n" + longLine + "\nline-3\n"))
	}))
	t.Cleanup(srv.Close)

	cl, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
	require.NoError(t, err)

	// 1. Live stream with >64 KiB line and batching
	var got []string
	sent, truncated, err := StreamPodLogs(t.Context(), cl, PodLogStreamOptions{
		Namespace:  "pdod-demo-prod",
		PodName:    "web-0",
		Container:  "app",
		Follow:     true,
		TailLines:  200,
		Timestamps: true,
		BatchLines: 2,
	}, nil, func(chunk PodLogChunk) error {
		got = append(got, chunk.Lines...)
		return nil
	})
	require.NoError(t, err)
	require.True(t, sent)
	require.False(t, truncated)
	require.Equal(t, []string{"line-1", longLine, "line-3"}, got)

	q, _ := lastQuery.Load().(url.Values)
	require.Equal(t, "app", q.Get("container"))
	require.Equal(t, "true", q.Get("follow"))
	require.Equal(t, "200", q.Get("tailLines"))
	require.Equal(t, "true", q.Get("timestamps"))
	require.Empty(t, q.Get("previous"))

	// 2. Previous crashed container logs
	got = nil
	sent, truncated, err = StreamPodLogs(t.Context(), cl, PodLogStreamOptions{
		Namespace: "pdod-demo-prod",
		PodName:   "web-0",
		Container: "app",
		Previous:  true,
	}, nil, func(chunk PodLogChunk) error {
		got = append(got, chunk.Lines...)
		return nil
	})
	require.NoError(t, err)
	require.True(t, sent)
	require.False(t, truncated)
	require.Equal(t, []string{"panic: nil pointer", "exit status 2"}, got)
	q, _ = lastQuery.Load().(url.Values)
	require.Equal(t, "true", q.Get("previous"))

	// 3. MaxBytes truncation guard
	var sawTruncated bool
	sent, truncated, err = StreamPodLogs(t.Context(), cl, PodLogStreamOptions{
		Namespace: "pdod-demo-prod",
		PodName:   "web-0",
		Container: "app",
		MaxBytes:  16,
	}, nil, func(chunk PodLogChunk) error {
		if chunk.Truncated {
			sawTruncated = true
		}
		return nil
	})
	require.NoError(t, err)
	require.True(t, sent)
	require.True(t, truncated)
	require.True(t, sawTruncated)
}

func TestStreamPodLogsCancelsCleanlyOnContextCancel(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("booting\n"))
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		close(started)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)

	cl, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var pings atomic.Int32
	done := make(chan error, 1)
	go func() {
		_, _, streamErr := StreamPodLogs(ctx, cl, PodLogStreamOptions{
			Namespace:   "pdod-demo-prod",
			PodName:     "web-0",
			Container:   "app",
			Follow:      true,
			FlushWindow: 10 * time.Millisecond,
			PingWindow:  15 * time.Millisecond,
		}, func() error {
			if pings.Add(1) >= 1 {
				cancel()
			}
			return nil
		}, func(_ PodLogChunk) error {
			return nil
		})
		done <- streamErr
	}()

	<-started
	err = <-done
	require.ErrorIs(t, err, context.Canceled)
}
