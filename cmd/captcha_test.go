package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
)

func TestValidateCaptcha(t *testing.T) {
	app := newValidatorTestApp(t)
	tests := []struct {
		name    string
		config  livechat.Config
		wantErr bool
	}{
		{name: "no provider", config: livechat.Config{}, wantErr: false},
		{name: "none ignores leftover keys", config: livechat.Config{CaptchaProvider: "none", CaptchaSiteKey: "site"}, wantErr: false},
		{name: "provider with both keys", config: livechat.Config{CaptchaProvider: "hcaptcha", CaptchaSiteKey: "site", CaptchaSecretKey: "secret"}, wantErr: false},
		{name: "provider without a secret key", config: livechat.Config{CaptchaProvider: "turnstile", CaptchaSiteKey: "site"}, wantErr: true},
		{name: "unknown provider", config: livechat.Config{CaptchaProvider: "other", CaptchaSiteKey: "site", CaptchaSecretKey: "secret"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertValidation(t, validateCaptcha(app, tt.config), tt.wantErr)
		})
	}
}

func TestVerifyCaptcha(t *testing.T) {
	app := newValidatorTestApp(t)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.FormValue("secret") != "secret" || r.FormValue("remoteip") != "203.0.113.8" {
			t.Errorf("unexpected siteverify form: %v", r.Form)
		}
		if r.FormValue("response") == "good" {
			_, _ = w.Write([]byte(`{"success":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
	}))
	original := captchaVerifyURLs["turnstile"]
	captchaVerifyURLs["turnstile"] = srv.URL
	t.Cleanup(func() { captchaVerifyURLs["turnstile"] = original })

	enabled := livechat.Config{CaptchaProvider: "turnstile", CaptchaSiteKey: "site", CaptchaSecretKey: "secret"}
	tests := []struct {
		name      string
		config    livechat.Config
		token     string
		wantErr   bool
		wantCalls int
	}{
		{name: "no provider skips the check", config: livechat.Config{}, token: "", wantErr: false, wantCalls: 0},
		{name: "none skips the check", config: livechat.Config{CaptchaProvider: "none"}, token: "", wantErr: false, wantCalls: 0},
		{name: "missing token is rejected without a call", config: enabled, token: "", wantErr: true, wantCalls: 0},
		{name: "valid token passes", config: enabled, token: "good", wantErr: false, wantCalls: 1},
		{name: "rejected token fails", config: enabled, token: "bad", wantErr: true, wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls = 0
			err := verifyCaptcha(app, tt.config, tt.token, "203.0.113.8")
			assertValidation(t, err, tt.wantErr)
			if calls != tt.wantCalls {
				t.Fatalf("siteverify calls = %d, want %d", calls, tt.wantCalls)
			}
		})
	}

	// An unreachable provider blocks the chat.
	srv.Close()
	assertValidation(t, verifyCaptcha(app, enabled, "good", "203.0.113.8"), true)
}
