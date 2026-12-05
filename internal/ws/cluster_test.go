package ws

import (
	"context"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/cluster"
	"github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

// teamResolver authorizes agents 1 and 2 for team 10 and agent 3 for anything assigned to them.
func teamResolver(h *Hub) AuthorizedResolver {
	return func(userID, teamID null.Int) []int {
		var out []int
		for _, id := range h.ConnectedUserIDs() {
			if (teamID.Valid && teamID.Int == 10 && (id == 1 || id == 2)) || (userID.Valid && userID.Int == id) {
				out = append(out, id)
			}
		}
		return out
	}
}

type testCluster struct {
	rdb  *redis.Client
	hubs []*Hub
}

func newTestCluster(t *testing.T, n int) *testCluster {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	tc := &testCluster{rdb: rdb}
	for i := 0; i < n; i++ {
		lo := logf.New(logf.Opts{Level: logf.FatalLevel})
		h := NewHub(&lo, nil)
		bus := cluster.NewBus(rdb, &lo, "")
		h.SetAuthorizedResolver(teamResolver(h))
		h.SetCluster(bus, cluster.NewPresence(rdb, &lo, bus.InstanceID(), h.ConnectedUserIDs))
		ctx, cancel := context.WithCancel(context.Background())
		go bus.Run(ctx)
		t.Cleanup(cancel)
		<-bus.Ready()
		tc.hubs = append(tc.hubs, h)
	}
	return tc
}

func connect(h *Hub, userID int) *Client {
	c := &Client{ID: userID, Hub: h, Send: make(chan models.WSMessage, 8)}
	h.AddClient(c)
	return c
}

func expect(t *testing.T, c *Client, want string) {
	t.Helper()
	select {
	case msg := <-c.Send:
		if string(msg.Data) != want {
			t.Fatalf("agent %d got %s, want %s", c.ID, msg.Data, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("agent %d got nothing, want %s", c.ID, want)
	}
}

func expectNothing(t *testing.T, c *Client) {
	t.Helper()
	select {
	case msg := <-c.Send:
		t.Fatalf("agent %d got unexpected %s", c.ID, msg.Data)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestAuthorizedBroadcastReachesAgentsOnEveryInstance(t *testing.T) {
	tc := newTestCluster(t, 2)
	onA := connect(tc.hubs[0], 1)
	onB := connect(tc.hubs[1], 2)
	outsider := connect(tc.hubs[1], 5)

	tc.hubs[0].BroadcastToAuthorized([]Assignment{{TeamID: null.IntFrom(10)}}, []byte(`{"n":1}`), "")

	expect(t, onA, `{"n":1}`)
	expect(t, onB, `{"n":1}`)
	expectNothing(t, outsider)
}

func TestSubscriberBroadcastAndRetainWorkAcrossInstances(t *testing.T) {
	tc := newTestCluster(t, 2)
	agent1 := connect(tc.hubs[1], 1)
	agent3 := connect(tc.hubs[1], 3)
	tc.hubs[1].SubscribeOpenConv(agent1, "conv-1")
	tc.hubs[1].SubscribeOpenConv(agent3, "conv-1")

	tc.hubs[0].BroadcastToSubscribers([]string{"conv-1"}, []byte(`"update"`))
	expect(t, agent1, `"update"`)
	expect(t, agent3, `"update"`)

	// Reassigned to agent 3 only: agent 1 loses the subscription everywhere.
	tc.hubs[0].RetainAuthorizedSubscribers("conv-1", Assignment{UserID: null.IntFrom(3)})
	time.Sleep(200 * time.Millisecond)
	tc.hubs[0].BroadcastToSubscribers([]string{"conv-1"}, []byte(`"second"`))
	expect(t, agent3, `"second"`)
	expectNothing(t, agent1)
}

func TestUserBroadcastAndKickReachOtherInstances(t *testing.T) {
	tc := newTestCluster(t, 2)
	agent := connect(tc.hubs[1], 4)

	tc.hubs[0].BroadcastMessage(models.BroadcastMessage{Users: []int{4}, Data: []byte(`"note"`)})
	expect(t, agent, `"note"`)

	tc.hubs[0].KickUser(4)
	deadline := time.Now().Add(2 * time.Second)
	for {
		agent.sendMu.Lock()
		closed := agent.closed
		agent.sendMu.Unlock()
		if closed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("kick did not close the agent's connection on the other instance")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAnAgentConnectedElsewhereIsNotMarkedOffline(t *testing.T) {
	tc := newTestCluster(t, 2)
	store := &fakeUserStore{offline: make(chan int, 1)}
	a, b := tc.hubs[0], tc.hubs[1]
	a.userStore = store
	a.offlineGrace = 50 * time.Millisecond

	connect(b, 7)
	tab := connect(a, 7)
	time.Sleep(100 * time.Millisecond) // let the presence writes land
	a.RemoveClient(tab)

	select {
	case id := <-store.offline:
		t.Fatalf("agent %d marked offline while still connected to another instance", id)
	case <-time.After(400 * time.Millisecond):
	}
}

func TestWithoutAClusterBroadcastsStayLocal(t *testing.T) {
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	h := NewHub(&lo, nil)
	h.SetAuthorizedResolver(teamResolver(h))
	agent := connect(h, 1)

	h.BroadcastToAuthorized([]Assignment{{TeamID: null.IntFrom(10)}}, []byte(`1`), "")
	expect(t, agent, `1`)
	h.SubscribeOpenConv(agent, "c")
	h.BroadcastToSubscribers([]string{"c"}, []byte(`2`))
	expect(t, agent, `2`)
	h.BroadcastMessage(models.BroadcastMessage{Data: []byte(`3`)})
	expect(t, agent, `3`)
}
