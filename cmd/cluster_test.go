package main

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/cluster"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/zerodha/logf"
)

func testNodes(t *testing.T, modes ...string) []*clusterNode {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	var nodes []*clusterNode
	for _, mode := range modes {
		bus := cluster.NewBus(rdb, &lo, "")
		nodes = append(nodes, &clusterNode{
			mode:     mode,
			leaseTTL: 300 * time.Millisecond,
			lo:       &lo,
			bus:      bus,
			locker:   cluster.NewLocker(rdb, &lo, bus.InstanceID()),
		})
	}
	return nodes
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestASingletonJobRunsOnOneWorkerAndMovesWhenItStops(t *testing.T) {
	nodes := testNodes(t, modeAll, modeWorker, modeWeb)
	var running atomic.Int32
	leaders := make(chan int, 10)
	cancels := make([]context.CancelFunc, len(nodes))
	for i, n := range nodes {
		ctx, cancel := context.WithCancel(context.Background())
		cancels[i] = cancel
		t.Cleanup(cancel)
		n.singleton(ctx, "sla", func(ctx context.Context) {
			running.Add(1)
			leaders <- i
			<-ctx.Done()
			running.Add(-1)
		})
	}
	first := <-leaders
	time.Sleep(400 * time.Millisecond)
	if running.Load() != 1 || len(leaders) != 0 {
		t.Fatalf("%d copies running", running.Load())
	}

	// Stopping the instance running it moves the job to the other worker, never to the web one.
	cancels[first]()
	select {
	case next := <-leaders:
		if next == first || next == 2 {
			t.Fatalf("job moved to instance %d", next)
		}
		cancels[next]()
	case <-time.After(3 * time.Second):
		t.Fatal("the job did not move after its instance stopped")
	}
	time.Sleep(500 * time.Millisecond)
	if running.Load() != 0 || len(leaders) != 0 {
		t.Fatal("a web instance ran a scheduled job")
	}
}

func TestASingleInstanceRunsEveryJob(t *testing.T) {
	var node *clusterNode
	done := make(chan struct{})
	node.singleton(context.Background(), "sla", func(context.Context) { close(done) })
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("job did not run without a cluster")
	}
	if !node.servesWeb() || !node.runsJobs() {
		t.Fatal("a single instance must serve the web app and run jobs")
	}
}

type fakeInbox struct {
	inbox.Inbox
	id       int
	channel  string
	receives atomic.Int32
}

func (f *fakeInbox) Identifier() int { return f.id }
func (f *fakeInbox) Channel() string { return f.channel }
func (f *fakeInbox) Receive(ctx context.Context) error {
	f.receives.Add(1)
	<-ctx.Done()
	return nil
}

func TestOnlyOneInstancePollsAMailbox(t *testing.T) {
	nodes := testNodes(t, modeAll, modeAll)
	mailbox := &fakeInbox{id: 1, channel: inbox.ChannelEmail}
	widget := &fakeInbox{id: 2, channel: inbox.ChannelLiveChat}
	for _, n := range nodes {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		run := n.receiverRunner()
		go run(ctx, mailbox, mailbox.Receive)
		go run(ctx, widget, widget.Receive)
	}
	waitFor(t, "receivers", func() bool { return mailbox.receives.Load() >= 1 && widget.receives.Load() == 2 })
	time.Sleep(400 * time.Millisecond)
	if n := mailbox.receives.Load(); n != 1 {
		t.Fatalf("mailbox polled by %d instances", n)
	}
}

func TestAnInstanceIgnoresItsOwnChangeAnnouncements(t *testing.T) {
	nodes := testNodes(t, modeAll, modeAll)
	a := nodes[0]
	got := make(chan reloadEvent, 4)
	for _, n := range nodes {
		n.bus.Handle(topicReload, func(p json.RawMessage) {
			if e, ok := n.remote(p); ok {
				got <- e
			}
		})
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		go n.bus.Run(ctx)
		<-n.bus.Ready()
	}
	a.announce(topicReload, reloadEvent{Kind: reloadInbox_, ID: 9})
	select {
	case e := <-got:
		if e.Kind != reloadInbox_ || e.ID != 9 || e.From != a.bus.InstanceID() {
			t.Fatalf("got %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the other instance did not hear the change")
	}
	select {
	case e := <-got:
		t.Fatalf("a change was applied twice: %+v", e)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestClusterModeValidation(t *testing.T) {
	defer ko.Delete("app.cluster")
	for mode, ok := range map[string]bool{"": true, "all": true, "web": true, "worker": true, "both": false} {
		_ = ko.Set("app.cluster.mode", mode)
		if _, err := clusterMode(); (err == nil) != ok {
			t.Errorf("mode %q: err = %v", mode, err)
		}
	}
	_ = ko.Set("app.cluster.mode", "web")
	_ = ko.Set("app.cluster.enabled", false)
	if _, err := initCluster(nil, nil, nil, nil); err == nil {
		t.Fatal("a web-only instance without a cluster was accepted")
	}
}
