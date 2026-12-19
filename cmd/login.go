package main

import (
	auth_ "github.com/abhinavxd/libredesk/internal/auth"
	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/httputil"
	"github.com/abhinavxd/libredesk/internal/user/models"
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
		loginReq loginRequest
	)

	if err := checkLocalLogin(app); err != nil {
		return sendErrorEnvelope(r, err)
	}

	// Decode JSON request.
	if err := r.Decode(&loginReq, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	if loginReq.Email == "" || loginReq.Password == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}

	// Verify email and password.
	user, err := app.user.VerifyPassword(loginReq.Email, []byte(loginReq.Password))
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	// Check if user is enabled.
	if !user.Enabled {
		app.lo.Warn("password login rejected: account disabled", "user_id", user.ID)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("user.accountDisabled"), nil))
	}

	status, err := app.twoFactor.Status(user.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if status.Enabled {
		if err := app.auth.BeginPendingLogin(r, auth_.PendingLogin{UserID: user.ID, CredentialHash: credentialHash(user.Password.String)}); err != nil {
			return sendErrorEnvelope(r, err)
		}
		r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
		return r.SendEnvelope(map[string]bool{"two_factor_required": true})
	}
	// Agents without an authenticator must set one up before they get a session.
	if app.requireTwoFactor.Load() {
		if err := app.auth.BeginPendingLogin(r, auth_.PendingLogin{UserID: user.ID, CredentialHash: credentialHash(user.Password.String)}); err != nil {
			return sendErrorEnvelope(r, err)
		}
		r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
		return r.SendEnvelope(map[string]bool{"two_factor_setup_required": true})
	}
	return completeLogin(r, user)
}

func completeLogin(r *fastglue.Request, user models.User) error {
	if err := startLoginSession(r, user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	return r.SendEnvelope(user)
}

// startLoginSession creates the session and CSRF cookie and records the login.
func startLoginSession(r *fastglue.Request, user models.User) error {
	app := r.Context.(*App)
	saveSession := app.auth.SaveSession
	if r.RequestCtx.UserValue("two_factor_verified") == true {
		saveSession = app.auth.SaveTwoFactorSession
	}
	if err := saveSession(amodels.User{ID: user.ID, Email: user.Email.String, FirstName: user.FirstName, LastName: user.LastName}, r); err != nil {
		return envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if err := app.auth.SetCSRFCookie(r); err != nil {
		return envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if err := app.user.UpdateLastLoginAt(user.ID); err != nil {
		return err
	}
	app.user.InvalidateAgentCache(user.ID)
	if err := app.activityLog.Login(user.ID, user.Email.String, httputil.ClientIP(r.RequestCtx, app.clientIPHeader)); err != nil {
		app.lo.Error("error creating login activity log", "error", err)
	}
	return nil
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

// checkLocalLogin allows password login when no enabled SSO provider can handle sign-in.
func checkLocalLogin(app *App) error {
	if !localLoginDisabledInConfig() {
		return nil
	}
	providers, err := app.oidc.GetAll()
	if err != nil {
		return err
	}
	if !isLocalLoginEnabled(providers) {
		return envelope.NewError(envelope.PermissionError, app.i18n.T("auth.localLoginDisabled"), nil)
	}
	app.lo.Warn("local login is disabled in config but no OIDC provider is enabled, allowing password login")
	return nil
}
