package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
)

func TestVerifyTurnstile(t *testing.T) {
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
	original := turnstileVerifyURL
	turnstileVerifyURL = srv.URL
	t.Cleanup(func() { turnstileVerifyURL = original })

	enabled := livechat.Config{TurnstileSiteKey: "site", TurnstileSecretKey: "secret"}
	tests := []struct {
		name      string
		config    livechat.Config
		token     string
		wantErr   bool
		wantCalls int
	}{
		{name: "no keys skips the check", config: livechat.Config{}, token: "", wantErr: false, wantCalls: 0},
		{name: "missing token is rejected without a call", config: enabled, token: "", wantErr: true, wantCalls: 0},
		{name: "valid token passes", config: enabled, token: "good", wantErr: false, wantCalls: 1},
		{name: "rejected token fails", config: enabled, token: "bad", wantErr: true, wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls = 0
			err := verifyTurnstile(app, tt.config, tt.token, "203.0.113.8")
			assertValidation(t, err, tt.wantErr)
			if calls != tt.wantCalls {
				t.Fatalf("siteverify calls = %d, want %d", calls, tt.wantCalls)
			}
		})
	}

	// An unreachable Cloudflare blocks the chat.
	srv.Close()
	assertValidation(t, verifyTurnstile(app, enabled, "good", "203.0.113.8"), true)
}
