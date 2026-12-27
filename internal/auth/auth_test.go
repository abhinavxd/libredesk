package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/alicebob/miniredis/v2"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/redis/go-redis/v9"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
	"github.com/zerodha/simplesessions/v3"
	"golang.org/x/oauth2"
)

type testOIDCKeys struct {
	payload []byte
}

type sessionRedisHook struct {
	process  func(redis.Cmder) error
	pipeline func([]redis.Cmder) error
}

func (k testOIDCKeys) VerifySignature(context.Context, string) ([]byte, error) {
	return k.payload, nil
}

func (h sessionRedisHook) DialHook(next redis.DialHook) redis.DialHook {
	return next
}

func (h sessionRedisHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if h.process != nil {
			if err := h.process(cmd); err != nil {
				return err
			}
		}
		return next(ctx, cmd)
	}
}

func (h sessionRedisHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		if h.pipeline != nil {
			if err := h.pipeline(cmds); err != nil {
				return err
			}
		}
		return next(ctx, cmds)
	}
}

func TestOIDCEmailVerification(t *testing.T) {
	for _, tt := range []struct {
		name          string
		email         string
		verified      any
		verifyEmail   bool
		reload        bool
		failReload    bool
		failureFirst  bool
		userInfo      map[string]any
		userInfoError bool
		want          bool
		wantUserInfo  bool
	}{
		{name: "verified", reload: true, email: "agent@example.com", verified: true, verifyEmail: true, want: true},
		{name: "unverified", reload: true, email: "agent@example.com", verified: false, verifyEmail: true},
		{name: "unverified cannot use userinfo", email: "agent@example.com", verified: false, verifyEmail: true, userInfo: map[string]any{"sub": "test-user", "email": "agent@example.com", "email_verified": true}},
		{name: "missing verification uses userinfo", email: "agent@example.com", verifyEmail: true, userInfo: map[string]any{"sub": "test-user", "email": "agent@example.com", "email_verified": true}, want: true, wantUserInfo: true},
		{name: "userinfo unverified", email: "agent@example.com", verifyEmail: true, userInfo: map[string]any{"sub": "test-user", "email": "agent@example.com", "email_verified": false}, wantUserInfo: true},
		{name: "userinfo silent", email: "agent@example.com", verifyEmail: true, userInfo: map[string]any{"sub": "test-user", "email": "agent@example.com"}, wantUserInfo: true},
		{name: "userinfo subject mismatch", email: "agent@example.com", verifyEmail: true, userInfo: map[string]any{"sub": "other-user", "email": "agent@example.com", "email_verified": true}, wantUserInfo: true},
		{name: "userinfo email missing", email: "agent@example.com", verifyEmail: true, userInfo: map[string]any{"sub": "test-user", "email_verified": true}, wantUserInfo: true},
		{name: "userinfo failure", email: "agent@example.com", verifyEmail: true, userInfoError: true, wantUserInfo: true},
		{name: "empty email falls back", email: "", verified: true, verifyEmail: true, userInfo: map[string]any{"sub": "test-user", "email": "agent@example.com", "email_verified": true}, want: true, wantUserInfo: true},
		{name: "verification cannot transfer between emails", email: "", verified: true, verifyEmail: true, userInfo: map[string]any{"sub": "test-user", "email": "other@example.com"}, wantUserInfo: true},
		{name: "blank email", email: " \t", verified: true, verifyEmail: true, userInfo: map[string]any{"sub": "test-user", "email": " \t", "email_verified": true}, wantUserInfo: true},
		{name: "verification disabled unverified", email: "agent@example.com", verified: false, want: true},
		{name: "verification disabled missing", reload: true, email: "agent@example.com", want: true},
		{name: "verification disabled empty email", userInfo: map[string]any{"sub": "test-user"}, wantUserInfo: true},
		{name: "failed reload enforces verification before failure", reload: true, failReload: true, email: "agent@example.com", verified: false, verifyEmail: true},
		{name: "failed reload enforces verification after failure", reload: true, failReload: true, failureFirst: true, email: "agent@example.com", verified: false, verifyEmail: true},
		{name: "failed reload accepts verified email", reload: true, failReload: true, email: "agent@example.com", verified: true, verifyEmail: true, want: true},
		{name: "failed reload verifies through userinfo", reload: true, failReload: true, failureFirst: true, email: "agent@example.com", verifyEmail: true, userInfo: map[string]any{"sub": "test-user", "email": "agent@example.com", "email_verified": true}, want: true, wantUserInfo: true},
		{name: "failed reload rejects missing verification", reload: true, failReload: true, email: "agent@example.com", verifyEmail: true, userInfo: map[string]any{"sub": "test-user", "email": "agent@example.com"}, wantUserInfo: true},
		{name: "failed reload cannot disable verification", reload: true, failReload: true, email: "agent@example.com", verified: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var token string
			userInfoCalls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/.well-known/openid-configuration":
					issuer := "http://" + r.Host
					json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "userinfo_endpoint": issuer + "/userinfo", "jwks_uri": issuer + "/jwks"})
				case "/token":
					json.NewEncoder(w).Encode(map[string]any{"access_token": "test-token", "token_type": "Bearer", "id_token": token})
				case "/userinfo":
					userInfoCalls++
					if r.Header.Get("Authorization") != "Bearer test-token" {
						t.Error("userinfo request missing access token")
					}
					if tt.userInfoError {
						http.Error(w, "unavailable", http.StatusServiceUnavailable)
						return
					}
					json.NewEncoder(w).Encode(tt.userInfo)
				case "/unavailable/.well-known/openid-configuration":
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			claims := map[string]any{"iss": server.URL, "aud": "desk", "sub": "test-user", "exp": time.Now().Add(time.Hour).Unix(), "email": tt.email}
			if tt.verified != nil {
				claims["email_verified"] = tt.verified
			}
			payload, err := json.Marshal(claims)
			if err != nil {
				t.Fatal(err)
			}
			token = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)) + "." + base64.RawURLEncoding.EncodeToString(payload) + ".c2ln"
			lo := logf.New(logf.Opts{})
			cfg := Config{Providers: []Provider{{ID: 1, ProviderURL: server.URL, ClientID: "desk", VerifyEmail: tt.verifyEmail, RedirectURL: func() (string, error) { return "https://app.example.com/finish", nil }}}}
			if tt.reload {
				cfg.Providers[0].VerifyEmail = !tt.verifyEmail
			}
			a, err := New(cfg, testutil.NewI18n(t), nil /** rd **/, &lo, nil /** dialControl **/)
			if err != nil {
				t.Fatal(err)
			}
			if tt.reload {
				cfg.Providers[0].VerifyEmail = tt.verifyEmail
				if tt.failReload {
					unavailable := Provider{ID: 2, ProviderURL: server.URL + "/unavailable"}
					if tt.failureFirst {
						cfg.Providers = append([]Provider{unavailable}, cfg.Providers...)
					} else {
						cfg.Providers = append(cfg.Providers, unavailable)
					}
				}
				if err := a.Reload(cfg); (err != nil) != tt.failReload {
					t.Fatalf("reload err = %v, want failure %v", err, tt.failReload)
				}
				if _, ok := a.providers[2]; ok {
					t.Fatal("unavailable provider became active")
				}
			}
			provider := a.providers[1]
			provider.verifier = oidc.NewVerifier(server.URL, testOIDCKeys{payload}, &oidc.Config{ClientID: "desk"})
			a.providers[1] = provider
			_, _, err = a.ExchangeOIDCToken(t.Context(), 1, "test-code")
			if (err == nil) != tt.want {
				t.Fatalf("exchange err = %v, want success %v", err, tt.want)
			}
			if (userInfoCalls > 0) != tt.wantUserInfo {
				t.Fatalf("userinfo calls = %d, want call %v", userInfoCalls, tt.wantUserInfo)
			}
		})
	}
}

