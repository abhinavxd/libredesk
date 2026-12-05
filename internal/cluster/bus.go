// Package cluster lets several libredesk instances share real-time events and coordinate
// background work through Redis: a publish/subscribe bus, per-run job locks and leader leases.
package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/zerodha/logf"
)

// DefaultChannel is the Redis channel events are published on.
const DefaultChannel = "libredesk:cluster:events"

// Handler processes one event payload. It runs on every instance, the publisher's included.
type Handler func(payload json.RawMessage)

type envelope struct {
	Topic   string          `json:"t"`
	From    string          `json:"f"`
	Payload json.RawMessage `json:"p"`
}

// Bus fans events out to every instance through Redis Pub/Sub. A nil *Bus is valid and
// runs handlers in-process only, which is what a single instance needs.
type Bus struct {
	rdb        *redis.Client
	lo         *logf.Logger
	channel    string
	instanceID string

	mu       sync.RWMutex
	handlers map[string]Handler
	ready    chan struct{}
}

// NewBus returns a bus on rdb. Call Run to start receiving.
func NewBus(rdb *redis.Client, lo *logf.Logger, channel string) *Bus {
	if channel == "" {
		channel = DefaultChannel
	}
	return &Bus{
		rdb:        rdb,
		lo:         lo,
		channel:    channel,
		instanceID: NewInstanceID(),
		handlers:   map[string]Handler{},
		ready:      make(chan struct{}),
	}
}

// NewInstanceID returns a readable, unique id for this process.
func NewInstanceID() string {
	host, _ := os.Hostname()
	if host == "" {
		host = "libredesk"
	}
	return fmt.Sprintf("%s-%d-%s", host, os.Getpid(), uuid.NewString()[:8])
}

// InstanceID identifies this process on the bus.
func (b *Bus) InstanceID() string {
	if b == nil {
		return "local"
	}
	return b.instanceID
}

// Handle registers the handler of a topic. Register handlers before Run.
func (b *Bus) Handle(topic string, h Handler) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.handlers[topic] = h
	b.mu.Unlock()
}

// Publish sends an event to every instance. If Redis refuses it, the event is handled
// locally so this instance's clients still get it.
func (b *Bus) Publish(topic string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshalling %s event: %w", topic, err)
	}
	if b == nil {
		return errors.New("cluster bus is not configured")
	}
	msg, err := json.Marshal(envelope{Topic: topic, From: b.instanceID, Payload: raw})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := b.rdb.Publish(ctx, b.channel, msg).Err(); err != nil {
		b.lo.Error("error publishing cluster event, delivering locally only", "topic", topic, "error", err)
		b.dispatch(envelope{Topic: topic, From: b.instanceID, Payload: raw})
		return err
	}
	return nil
}

// Run subscribes and dispatches events until ctx is done, resubscribing after errors.
func (b *Bus) Run(ctx context.Context) {
	if b == nil {
		return
	}
	readyOnce := sync.Once{}
	for ctx.Err() == nil {
		sub := b.rdb.Subscribe(ctx, b.channel)
		if _, err := sub.Receive(ctx); err != nil {
			_ = sub.Close()
			if ctx.Err() != nil {
				return
			}
			b.lo.Error("error subscribing to cluster events, retrying", "error", err)
			sleep(ctx, 2*time.Second)
			continue
		}
		readyOnce.Do(func() { close(b.ready) })
		b.lo.Info("subscribed to cluster events", "channel", b.channel, "instance", b.instanceID)

		ch := sub.Channel(redis.WithChannelHealthCheckInterval(30 * time.Second))
	loop:
		for {
			select {
			case <-ctx.Done():
				break loop
			case m, ok := <-ch:
				if !ok {
					break loop
				}
				var env envelope
				if err := json.Unmarshal([]byte(m.Payload), &env); err != nil {
					b.lo.Warn("dropping malformed cluster event", "error", err)
					continue
				}
				b.dispatch(env)
			}
		}
		_ = sub.Close()
		if ctx.Err() == nil {
			b.lo.Warn("cluster event subscription closed, resubscribing")
			sleep(ctx, time.Second)
		}
	}
}

// Ready is closed once the first subscription is active.
func (b *Bus) Ready() <-chan struct{} {
	return b.ready
}

func (b *Bus) dispatch(env envelope) {
	b.mu.RLock()
	h, ok := b.handlers[env.Topic]
	b.mu.RUnlock()
	if !ok {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			b.lo.Error("panic in cluster event handler", "topic", env.Topic, "panic", r)
		}
	}()
	h(env.Payload)
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
