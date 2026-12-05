package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/ratelimit"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/valyala/fasthttp"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
	"golang.org/x/crypto/bcrypt"
)

func twoFactorLoginStatus(t *testing.T, app *App, token, code string) (int, string) {
	t.Helper()
	ctx := &fasthttp.RequestCtx{}
	body, _ := json.Marshal(twoFactorLoginRequest{Token: token, Code: code})
	ctx.Request.Header.SetContentType("application/json")
	ctx.Request.SetBody(body)
	if err := handleTwoFactorLogin(&fastglue.Request{RequestCtx: ctx, Context: app}); err != nil {
		t.Fatal(err)
	}
	return ctx.Response.StatusCode(), string(ctx.Response.Body())
}

func TestTwoFactorChallengeEndsAfterRepeatedWrongCodes(t *testing.T) {
	db := testutil.NewDB(t, "cmd_two_factor")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	i18n := testutil.NewI18n(t)
	users, err := user.New(i18n, user.Opts{DB: db, Lo: &lo, EncryptionKey: "0123456789abcdef0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	app := &App{lo: &lo, i18n: i18n, user: users, redis: rdb}

	var id int
	if err := db.Get(&id, `INSERT INTO users (type, email, first_name) VALUES ('agent', 'ana@example.com', 'Ana') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO user_two_factor (user_id, secret, enabled_at) VALUES ($1, 'x', NOW())`, id)

	if code, _ := twoFactorLoginStatus(t, app, "missing", "123456"); code == fasthttp.StatusOK {
		t.Fatal("an unknown challenge was accepted")
	}

	token, err := newTwoFactorChallenge(app, id)
	if err != nil {
		t.Fatal(err)
	}
	if ttl := mr.TTL(twoFactorKeyPrefix + token); ttl <= 0 || ttl > twoFactorChallengeTTL {
		t.Fatalf("challenge ttl %s", ttl)
	}
	for i := 1; i <= twoFactorMaxAttempts; i++ {
		if code, _ := twoFactorLoginStatus(t, app, token, "000000"); code == fasthttp.StatusOK {
			t.Fatal("a wrong code signed in")
		}
	}
	if mr.Exists(twoFactorKeyPrefix + token) {
		t.Fatal("the challenge survived repeated wrong codes")
	}
}

func loginStatus(t *testing.T, app *App, email, password string) int {
	t.Helper()
	ctx := &fasthttp.RequestCtx{}
	body, _ := json.Marshal(loginRequest{Email: email, Password: password})
	ctx.Request.Header.SetContentType("application/json")
	ctx.Request.SetBody(body)
	if err := handleLogin(&fastglue.Request{RequestCtx: ctx, Context: app}); err != nil {
		t.Fatal(err)
	}
	return ctx.Response.StatusCode()
}

func TestAccountLockoutAfterFailedSignIns(t *testing.T) {
	db := testutil.NewDB(t, "cmd_login_lockout")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	i18n := testutil.NewI18n(t)
	users, err := user.New(i18n, user.Opts{DB: db, Lo: &lo, EncryptionKey: "0123456789abcdef0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	app := &App{lo: &lo, i18n: i18n, user: users, redis: rdb, loginLockout: ratelimit.NewLockout(rdb, 3, 15*time.Minute)}

	hash, _ := bcrypt.GenerateFromPassword([]byte("Right-pass-123!"), bcrypt.MinCost)
	var id int
	if err := db.Get(&id, `INSERT INTO users (type, email, first_name, password, enabled) VALUES ('agent', 'ana@example.com', 'Ana', $1, true) RETURNING id`, string(hash)); err != nil {
		t.Fatal(err)
	}

	for range 3 {
		if code := loginStatus(t, app, "Ana@Example.com", "wrong"); code == fasthttp.StatusOK || code == fasthttp.StatusTooManyRequests {
			t.Fatalf("wrong password: HTTP %d", code)
		}
	}
	// Locked even with the right password, and the email's case does not matter.
	if code := loginStatus(t, app, "ana@example.com", "Right-pass-123!"); code != fasthttp.StatusTooManyRequests {
		t.Fatalf("locked account: HTTP %d", code)
	}
	if code := loginStatus(t, app, "other@example.com", "wrong"); code == fasthttp.StatusTooManyRequests {
		t.Fatal("another account was locked")
	}

	// Wrong two-factor codes lock the user even across fresh challenges.
	db.MustExec(`INSERT INTO user_two_factor (user_id, secret, enabled_at) VALUES ($1, 'x', NOW())`, id)
	resetLoginFailures(app, umodels.User{ID: id, Email: null.StringFrom("ana@example.com")})
	for range 3 {
		token, err := newTwoFactorChallenge(app, id)
		if err != nil {
			t.Fatal(err)
		}
		if code, _ := twoFactorLoginStatus(t, app, token, "000000"); code == fasthttp.StatusOK {
			t.Fatal("a wrong code signed in")
		}
	}
	token, err := newTwoFactorChallenge(app, id)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := twoFactorLoginStatus(t, app, token, "000000"); code != fasthttp.StatusTooManyRequests {
		t.Fatalf("two-factor step of a locked user: HTTP %d", code)
	}
	if code := loginStatus(t, app, "ana@example.com", "Right-pass-123!"); code != fasthttp.StatusTooManyRequests {
		t.Fatalf("password step of a user locked at the two-factor step: HTTP %d", code)
	}
}
