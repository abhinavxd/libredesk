package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
)

var (
	turnstileVerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
	turnstileClient    = &http.Client{Timeout: 5 * time.Second}
)

// verifyTurnstile checks a Cloudflare Turnstile token when the inbox has Turnstile keys, and rejects the chat on a bad token or an unreachable Cloudflare.
func verifyTurnstile(app *App, config livechat.Config, token, clientIP string) error {
	if config.TurnstileSiteKey == "" {
		return nil
	}
	failed := envelope.NewError(envelope.InputError, app.i18n.T("widget.verificationFailed"), nil)
	if token == "" {
		return failed
	}
	resp, err := turnstileClient.PostForm(turnstileVerifyURL, url.Values{
		"secret":   {config.TurnstileSecretKey},
		"response": {token},
		"remoteip": {clientIP},
	})
	if err != nil {
		app.lo.Error("error calling turnstile siteverify", "error", err)
		return failed
	}
	defer resp.Body.Close()

	var out struct {
		Success    bool     `json:"success"`
		ErrorCodes []string `json:"error-codes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		app.lo.Error("error decoding turnstile siteverify response", "status", resp.StatusCode, "error", err)
		return failed
	}
	if !out.Success {
		app.lo.Warn("turnstile rejected chat init", "error_codes", out.ErrorCodes)
		return failed
	}
	return nil
}
