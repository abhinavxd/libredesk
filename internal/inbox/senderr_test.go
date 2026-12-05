package inbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"syscall"
	"testing"
	"time"
)

type providerErr struct {
	status int
	wait   time.Duration
}

func (e *providerErr) Error() string                     { return fmt.Sprintf("provider %d", e.status) }
func (e *providerErr) Transient() bool                   { return e.status == 429 || e.status >= 500 }
func (e *providerErr) RetryAfterDuration() time.Duration { return e.wait }

func TestTransientSendErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain", errors.New("recipient missing"), false},
		{"deadline", fmt.Errorf("send: %w", context.DeadlineExceeded), true},
		{"refused", &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, true},
		{"reset", fmt.Errorf("x: %w", syscall.ECONNRESET), true},
		{"smtp temporary", &textproto.Error{Code: 451, Msg: "try later"}, true},
		{"smtp permanent", &textproto.Error{Code: 550, Msg: "no such user"}, false},
		{"provider 429", fmt.Errorf("wrap: %w", &providerErr{status: 429}), true},
		{"provider 503", &providerErr{status: 503}, true},
		{"provider 400", &providerErr{status: 400}, false},
		{"marked", &TransientError{Err: errors.New("busy")}, true},
		{"dns not found", &net.DNSError{Err: "no such host", IsNotFound: true}, false},
		{"dns timeout", &net.DNSError{Err: "timeout", IsTimeout: true}, true},
	}
	for _, c := range cases {
		if got := IsTransientSendError(c.err); got != c.want {
			t.Errorf("%s: IsTransientSendError = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSendRetryAfter(t *testing.T) {
	if got := SendRetryAfter(fmt.Errorf("w: %w", &providerErr{status: 429, wait: 7 * time.Second})); got != 7*time.Second {
		t.Fatalf("SendRetryAfter = %s, want 7s", got)
	}
	if got := SendRetryAfter(errors.New("x")); got != 0 {
		t.Fatalf("SendRetryAfter of a plain error = %s", got)
	}
}
