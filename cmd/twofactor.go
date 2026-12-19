package main

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"

	auth_ "github.com/abhinavxd/libredesk/internal/auth"
	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

const requireTwoFactorKey = "security.require_two_factor"

type twoFactorRequest struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

func handleVerifyTwoFactorLogin(r *fastglue.Request) error {
	app := r.Context.(*App)
	var req twoFactorRequest
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	_, user, err := pendingLoginUser(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.twoFactor.Verify(user.ID, req.Code); err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.auth.ConsumePendingLogin(r); err != nil {
		return sendErrorEnvelope(r, err)
	}
	r.RequestCtx.SetUserValue("two_factor_verified", true)
	return completeLogin(r, user)
}

// handleBeginLoginTwoFactorSetup starts authenticator setup for an agent who passed the password step while two-factor is required.
func handleBeginLoginTwoFactorSetup(r *fastglue.Request) error {
	app := r.Context.(*App)
	if !twoFactorRequired() {
		return sendErrorEnvelope(r, envelope.NewError(envelope.UnauthorizedError, app.i18n.T("twoFactor.loginExpired"), nil))
	}
	_, user, err := pendingLoginUser(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	setup, err := app.twoFactor.BeginSetup(user.ID, user.Email.String)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	return r.SendEnvelope(setup)
}

// handleConfirmLoginTwoFactorSetup enables the authenticator from a required setup and finishes the sign-in.
func handleConfirmLoginTwoFactorSetup(r *fastglue.Request) error {
	app := r.Context.(*App)
	var req twoFactorRequest
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	_, user, err := pendingLoginUser(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	codes, err := app.twoFactor.ConfirmSetup(user.ID, req.Code)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	app.lo.Info("two-factor authentication enabled", "user_id", user.ID)
	if err := app.auth.ConsumePendingLogin(r); err != nil {
		return sendErrorEnvelope(r, err)
	}
	r.RequestCtx.SetUserValue("two_factor_verified", true)
	if err := startLoginSession(r, user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	return r.SendEnvelope(map[string]any{"user": user, "recovery_codes": codes})
}

func handleGetTwoFactor(r *fastglue.Request) error {
	app := r.Context.(*App)
	user := r.RequestCtx.UserValue("user").(amodels.User)
	status, err := app.twoFactor.Status(user.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	return r.SendEnvelope(map[string]any{"enabled": status.Enabled, "recovery_codes_remaining": status.RecoveryCodesRemaining, "verification_required": !app.auth.HasRecentTwoFactorVerification(r), "required": twoFactorRequired()})
}

func handleSetupTwoFactor(r *fastglue.Request) error {
	app := r.Context.(*App)
	_, user, err := verifyTwoFactorPassword(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	setup, err := app.twoFactor.BeginSetup(user.ID, user.Email.String)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	return r.SendEnvelope(setup)
}

func handleEnableTwoFactor(r *fastglue.Request) error {
	app := r.Context.(*App)
	req, user, err := verifyTwoFactorPassword(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	codes, err := app.twoFactor.ConfirmSetup(user.ID, req.Code)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	app.lo.Info("two-factor authentication enabled", "user_id", user.ID)
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	return r.SendEnvelope(map[string]any{"recovery_codes": codes})
}

func handleDisableTwoFactor(r *fastglue.Request) error {
	app := r.Context.(*App)
	if twoFactorRequired() {
		return sendErrorEnvelope(r, envelope.NewError(envelope.PermissionError, app.i18n.T("twoFactor.requiredByAdmin"), nil))
	}
	req, user, err := verifyTwoFactorPassword(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if app.auth.HasRecentTwoFactorVerification(r) {
		err = app.twoFactor.DisableAfterVerification(user.ID)
	} else {
		err = app.twoFactor.Disable(user.ID, req.Code)
	}
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	app.lo.Info("two-factor authentication disabled", "user_id", user.ID)
	return r.SendEnvelope(true)
}

func handleRegenerateTwoFactorCodes(r *fastglue.Request) error {
	app := r.Context.(*App)
	req, user, err := verifyTwoFactorPassword(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	var codes []string
	// This sign-in may have consumed the last recovery code.
	if app.auth.HasRecentTwoFactorVerification(r) {
		codes, err = app.twoFactor.RegenerateRecoveryCodesAfterVerification(user.ID)
	} else {
		codes, err = app.twoFactor.RegenerateRecoveryCodes(user.ID, req.Code)
	}
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	app.lo.Info("two-factor recovery codes regenerated", "user_id", user.ID)
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	return r.SendEnvelope(map[string]any{"recovery_codes": codes})
}

// handleGetAgentTwoFactor returns whether an agent has two-factor authentication enabled.
func handleGetAgentTwoFactor(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id <= 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("globals.messages.empty", "name", "{globals.terms.user} `id`"), nil, envelope.InputError)
	}
	status, err := app.twoFactor.Status(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(map[string]bool{"enabled": status.Enabled})
}

// handleResetAgentTwoFactor removes an agent's authenticator and signs them out, for agents who lost their device and recovery codes.
func handleResetAgentTwoFactor(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
	)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id <= 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("globals.messages.empty", "name", "{globals.terms.user} `id`"), nil, envelope.InputError)
	}
	agent, err := app.user.GetAgent(id, "")
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if agent.Type != models.UserTypeAgent {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, app.i18n.Ts("globals.messages.notFound", "name", app.i18n.T("globals.terms.agent")), nil, envelope.NotFoundError)
	}
	if err := app.auth.DestroyUserSessions(r.RequestCtx, id); err != nil {
		return sendErrorEnvelope(r, err)
	}
	app.wsHub.KickUser(id)
	if err := app.twoFactor.Reset(id); err != nil {
		return sendErrorEnvelope(r, err)
	}
	app.lo.Info("two-factor authentication reset by admin", "user_id", id, "admin_id", auser.ID)
	return r.SendEnvelope(true)
}

// signOutAgentsWithoutTwoFactor ends the sessions of agents who have not enabled two-factor, so their next password sign-in asks them to set it up.
func signOutAgentsWithoutTwoFactor(app *App, r *fastglue.Request) error {
	ids, err := app.twoFactor.AgentIDsWithoutTwoFactor()
	if err != nil {
		return err
	}
	for _, id := range ids {
		app.wsHub.KickUser(id)
		if err := app.auth.DestroyUserSessions(r.RequestCtx, id); err != nil {
			return err
		}
	}
	return nil
}

func verifyTwoFactorPassword(r *fastglue.Request) (twoFactorRequest, models.User, error) {
	app := r.Context.(*App)
	var req twoFactorRequest
	var user models.User
	if r.RequestCtx.UserValue("auth_method") != authMethodSession {
		return req, user, envelope.NewError(envelope.PermissionError, app.i18n.T("twoFactor.sessionRequired"), nil)
	}
	if err := r.Decode(&req, "json"); err != nil {
		return req, user, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil)
	}
	current := r.RequestCtx.UserValue("user").(amodels.User)
	user, err := app.user.VerifyPassword(current.Email, []byte(req.Password))
	if err != nil {
		return req, user, err
	}
	if user.ID != current.ID || !user.Enabled {
		return req, user, envelope.NewError(envelope.PermissionError, app.i18n.T("twoFactor.sessionRequired"), nil)
	}
	return req, user, nil
}

// pendingLoginUser loads the agent behind the sign-in waiting for a two-factor step, rejecting it if the account changed since the password check.
func pendingLoginUser(r *fastglue.Request) (auth_.PendingLogin, models.User, error) {
	app := r.Context.(*App)
	pending, err := app.auth.PendingLogin(r)
	if err != nil {
		return pending, models.User{}, err
	}
	user, err := app.user.GetAgent(pending.UserID, "")
	if err != nil {
		return pending, user, err
	}
	// A password reset invalidates any unfinished sign-in.
	if !user.Enabled || user.Type != models.UserTypeAgent || credentialHash(user.Password.String) != pending.CredentialHash {
		return pending, user, envelope.NewError(envelope.UnauthorizedError, app.i18n.T("twoFactor.loginExpired"), nil)
	}
	return pending, user, nil
}

func twoFactorRequired() bool {
	return ko.Bool(requireTwoFactorKey)
}

func credentialHash(password string) string {
	sum := sha256.Sum256([]byte(password))
	return hex.EncodeToString(sum[:])
}
