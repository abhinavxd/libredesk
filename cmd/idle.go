package main

import (
	"context"
	"crypto/tls"
	"log"
	"net"
	"time"

	"github.com/abhinavxd/libredesk/internal/colorlog"
	"github.com/abhinavxd/libredesk/internal/idle"
	"github.com/jmoiron/sqlx"
	"github.com/redis/go-redis/v9"
	"github.com/zerodha/fastglue"
)

const (
	// idlePoolConnMaxIdleTime is how long an unused database or Redis connection stays open while
	// idle gating is on. Open connections send TCP keepalives, which keep a sleeping host awake.
	idlePoolConnMaxIdleTime = time.Minute

	// dbConnectTimeout bounds how long startup keeps retrying the database, which may itself be
	// waking up from sleep when the app starts.
	dbConnectTimeout = 2 * time.Minute
)

// initIdle turns on idle gating when `app.idle_timeout` is set: background jobs stand down once
// nothing has used the app for that long, so a host such as Railway can put it to sleep.
func initIdle() {
	d := ko.Duration("app.idle_timeout")
	idle.Configure(d)
	if d > 0 {
		colorlog.Green("Idle gating on: background jobs pause %s after the last request", d)
	}
}

// trackActivity counts every HTTP request as activity.
func trackActivity(g *fastglue.Fastglue) {
	g.Before(func(r *fastglue.Request) *fastglue.Request {
		idle.Touch()
		return r
	})
}

// watchIdle logs when the app goes idle and when it becomes active again.
func watchIdle(ctx context.Context) {
	if !idle.Enabled() {
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	wasActive := true
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			active := idle.Active()
			if active != wasActive {
				if active {
					log.Println("idle: activity resumed, background jobs running")
				} else {
					log.Printf("idle: no activity for %s, background jobs paused", idle.Timeout())
				}
				wasActive = active
			}
		}
	}
}

// connectDB connects to the database, retrying for a while in case it is still starting or
// waking from sleep.
func connectDB(dsn string) *sqlx.DB {
	deadline := time.Now().Add(dbConnectTimeout)
	wait := time.Second
	for {
		db, err := sqlx.Connect("postgres", dsn)
		if err == nil {
			return db
		}
		if time.Now().After(deadline) {
			log.Fatalf("error connecting to DB: %v", err)
		}
		log.Printf("error connecting to DB, retrying in %s: %v", wait, err)
		time.Sleep(wait)
		wait = min(wait*2, 10*time.Second)
	}
}

// applyIdleDBSettings closes unused database connections while idle gating is on.
func applyIdleDBSettings(db *sqlx.DB) {
	if idle.Enabled() {
		db.SetConnMaxIdleTime(idlePoolConnMaxIdleTime)
	}
}

// applyIdleRedisSettings stops idle Redis connections from sending TCP keepalives while idle
// gating is on. go-redis has no background reaper, so idle connections otherwise stay open and
// probe the server every few minutes. Stale connections are dropped when next taken from the pool.
func applyIdleRedisSettings(opts *redis.Options) {
	if !idle.Enabled() {
		return
	}
	opts.ConnMaxIdleTime = idlePoolConnMaxIdleTime
	opts.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialer := &net.Dialer{Timeout: opts.DialTimeout, KeepAlive: -1}
		if opts.DialTimeout == 0 {
			dialer.Timeout = 5 * time.Second
		}
		if opts.TLSConfig == nil {
			return dialer.DialContext(ctx, network, addr)
		}
		return (&tls.Dialer{NetDialer: dialer, Config: opts.TLSConfig}).DialContext(ctx, network, addr)
	}
}
