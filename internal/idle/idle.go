// Package idle tracks when the app last did work on behalf of someone, so background jobs can
// stand down while nobody is using it. A host that suspends an app after a stretch with no
// network traffic (e.g. Railway's app sleeping) can then suspend it: with the jobs idle and the
// database and Redis pools drained, the process sends nothing until the next request wakes it.
//
// It is off by default: with no timeout configured, Active always reports true and every
// background job runs on its usual schedule.
package idle

import (
	"sync/atomic"
	"time"
)

var (
	// timeout is how long after the last activity the app counts as active. 0 disables gating.
	timeout atomic.Int64
	// lastActive is the time of the last activity, in Unix nanoseconds.
	lastActive atomic.Int64
)

// Configure sets how long the app stays active after the last activity and starts that window
// now, so the jobs get a chance to run after startup. A timeout of 0 or less turns gating off.
func Configure(d time.Duration) {
	Touch()
	timeout.Store(int64(d))
}

// Enabled reports whether idle gating is turned on.
func Enabled() bool {
	return timeout.Load() > 0
}

// Timeout returns the configured idle timeout, 0 when gating is off.
func Timeout() time.Duration {
	return time.Duration(timeout.Load())
}

// Touch records activity now: an HTTP request, a connected websocket client, and so on.
func Touch() {
	lastActive.Store(time.Now().UnixNano())
}

// Active reports whether background jobs should run: always when gating is off, otherwise only
// within the timeout of the last activity.
func Active() bool {
	d := timeout.Load()
	if d <= 0 {
		return true
	}
	return time.Now().UnixNano()-lastActive.Load() < d
}
