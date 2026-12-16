package automation

import "testing"

func TestEngineQueueStats(t *testing.T) {
	e := &Engine{
		taskQueue: make(chan ConversationTask, 10),
	}

	e.taskQueue <- ConversationTask{}

	depth, capacity := e.QueueStats()
	if depth != 1 || capacity != 10 {
		t.Fatalf("QueueStats() = (%d, %d), want (1, 10)", depth, capacity)
	}
}
