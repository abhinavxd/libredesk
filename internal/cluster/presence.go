package cluster

import (
	"context"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/zerodha/logf"
)

const (
	presenceHeartbeat = 15 * time.Second
	presenceTTL       = 3 * presenceHeartbeat
)

// Presence records which agents have a websocket open on which instance, so an instance
// does not mark an agent offline while they are still connected to another one.
// A nil *Presence knows only about this instance.
type Presence struct {
	rdb        *redis.Client
	lo         *logf.Logger
	instanceID string
	local      func() []int
}

// NewPresence returns a presence tracker. local lists the users connected to this instance.
func NewPresence(rdb *redis.Client, lo *logf.Logger, instanceID string, local func() []int) *Presence {
	return &Presence{rdb: rdb, lo: lo, instanceID: instanceID, local: local}
}

func presenceKey(userID int) string {
	return keyPrefix + "presence:" + strconv.Itoa(userID)
}

// Run refreshes this instance's entries until ctx is done, then removes them.
func (p *Presence) Run(ctx context.Context) {
	if p == nil {
		return
	}
	t := time.NewTicker(presenceHeartbeat)
	defer t.Stop()
	for {
		p.refresh(ctx)
		select {
		case <-ctx.Done():
			cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			for _, id := range p.local() {
				p.Disconnected(cleanup, id)
			}
			cancel()
			return
		case <-t.C:
		}
	}
}

func (p *Presence) refresh(ctx context.Context) {
	ids := p.local()
	if len(ids) == 0 {
		return
	}
	expires := time.Now().Add(presenceTTL).Unix()
	pipe := p.rdb.Pipeline()
	for _, id := range ids {
		key := presenceKey(id)
		pipe.HSet(ctx, key, p.instanceID, expires)
		pipe.Expire(ctx, key, presenceTTL+presenceHeartbeat)
	}
	if _, err := pipe.Exec(ctx); err != nil && ctx.Err() == nil {
		p.lo.Error("error refreshing agent presence", "error", err)
	}
}

// Connected records that userID has a socket on this instance.
func (p *Presence) Connected(ctx context.Context, userID int) {
	if p == nil {
		return
	}
	key := presenceKey(userID)
	pipe := p.rdb.Pipeline()
	pipe.HSet(ctx, key, p.instanceID, time.Now().Add(presenceTTL).Unix())
	pipe.Expire(ctx, key, presenceTTL+presenceHeartbeat)
	if _, err := pipe.Exec(ctx); err != nil {
		p.lo.Error("error recording agent presence", "user_id", userID, "error", err)
	}
}

// Disconnected records that userID has no socket left on this instance.
func (p *Presence) Disconnected(ctx context.Context, userID int) {
	if p == nil {
		return
	}
	if err := p.rdb.HDel(ctx, presenceKey(userID), p.instanceID).Err(); err != nil {
		p.lo.Error("error clearing agent presence", "user_id", userID, "error", err)
	}
}

// ConnectedElsewhere reports whether userID has a live socket on another instance.
// On a Redis error it answers true, so an agent is not marked offline by mistake.
func (p *Presence) ConnectedElsewhere(ctx context.Context, userID int) bool {
	if p == nil {
		return false
	}
	entries, err := p.rdb.HGetAll(ctx, presenceKey(userID)).Result()
	if err != nil {
		p.lo.Error("error reading agent presence", "user_id", userID, "error", err)
		return true
	}
	now := time.Now().Unix()
	for instance, exp := range entries {
		if instance == p.instanceID {
			continue
		}
		if until, err := strconv.ParseInt(exp, 10, 64); err == nil && until > now {
			return true
		}
	}
	return false
}
