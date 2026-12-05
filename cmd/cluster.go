package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/abhinavxd/libredesk/internal/automation"
	"github.com/abhinavxd/libredesk/internal/cluster"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/redis/go-redis/v9"
	"github.com/zerodha/logf"
)

// Process modes, set with app.cluster.mode.
const (
	// modeAll serves the web app and runs the background work: a single instance, or any
	// number of identical ones.
	modeAll = "all"
	// modeWeb serves the web app (HTTP API, agent and widget websockets, channel webhooks) and
	// processes what it receives, leaving scheduled jobs, inbox polling and the outgoing queue
	// to worker instances.
	modeWeb = "web"
	// modeWorker runs scheduled jobs, inbox polling and the outgoing queue, without serving
	// the web app.
	modeWorker = "worker"
)

// leaderLeaseTTL bounds how long a stopped or partitioned instance keeps a job or inbox
// poller before another instance takes it over.
const leaderLeaseTTL = 30 * time.Second

// Cluster event topics handled in cmd.
const (
	topicLiveChat  = "livechat.deliver"
	topicReload    = "app.reload"
	topicAgent     = "user.agent_cache"
	topicAutomRule = "automation.rules"
)

// Kinds of in-memory state reloaded on every instance after a change.
const (
	reloadSettings_  = "settings"
	reloadTemplates_ = "templates"
	reloadAuth_      = "auth"
	reloadInbox_     = "inbox"
)

type liveChatEvent struct {
	InboxID   int             `json:"inbox_id"`
	ContactID string          `json:"contact_id"`
	Data      json.RawMessage `json:"data"`
}

type reloadEvent struct {
	From string `json:"from"`
	Kind string `json:"kind"`
	ID   int    `json:"id,omitempty"`
}

// clusterNode is this instance's place in a cluster. A nil *clusterNode is a single instance
// that does everything itself.
type clusterNode struct {
	mode     string
	leaseTTL time.Duration
	lo       *logf.Logger
	bus      *cluster.Bus
	locker   *cluster.Locker
	presence *cluster.Presence
}

// clusterMode returns the configured process mode.
func clusterMode() (string, error) {
	mode := ko.String("app.cluster.mode")
	switch mode {
	case "":
		return modeAll, nil
	case modeAll, modeWeb, modeWorker:
		return mode, nil
	}
	return "", fmt.Errorf("app.cluster.mode must be %q, %q or %q, not %q", modeAll, modeWeb, modeWorker, mode)
}

// initCluster joins the cluster when app.cluster.enabled is set, sharing websocket broadcasts,
// agent presence and cache invalidations with the other instances through Redis. It returns
// nil for a single instance.
func initCluster(rdb *redis.Client, hub *ws.Hub, users *user.Manager, engine *automation.Engine) (*clusterNode, error) {
	mode, err := clusterMode()
	if err != nil {
		return nil, err
	}
	if !ko.Bool("app.cluster.enabled") {
		if mode != modeAll {
			return nil, fmt.Errorf("app.cluster.mode %q needs app.cluster.enabled", mode)
		}
		return nil, nil
	}

	lo := initLogger("cluster")
	bus := cluster.NewBus(rdb, lo, "")
	n := &clusterNode{
		mode:     mode,
		leaseTTL: leaderLeaseTTL,
		lo:       lo,
		bus:      bus,
		locker:   cluster.NewLocker(rdb, lo, bus.InstanceID()),
		presence: cluster.NewPresence(rdb, lo, bus.InstanceID(), hub.ConnectedUserIDs),
	}
	hub.SetCluster(bus, n.presence)

	users.SetCacheInvalidationHook(func(id int) { n.announce(topicAgent, reloadEvent{ID: id}) })
	bus.Handle(topicAgent, func(p json.RawMessage) {
		if e, ok := n.remote(p); ok {
			users.DropCachedAgent(e.ID)
		}
	})
	engine.SetRulesChangedHook(func() { n.announce(topicAutomRule, reloadEvent{}) })
	bus.Handle(topicAutomRule, func(p json.RawMessage) {
		if _, ok := n.remote(p); ok {
			engine.ReloadRules()
		}
	})
	engine.SetTimeTriggerGate(func(ctx context.Context) bool {
		return n.runsJobs() && n.locker.TryRun(ctx, "automation_time_triggers", cluster.JobTTL(time.Hour))
	})

	lo.Info("joined cluster", "instance", bus.InstanceID(), "mode", mode)
	return n, nil
}

