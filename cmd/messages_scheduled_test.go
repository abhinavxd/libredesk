package main

import (
	"testing"
	"time"
)

func TestWhatsAppTypingNotifierThrottles(t *testing.T) {
	n := newWhatsAppTypingNotifier(nil)
	start := time.Now()
	if !n.claim("a", start) {
		t.Fatal("first keystroke should send the indicator")
	}
	if n.claim("a", start.Add(5*time.Second)) {
		t.Fatal("indicator renewed too early")
	}
	if !n.claim("b", start.Add(5*time.Second)) {
		t.Fatal("another conversation is throttled on its own")
	}
	if !n.claim("a", start.Add(whatsAppTypingInterval)) {
		t.Fatal("indicator should be renewed after the interval")
	}
	for i := range 1100 {
		n.claim(string(rune('A'+i%26))+time.Duration(i).String(), start)
	}
	n.claim("fresh", start.Add(time.Hour))
	if len(n.last) > 2 {
		t.Fatalf("stale conversations kept: %d", len(n.last))
	}
}
