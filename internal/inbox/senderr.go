package inbox

import (
	"context"
	"errors"
	"io"
	"net"
	"net/textproto"
	"syscall"
	"time"
)

// transientError is implemented by channel errors that know whether a send may succeed later.
type transientError interface {
	Transient() bool
}

// retryAfterError is implemented by channel errors that carry the provider's requested wait.
type retryAfterError interface {
	RetryAfterDuration() time.Duration
}

// TransientError marks a send failure as worth retrying.
type TransientError struct {
	Err        error
	RetryAfter time.Duration
}

func (e *TransientError) Error() string                     { return e.Err.Error() }
func (e *TransientError) Unwrap() error                     { return e.Err }
func (e *TransientError) Transient() bool                   { return true }
func (e *TransientError) RetryAfterDuration() time.Duration { return e.RetryAfter }

// IsTransientSendError reports whether a failed send may succeed if tried again later:
// network failures, timeouts, provider rate limits and 5xx replies, and SMTP 4xx replies.
// Errors from bad input, rejected credentials or permanent provider refusals are not transient.
func IsTransientSendError(err error) bool {
	if err == nil {
		return false
	}
	var te transientError
	if errors.As(err, &te) {
		return te.Transient()
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) {
		return true
	}
	var tp *textproto.Error
	if errors.As(err, &tp) {
		return tp.Code >= 400 && tp.Code < 500
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return dnsErr.IsTemporary || dnsErr.IsTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	return false
}

// SendRetryAfter returns the wait the provider asked for, or zero.
func SendRetryAfter(err error) time.Duration {
	var ra retryAfterError
	if errors.As(err, &ra) {
		return ra.RetryAfterDuration()
	}
	return 0
}