func TestRemovedProviderStaysDisabledWhenReloadFails(t *testing.T) {
	lo := logf.New(logf.Opts{})
	a := &Auth{
		logger:       &lo,
		i18n:         testutil.NewI18n(t),
		oidcClient:   http.DefaultClient,
		oauthCfgs:    map[int]oauth2.Config{1: {ClientID: "desk", Endpoint: oauth2.Endpoint{AuthURL: "https://id.example.com/auth"}}},
		providers:    map[int]oidcProvider{1: {}},
		redirectURLs: map[int]func() (string, error){1: func() (string, error) { return "https://app.example.com/finish", nil }},
	}
	if _, err := a.LoginURL(1, "state"); err != nil {
		t.Fatal(err)
	}
	a.RemoveProvider(1)
	if err := a.Reload(Config{Providers: []Provider{{ID: 2, ProviderURL: ":invalid"}}}); err == nil {
		t.Fatal("expected failed discovery")
	}
	if _, err := a.LoginURL(1, "state"); err == nil {
		t.Fatal("removed provider still accepts logins")
	}
	if _, _, err := a.ExchangeOIDCToken(t.Context(), 1, "code"); err == nil {
		t.Fatal("removed provider still accepts callbacks")
	}
}

func TestProviderUnavailableAtStartupInitializesOnFirstUse(t *testing.T) {
	var up, hold atomic.Bool
	entered := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, ok := strings.CutSuffix(r.URL.Path, "/.well-known/openid-configuration")
		if !up.Load() || !ok || path == "/unavailable" {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if hold.Load() {
			entered <- struct{}{}
			<-release
		}
		issuer := "http://" + r.Host + path
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/jwks"})
	}))
	defer server.Close()
	defer close(release)
	lo := logf.New(logf.Opts{})
	provider := Provider{ID: 1, ProviderURL: server.URL, ClientID: "desk", RedirectURL: func() (string, error) { return "https://app.example.com/finish", nil }}
	tightened, removed := provider, provider
	tightened.ID, removed.ID = 3, 4
	replaced, changedClient, rotatedSecret := provider, provider, provider
	replaced.ID, changedClient.ID, rotatedSecret.ID = 5, 6, 7
	rotatedSecret.ClientSecret = "old"
	rotatedSecret.VerifyEmail = true
	cfg := Config{Providers: []Provider{provider, tightened, removed, replaced, changedClient, rotatedSecret}}
	a, err := New(cfg, testutil.NewI18n(t), nil /** rd **/, &lo, nil /** dialControl **/)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.LoginURL(1, "state"); err == nil {
		t.Fatal("login URL without discovery")
	}
	provider.VerifyEmail = true
	if err := a.Reload(Config{Providers: []Provider{provider}}); err == nil {
		t.Fatal("expected failed discovery")
	}

	up.Store(true)
	if _, err := a.LoginURL(1, "state"); err != nil {
		t.Fatal(err)
	}
	if !a.providers[1].verifyEmail {
		t.Fatal("failed reload did not enforce verification for the provider initialized on first use")
	}

	// Pause discovery to check that concurrent configuration changes take effect.
	duringDiscovery := func(id int, change func()) {
		hold.Store(true)
		done := make(chan struct{})
		go func() {
			a.LoginURL(id, "state")
			close(done)
		}()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("no discovery on first use")
		}
		hold.Store(false)
		changed := make(chan struct{})
		go func() {
			change()
			close(changed)
		}()
		select {
		case <-changed:
		case <-time.After(5 * time.Second):
			t.Fatal("discovery on first use holds the lock")
		}
		release <- struct{}{}
		<-done
	}
	tightened.VerifyEmail = true
	duringDiscovery(3, func() {
		if err := a.Reload(Config{Providers: []Provider{provider, tightened, removed, {ID: 2, ProviderURL: server.URL + "/unavailable"}}}); err == nil {
			t.Error("expected failed discovery")
		}
	})
	if p, ok := a.providers[3]; !ok || !p.verifyEmail {
		t.Fatal("failed reload during discovery did not enforce verification")
	}
	duringDiscovery(4, func() { a.RemoveProvider(4) })
	if _, ok := a.providers[4]; ok {
		t.Fatal("provider removed during discovery was stored")
	}

	replaced.ProviderURL = server.URL + "/new"
	changedClient.ClientID = "new"
	rotatedSecret.ClientSecret = "new"
	rotatedSecret.VerifyEmail = false
	unavailable := Provider{ID: 2, ProviderURL: server.URL + "/unavailable"}
	for _, updated := range []Provider{replaced, changedClient, rotatedSecret} {
		duringDiscovery(updated.ID, func() {
			if err := a.Reload(Config{Providers: []Provider{unavailable, updated}}); err == nil {
				t.Error("expected failed discovery")
			}
		})
		if _, ok := a.providers[updated.ID]; ok {
			t.Errorf("provider %d stored obsolete discovery results", updated.ID)
		}
		loginURL, err := a.LoginURL(updated.ID, "state")
		if err != nil {
			t.Errorf("provider %d did not recover: %v", updated.ID, err)
			continue
		}
		oauthCfg := a.oauthCfgs[updated.ID]
		if !strings.HasPrefix(loginURL, updated.ProviderURL+"/authorize?") {
			t.Errorf("provider %d redirected to the old issuer", updated.ID)
		}
		if oauthCfg.ClientID != updated.ClientID || oauthCfg.ClientSecret != updated.ClientSecret {
			t.Errorf("provider %d recovered with obsolete credentials", updated.ID)
		}
	}
	if !a.providers[rotatedSecret.ID].verifyEmail {
		t.Error("failed reload disabled email verification after secret rotation")
	}

	a.RemoveProvider(1)
	if err := a.Reload(Config{Providers: []Provider{{ID: 2, ProviderURL: server.URL + "/unavailable"}}}); err == nil {
		t.Fatal("expected failed discovery")
	}
	if _, err := a.LoginURL(1, "state"); err == nil {
		t.Fatal("removed provider initialized again on first use")
	}
}

