package notifier

import (
	"testing"

	"github.com/zerodha/logf"
)

func TestServiceQueueStats(t *testing.T) {
	lo := logf.New(logf.Opts{})
	s := NewService(nil, 1, 20, &lo)

	if err := s.Send(Message{}); err != nil {
		t.Fatal(err)
	}

	depth, capacity := s.QueueStats()
	if depth != 1 || capacity != 20 {
		t.Fatalf("QueueStats() = (%d, %d), want (1, 20)", depth, capacity)
	}
}
