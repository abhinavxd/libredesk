package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
)

const captchaProviderNone = "none"

var (
	// captchaVerifyURLs maps each captcha provider to its siteverify endpoint. All of them take secret, response and remoteip and reply with success.
	captchaVerifyURLs = map[string]string{
		"turnstile": "https://challenges.cloudflare.com/turnstile/v0/siteverify",
		"hcaptcha":  "https://api.hcaptcha.com/siteverify",
		// recaptcha.net serves reCAPTCHA where google.com is blocked.
		"recaptcha": "https://www.recaptcha.net/recaptcha/api/siteverify",
	}
	captchaClient = &http.Client{Timeout: 5 * time.Second}
)

// validateCaptcha requires a known provider and both of its keys when the inbox turns the captcha on.
func validateCaptcha(app *App, config livechat.Config) error {
	if config.CaptchaProvider == "" || config.CaptchaProvider == captchaProviderNone {
		return nil
	}
	if _, ok := captchaVerifyURLs[config.CaptchaProvider]; !ok {
		return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidValue"), nil)
	}
	if config.CaptchaSiteKey == "" || config.CaptchaSecretKey == "" {
		return envelope.NewError(envelope.InputError, app.i18n.T("admin.inbox.livechat.captcha.keysRequired"), nil)
	}
	return nil
}

// verifyCaptcha checks a captcha token when the inbox has a captcha provider, and rejects the chat on a bad token or an unreachable provider.
func verifyCaptcha(app *App, config livechat.Config, token, clientIP string) error {
	verifyURL, ok := captchaVerifyURLs[config.CaptchaProvider]
	if !ok {
		return nil
	}
	failed := envelope.NewError(envelope.InputError, app.i18n.T("widget.verificationFailed"), nil)
	if token == "" {
		return failed
	}
	resp, err := captchaClient.PostForm(verifyURL, url.Values{
		"secret":   {config.CaptchaSecretKey},
		"response": {token},
		"remoteip": {clientIP},
	})
	if err != nil {
		app.lo.Error("error calling captcha siteverify", "provider", config.CaptchaProvider, "error", err)
		return failed
	}
	defer resp.Body.Close()

	var out struct {
		Success    bool     `json:"success"`
		ErrorCodes []string `json:"error-codes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		app.lo.Error("error decoding captcha siteverify response", "provider", config.CaptchaProvider, "status", resp.StatusCode, "error", err)
		return failed
	}
	if !out.Success {
		app.lo.Warn("captcha rejected chat init", "provider", config.CaptchaProvider, "error_codes", out.ErrorCodes)
		return failed
	}
	return nil
}
