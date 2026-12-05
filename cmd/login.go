package main

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/httputil"
	"github.com/abhinavxd/libredesk/internal/metrics"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// handleLogin logs in the user and returns the user.
func handleLogin(r *fastglue.Request) error {
	var (
		app      = r.Context.(*App)
		ip       = httputil.ClientIP(r.RequestCtx, app.clientIPHeader)
		loginReq loginRequest
	)

	if localLoginDisabledInConfig() {
		oidcProviders, err := app.oidc.GetAll()
		if err != nil {
			return sendErrorEnvelope(r, err)
		}
		if !isLocalLoginEnabled(oidcProviders) {
			return r.SendErrorEnvelope(fasthttp.StatusForbidden, app.i18n.T("auth.localLoginDisabled"), nil, envelope.PermissionError)
		}
		app.lo.Warn("local login is disabled in config but no OIDC provider is enabled, allowing password login")
	}

	// Decode JSON request.
	if err := r.Decode(&loginReq, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	if loginReq.Email == "" || loginReq.Password == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}

	// Too many failures lock the account for a while, whatever address they come from.
	ctx, cancel := context.WithTimeout(context.Background(), redisCallTimeout)
	defer cancel()
	emailKey := loginEmailKey(loginReq.Email)
	if locked, wait := app.loginLockout.Locked(ctx, emailKey); locked {
		return sendAccountLocked(r, app, wait)
	}

	// Verify email and password.
	user, err := app.user.VerifyPassword(loginReq.Email, []byte(loginReq.Password))
	if err != nil {
		var envErr envelope.Error
		if errors.As(err, &envErr) && envErr.ErrorType == envelope.InputError {
			app.loginLockout.Fail(ctx, emailKey)
			metrics.LoginFailures.Inc("password")
		}
		return sendErrorEnvelope(r, err)
	}
	// Wrong two-factor codes lock the user, not the email typed.
	if locked, wait := app.loginLockout.Locked(ctx, loginUserKey(user.ID)); locked {
		return sendAccountLocked(r, app, wait)
	}

	// Check if user is enabled.
	if !user.Enabled {
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("user.accountDisabled"), nil))
	}

	// With two-factor on, the password only earns a short-lived challenge for the second step.
	if on, err := app.user.TwoFactorEnabled(user.ID); err != nil {
		return sendErrorEnvelope(r, err)
	} else if on {
		token, err := newTwoFactorChallenge(app, user.ID)
		if err != nil {
			return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
		}
		return r.SendEnvelope(map[string]any{"two_factor_required": true, "two_factor_token": token})
	}

	return completeLogin(r, app, user, ip)
}

// completeLogin starts the session of a user who proved who they are.
func completeLogin(r *fastglue.Request, app *App, user umodels.User, ip string) error {
	if err := app.auth.SaveSession(amodels.User{
		ID:        user.ID,
		Email:     user.Email.String,
		FirstName: user.FirstName,
		LastName:  user.LastName,
	}, r); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	// Set CSRF cookie if not already set.
	if err := app.auth.SetCSRFCookie(r); err != nil {
		app.lo.Error("error setting csrf cookie", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}

	// Update last login time.
	if err := app.user.UpdateLastLoginAt(user.ID); err != nil {
		return sendErrorEnvelope(r, err)
	}

	app.user.InvalidateAgentCache(user.ID)
	resetLoginFailures(app, user)

	// Insert activity log.
	if err := app.activityLog.Login(user.ID, user.Email.String, ip); err != nil {
		app.lo.Error("error creating login activity log", "error", err)
	}

	return r.SendEnvelope(user)
}

// handleLogout logs out the user and redirects to the dashboard.
func handleLogout(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		ip    = httputil.ClientIP(r.RequestCtx, app.clientIPHeader)
	)

	// Insert activity log.
	if err := app.activityLog.Logout(auser.ID, auser.Email, ip); err != nil {
		app.lo.Error("error creating logout activity log", "error", err)
	}

	if err := app.auth.DestroySession(r); err != nil {
		app.lo.Error("error destroying session", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	return r.SendEnvelope(true)
}

// loginEmailKey and loginUserKey name the failure counters of the account lockout: one per
// email typed at the password step, one per user at the two-factor step.
func loginEmailKey(email string) string { return "email:" + strings.ToLower(strings.TrimSpace(email)) }
func loginUserKey(id int) string        { return "user:" + strconv.Itoa(id) }

// resetLoginFailures clears the lockout counters of a user who signed in or reset their password.
func resetLoginFailures(app *App, user umodels.User) {
	ctx, cancel := context.WithTimeout(context.Background(), redisCallTimeout)
	defer cancel()
	app.loginLockout.Reset(ctx, loginEmailKey(user.Email.String), loginUserKey(user.ID))
}

// sendAccountLocked answers 429 with the minutes left until the lock ends.
func sendAccountLocked(r *fastglue.Request, app *App, wait time.Duration) error {
	metrics.LoginFailures.Inc("locked")
	minutes := max(1, int(math.Ceil(wait.Minutes())))
	r.RequestCtx.Response.Header.Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	return r.SendErrorEnvelope(fasthttp.StatusTooManyRequests, app.i18n.Ts("auth.accountLocked", "minutes", strconv.Itoa(minutes)), nil, envelope.RateLimitError)
}
