package conversation

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
)

func TestManagerQueueStats(t *testing.T) {
	m := &Manager{
		incomingMessageQueue: make(chan models.IncomingMessage, 8),
		outgoingMessageQueue: make(chan models.Message, 16),
	}

	m.incomingMessageQueue <- models.IncomingMessage{}

	inDepth, inCap := m.IncomingQueueStats()
	if inDepth != 1 || inCap != 8 {
		t.Fatalf("IncomingQueueStats() = (%d, %d), want (1, 8)", inDepth, inCap)
	}

	outDepth, outCap := m.OutgoingQueueStats()
	if outDepth != 0 || outCap != 16 {
		t.Fatalf("OutgoingQueueStats() = (%d, %d), want (0, 16)", outDepth, outCap)
	}
}
