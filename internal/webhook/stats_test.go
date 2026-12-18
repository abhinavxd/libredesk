package webhook

import "testing"

func TestManagerQueueStats(t *testing.T) {
	m := &Manager{
		deliveryQueue: make(chan DeliveryTask, 12),
	}

	m.deliveryQueue <- DeliveryTask{}
	m.deliveryQueue <- DeliveryTask{}

	depth, capacity := m.QueueStats()
	if depth != 2 || capacity != 12 {
		t.Fatalf("QueueStats() = (%d, %d), want (2, 12)", depth, capacity)
	}
}
