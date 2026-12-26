package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	activitylog "github.com/abhinavxd/libredesk/internal/activity_log"
	auth_ "github.com/abhinavxd/libredesk/internal/auth"
	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	notifier "github.com/abhinavxd/libredesk/internal/notification"
	"github.com/abhinavxd/libredesk/internal/oidc"
	omodels "github.com/abhinavxd/libredesk/internal/oidc/models"
	"github.com/abhinavxd/libredesk/internal/setting"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/twofactor"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/alicebob/miniredis/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jmoiron/sqlx"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
	"golang.org/x/crypto/bcrypt"
)

func TestTwoFactorLoginRequiresSecondFactor(t *testing.T) {
	app, db, id := newTwoFactorTestApp(t, "twofactor_login")
	setup, err := app.twoFactor.BeginSetup(id, "agent@example.com")
	if err != nil {
		t.Fatal(err)
	}
	code, _ := totp.GenerateCode(setup.Secret, time.Now())
	codes, err := app.twoFactor.ConfirmSetup(id, code)
	if err != nil {
		t.Fatal(err)
	}
	login := twoFactorRequestForTest(app, map[string]string{"email": "agent@example.com", "password": "TestPassword123!"})
	if err := handleLogin(login); err != nil {
		t.Fatal(err)
	}
	var response struct {
		Data struct {
			Required bool `json:"two_factor_required"`
		}
	}
	if err := json.Unmarshal(login.RequestCtx.Response.Body(), &response); err != nil {
		t.Fatal(err)
	}
	if !response.Data.Required {
		t.Fatalf("no second-factor challenge: %s", login.RequestCtx.Response.Body())
	}
	var fullCookie fasthttp.Cookie
	fullCookie.SetKey("libredesk_session")
	if login.RequestCtx.Response.Header.Cookie(&fullCookie) {
		t.Fatal("password alone created a session")
	}
	var pending fasthttp.Cookie
	pending.SetKey("libredesk_two_factor")
	if !login.RequestCtx.Response.Header.Cookie(&pending) {
		t.Fatal("missing challenge cookie")
	}
	verify := twoFactorRequestForTest(app, map[string]string{"code": codes[0]})
	verify.RequestCtx.Request.Header.SetCookie("libredesk_two_factor", string(pending.Value()))
	verify.RequestCtx.Request.Header.SetCookie("csrf_token", "test")
	verify.RequestCtx.Request.Header.Set("X-CSRFTOKEN", "test")
	if _, err := authenticateUser(verify, app); err == nil {
		t.Fatal("pending challenge grants API access")
	}
	if err := handleVerifyTwoFactorLogin(verify); err != nil {
		t.Fatal(err)
	}
	if verify.RequestCtx.Response.StatusCode() != 200 || !verify.RequestCtx.Response.Header.Cookie(&fullCookie) {
		t.Fatalf("recovery login failed: %s", verify.RequestCtx.Response.Body())
	}
	repeat := twoFactorRequestForTest(app, map[string]string{"code": codes[1]})
	repeat.RequestCtx.Request.Header.SetCookie("libredesk_two_factor", string(pending.Value()))
	handleVerifyTwoFactorLogin(repeat)
	if repeat.RequestCtx.Response.StatusCode() != 401 {
		t.Fatal("challenge reused")
	}
	regenerate := func(code string) *fastglue.Request {
		r := twoFactorRequestForTest(app, map[string]string{"password": "TestPassword123!", "code": code})
		r.RequestCtx.Request.Header.SetCookie("libredesk_session", string(fullCookie.Value()))
		r.RequestCtx.Request.Header.SetCookie("csrf_token", "test")
		r.RequestCtx.Request.Header.Set("X-CSRFTOKEN", "test")
		if err := auth(handleRegenerateTwoFactorCodes)(r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := regenerate("" /** code **/); r.RequestCtx.Response.StatusCode() == 200 {
		t.Fatal("a fresh two-factor sign-in changed recovery codes without a code")
	}
	var recovery struct {
		Data struct {
			Codes []string `json:"recovery_codes"`
		}
	}
	r := regenerate(codes[1])
	if err := json.Unmarshal(r.RequestCtx.Response.Body(), &recovery); err != nil || len(recovery.Data.Codes) != 10 {
		t.Fatalf("recovery code did not regenerate codes: %s %v", r.RequestCtx.Response.Body(), err)
	}
	var lastLogin bool
	if err := db.Get(&lastLogin, `SELECT last_login_at IS NOT NULL FROM users WHERE id=$1`, id); err != nil || !lastLogin {
		t.Fatal("completed login not recorded")
	}
}

func TestPendingLoginRejectsChangedPasswordAndDisabledAgent(t *testing.T) {
	app, db, id := newTwoFactorTestApp(t, "twofactor_login_change")
	setup, err := app.twoFactor.BeginSetup(id, "agent@example.com")
	if err != nil {
		t.Fatal(err)
	}
	code, _ := totp.GenerateCode(setup.Secret, time.Now())
	codes, err := app.twoFactor.ConfirmSetup(id, code)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"password", "enabled"} {
		db.MustExec(`UPDATE users SET enabled=true WHERE id=$1`, id)
		agent, err := app.user.GetAgent(id, "")
		if err != nil {
			t.Fatal(err)
		}
		begin := twoFactorRequestForTest(app, nil)
		if err := app.auth.BeginPendingLogin(begin, auth_.PendingLogin{UserID: id, CredentialHash: credentialHash(agent.Password.String)}); err != nil {
			t.Fatal(err)
		}
		var pending fasthttp.Cookie
		pending.SetKey("libredesk_two_factor")
		begin.RequestCtx.Response.Header.Cookie(&pending)
		if change == "password" {
			db.MustExec(`UPDATE users SET password='changed' WHERE id=$1`, id)
		} else {
			db.MustExec(`UPDATE users SET enabled=false WHERE id=$1`, id)
		}
		verify := twoFactorRequestForTest(app, map[string]string{"code": codes[0]})
		verify.RequestCtx.Request.Header.SetCookie("libredesk_two_factor", string(pending.Value()))
		handleVerifyTwoFactorLogin(verify)
		if verify.RequestCtx.Response.StatusCode() != 401 {
			t.Fatalf("%s change did not invalidate pending login: %s", change, verify.RequestCtx.Response.Body())
		}
	}
}

func TestOIDCLoginSkipsSecondFactor(t *testing.T) {
	app, db, id := newTwoFactorTestApp(t, "twofactor_oidc")
	setup, err := app.twoFactor.BeginSetup(id, "agent@example.com")
	if err != nil {
		t.Fatal(err)
	}
	code, _ := totp.GenerateCode(setup.Secret, time.Now())
	if _, err := app.twoFactor.ConfirmSetup(id, code); err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var issuer string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "test", "alg": "RS256", "use": "sig", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": "AQAB"}}})
		case "/token":
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": issuer, "aud": "libredesk", "sub": "agent", "exp": time.Now().Add(time.Minute).Unix(), "email": "agent@example.com", "email_verified": true})
			token.Header["kid"] = "test"
			signed, err := token.SignedString(key)
			if err != nil {
				t.Error(err)
				http.Error(w, "token failed", 500)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "test", "token_type": "Bearer", "id_token": signed})
		}
	}))
	defer provider.Close()
	issuer = provider.URL
	settings, err := setting.New(setting.Opts{DB: db, Lo: app.lo})
	if err != nil {
		t.Fatal(err)
	}
	app.oidc, err = oidc.New(oidc.Opts{DB: db, Lo: app.lo, I18n: app.i18n, EncryptionKey: "01234567890123456789012345678901"}, settings)
	if err != nil {
		t.Fatal(err)
	}
	// Local login is allowed only until the first SSO provider becomes available.
	if err := ko.Set(localLoginEnabledKey, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ko.Delete(localLoginEnabledKey) })
	login := twoFactorRequestForTest(app, map[string]string{"email": "agent@example.com", "password": "TestPassword123!"})
	if err := handleLogin(login); err != nil {
		t.Fatal(err)
	}
	pending := responseCookie(login, "libredesk_two_factor")
	if pending == "" {
		t.Fatal("expected a pending login before SSO was available")
	}
	config, err := app.oidc.Create(omodels.OIDC{
		Name: "Test SSO", Provider: "Custom", ProviderURL: issuer, ClientID: "libredesk", ClientSecret: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	providers, err := buildProviders(app.oidc)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.auth.Reload(auth_.Config{Providers: providers}); err != nil {
		t.Fatal(err)
	}
	verify := twoFactorRequestForTest(app, map[string]string{"code": code})
	verify.RequestCtx.Request.Header.SetCookie("libredesk_two_factor", pending)
	if err := handleVerifyTwoFactorLogin(verify); err != nil {
		t.Fatal(err)
	}
	if verify.RequestCtx.Response.StatusCode() != fasthttp.StatusForbidden {
		t.Fatalf("expected local login to be disabled, got %d", verify.RequestCtx.Response.StatusCode())
	}
	start := twoFactorRequestForTest(app, nil)
	if err := app.auth.SetSessionValues(start, map[string]any{oidcStateSessKey: "test-state", oidcNextSessKey: "/account/security"}); err != nil {
		t.Fatal(err)
	}
	var session fasthttp.Cookie
	session.SetKey("libredesk_session")
	start.RequestCtx.Response.Header.Cookie(&session)
	callback := twoFactorRequestForTest(app, nil)
	callback.RequestCtx.Request.Header.SetMethod("GET")
	providerID := strconv.Itoa(config.ID)
	callback.RequestCtx.Request.SetRequestURI("http://localhost/api/v1/oidc/" + providerID + "/finish?code=test&state=test-state")
	callback.RequestCtx.SetUserValue("id", providerID)
	callback.RequestCtx.Request.Header.SetCookie("libredesk_session", string(session.Value()))
	if err := handleOIDCCallback(callback); err != nil {
		t.Fatal(err)
	}
	var challenge fasthttp.Cookie
	challenge.SetKey("libredesk_two_factor")
	if callback.RequestCtx.Response.Header.Cookie(&challenge) {
		t.Fatal("SSO login asked for a second factor")
	}
	var loggedIn fasthttp.Cookie
	loggedIn.SetKey("libredesk_session")
	if !callback.RequestCtx.Response.Header.Cookie(&loggedIn) {
		t.Fatal("SSO login did not create a session")
	}
	after := twoFactorRequestForTest(app, nil)
	after.RequestCtx.Request.Header.SetCookie("libredesk_session", string(loggedIn.Value()))
	if sessionUser, err := app.auth.ValidateSession(after); err != nil || sessionUser.ID != id {
		t.Fatalf("SSO session user = %d, %v", sessionUser.ID, err)
	}
}

func TestRequiredTwoFactorSetupAtLogin(t *testing.T) {
	app, _, id := newTwoFactorTestApp(t, "twofactor_required_setup")
	app.requireTwoFactor.Store(true)

	login := twoFactorRequestForTest(app, map[string]string{"email": "agent@example.com", "password": "TestPassword123!"})
	if err := handleLogin(login); err != nil {
		t.Fatal(err)
	}
	var loginResp struct {
		Data struct {
			SetupRequired bool `json:"two_factor_setup_required"`
		}
	}
	if err := json.Unmarshal(login.RequestCtx.Response.Body(), &loginResp); err != nil || !loginResp.Data.SetupRequired {
		t.Fatalf("login did not ask for setup: %s %v", login.RequestCtx.Response.Body(), err)
	}
	if responseCookie(login, "libredesk_session") != "" {
		t.Fatal("password alone created a session while two-factor is required")
	}
	pending := responseCookie(login, "libredesk_two_factor")
	if pending == "" {
		t.Fatal("missing pending login cookie")
	}

	verify := twoFactorRequestForTest(app, map[string]string{"code": "123456"})
	verify.RequestCtx.Request.Header.SetCookie("libredesk_two_factor", pending)
	handleVerifyTwoFactorLogin(verify)
	if verify.RequestCtx.Response.StatusCode() == 200 {
		t.Fatal("setup-pending login finished through the code check")
	}

	begin := twoFactorRequestForTest(app, nil)
	begin.RequestCtx.Request.Header.SetCookie("libredesk_two_factor", pending)
	if err := handleBeginLoginTwoFactorSetup(begin); err != nil {
		t.Fatal(err)
	}
	var setupResp struct {
		Data twofactor.Setup
	}
	if err := json.Unmarshal(begin.RequestCtx.Response.Body(), &setupResp); err != nil || setupResp.Data.Secret == "" {
		t.Fatalf("setup did not start: %s %v", begin.RequestCtx.Response.Body(), err)
	}

	wrong := twoFactorRequestForTest(app, map[string]string{"code": "000000"})
	wrong.RequestCtx.Request.Header.SetCookie("libredesk_two_factor", pending)
	handleConfirmLoginTwoFactorSetup(wrong)
	if wrong.RequestCtx.Response.StatusCode() == 200 || responseCookie(wrong, "libredesk_session") != "" {
		t.Fatal("wrong setup code finished the sign-in")
	}

	code, _ := totp.GenerateCode(setupResp.Data.Secret, time.Now())
	confirm := twoFactorRequestForTest(app, map[string]string{"code": code})
	confirm.RequestCtx.Request.Header.SetCookie("libredesk_two_factor", pending)
	if err := handleConfirmLoginTwoFactorSetup(confirm); err != nil {
		t.Fatal(err)
	}
	var confirmResp struct {
		Data struct {
			User  struct{ ID int } `json:"user"`
			Codes []string         `json:"recovery_codes"`
		}
	}
	if err := json.Unmarshal(confirm.RequestCtx.Response.Body(), &confirmResp); err != nil || confirmResp.Data.User.ID != id || len(confirmResp.Data.Codes) != 10 {
		t.Fatalf("setup confirm response wrong: %s %v", confirm.RequestCtx.Response.Body(), err)
	}
	if responseCookie(confirm, "libredesk_session") == "" {
		t.Fatal("finished setup did not create a session")
	}
	if status, err := app.twoFactor.Status(id); err != nil || !status.Enabled {
		t.Fatalf("two-factor not enabled after setup: %+v %v", status, err)
	}

	// A password-only login for an enrolled agent must not be able to replace the authenticator.
	again := twoFactorRequestForTest(app, map[string]string{"email": "agent@example.com", "password": "TestPassword123!"})
	if err := handleLogin(again); err != nil {
		t.Fatal(err)
	}
	replace := twoFactorRequestForTest(app, nil)
	replace.RequestCtx.Request.Header.SetCookie("libredesk_two_factor", responseCookie(again, "libredesk_two_factor"))
	handleBeginLoginTwoFactorSetup(replace)
	if replace.RequestCtx.Response.StatusCode() == 200 {
		t.Fatal("password-only login replaced an enabled authenticator")
	}
}

func TestSystemUserRecoversFromLostAuthenticator(t *testing.T) {
	app, db, _ := newTwoFactorTestApp(t, "twofactor_system_recovery")
	app.requireTwoFactor.Store(true)
	if err := user.CreateSystemUser(context.Background(), "Old-System-Pass-1!", db); err != nil {
		t.Fatal(err)
	}
	var systemID int
	if err := db.Get(&systemID, `SELECT id FROM users WHERE email = 'System'`); err != nil {
		t.Fatal(err)
	}
	// System enrolls an authenticator and then loses the device and its recovery codes.
	setup, err := app.twoFactor.BeginSetup(systemID, "System")
	if err != nil {
		t.Fatal(err)
	}
	code, _ := totp.GenerateCode(setup.Secret, time.Now())
	if _, err := app.twoFactor.ConfirmSetup(systemID, code); err != nil {
		t.Fatal(err)
	}

	login := func(password string) (*fastglue.Request, map[string]bool) {
		t.Helper()
		r := twoFactorRequestForTest(app, map[string]string{"email": "System", "password": password})
		if err := handleLogin(r); err != nil {
			t.Fatal(err)
		}
		var resp struct{ Data map[string]bool }
		json.Unmarshal(r.RequestCtx.Response.Body(), &resp)
		return r, resp.Data
	}
	if _, data := login("Old-System-Pass-1!"); !data["two_factor_required"] {
		t.Fatal("System was not asked for the lost authenticator")
	}

	// Run the --set-system-user-password prompt with the new password on stdin.
	stdin, input, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	input.WriteString("New-System-Pass-2!\n")
	input.Close()
	realStdin := os.Stdin
	os.Stdin = stdin
	t.Cleanup(func() { os.Stdin = realStdin })
	if id, err := user.ChangeSystemUserPassword(context.Background(), db); err != nil || id != systemID {
		t.Fatalf("password reset id = %d, err = %v", id, err)
	}

	if old, _ := login("Old-System-Pass-1!"); old.RequestCtx.Response.StatusCode() == 200 {
		t.Fatal("old System password still accepted")
	}
	r, data := login("New-System-Pass-2!")
	if !data["two_factor_setup_required"] {
		t.Fatalf("System was not sent to authenticator setup: %s", r.RequestCtx.Response.Body())
	}
	pending := responseCookie(r, "libredesk_two_factor")

	begin := twoFactorRequestForTest(app, nil)
	begin.RequestCtx.Request.Header.SetCookie("libredesk_two_factor", pending)
	if err := handleBeginLoginTwoFactorSetup(begin); err != nil {
		t.Fatal(err)
	}
	var setupResp struct{ Data twofactor.Setup }
	if err := json.Unmarshal(begin.RequestCtx.Response.Body(), &setupResp); err != nil || setupResp.Data.Secret == "" {
		t.Fatalf("new authenticator setup did not start: %s %v", begin.RequestCtx.Response.Body(), err)
	}
	code, _ = totp.GenerateCode(setupResp.Data.Secret, time.Now())
	confirm := twoFactorRequestForTest(app, map[string]string{"code": code})
	confirm.RequestCtx.Request.Header.SetCookie("libredesk_two_factor", pending)
	if err := handleConfirmLoginTwoFactorSetup(confirm); err != nil {
		t.Fatal(err)
	}
	if responseCookie(confirm, "libredesk_session") == "" {
		t.Fatalf("System did not get a session after recovery: %s", confirm.RequestCtx.Response.Body())
	}
}

func TestRequiredTwoFactorBlocksDisableAndAllowsAdminReset(t *testing.T) {
	server := miniredis.RunT(t)
	app, db, id := newTwoFactorTestAppWithRedis(t, "twofactor_required_reset", server)
	setup, err := app.twoFactor.BeginSetup(id, "agent@example.com")
	if err != nil {
		t.Fatal(err)
	}
	code, _ := totp.GenerateCode(setup.Secret, time.Now())
	codes, err := app.twoFactor.ConfirmSetup(id, code)
	if err != nil {
		t.Fatal(err)
	}
	app.requireTwoFactor.Store(true)
	session := sessionCookieForTest(t, app, id)

	disable := twoFactorRequestForTest(app, map[string]string{"password": "TestPassword123!", "code": codes[0]})
	disable.RequestCtx.Request.Header.SetCookie("libredesk_session", session)
	disable.RequestCtx.Request.Header.SetCookie("csrf_token", "test")
	disable.RequestCtx.Request.Header.Set("X-CSRFTOKEN", "test")
	if err := auth(handleDisableTwoFactor)(disable); err != nil {
		t.Fatal(err)
	}
	if disable.RequestCtx.Response.StatusCode() != 403 {
		t.Fatalf("agent turned off required two-factor: %d %s", disable.RequestCtx.Response.StatusCode(), disable.RequestCtx.Response.Body())
	}

	reset := func() *fastglue.Request {
		r := twoFactorRequestForTest(app, nil)
		r.RequestCtx.SetUserValue("id", strconv.Itoa(id))
		r.RequestCtx.SetUserValue("user", amodels.User{ID: id + 1000})
		if err := handleResetAgentTwoFactor(r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	server.SetError("storage unavailable")
	if r := reset(); r.RequestCtx.Response.StatusCode() != fasthttp.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", r.RequestCtx.Response.StatusCode())
	}
	server.SetError("" /** clear error **/)
	if status, err := app.twoFactor.Status(id); err != nil || !status.Enabled {
		t.Fatalf("failed signout removed authenticator: %+v %v", status, err)
	}
	db.MustExec(`INSERT INTO notification_push_subscriptions (user_id, endpoint, p256dh, auth) VALUES ($1, 'https://push.example/lost-laptop', 'key', 'auth')`, id)
	if r := reset(); r.RequestCtx.Response.StatusCode() != fasthttp.StatusOK {
		t.Fatalf("admin reset failed: %s", r.RequestCtx.Response.Body())
	}
	if status, err := app.twoFactor.Status(id); err != nil || status.Enabled {
		t.Fatalf("reset left two-factor enabled: %+v %v", status, err)
	}
	after := twoFactorRequestForTest(app, nil)
	after.RequestCtx.Request.Header.SetCookie("libredesk_session", session)
	if sessionUser, _ := app.auth.ValidateSession(after); sessionUser.ID != 0 {
		t.Fatal("reset kept the agent signed in")
	}
	if endpoints, err := app.pushNotification.Endpoints(id); err != nil || len(endpoints) != 0 {
		t.Fatalf("reset kept push subscriptions: %v %v", endpoints, err)
	}
}

func TestEnableTwoFactorEndsOtherSessions(t *testing.T) {
	app, db, id := newTwoFactorTestApp(t, "twofactor_enable_sessions")
	db.MustExec(`INSERT INTO notification_push_subscriptions (user_id, endpoint, p256dh, auth) VALUES ($1, 'https://push.example/old-laptop', 'key', 'auth')`, id)
	current := sessionCookieForTest(t, app, id)
	other := sessionCookieForTest(t, app, id)
	setup, err := app.twoFactor.BeginSetup(id, "agent@example.com")
	if err != nil {
		t.Fatal(err)
	}
	code, _ := totp.GenerateCode(setup.Secret, time.Now())
	enable := twoFactorRequestForTest(app, map[string]string{"password": "TestPassword123!", "code": code})
	enable.RequestCtx.Request.Header.SetCookie("libredesk_session", current)
	enable.RequestCtx.Request.Header.SetCookie("csrf_token", "test")
	enable.RequestCtx.Request.Header.Set("X-CSRFTOKEN", "test")
	if err := auth(handleEnableTwoFactor)(enable); err != nil {
		t.Fatal(err)
	}
	if enable.RequestCtx.Response.StatusCode() != fasthttp.StatusOK {
		t.Fatalf("enable failed: %d %s", enable.RequestCtx.Response.StatusCode(), enable.RequestCtx.Response.Body())
	}
	// The browser that turned two-factor on stays signed in. A session opened before it is ended.
	for _, tc := range []struct {
		cookie string
		want   int
	}{{current, id}, {other, 0}} {
		check := twoFactorRequestForTest(app, nil)
		check.RequestCtx.Request.Header.SetCookie("libredesk_session", tc.cookie)
		if sessionUser, _ := app.auth.ValidateSession(check); sessionUser.ID != tc.want {
			t.Fatalf("session user = %d, want %d", sessionUser.ID, tc.want)
		}
	}
	if endpoints, err := app.pushNotification.Endpoints(id); err != nil || len(endpoints) != 0 {
		t.Fatalf("enabling two-factor kept push subscriptions: %v %v", endpoints, err)
	}
}

func TestSignOutAgentsWithoutTwoFactor(t *testing.T) {
	app, db, enrolled := newTwoFactorTestApp(t, "twofactor_signout")
	setup, err := app.twoFactor.BeginSetup(enrolled, "agent@example.com")
	if err != nil {
		t.Fatal(err)
	}
	code, _ := totp.GenerateCode(setup.Secret, time.Now())
	if _, err := app.twoFactor.ConfirmSetup(enrolled, code); err != nil {
		t.Fatal(err)
	}
	var other int
	if err := db.Get(&other, `INSERT INTO users(type,email,first_name,last_name,enabled) VALUES('agent','other@example.com','Other','Agent',true) RETURNING id`); err != nil {
		t.Fatal(err)
	}
	// A setup that was started but never confirmed still counts as no two-factor.
	if _, err := app.twoFactor.BeginSetup(other, "other@example.com"); err != nil {
		t.Fatal(err)
	}
	enrolledSession := sessionCookieForTest(t, app, enrolled)
	otherSession := sessionCookieForTest(t, app, other)

	if err := signOutAgentsWithoutTwoFactor(app, twoFactorRequestForTest(app, nil)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		cookie string
		want   int
	}{{enrolledSession, enrolled}, {otherSession, 0}} {
		check := twoFactorRequestForTest(app, nil)
		check.RequestCtx.Request.Header.SetCookie("libredesk_session", tc.cookie)
		if sessionUser, _ := app.auth.ValidateSession(check); sessionUser.ID != tc.want {
			t.Fatalf("session user = %d, want %d", sessionUser.ID, tc.want)
		}
	}
}

func TestUpdateSecuritySettings(t *testing.T) {
	server := miniredis.RunT(t)
	app, db, admin := newTwoFactorTestAppWithRedis(t, "twofactor_security_settings", server)
	settings, err := setting.New(setting.Opts{DB: db, Lo: app.lo, EncryptionKey: "01234567890123456789012345678901"})
	if err != nil {
		t.Fatal(err)
	}
	app.setting = settings
	var other int
	if err := db.Get(&other, `INSERT INTO users(type,email,first_name,last_name,enabled) VALUES('agent','other@example.com','Other','Agent',true) RETURNING id`); err != nil {
		t.Fatal(err)
	}
	otherSession := sessionCookieForTest(t, app, other)
	turnOn := func() *fastglue.Request {
		r := twoFactorRequestForTest(app, map[string]bool{"security.require_two_factor": true})
		r.RequestCtx.SetUserValue("user", amodels.User{ID: admin})
		if err := handleUpdateSecuritySettings(r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	// An admin without two-factor cannot require it, so the change cannot sign them out.
	if r := turnOn(); r.RequestCtx.Response.StatusCode() != fasthttp.StatusBadRequest {
		t.Fatalf("status = %d, want 400", r.RequestCtx.Response.StatusCode())
	}
	if app.requireTwoFactor.Load() {
		t.Fatal("requirement saved without admin two-factor")
	}

	setup, err := app.twoFactor.BeginSetup(admin, "agent@example.com")
	if err != nil {
		t.Fatal(err)
	}
	code, _ := totp.GenerateCode(setup.Secret, time.Now())
	if _, err := app.twoFactor.ConfirmSetup(admin, code); err != nil {
		t.Fatal(err)
	}
	server.SetError("storage unavailable")
	if r := turnOn(); r.RequestCtx.Response.StatusCode() != fasthttp.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", r.RequestCtx.Response.StatusCode())
	}
	var stored bool
	if err := db.Get(&stored, `SELECT value::bool FROM settings WHERE key = 'security.require_two_factor'`); err != nil {
		t.Fatal(err)
	}
	if stored || app.requireTwoFactor.Load() {
		t.Fatal("requirement enabled after signout failed")
	}

	server.SetError("" /** clear error **/)
	if r := turnOn(); r.RequestCtx.Response.StatusCode() != fasthttp.StatusOK {
		t.Fatalf("status = %d, body = %s", r.RequestCtx.Response.StatusCode(), r.RequestCtx.Response.Body())
	}
	if !app.requireTwoFactor.Load() {
		t.Fatal("requirement not loaded after save")
	}
	if err := db.Get(&stored, `SELECT value::bool FROM settings WHERE key = 'security.require_two_factor'`); err != nil || !stored {
		t.Fatalf("stored = %v, err = %v", stored, err)
	}
	check := twoFactorRequestForTest(app, nil)
	check.RequestCtx.Request.Header.SetCookie("libredesk_session", otherSession)
	if sessionUser, _ := app.auth.ValidateSession(check); sessionUser.ID != 0 {
		t.Fatalf("agent without two-factor still signed in as %d", sessionUser.ID)
	}

	get := twoFactorRequestForTest(app, nil)
	if err := handleGetSecuritySettings(get); err != nil {
		t.Fatal(err)
	}
	if body := string(get.RequestCtx.Response.Body()); !strings.Contains(body, `"security.require_two_factor":true`) {
		t.Fatalf("get body = %s", body)
	}
}

func sessionCookieForTest(t *testing.T, app *App, userID int) string {
	t.Helper()
	r := twoFactorRequestForTest(app, nil)
	if err := app.auth.SaveSession(amodels.User{ID: userID}, r); err != nil {
		t.Fatal(err)
	}
	return responseCookie(r, "libredesk_session")
}

func responseCookie(r *fastglue.Request, name string) string {
	var cookie fasthttp.Cookie
	cookie.SetKey(name)
	if !r.RequestCtx.Response.Header.Cookie(&cookie) {
		return ""
	}
	return string(cookie.Value())
}

func newTwoFactorTestApp(t *testing.T, name string) (*App, *sqlx.DB, int) {
	t.Helper()
	return newTwoFactorTestAppWithRedis(t, name, miniredis.RunT(t))
}

func newTwoFactorTestAppWithRedis(t *testing.T, name string, server *miniredis.Miniredis) (*App, *sqlx.DB, int) {
	t.Helper()
	db := testutil.NewDB(t, name)
	translations := testutil.NewI18n(t)
	lo := logf.New(logf.Opts{})
	users, err := user.New(translations, user.Opts{DB: db, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	mfa, err := twofactor.New(db, "01234567890123456789012345678901", translations, &lo)
	if err != nil {
		t.Fatal(err)
	}
	rd := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { rd.Close() })
	a, err := auth_.New(auth_.Config{}, translations, rd, &lo, nil)
	if err != nil {
		t.Fatal(err)
	}
	logs, err := activitylog.New(activitylog.Opts{DB: db, Lo: &lo, I18n: translations})
	if err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("TestPassword123!"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	var id int
	if err := db.Get(&id, `INSERT INTO users(type,email,first_name,last_name,password,enabled) VALUES('agent','agent@example.com','Test','Agent',$1,true) RETURNING id`, string(hash)); err != nil {
		t.Fatal(err)
	}
	settings, err := setting.New(setting.Opts{DB: db, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	push, err := notifier.NewPushManager(notifier.PushManagerOpts{DB: db, Settings: settings, Lo: &lo, I18n: translations})
	if err != nil {
		t.Fatal(err)
	}
	app := &App{user: users, twoFactor: mfa, auth: a, lo: &lo, i18n: translations, activityLog: logs, wsHub: ws.NewHub(&lo, users), pushNotification: push}
	app.consts.Store(&constants{AppBaseURL: "http://localhost:9000"})
	return app, db, id
}

func twoFactorRequestForTest(app *App, data any) *fastglue.Request {
	ctx := &fasthttp.RequestCtx{}
	ctx.Init(&fasthttp.Request{}, nil, nil)
	ctx.Request.Header.SetHost("localhost")
	ctx.Request.Header.SetMethod("POST")
	ctx.Request.Header.SetContentType("application/json")
	raw, _ := json.Marshal(data)
	ctx.Request.SetBody(raw)
	return &fastglue.Request{RequestCtx: ctx, Context: app}
}
