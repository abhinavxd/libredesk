package cluster

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/zerodha/logf"
)

func newRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return mr, rdb
}

func testLogger() *logf.Logger {
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	return &lo
}

func TestEveryInstanceHandlesEveryEvent(t *testing.T) {
	_, rdb := newRedis(t)
	var mu sync.Mutex
	got := map[string][]string{}
	record := func(name string) Handler {
		return func(p json.RawMessage) {
			var s string
			_ = json.Unmarshal(p, &s)
			mu.Lock()
			got[name] = append(got[name], s)
			mu.Unlock()
		}
	}
	a := NewBus(rdb, testLogger(), "")
	b := NewBus(rdb, testLogger(), "")
	a.Handle("greet", record("a"))
	b.Handle("greet", record("b"))
	for _, bus := range []*Bus{a, b} {
		ctx, cancel := context.WithCancel(context.Background())
		go bus.Run(ctx)
		t.Cleanup(cancel)
		<-bus.Ready()
	}

	if err := a.Publish("greet", "hola"); err != nil {
		t.Fatal(err)
	}
	if err := a.Publish("unknown", 1); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := len(got["a"]) + len(got["b"])
		mu.Unlock()
		if n == 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got["a"]) != 1 || len(got["b"]) != 1 || got["a"][0] != "hola" || got["b"][0] != "hola" {
		t.Fatalf("each instance should handle the event once, publisher included: %v", got)
	}
}

func TestPublishFallsBackToLocalDeliveryWhenRedisIsDown(t *testing.T) {
	mr, rdb := newRedis(t)
	b := NewBus(rdb, testLogger(), "")
	var calls atomic.Int32
	b.Handle("x", func(json.RawMessage) { calls.Add(1) })
	mr.Close()

	if err := b.Publish("x", 1); err == nil {
		t.Fatal("publishing with Redis down returned no error")
	}
	if calls.Load() != 1 {
		t.Fatalf("local fallback ran %d times, want 1", calls.Load())
	}
}

