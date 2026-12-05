package main

import (
	"net/http"
	"strconv"
	"strings"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/image"
	"github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/simplesessions/v3"
)

const (
	authMethodAPIKey    = "api_key"
	authMethodSession   = "session"
	authMethodSignedURL = "signed_url"
	authMethodPublic    = "public"

	// rateLimitPaidKey holds the rule name a request was already charged for upstream of the router.
	rateLimitPaidKey = "rate_limit_paid"
)

// authenticateUser handles both API key and session-based authentication
// Returns the authenticated user or an error
// For session-based auth, CSRF is checked for POST/PUT/DELETE requests
func authenticateUser(r *fastglue.Request, app *App) (models.User, error) {
	var user models.User

	// Check for Authorization header first (API key authentication)
	apiKey, apiSecret, err := r.ParseAuthHeader(fastglue.AuthBasic | fastglue.AuthToken)
	if err == nil && len(apiKey) > 0 && len(apiSecret) > 0 {
		user, err = app.user.ValidateAPIKey(string(apiKey), string(apiSecret))
		if err != nil {
			return user, err
		}
		// Each API key has its own budget, whatever address its requests come from.
		if err := app.rateLimit.CheckKey(r.RequestCtx, "api", string(apiKey)); err != nil {
			return user, envelope.NewError(envelope.RateLimitError, app.i18n.T("auth.apiRateLimited"), nil)
		}
		r.RequestCtx.SetUserValue("auth_method", authMethodAPIKey)
		return user, nil
	}

	// Help center custom code runs on its custom domain, so agent sessions are never honored there.
	if isHelpCenter, err := isHelpCenterHost(app, r); err != nil {
		return user, err
	} else if isHelpCenter {
		return user, envelope.NewError(envelope.GeneralError, app.i18n.T("auth.invalidOrExpiredSession"), nil)
	}

	// Session-based authentication - Check CSRF first.
	method := string(r.RequestCtx.Method())
	if method == http.MethodPost || method == http.MethodPut || method == http.MethodDelete {
		cookieToken := string(r.RequestCtx.Request.Header.Cookie("csrf_token"))
		hdrToken := string(r.RequestCtx.Request.Header.Peek("X-CSRFTOKEN"))

		// Match CSRF token from cookie and header.
		if cookieToken == "" || hdrToken == "" || cookieToken != hdrToken {
			app.lo.Warn("csrf token mismatch", "method", method, "cookie_present", cookieToken != "", "header_present", hdrToken != "")
			return user, envelope.NewError(envelope.PermissionError, app.i18n.T("auth.csrfTokenMismatch"), nil)
		}
	}

	// Validate session and fetch user.
	sessUser, err := app.auth.ValidateSession(r)
	if err != nil || sessUser.ID <= 0 {
		if err != nil && err != simplesessions.ErrInvalidSession {
			app.lo.Error("error validating session", "error", err)
		}
		return user, envelope.NewError(envelope.GeneralError, app.i18n.T("auth.invalidOrExpiredSession"), nil)
	}

	// Get agent user from cache or load it.
	user, err = app.user.GetAgentCachedOrLoad(sessUser.ID)
	if err != nil {
		return user, err
	}

	// Destroy session if user is disabled.
	if !user.Enabled {
		if err := app.auth.DestroySession(r); err != nil {
			app.lo.Error("error destroying session", "error", err)
		}
		return user, envelope.NewError(envelope.PermissionError, app.i18n.T("user.accountDisabled"), nil)
	}

	r.RequestCtx.SetUserValue("auth_method", authMethodSession)
	return user, nil
}

// tryAuth attempts to authenticate the user and add them to the context but doesn't enforce authentication.
// Handlers can check if user exists in context optionally.
// Supports both API key authentication (Authorization header) and session-based authentication.
func tryAuth(handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		app := r.Context.(*App)

		// Try to authenticate user using shared authentication logic, but don't return errors
		user, err := authenticateUser(r, app)
		if err != nil {
			// Authentication failed, but this is optional, so continue without user
			return handler(r)
		}

		// Set user in context if authentication succeeded.
		r.RequestCtx.SetUserValue("user", amodels.User{
			ID:        user.ID,
			Email:     user.Email.String,
			FirstName: user.FirstName,
			LastName:  user.LastName,
		})

		return handler(r)
	}
}