func TestSessionValidationDuringProviderUpdate(t *testing.T) {
	a, _, _ := sessionAuthForTest(t, time.Hour)
	cookie := saveTestSession(t, a, 1)

	a.providerMu.Lock()
	done := make(chan struct{})
	defer func() {
		a.providerMu.Unlock()
		<-done
	}()
	go func() {
		defer close(done)
		user, err := a.ValidateSession(sessionRequest(cookie))
		if err != nil || user.ID != 1 {
			t.Errorf("session user=%d err=%v, want user=1", user.ID, err)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("session validation blocked on a provider update")
	}
}

func TestSessionsRejectRevokedAndLegacyCookies(t *testing.T) {
	a, rd, _ := sessionAuthForTest(t, time.Hour)
	first := saveTestSession(t, a, 1)
	second := saveTestSession(t, a, 1)
	other := saveTestSession(t, a, 2)
	requireSession(t, a, first, 1)
	requireSession(t, a, second, 1)
	if err := rd.SAdd(t.Context(), userSessionKeyPrefix+"1", first).Err(); err != nil {
		t.Fatal(err)
	}
	if err := a.DestroyUserSessions(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	requireSession(t, a, first, 0 /** wantID **/)
	requireSession(t, a, second, 0 /** wantID **/)
	requireSession(t, a, other, 2)
	if n, err := rd.Exists(t.Context(), userSessionKeyPrefix+"1", sessionKeyPrefix+first, sessionKeyPrefix+second).Result(); err != nil || n != 0 {
		t.Fatalf("revoked sessions remain: count=%d err=%v", n, err)
	}
	if err := a.DestroyUserSessions(t.Context(), 1); err != nil {
		t.Fatalf("repeated revocation: %v", err)
	}
	requireSession(t, a, saveTestSession(t, a, 1), 1)

	r := sessionRequest("" /** cookie **/)
	sess, err := a.sess.NewSession(r, r)
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.SetMulti(map[string]any{"id": 1}); err != nil {
		t.Fatal(err)
	}
	requireSession(t, a, sess.ID(), 0 /** wantID **/)
}

func TestSessionLogoutPreservesOtherLogins(t *testing.T) {
	a, rd, _ := sessionAuthForTest(t, time.Hour)
	first := saveTestSession(t, a, 1)
	second := saveTestSession(t, a, 1)
	if err := a.DestroySession(sessionRequest(first)); err != nil {
		t.Fatal(err)
	}
	requireSession(t, a, first, 0 /** wantID **/)
	requireSession(t, a, second, 1)
	ids, err := rd.SMembers(t.Context(), userSessionKeyPrefix+"1").Result()
	if err != nil || len(ids) != 1 || ids[0] != second {
		t.Fatalf("remaining sessions = %v, err = %v", ids, err)
	}
	if err := a.DestroySession(sessionRequest(first)); err != nil {
		t.Fatalf("repeated logout: %v", err)
	}
}

func TestSessionIndexExpiresAfterLastLogin(t *testing.T) {
	a, rd, mr := sessionAuthForTest(t, time.Hour)
	first := saveTestSession(t, a, 1)
	mr.FastForward(30 * time.Minute)
	second := saveTestSession(t, a, 1)
	if ttl := mr.TTL(userSessionKeyPrefix + "1"); ttl != time.Hour {
		t.Fatalf("index TTL = %v, want %v", ttl, time.Hour)
	}
	mr.FastForward(31 * time.Minute)
	requireSession(t, a, first, 0 /** wantID **/)
	requireSession(t, a, second, 1)
	if err := a.DestroyUserSessions(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	requireSession(t, a, second, 0 /** wantID **/)

	last := saveTestSession(t, a, 1)
	mr.FastForward(time.Hour)
	requireSession(t, a, last, 0 /** wantID **/)
	if n, err := rd.Exists(t.Context(), userSessionKeyPrefix+"1").Result(); err != nil || n != 0 {
		t.Fatalf("expired index remains: count=%d err=%v", n, err)
	}
}

func TestSessionIndexPreservesLongerSessionLifetime(t *testing.T) {
	a, rd, mr := sessionAuthForTest(t, time.Hour)
	first := saveTestSession(t, a, 1)
	mr.FastForward(10 * time.Minute)
	shorter, err := New(Config{SessionLifetime: time.Minute}, a.i18n, rd, a.logger, nil /** dialControl **/)
	if err != nil {
		t.Fatal(err)
	}
	second := saveTestSession(t, shorter, 1)
	if ttl := mr.TTL(userSessionKeyPrefix + "1"); ttl != 50*time.Minute {
		t.Fatalf("index expired before older sessions: TTL=%v", ttl)
	}
	if err := shorter.DestroyUserSessions(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	requireSession(t, shorter, first, 0 /** wantID **/)
	requireSession(t, shorter, second, 0 /** wantID **/)
}

func TestSessionIndexFailureDoesNotAuthenticate(t *testing.T) {
	a, rd, _ := sessionAuthForTest(t, time.Hour)
	if err := rd.Set(t.Context(), userSessionKeyPrefix+"1", "wrong type", 0 /** expiration **/).Err(); err != nil {
		t.Fatal(err)
	}
	r := sessionRequest("" /** cookie **/)
	if err := a.SaveSession(amodels.User{ID: 1}, r); err == nil {
		t.Fatal("login succeeded without indexing the session")
	}
	var cookie fasthttp.Cookie
	cookie.SetKey("libredesk_session")
	if !r.RequestCtx.Response.Header.Cookie(&cookie) {
		t.Fatal("missing session cookie")
	}
	user, err := a.ValidateSession(sessionRequest(string(cookie.Value())))
	if err != nil || user.ID != 0 {
		t.Fatalf("failed login acquired a user: id=%d err=%v", user.ID, err)
	}
}

func TestSessionRevocationFailurePreservesIndex(t *testing.T) {
	a, rd, _ := sessionAuthForTest(t, time.Hour)
	cookie := saveTestSession(t, a, 1)
	rd.AddHook(sessionRedisHook{process: func(cmd redis.Cmder) error {
		if cmd.Name() == "del" {
			return errors.New("redis unavailable")
		}
		return nil
	}})
	if err := a.DestroyUserSessions(t.Context(), 1); err == nil {
		t.Fatal("revocation failure reported success")
	}
	requireSession(t, a, cookie, 1)
	if n, err := rd.SCard(t.Context(), userSessionKeyPrefix+"1").Result(); err != nil || n != 1 {
		t.Fatalf("failed revocation lost its index: count=%d err=%v", n, err)
	}
}

func TestSessionRevocationWaitsForRegistration(t *testing.T) {
	a, rd, _ := sessionAuthForTest(t, time.Hour)
	entered := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	rd.AddHook(sessionRedisHook{pipeline: func(cmds []redis.Cmder) error {
		for _, cmd := range cmds {
			if cmd.Name() == "hmset" {
				close(entered)
				<-release
			}
		}
		return nil
	}})
	r := sessionRequest("" /** cookie **/)
	loginDone := make(chan error, 1)
	go func() { loginDone <- a.SaveSession(amodels.User{ID: 1}, r) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("login did not reach session registration")
	}
	revokeDone := make(chan error, 1)
	go func() { revokeDone <- a.DestroyUserSessions(t.Context(), 1) }()
	release <- struct{}{}
	if err := <-loginDone; err != nil {
		t.Fatal(err)
	}
	if err := <-revokeDone; err != nil {
		t.Fatal(err)
	}
	var cookie fasthttp.Cookie
	cookie.SetKey("libredesk_session")
	if !r.RequestCtx.Response.Header.Cookie(&cookie) {
		t.Fatal("missing session cookie")
	}
	requireSession(t, a, string(cookie.Value()), 0 /** wantID **/)
}

func TestSessionValidationUsesOneRedisRead(t *testing.T) {
	a, _, mr := sessionAuthForTest(t, 0 /** lifetime **/)
	cookie := saveTestSession(t, a, 1)
	before := mr.CommandCount()
	requireSession(t, a, cookie, 1)
	if count := mr.CommandCount() - before; count != 1 {
		t.Fatalf("validation used %d Redis commands, want 1", count)
	}
	if ttl := mr.TTL(userSessionKeyPrefix + "1"); ttl != defaultSessionLifetime {
		t.Fatalf("default index TTL = %v", ttl)
	}
}

func TestSessionValuesPreserveLoginAndReplaceInvalidCookies(t *testing.T) {
	for _, cookieType := range []string{"missing", "unknown", "expired", "authenticated"} {
		t.Run(cookieType, func(t *testing.T) {
			a, _, mr := sessionAuthForTest(t, time.Hour)
			cookie := ""
			switch cookieType {
			case "unknown":
				cookie = "unknown-session"
			case "expired", "authenticated":
				cookie = saveTestSession(t, a, 1)
				if cookieType == "expired" {
					mr.FastForward(2 * time.Hour)
				}
			}
			r := sessionRequest(cookie)
			if err := a.SetSessionValues(r, map[string]any{"oidc_state": "state"}); err != nil {
				t.Fatal(err)
			}
			var responseCookie fasthttp.Cookie
			responseCookie.SetKey("libredesk_session")
			hasCookie := r.RequestCtx.Response.Header.Cookie(&responseCookie)
			if cookieType == "authenticated" {
				if hasCookie {
					t.Fatal("SSO replaced the authenticated session cookie")
				}
				requireSession(t, a, cookie, 1)
			} else {
				if !hasCookie || len(responseCookie.Value()) != 64 || string(responseCookie.Value()) == cookie {
					t.Fatal("SSO did not issue a new random session cookie")
				}
				cookie = string(responseCookie.Value())
			}
			state, err := a.GetSessionValue(sessionRequest(cookie), "oidc_state")
			if err != nil || state != "state" {
				t.Fatalf("SSO state = %v, error = %v", state, err)
			}
		})
	}
}

func TestSessionValidationDoesNotCreateAnonymousSessions(t *testing.T) {
	a, _, mr := sessionAuthForTest(t, time.Hour)
	for _, cookie := range []string{"", "unknown-session"} {
		r := sessionRequest(cookie)
		if _, err := a.ValidateSession(r); !errors.Is(err, simplesessions.ErrInvalidSession) {
			t.Fatalf("invalid session accepted: %v", err)
		}
		if len(mr.Keys()) != 0 || len(r.RequestCtx.Response.Header.Peek("Set-Cookie")) != 0 {
			t.Fatal("invalid session validation created an anonymous session")
		}
	}
}

func TestSlidingSessionRefreshesTTLAndCookies(t *testing.T) {
	a, _, mr := sessionAuthForTest(t, time.Hour)
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }

	cookie := saveTestSession(t, a, 1)

	// Immediately after login, validation should not re-issue cookies.
	earlyReq := sessionRequest(cookie)
	earlyReq.RequestCtx.Request.Header.SetCookie("csrf_token", "tok-123")
	if user, err := a.ValidateSession(earlyReq); err != nil || user.ID != 1 {
		t.Fatalf("early ValidateSession = (%d, %v), want (1, nil)", user.ID, err)
	}
	if len(earlyReq.RequestCtx.Response.Header.Peek("Set-Cookie")) != 0 {
		t.Fatalf("unexpected Set-Cookie before refresh interval: %q", earlyReq.RequestCtx.Response.Header.Peek("Set-Cookie"))
	}

	// Advance past refresh interval (30m = lifetime/2).
	now = now.Add(35 * time.Minute)
	mr.FastForward(35 * time.Minute)
	if ttl := mr.TTL(sessionKeyPrefix + cookie); ttl != 25*time.Minute {
		t.Fatalf("pre-refresh TTL = %v, want 25m", ttl)
	}

	req := sessionRequest(cookie)
	req.RequestCtx.Request.Header.SetCookie("csrf_token", "tok-123")
	if user, err := a.ValidateSession(req); err != nil || user.ID != 1 {
		t.Fatalf("ValidateSession after interval = (%d, %v), want (1, nil)", user.ID, err)
	}

	if ttl := mr.TTL(sessionKeyPrefix + cookie); ttl != time.Hour {
		t.Fatalf("post-refresh session TTL = %v, want 1h", ttl)
	}
	if ttl := mr.TTL(userSessionKeyPrefix + "1"); ttl != time.Hour {
		t.Fatalf("post-refresh index TTL = %v, want 1h", ttl)
	}

	var sessCookie fasthttp.Cookie
	sessCookie.SetKey("libredesk_session")
	if !req.RequestCtx.Response.Header.Cookie(&sessCookie) {
		t.Fatal("expected refreshed libredesk_session Set-Cookie")
	}
	if sessCookie.MaxAge() != 3600 || string(sessCookie.Value()) != cookie {
		t.Fatalf("refreshed session cookie value=%q maxAge=%d, want (%q, 3600)", sessCookie.Value(), sessCookie.MaxAge(), cookie)
	}

	var csrfCookie fasthttp.Cookie
	csrfCookie.SetKey("csrf_token")
	if !req.RequestCtx.Response.Header.Cookie(&csrfCookie) {
		t.Fatal("expected refreshed csrf_token Set-Cookie")
	}
	if csrfCookie.MaxAge() != 3600 || string(csrfCookie.Value()) != "tok-123" {
		t.Fatalf("refreshed csrf cookie value=%q maxAge=%d, want (tok-123, 3600)", csrfCookie.Value(), csrfCookie.MaxAge())
	}

	// Explicit logout still destroys the session immediately and clears cookie at path=/
	logoutReq := sessionRequest(cookie)
	if err := a.DestroySession(logoutReq); err != nil {
		t.Fatalf("DestroySession failed: %v", err)
	}
	requireSession(t, a, cookie, 0 /** wantID **/)
	var cleared fasthttp.Cookie
	cleared.SetKey("libredesk_session")
	if !logoutReq.RequestCtx.Response.Header.Cookie(&cleared) {
		t.Fatal("expected clearing Set-Cookie on logout")
	}
	if string(cleared.Path()) != "/" {
		t.Fatalf("cleared cookie path = %q, want /", cleared.Path())
	}
}

func TestSetCSRFCookieIsPersistent(t *testing.T) {
	a, _, _ := sessionAuthForTest(t, 9600*time.Hour)
	r := sessionRequest("" /** cookie **/)
	if err := a.SetCSRFCookie(r); err != nil {
		t.Fatalf("SetCSRFCookie failed: %v", err)
	}
	var c fasthttp.Cookie
	c.SetKey("csrf_token")
	if !r.RequestCtx.Response.Header.Cookie(&c) {
		t.Fatal("missing csrf_token cookie")
	}
	wantMaxAge := int((9600 * time.Hour).Seconds())
	if c.MaxAge() != wantMaxAge || string(c.Path()) != "/" {
		t.Fatalf("csrf cookie maxAge=%d path=%q, want (%d, /)", c.MaxAge(), c.Path(), wantMaxAge)
	}
}

func TestLegacySessionWithoutRefreshedAtUpgradesOnValidate(t *testing.T) {
	a, rd, mr := sessionAuthForTest(t, time.Hour)
	cookie := saveTestSession(t, a, 1)
	if err := rd.HDel(t.Context(), sessionKeyPrefix+cookie, "refreshed_at").Err(); err != nil {
		t.Fatal(err)
	}
	mr.FastForward(40 * time.Minute)
	req := sessionRequest(cookie)
	if user, err := a.ValidateSession(req); err != nil || user.ID != 1 {
		t.Fatalf("legacy ValidateSession = (%d, %v), want (1, nil)", user.ID, err)
	}
	if ttl := mr.TTL(sessionKeyPrefix + cookie); ttl != time.Hour {
		t.Fatalf("upgraded session TTL = %v, want 1h", ttl)
	}
}

func sessionAuthForTest(t *testing.T, lifetime time.Duration) (*Auth, *redis.Client, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rd := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { rd.Close() })
	lo := logf.New(logf.Opts{})
	a, err := New(Config{SessionLifetime: lifetime}, testutil.NewI18n(t), rd, &lo, nil /** dialControl **/)
	if err != nil {
		t.Fatal(err)
	}
	return a, rd, mr
}

func sessionRequest(cookie string) *fastglue.Request {
	r := &fastglue.Request{RequestCtx: &fasthttp.RequestCtx{}}
	var req fasthttp.Request
	r.RequestCtx.Init(&req, nil /** remoteAddr **/, nil /** logger **/)
	r.RequestCtx.Request.SetRequestURI("https://app.example.com/")
	if cookie != "" {
		r.RequestCtx.Request.Header.SetCookie("libredesk_session", cookie)
	}
	return r
}

func saveTestSession(t *testing.T, a *Auth, id int) string {
	t.Helper()
	r := sessionRequest("" /** cookie **/)
	if err := a.SaveSession(amodels.User{ID: id}, r); err != nil {
		t.Fatal(err)
	}
	var cookie fasthttp.Cookie
	cookie.SetKey("libredesk_session")
	if !r.RequestCtx.Response.Header.Cookie(&cookie) {
		t.Fatal("missing session cookie")
	}
	return string(cookie.Value())
}

func requireSession(t *testing.T, a *Auth, cookie string, wantID int) {
	t.Helper()
	user, err := a.ValidateSession(sessionRequest(cookie))
	if wantID > 0 {
		if err != nil || user.ID != wantID {
			t.Fatalf("session user=%d err=%v, want user=%d", user.ID, err, wantID)
		}
	} else if !errors.Is(err, simplesessions.ErrInvalidSession) {
		t.Fatalf("revoked session accepted: user=%d err=%v", user.ID, err)
	}
}
