package asynq

import (
	"errors"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
)

type snoozeError struct {
	delay time.Duration
}

func (e *snoozeError) Error() string {
	return fmt.Sprintf("asynq: snooze task for %s", e.delay)
}

// Snooze returns a cooperative yield error instructing the worker server to
// reschedule the task after delay without incrementing its retry counter or
// recording a failure metric. Negative delays are clamped to zero.
func Snooze(delay time.Duration) error {
	if delay < 0 {
		delay = 0
	}
	return &snoozeError{delay: delay}
}

// SnoozeDelay extracts the requested delay if err was produced by Snooze.
func SnoozeDelay(err error) (time.Duration, bool) {
	var target *snoozeError
	if errors.As(err, &target) {
		return target.delay, true
	}
	return 0, false
}

// IsSnooze reports whether err requests a retry-free Snooze reschedule.
func IsSnooze(err error) bool {
	_, ok := SnoozeDelay(err)
	return ok
}

type terminalError struct {
	cause error
}

func (e *terminalError) Error() string        { return e.cause.Error() }
func (e *terminalError) Unwrap() error        { return e.cause }
func (e *terminalError) Is(target error) bool { return target == asynq.SkipRetry }

// Terminal marks err as non-retryable while preserving its full error chain
// (such as Kratos *errors.Error code, reason, message, and metadata) and clean
// Error() text. Returns nil when err is nil.
func Terminal(err error) error {
	if err == nil {
		return nil
	}
	return &terminalError{cause: err}
}

// IsTerminal reports whether err skips further retries (via Terminal or asynq.SkipRetry).
func IsTerminal(err error) bool {
	return errors.Is(err, asynq.SkipRetry)
}
