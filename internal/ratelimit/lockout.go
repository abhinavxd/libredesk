package ratelimit

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// Lockout locks an account after repeated failed sign-in attempts, whatever address they come
// from. Counts live in Redis so every instance sees them. A lock ends on its own once the window
// since the first failure has passed.
type Lockout struct {
	redis       *redis.Client
	maxAttempts int64
	window      time.Duration
}

// NewLockout returns a Lockout that locks after maxAttempts failures within window. With
// maxAttempts <= 0 it never locks.
func NewLockout(rd *redis.Client, maxAttempts int, window time.Duration) *Lockout {
	return &Lockout{redis: rd, maxAttempts: int64(maxAttempts), window: window}
}

func lockoutKey(account string) string { return "login_fail:" + account }

// Locked reports whether account is locked and for how long. Redis errors leave it unlocked,
// like the rate limiter does, so a Redis outage does not lock everybody out.
func (l *Lockout) Locked(ctx context.Context, account string) (bool, time.Duration) {
	if l == nil || l.maxAttempts <= 0 {
		return false, 0
	}
	key := lockoutKey(account)
	pipe := l.redis.Pipeline()
	countCmd := pipe.Get(ctx, key)
	ttlCmd := pipe.PTTL(ctx, key)
	_, _ = pipe.Exec(ctx)
	count, err := countCmd.Int64()
	if err != nil || count < l.maxAttempts {
		return false, 0
	}
	ttl := ttlCmd.Val()
	if ttl <= 0 {
		ttl = l.window
	}
	return true, ttl
}

// Fail records a failed attempt. The window starts at the first failure.
func (l *Lockout) Fail(ctx context.Context, account string) {
	if l == nil || l.maxAttempts <= 0 {
		return
	}
	key := lockoutKey(account)
	pipe := l.redis.TxPipeline()
	pipe.Incr(ctx, key)
	pipe.ExpireNX(ctx, key, l.window)
	_, _ = pipe.Exec(ctx)
}

// Reset clears the failures of the given accounts, after a successful sign-in or a password reset.
func (l *Lockout) Reset(ctx context.Context, accounts ...string) {
	if l == nil || len(accounts) == 0 {
		return
	}
	keys := make([]string, len(accounts))
	for i, a := range accounts {
		keys[i] = lockoutKey(a)
	}
	_ = l.redis.Del(ctx, keys...).Err()
}
