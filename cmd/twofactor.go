package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/httputil"
	"github.com/abhinavxd/libredesk/internal/metrics"
	"github.com/redis/go-redis/v9"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

const (
	// twoFactorChallengeTTL is how long a user has to type their code after the password.
	twoFactorChallengeTTL = 5 * time.Minute
	// twoFactorMaxAttempts is how many wrong codes end a challenge.
	twoFactorMaxAttempts = 5
	twoFactorKeyPrefix   = "libredesk:2fa:challenge:"
	redisCallTimeout     = 5 * time.Second
)

type twoFactorLoginRequest struct {
	Token string `json:"token"`
	Code  string `json:"code"`
}

type twoFactorCodeRequest struct {
	Code     string `json:"code"`
	Password string `json:"password"`
}

// newTwoFactorChallenge remembers, for a few minutes, that a user gave the right password.
func newTwoFactorChallenge(app *App, userID int) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), redisCallTimeout)
	defer cancel()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	if err := app.redis.Set(ctx, twoFactorKeyPrefix+token, userID, twoFactorChallengeTTL).Err(); err != nil {
		app.lo.Error("error saving two-factor challenge", "error", err)
		return "", err
	}
	return token, nil
}

// handleTwoFactorLogin completes a password login with a code from the authenticator app or
// a recovery code.
func handleTwoFactorLogin(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		ip  = httputil.ClientIP(r.RequestCtx, app.clientIPHeader)
		req twoFactorLoginRequest
	)
	ctx, cancel := context.WithTimeout(context.Background(), redisCallTimeout)
	defer cancel()
	if err := r.Decode(&req, "json"); err != nil || req.Token == "" || req.Code == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}
	expired := envelope.NewError(envelope.InputError, app.i18n.T("user.twoFactor.challengeExpired"), nil)
	key := twoFactorKeyPrefix + req.Token
	userID, err := app.redis.Get(ctx, key).Int()
	if errors.Is(err, redis.Nil) {
		return sendErrorEnvelope(r, expired)
	} else if err != nil {
		app.lo.Error("error reading two-factor challenge", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}

	if locked, wait := app.loginLockout.Locked(ctx, loginUserKey(userID)); locked {
		return sendAccountLocked(r, app, wait)
	}
	if err := app.user.VerifyTwoFactor(userID, req.Code); err != nil {
		app.loginLockout.Fail(ctx, loginUserKey(userID))
		metrics.LoginFailures.Inc("two_factor")
		attempts, aerr := app.redis.Incr(ctx, key+":attempts").Result()
		if aerr == nil {
			app.redis.Expire(ctx, key+":attempts", twoFactorChallengeTTL)
		}
		if aerr != nil || attempts >= twoFactorMaxAttempts {
			app.redis.Del(ctx, key, key+":attempts")
			app.lo.Warn("two-factor challenge ended after repeated wrong codes", "user_id", userID)
			return sendErrorEnvelope(r, expired)
		}
		return sendErrorEnvelope(r, err)
	}
	// A challenge signs in once.
	if n, err := app.redis.Del(ctx, key, key+":attempts").Result(); err != nil || n == 0 {
		return sendErrorEnvelope(r, expired)
	}

	user, err := app.user.GetAgent(userID, "")
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if !user.Enabled {
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("user.accountDisabled"), nil))
	}
	return completeLogin(r, app, user, ip)
}

// handleGetTwoFactorStatus returns whether the current user has two-factor on.
func handleGetTwoFactorStatus(r *fastglue.Request) error {
	app := r.Context.(*App)
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	st, err := app.user.GetTwoFactorStatus(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(st)
}

// handleBeginTwoFactorSetup creates a secret for the current user's authenticator app.
func handleBeginTwoFactorSetup(r *fastglue.Request) error {
	app := r.Context.(*App)
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	issuer := app.consts.Load().(*constants).SiteName
	if issuer == "" {
		issuer = "Libredesk"
	}
	setup, err := app.user.BeginTwoFactorSetup(auser.ID, issuer, auser.Email)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(setup)
}

// handleEnableTwoFactor turns two-factor on with a first code and returns the recovery codes.
func handleEnableTwoFactor(r *fastglue.Request) error {
	app := r.Context.(*App)
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	var req twoFactorCodeRequest
	if err := r.Decode(&req, "json"); err != nil || req.Code == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}
	codes, err := app.user.EnableTwoFactor(auser.ID, req.Code)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(map[string]any{"recovery_codes": codes})
}

// handleRegenerateRecoveryCodes replaces the current user's recovery codes.
func handleRegenerateRecoveryCodes(r *fastglue.Request) error {
	app := r.Context.(*App)
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	var req twoFactorCodeRequest
	if err := r.Decode(&req, "json"); err != nil || req.Code == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}
	codes, err := app.user.RegenerateRecoveryCodes(auser.ID, req.Code)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(map[string]any{"recovery_codes": codes})
}

// handleDisableTwoFactor turns two-factor off for the current user, who must give their
// password and a code.
func handleDisableTwoFactor(r *fastglue.Request) error {
	app := r.Context.(*App)
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	var req twoFactorCodeRequest
	if err := r.Decode(&req, "json"); err != nil || req.Code == "" || req.Password == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}
	if _, err := app.user.VerifyPassword(auser.Email, []byte(req.Password)); err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.user.VerifyTwoFactor(auser.ID, req.Code); err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.user.DisableTwoFactor(auser.ID); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleResetAgentTwoFactor lets an admin turn two-factor off for an agent who lost their
// authenticator app and recovery codes.
func handleResetAgentTwoFactor(r *fastglue.Request) error {
	app := r.Context.(*App)
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id <= 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}
	if _, err := app.user.GetAgent(id, ""); err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.user.DisableTwoFactor(id); err != nil {
		return sendErrorEnvelope(r, err)
	}
	app.lo.Info("two-factor reset by admin", "user_id", id, "admin_id", auser.ID)
	return r.SendEnvelope(true)
}