// auth validates the session or API key and adds the user to the request context.
// Supports both API key authentication (Authorization header) and session-based authentication.
func auth(handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		var app = r.Context.(*App)

		// Authenticate user using shared authentication logic
		user, err := authenticateUser(r, app)
		if err != nil {
			if envErr, ok := err.(envelope.Error); ok {
				if envErr.ErrorType == envelope.PermissionError {
					return r.SendErrorEnvelope(http.StatusForbidden, envErr.Message, nil, envelope.PermissionError)
				}
				if envErr.ErrorType == envelope.RateLimitError {
					return r.SendErrorEnvelope(http.StatusTooManyRequests, envErr.Message, nil, envelope.RateLimitError)
				}
				return r.SendErrorEnvelope(http.StatusUnauthorized, envErr.Message, nil, envelope.GeneralError)
			}
			return sendErrorEnvelope(r, err)
		}

		// Set user in the request context.
		r.RequestCtx.SetUserValue("user", amodels.User{
			ID:        user.ID,
			Email:     user.Email.String,
			FirstName: user.FirstName,
			LastName:  user.LastName,
		})

		return handler(r)
	}
}

// perm checks if the user has the required permission to access the endpoint.
// Supports both API key authentication (Authorization header) and session-based authentication.
func perm(handler fastglue.FastRequestHandler, perm string) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		var app = r.Context.(*App)

		// Authenticate user using shared authentication logic
		user, err := authenticateUser(r, app)
		if err != nil {
			if envErr, ok := err.(envelope.Error); ok {
				if envErr.ErrorType == envelope.PermissionError {
					return r.SendErrorEnvelope(http.StatusForbidden, envErr.Message, nil, envelope.PermissionError)
				}
				if envErr.ErrorType == envelope.RateLimitError {
					return r.SendErrorEnvelope(http.StatusTooManyRequests, envErr.Message, nil, envelope.RateLimitError)
				}
				return r.SendErrorEnvelope(http.StatusUnauthorized, envErr.Message, nil, envelope.GeneralError)
			}
			return sendErrorEnvelope(r, err)
		}

		// Split the permission string into object and action and enforce it.
		parts := strings.Split(perm, ":")
		if len(parts) != 2 {
			return r.SendErrorEnvelope(http.StatusInternalServerError, app.i18n.T("validation.invalidPermission"), nil, envelope.GeneralError)
		}
		object, action := parts[0], parts[1]
		ok, err := app.authz.Enforce(user, object, action)
		if err != nil {
			app.lo.Error("error checking permission", "error", err)
			return r.SendErrorEnvelope(http.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
		}
		if !ok {
			return r.SendErrorEnvelope(http.StatusForbidden, app.i18n.T("status.deniedPermission"), nil, envelope.PermissionError)
		}

		// Set user in the request context.
		r.RequestCtx.SetUserValue("user", amodels.User{
			ID:        user.ID,
			Email:     user.Email.String,
			FirstName: user.FirstName,
			LastName:  user.LastName,
		})

		return handler(r)
	}
}

// authPage ensures the user is logged in; otherwise, redirects to the login page.
func authPage(handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		app := r.Context.(*App)
		if isHelpCenter, err := isHelpCenterHost(app, r); err != nil {
			return sendErrorEnvelope(r, err)
		} else if isHelpCenter {
			fastglue.NotFoundHandler(r.RequestCtx)
			return nil
		}

		user, err := validatePageSession(r, app)
		if err != nil {
			return r.SendErrorEnvelope(http.StatusUnauthorized, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
		}

		// User is authenticated.
		if user.ID > 0 {
			return handler(r)
		}

		nextURI := r.RequestCtx.QueryArgs().Peek("next")
		if len(nextURI) == 0 {
			nextURI = r.RequestCtx.RequestURI()
		}
		return r.RedirectURI("/", fasthttp.StatusFound, map[string]any{
			"next": string(nextURI),
		}, "")
	}
}

