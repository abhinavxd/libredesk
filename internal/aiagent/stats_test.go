package aiagent

import "testing"

func TestManagerQueueStats(t *testing.T) {
	m := &Manager{
		queue:       make(chan int, 6),
		miningQueue: make(chan int, 4),
	}

	m.queue <- 1
	m.queue <- 2
	m.miningQueue <- 10

	depth, capacity := m.QueueStats()
	if depth != 2 || capacity != 6 {
		t.Fatalf("QueueStats() = (%d, %d), want (2, 6)", depth, capacity)
	}

	miningDepth, miningCap := m.MiningQueueStats()
	if miningDepth != 1 || miningCap != 4 {
		t.Fatalf("MiningQueueStats() = (%d, %d), want (1, 4)", miningDepth, miningCap)
	}
}
