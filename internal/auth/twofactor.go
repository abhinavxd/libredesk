package auth

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/redis/go-redis/v9"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

const (
	pendingLoginCookie   = "libredesk_two_factor"
	pendingLoginPrefix   = "libredesk:pending_login:"
	pendingLoginLifetime = 5 * time.Minute
)

// PendingLogin is a sign-in that passed the password check and still needs its two-factor step.
type PendingLogin struct {
	UserID         int    `json:"user_id"`
	CredentialHash string `json:"credential_hash"`
}

// BeginPendingLogin stores the pending login under a random token and sends the token as a cookie.
func (a *Auth) BeginPendingLogin(r *fastglue.Request, pending PendingLogin) error {
	token, err := stringutil.RandomAlphanumeric(32)
	if err != nil {
		return a.pendingLoginError(err)
	}
	data, err := json.Marshal(pending)
	if err != nil {
		return a.pendingLoginError(err)
	}
	if err := a.rd.Set(context.Background(), pendingLoginPrefix+token, data, pendingLoginLifetime).Err(); err != nil {
		return a.pendingLoginError(err)
	}
	a.setPendingLoginCookie(r, token, int(pendingLoginLifetime.Seconds()))
	return nil
}

// PendingLogin returns the pending login for the request's cookie, or an unauthorized error when it is missing or expired.
func (a *Auth) PendingLogin(r *fastglue.Request) (PendingLogin, error) {
	var pending PendingLogin
	token := string(r.RequestCtx.Request.Header.Cookie(pendingLoginCookie))
	data, err := a.rd.Get(context.Background(), pendingLoginPrefix+token).Bytes()
	if err != nil {
		return pending, a.pendingLoginError(err)
	}
	if err := json.Unmarshal(data, &pending); err != nil {
		return pending, a.pendingLoginError(err)
	}
	return pending, nil
}

// ConsumePendingLogin deletes the pending login and its cookie once the sign-in has finished.
func (a *Auth) ConsumePendingLogin(r *fastglue.Request) error {
	token := string(r.RequestCtx.Request.Header.Cookie(pendingLoginCookie))
	if err := a.rd.Del(context.Background(), pendingLoginPrefix+token).Err(); err != nil {
		return a.pendingLoginError(err)
	}
	a.setPendingLoginCookie(r, "" /** value **/, -1 /** maxAge **/)
	return nil
}

func (a *Auth) setPendingLoginCookie(r *fastglue.Request, value string, maxAge int) {
	var cookie fasthttp.Cookie
	cookie.SetKey(pendingLoginCookie)
	cookie.SetValue(value)
	cookie.SetPath("/api/v1/auth/2fa")
	cookie.SetHTTPOnly(true)
	cookie.SetSecure(a.cfg.SecureCookies)
	cookie.SetSameSite(fasthttp.CookieSameSiteStrictMode)
	cookie.SetMaxAge(maxAge)
	r.RequestCtx.Response.Header.SetCookie(&cookie)
}

func (a *Auth) pendingLoginError(err error) error {
	if errors.Is(err, redis.Nil) {
		return envelope.NewError(envelope.UnauthorizedError, a.i18n.T("auth.oidcSessionExpired"), nil)
	}
	a.logger.Error("pending two-factor login failed", "error", err)
	return envelope.NewError(envelope.GeneralError, a.i18n.T("globals.messages.somethingWentWrong"), nil)
}