func TestAPanickingHandlerDoesNotStopTheBus(t *testing.T) {
	_, rdb := newRedis(t)
	b := NewBus(rdb, testLogger(), "")
	var calls atomic.Int32
	b.Handle("boom", func(json.RawMessage) { panic("handler bug") })
	b.Handle("ok", func(json.RawMessage) { calls.Add(1) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.Run(ctx)
	<-b.Ready()

	_ = b.Publish("boom", 1)
	_ = b.Publish("ok", 1)
	deadline := time.Now().Add(3 * time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if calls.Load() != 1 {
		t.Fatal("an event after a panicking handler was not handled")
	}
}

func TestOnlyOneInstanceRunsAJobPerWindow(t *testing.T) {
	mr, rdb := newRedis(t)
	a := NewLocker(rdb, testLogger(), "a")
	b := NewLocker(rdb, testLogger(), "b")
	ctx := context.Background()

	if !a.TryRun(ctx, "sla", time.Minute) {
		t.Fatal("first instance did not get the job")
	}
	if b.TryRun(ctx, "sla", time.Minute) || a.TryRun(ctx, "sla", time.Minute) {
		t.Fatal("the job ran twice in one window")
	}
	if !b.TryRun(ctx, "unsnooze", time.Minute) {
		t.Fatal("another job was blocked by the first one's lock")
	}
	mr.FastForward(time.Minute)
	if !b.TryRun(ctx, "sla", time.Minute) {
		t.Fatal("the job did not run in the next window")
	}
	var nilLocker *Locker
	if !nilLocker.TryRun(ctx, "sla", time.Minute) {
		t.Fatal("a single instance without a locker must always run")
	}
}

func TestATaskLockIsSkippedWhenRedisIsDown(t *testing.T) {
	mr, rdb := newRedis(t)
	l := NewLocker(rdb, testLogger(), "a")
	mr.Close()
	if l.TryRun(context.Background(), "sla", time.Minute) {
		t.Fatal("job ran without being able to take its lock")
	}
}

func TestJobTTL(t *testing.T) {
	if got := JobTTL(5 * time.Minute); got != 270*time.Second {
		t.Fatalf("JobTTL(5m) = %s", got)
	}
	if got := JobTTL(100 * time.Millisecond); got != time.Second {
		t.Fatalf("JobTTL floor = %s", got)
	}
}

func TestLeadershipMovesToAnotherInstanceWhenTheLeaderStops(t *testing.T) {
	_, rdb := newRedis(t)
	var leaders atomic.Int32
	var maxLeaders atomic.Int32
	ran := make(chan string, 10)
	run := func(name string) func(context.Context) {
		return func(ctx context.Context) {
			n := leaders.Add(1)
			if n > maxLeaders.Load() {
				maxLeaders.Store(n)
			}
			ran <- name
			<-ctx.Done()
			leaders.Add(-1)
		}
	}
	ctxA, stopA := context.WithCancel(context.Background())
	ctxB, stopB := context.WithCancel(context.Background())
	defer stopB()
	a := NewLocker(rdb, testLogger(), "a")
	b := NewLocker(rdb, testLogger(), "b")
	doneA := make(chan struct{})
	go func() { a.RunAsLeader(ctxA, "imap", 300*time.Millisecond, run("a")); close(doneA) }()
	first := <-ran
	go b.RunAsLeader(ctxB, "imap", 300*time.Millisecond, run("b"))

	time.Sleep(500 * time.Millisecond)
	if maxLeaders.Load() != 1 {
		t.Fatalf("%d leaders at once", maxLeaders.Load())
	}
	if first != "a" {
		t.Fatalf("first leader = %s", first)
	}
	stopA()
	<-doneA
	select {
	case next := <-ran:
		if next != "b" {
			t.Fatalf("leadership went to %s", next)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("leadership did not move after the leader stopped")
	}
	if maxLeaders.Load() != 1 {
		t.Fatalf("%d leaders at once", maxLeaders.Load())
	}
}

func TestALeaderThatCannotRenewStepsDown(t *testing.T) {
	mr, rdb := newRedis(t)
	l := NewLocker(rdb, testLogger(), "a")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stepped := make(chan struct{})
	go l.RunAsLeader(ctx, "imap", 300*time.Millisecond, func(lctx context.Context) {
		<-lctx.Done()
		close(stepped)
		cancel()
	})
	time.Sleep(150 * time.Millisecond)
	// Another instance took the key, as if our lease had expired during a network split.
	mr.Set(keyPrefix+"leader:imap", "b")
	select {
	case <-stepped:
	case <-time.After(3 * time.Second):
		t.Fatal("leader kept running after losing its lease")
	}
}

func TestPresenceSeesAgentsOnOtherInstances(t *testing.T) {
	_, rdb := newRedis(t)
	ctx := context.Background()
	a := NewPresence(rdb, testLogger(), "a", func() []int { return nil })
	b := NewPresence(rdb, testLogger(), "b", func() []int { return []int{7} })

	if a.ConnectedElsewhere(ctx, 7) {
		t.Fatal("nobody is connected yet")
	}
	b.Connected(ctx, 7)
	if !a.ConnectedElsewhere(ctx, 7) {
		t.Fatal("agent connected to b not seen from a")
	}
	if b.ConnectedElsewhere(ctx, 7) {
		t.Fatal("an instance counted its own socket as elsewhere")
	}
	b.Disconnected(ctx, 7)
	if a.ConnectedElsewhere(ctx, 7) {
		t.Fatal("agent still seen after disconnecting")
	}
	// An instance that died leaves an entry that expires.
	rdb.HSet(ctx, presenceKey(9), "dead", time.Now().Add(-time.Second).Unix())
	if a.ConnectedElsewhere(ctx, 9) {
		t.Fatal("an expired entry kept the agent online")
	}
	var nilPresence *Presence
	if nilPresence.ConnectedElsewhere(ctx, 7) {
		t.Fatal("a single instance has no other instances")
	}
}
