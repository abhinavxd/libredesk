package ratelimit

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/logf"
)

func TestLockoutLocksAfterMaxAttempts(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { client.Close() })
	ctx := context.Background()
	l := NewLockout(client, 3, 15*time.Minute)

	for range 2 {
		l.Fail(ctx, "email:ana@example.com")
	}
	if locked, _ := l.Locked(ctx, "email:ana@example.com"); locked {
		t.Fatal("locked before the limit")
	}
	l.Fail(ctx, "email:ana@example.com")
	locked, wait := l.Locked(ctx, "email:ana@example.com")
	if !locked || wait <= 0 || wait > 15*time.Minute {
		t.Fatalf("locked=%v wait=%v", locked, wait)
	}
	if locked, _ := l.Locked(ctx, "email:other@example.com"); locked {
		t.Fatal("another account was locked")
	}

	// The window is counted from the first failure, so it ends on its own.
	server.FastForward(16 * time.Minute)
	if locked, _ := l.Locked(ctx, "email:ana@example.com"); locked {
		t.Fatal("still locked after the window")
	}

	for range 3 {
		l.Fail(ctx, "user:7")
	}
	l.Reset(ctx, "user:7")
	if locked, _ := l.Locked(ctx, "user:7"); locked {
		t.Fatal("still locked after a reset")
	}

	// Redis down: nobody is locked out.
	for range 3 {
		l.Fail(ctx, "user:8")
	}
	server.SetError("down")
	if locked, _ := l.Locked(ctx, "user:8"); locked {
		t.Fatal("locked while redis is down")
	}

	if locked, _ := NewLockout(client, 0, time.Minute).Locked(ctx, "user:8"); locked {
		t.Fatal("a disabled lockout locked")
	}
}

func TestCheckKeyCountsPerIdentity(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { client.Close() })
	lo := logf.New(logf.Opts{})
	limiter := New(client, &lo, "")
	limiter.AddRule(Rule{Name: "api", Enabled: true, RequestsPerMinute: 2})

	req := func() *fasthttp.RequestCtx {
		var r fasthttp.RequestCtx
		r.Init(&fasthttp.Request{}, nil, nil)
		return &r
	}
	for range 2 {
		if err := limiter.CheckKey(req(), "api", "key-a"); err != nil {
			t.Fatal(err)
		}
	}
	r := req()
	if err := limiter.CheckKey(r, "api", "key-a"); err != ErrExceeded {
		t.Fatalf("third request: %v", err)
	}
	if r.Response.StatusCode() != fasthttp.StatusTooManyRequests {
		t.Fatalf("HTTP %d", r.Response.StatusCode())
	}
	// Another key from the same address has its own budget.
	if err := limiter.CheckKey(req(), "api", "key-b"); err != nil {
		t.Fatal(err)
	}
	for _, k := range server.Keys() {
		if k == "rate_limit:api:key:key-a" {
			t.Fatal("the raw key was stored in redis")
		}
	}
}