// start registers the handlers that need the app and starts listening to the other instances.
func (n *clusterNode) start(ctx context.Context, app *App) {
	if n == nil {
		return
	}
	n.bus.Handle(topicLiveChat, func(p json.RawMessage) {
		var e liveChatEvent
		if err := json.Unmarshal(p, &e); err != nil {
			return
		}
		if lc := liveChatInbox(app.inbox, e.InboxID); lc != nil {
			lc.DeliverLocal(e.ContactID, e.Data, "cluster")
		}
	})
	n.bus.Handle(topicReload, func(p json.RawMessage) {
		e, ok := n.remote(p)
		if !ok {
			return
		}
		if err := reloadLocal(app, e); err != nil {
			n.lo.Error("error applying a change made on another instance", "kind", e.Kind, "id", e.ID, "error", err)
		}
	})
	go n.bus.Run(ctx)
	go n.presence.Run(ctx)
}

// announce tells the other instances about a change made on this one.
func (n *clusterNode) announce(topic string, e reloadEvent) {
	if n == nil {
		return
	}
	e.From = n.bus.InstanceID()
	if err := n.bus.Publish(topic, e); err != nil {
		n.lo.Error("error announcing a change to the other instances", "topic", topic, "kind", e.Kind, "error", err)
	}
}

// remote decodes a change announcement, reporting false for this instance's own.
func (n *clusterNode) remote(p json.RawMessage) (reloadEvent, bool) {
	var e reloadEvent
	if err := json.Unmarshal(p, &e); err != nil {
		return e, false
	}
	return e, e.From != n.bus.InstanceID()
}

// servesWeb reports whether this instance serves the web app.
func (n *clusterNode) servesWeb() bool {
	return n == nil || n.mode != modeWorker
}

// runsJobs reports whether this instance takes part in background work.
func (n *clusterNode) runsJobs() bool {
	return n == nil || n.mode != modeWeb
}

// singleton runs a background job on exactly one worker instance of the cluster at a time,
// moving it to another one if its instance stops. A single instance just runs it.
func (n *clusterNode) singleton(ctx context.Context, name string, run func(ctx context.Context)) {
	if n == nil {
		go run(ctx)
		return
	}
	if !n.runsJobs() {
		return
	}
	go n.locker.RunAsLeader(ctx, "job:"+name, n.leaseTTL, func(lctx context.Context) {
		run(lctx)
		// Some jobs start goroutines and return: hold the lease until they are told to stop.
		<-lctx.Done()
	})
}

// receiverRunner keeps a single instance polling each mailbox or Telegram bot. Channels that
// only receive through webhooks need no poller, so their receivers run everywhere.
func (n *clusterNode) receiverRunner() inbox.ReceiverRunner {
	return func(ctx context.Context, inb inbox.Inbox, receive func(context.Context) error) {
		switch inb.Channel() {
		case inbox.ChannelEmail, inbox.ChannelTelegram:
		default:
			if err := receive(ctx); err != nil {
				n.lo.Error("error starting inbox receiver", "inbox_id", inb.Identifier(), "error", err)
			}
			return
		}
		if !n.runsJobs() {
			return
		}
		n.locker.RunAsLeader(ctx, "inbox:"+strconv.Itoa(inb.Identifier()), n.leaseTTL, func(lctx context.Context) {
			if err := receive(lctx); err != nil {
				n.lo.Error("error starting inbox receiver", "inbox_id", inb.Identifier(), "error", err)
			}
			// A receiver with nothing to poll returns at once: keep the lease so it is not
			// restarted in a loop.
			<-lctx.Done()
		})
	}
}

// liveChatPublisher returns the publisher a live chat inbox hands widget payloads to, or nil
// for a single instance.
func (n *clusterNode) liveChatPublisher() livechat.Publisher {
	if n == nil {
		return nil
	}
	return func(inboxID int, contactID string, payload []byte) {
		if err := n.bus.Publish(topicLiveChat, liveChatEvent{InboxID: inboxID, ContactID: contactID, Data: payload}); err != nil {
			n.lo.Error("error publishing widget update", "inbox_id", inboxID, "error", err)
		}
	}
}

func liveChatInbox(mgr *inbox.Manager, id int) *livechat.LiveChat {
	inb, err := mgr.Get(id)
	if err != nil {
		return nil
	}
	lc, _ := inb.(*livechat.LiveChat)
	return lc
}

// reloadLocal applies, on this instance, a change made on another one.
func reloadLocal(app *App, e reloadEvent) error {
	switch e.Kind {
	case reloadSettings_:
		return reloadSettingsLocal(app)
	case reloadTemplates_:
		return reloadTemplatesLocal(app)
	case reloadAuth_:
		return reloadAuthLocal(app)
	case reloadInbox_:
		return reloadInboxLocal(app, e.ID)
	}
	return nil
}
