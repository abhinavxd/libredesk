package cluster

import (
	"context"
	"sync"
	"time"

	"github.com/abhinavxd/libredesk/internal/metrics"
	"github.com/redis/go-redis/v9"
	"github.com/zerodha/logf"
)

const keyPrefix = "libredesk:cluster:"

// Locker coordinates background work between instances. A nil *Locker lets every caller run,
// which is right for a single instance.
type Locker struct {
	rdb        *redis.Client
	lo         *logf.Logger
	instanceID string
}

// NewLocker returns a locker on rdb that identifies this process as instanceID.
func NewLocker(rdb *redis.Client, lo *logf.Logger, instanceID string) *Locker {
	return &Locker{rdb: rdb, lo: lo, instanceID: instanceID}
}

// TryRun reports whether this instance should run the named periodic job now. The first
// instance to ask in each window of ttl wins; the lock then expires on its own, so the job
// runs about once per ttl across the cluster. Pass a ttl slightly below the job's interval.
// On a Redis error the run is skipped: running a job twice is worse than running it late.
func (l *Locker) TryRun(ctx context.Context, job string, ttl time.Duration) bool {
	if l == nil {
		metrics.ScheduledJobRuns.Inc(job, "ran")
		return true
	}
	ok, err := l.rdb.SetNX(ctx, keyPrefix+"job:"+job, l.instanceID, ttl).Result()
	if err != nil {
		l.lo.Error("error taking job lock, skipping this run", "job", job, "error", err)
		metrics.ScheduledJobRuns.Inc(job, "skipped")
		return false
	}
	if ok {
		metrics.ScheduledJobRuns.Inc(job, "ran")
	} else {
		metrics.ScheduledJobRuns.Inc(job, "skipped")
	}
	return ok
}

// JobTTL is the lock window for a job that runs every interval: long enough to cover the
// clock skew between instances' tickers, short enough to free the next run.
func JobTTL(interval time.Duration) time.Duration {
	ttl := interval * 9 / 10
	return max(ttl, time.Second)
}

// renewScript extends a lease only while this instance still holds it.
var renewScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0`)

// releaseScript deletes a lease only while this instance still holds it.
var releaseScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0`)

// RunAsLeader runs fn while this instance holds the named lease, and keeps competing for it
// until ctx is done. Only one instance in the cluster runs fn at a time. fn's context is
// cancelled when the lease is lost (for example, Redis was unreachable for longer than ttl),
// and fn must return promptly after that. With a nil Locker, fn simply runs once with ctx.
func (l *Locker) RunAsLeader(ctx context.Context, name string, ttl time.Duration, fn func(ctx context.Context)) {
	if l == nil {
		fn(ctx)
		return
	}
	key := keyPrefix + "leader:" + name
	renewEvery := ttl / 3
	for ctx.Err() == nil {
		ok, err := l.rdb.SetNX(ctx, key, l.instanceID, ttl).Result()
		if err != nil || !ok {
			if err != nil && ctx.Err() == nil {
				l.lo.Error("error competing for leadership", "name", name, "error", err)
			}
			sleep(ctx, renewEvery)
			continue
		}

		l.lo.Info("acquired leadership", "name", name, "instance", l.instanceID)
		leadCtx, cancel := context.WithCancel(ctx)
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer cancel()
			l.keepLease(leadCtx, key, ttl, renewEvery)
		}()
		fn(leadCtx)
		cancel()
		wg.Wait()

		releaseCtx, done := context.WithTimeout(context.Background(), 2*time.Second)
		_ = releaseScript.Run(releaseCtx, l.rdb, []string{key}, l.instanceID).Err()
		done()
		if ctx.Err() == nil {
			l.lo.Warn("lost leadership, competing again", "name", name, "instance", l.instanceID)
			sleep(ctx, renewEvery)
		}
	}
}

// keepLease renews the lease until ctx is done or the lease cannot be renewed in time.
func (l *Locker) keepLease(ctx context.Context, key string, ttl, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	lastRenewed := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		rctx, cancel := context.WithTimeout(ctx, every)
		n, err := renewScript.Run(rctx, l.rdb, []string{key}, l.instanceID, ttl.Milliseconds()).Int()
		cancel()
		switch {
		case err == nil && n == 1:
			lastRenewed = time.Now()
		case err == nil:
			// Another instance holds the key: the lease expired while we could not renew it.
			return
		default:
			if ctx.Err() != nil {
				return
			}
			l.lo.Error("error renewing leadership lease", "key", key, "error", err)
			// Give up before the lease can expire, so two leaders never overlap.
			if time.Since(lastRenewed) > ttl-every {
				return
			}
		}
	}
}
