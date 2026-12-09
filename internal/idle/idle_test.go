package idle

import (
	"testing"
	"time"
)

func TestActiveWhenDisabled(t *testing.T) {
	Configure(0)
	lastActive.Store(0)
	if !Active() {
		t.Fatal("Active() = false with gating off, want true")
	}
	if Enabled() {
		t.Fatal("Enabled() = true with a zero timeout")
	}
}

func TestActiveWindow(t *testing.T) {
	t.Cleanup(func() { Configure(0) })

	Configure(time.Minute)
	if !Enabled() || !Active() {
		t.Fatal("want enabled and active right after Configure")
	}

	// Pretend the last activity was two minutes ago.
	lastActive.Store(time.Now().Add(-2 * time.Minute).UnixNano())
	if Active() {
		t.Fatal("Active() = true two minutes after the last activity with a one minute timeout")
	}

	Touch()
	if !Active() {
		t.Fatal("Active() = false right after Touch")
	}
}