// notAuthPage allows access only if the user is not authenticated; otherwise, redirects to the user inbox.
func notAuthPage(handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		app := r.Context.(*App)
		if isHelpCenter, err := isHelpCenterHost(app, r); err != nil {
			return sendErrorEnvelope(r, err)
		} else if isHelpCenter {
			fastglue.NotFoundHandler(r.RequestCtx)
			return nil
		}

		user, err := validatePageSession(r, app)
		if err != nil {
			return r.SendErrorEnvelope(http.StatusUnauthorized, app.i18n.T("auth.invalidOrExpiredSessionClearCookie"), nil, envelope.GeneralError)
		}

		if user.ID != 0 {
			nextURI := string(r.RequestCtx.QueryArgs().Peek("next"))
			if nextURI == "" {
				nextURI = "/inboxes/assigned"
			}
			return r.RedirectURI(nextURI, fasthttp.StatusFound, nil, "")
		}
		return handler(r)
	}
}

// rateLimit applies rate limiting for the given rule name.
func rateLimit(handler fastglue.FastRequestHandler, ruleName string) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		app := r.Context.(*App)
		if r.RequestCtx.UserValue(rateLimitPaidKey) != ruleName {
			if err := app.rateLimit.Check(r.RequestCtx, ruleName); err != nil {
				return err
			}
		}
		return handler(r)
	}
}

// authOrSignedURL allows access if user is authenticated OR if URL has valid signature.
// Used for media endpoints that support both access methods.
func authOrSignedURL(handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		app := r.Context.(*App)

		// First, try to authenticate normally.
		user, err := authenticateUser(r, app)
		if err == nil && user.ID > 0 {
			r.RequestCtx.SetUserValue("user", amodels.User{
				ID:        user.ID,
				Email:     user.Email.String,
				FirstName: user.FirstName,
				LastName:  user.LastName,
			})
			r.RequestCtx.SetUserValue("auth_method", authMethodSession)
			return handler(r)
		}

		// Authentication failed, check for signed URL, parse signature and expiry from query params.
		validator := app.media.SignedURLValidator()
		sig := string(r.RequestCtx.QueryArgs().Peek("sig"))
		expStr := string(r.RequestCtx.QueryArgs().Peek("exp"))

		// No signature (or store doesn't support them) - let the handler through without
		// a user; it serves public media and rejects private media.
		if validator == nil || sig == "" || expStr == "" {
			if err := app.rateLimit.Check(r.RequestCtx, "media"); err != nil {
				return err
			}
			r.RequestCtx.SetUserValue("auth_method", authMethodPublic)
			return handler(r)
		}

		exp, err := strconv.ParseInt(expStr, 10, 64)
		if err != nil {
			return r.SendErrorEnvelope(http.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
		}

		// Get the UUID from the route.
		uuid := r.RequestCtx.UserValue("uuid").(string)

		// Strip thumb prefix for signature validation (thumbnails use the same signature as the original).
		signatureUUID := strings.TrimPrefix(uuid, image.ThumbPrefix)

		// Validate signature.
		if !validator(signatureUUID, sig, exp) {
			return r.SendErrorEnvelope(http.StatusForbidden, app.i18n.T("media.invalidOrExpiredURL"), nil, envelope.PermissionError)
		}

		// Mark as signed URL access (no user context).
		r.RequestCtx.SetUserValue("auth_method", authMethodSignedURL)
		return handler(r)
	}
}

// validatePageSession returns the session user and clears a revoked or expired session.
func validatePageSession(r *fastglue.Request, app *App) (models.User, error) {
	user, err := app.auth.ValidateSession(r)
	if err == nil && user.ID > 0 {
		agent, lookupErr := app.user.GetAgentCachedOrLoad(user.ID)
		if lookupErr != nil {
			if e, ok := lookupErr.(envelope.Error); ok && e.ErrorType == envelope.NotFoundError {
				err = simplesessions.ErrInvalidSession
			} else {
				return models.User{}, lookupErr
			}
		} else if !agent.Enabled {
			err = simplesessions.ErrInvalidSession
		}
	}
	if err == nil {
		return user, nil
	}
	if err != simplesessions.ErrInvalidSession {
		app.lo.Error("error validating session", "error", err)
		return user, err
	}
	if err := app.auth.DestroySession(r); err != nil {
		app.lo.Error("error destroying session", "error", err)
	}
	return models.User{}, nil
}

func sessionLogin(handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		app := r.Context.(*App)
		app.sessionsMu.RLock()
		defer app.sessionsMu.RUnlock()
		return handler(r)
	}
}

func sessionChange(handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		app := r.Context.(*App)
		app.sessionsMu.Lock()
		defer app.sessionsMu.Unlock()
		return handler(r)
	}
}
