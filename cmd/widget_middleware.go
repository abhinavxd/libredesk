package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/httputil"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/google/uuid"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

const (
	ctxWidgetContact = "widget_contact"
	ctxWidgetInbox   = "widget_inbox"
	ctxWidgetConfig  = "widget_config"

	hdrWidgetInboxID      = "X-Libredesk-Inbox-ID"
	hdrWidgetVisitorToken = "X-Libredesk-Visitor-Token"
	hdrClearVisitorToken  = "X-Libredesk-Clear-Visitor"
)

// Only exact origin matches receive CORS headers. Opaque origins never qualify.
func allowWidgetOrigin(ctx *fasthttp.RequestCtx, origins []string) bool {
	if len(origins) == 0 {
		return false
	}
	ctx.Response.Header.Add("Vary", "Origin")
	origin := string(ctx.Request.Header.Peek("Origin"))
	if origin == "" || origin == "null" || origin == "*" {
		return false
	}
	if !slices.Contains(origins, origin) {
		return false
	}
	ctx.Response.Header.Set("Access-Control-Allow-Origin", origin)
	return true
}

// Preflight requests omit the inbox ID and bearer token.
func widgetPreflight(method string) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		ctx := r.RequestCtx
		ctx.Response.Header.Set("Allow", method+", OPTIONS")
		if allowWidgetOrigin(ctx, r.Context.(*App).widgetOrigins) {
			ctx.Response.Header.Set("Access-Control-Allow-Methods", method)
			ctx.Response.Header.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, "+hdrWidgetInboxID+", "+hdrWidgetVisitorToken)
		}
		ctx.SetStatusCode(fasthttp.StatusNoContent)
		return nil
	}
}

// Set CORS headers before authentication and rate limiting so browsers can read errors.
func widgetCORS(next fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		if allowWidgetOrigin(r.RequestCtx, r.Context.(*App).widgetOrigins) {
			r.RequestCtx.Response.Header.Set("Access-Control-Expose-Headers", "Content-Disposition, "+hdrClearVisitorToken)
		}
		return next(r)
	}
}

// validateWidgetInbox middleware validates the inbox from the request header or query param,
// checks IP/domain restrictions, and sets inbox + config in context.
func validateWidgetInbox(next func(*fastglue.Request) error) func(*fastglue.Request) error {
	return func(r *fastglue.Request) error {
		app := r.Context.(*App)

		inboxUUID := string(r.RequestCtx.Request.Header.Peek(hdrWidgetInboxID))
		if inboxUUID == "" {
			inboxUUID = string(r.RequestCtx.QueryArgs().Peek("inbox_id"))
		}
		if inboxUUID == "" {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("globals.messages.required", "name", "{globals.terms.inbox}"), nil, envelope.InputError)
		}

		// Require a UUID here so widget callers cannot enumerate inboxes by numeric ID.
		if _, err := uuid.Parse(inboxUUID); err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("validation.notFoundInbox"), nil, envelope.InputError)
		}

		inbox, err := app.inbox.GetDBRecord(inboxUUID)
		if err != nil {
			app.lo.Debug("error fetching inbox", "inbox_uuid", inboxUUID, "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("validation.notFoundInbox"), nil, envelope.InputError)
		}
		if !inbox.Enabled || inbox.Channel != livechat.ChannelLiveChat {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("validation.notFoundInbox"), nil, envelope.InputError)
		}

		var config livechat.Config
		if err := json.Unmarshal(inbox.Config, &config); err != nil {
			app.lo.Error("error parsing live chat config", "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
		}

		if len(config.BlockedIPs) > 0 {
			clientIP := httputil.ClientIP(r.RequestCtx, app.clientIPHeader)
			if httputil.IsIPBlocked(clientIP, config.BlockedIPs) {
				return r.SendErrorEnvelope(fasthttp.StatusForbidden, app.i18n.T("widget.ipBlocked"), nil, envelope.PermissionError)
			}
		}

		r.RequestCtx.SetUserValue(ctxWidgetInbox, inbox)
		r.RequestCtx.SetUserValue(ctxWidgetConfig, config)
		return next(r)
	}
}

// widgetAuth middleware validates the session token from the Authorization header
// using Redis lookup. Wraps validateWidgetInbox for inbox validation.
// For /conversations/init without a token, allows visitor creation.
func widgetAuth(next func(*fastglue.Request) error) func(*fastglue.Request) error {
	return validateWidgetInbox(func(r *fastglue.Request) error {
		app := r.Context.(*App)
		inbox, err := getWidgetInbox(r)
		if err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
		}
		config, err := getWidgetConfig(r)
		if err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
		}

		authHeader := string(r.RequestCtx.Request.Header.Peek("Authorization"))

		// For init endpoint, allow requests without token (visitor creation).
		if authHeader == "" && strings.HasSuffix(string(r.RequestCtx.Path()), "/conversations/init") {
			return next(r)
		}

		if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
			return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, app.i18n.T("globals.terms.unAuthorized"), nil, envelope.UnauthorizedError)
		}
		token := strings.TrimPrefix(authHeader, "Bearer ")

		contact, err := loadSession(app, token, inbox.ID, config)
		if err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, app.i18n.T("globals.terms.unAuthorized"), nil, envelope.UnauthorizedError)
		}
		r.RequestCtx.SetUserValue(ctxWidgetContact, contact)

		visitorToken := string(r.RequestCtx.Request.Header.Peek(hdrWidgetVisitorToken))
		if visitorToken != "" && contact.ExternalUserID.String != "" {
			visitor, err := loadSession(app, visitorToken, inbox.ID, config)
			if err == nil && visitor.Type == umodels.UserTypeVisitor && visitor.ID != contact.ID {
				merged, err := app.user.MergeVisitorToContact(visitor.ID, contact.ID)
				if err != nil {
					app.lo.Error("error merging visitor to contact", "visitor_id", visitor.ID, "contact_id", contact.ID, "error", err)
				} else if merged {
					app.lo.Info("merged visitor to contact", "visitor_id", visitor.ID, "contact_id", contact.ID)
					deleteSessionToken(app, visitorToken)
					r.RequestCtx.Response.Header.Set(hdrClearVisitorToken, "true")
				}
			}
		}

		return next(r)
	})
}

// Anonymous requests have no contact until the widget starts a conversation.
func widgetContact(r *fastglue.Request) umodels.User {
	contact, _ := r.RequestCtx.UserValue(ctxWidgetContact).(umodels.User)
	return contact
}

func getWidgetContactID(r *fastglue.Request) (int, error) {
	id := widgetContact(r).ID
	if id == 0 {
		return 0, fmt.Errorf("widget middleware not applied: missing contact ID in context")
	}
	return id, nil
}

func getWidgetIsVisitor(r *fastglue.Request) bool {
	return widgetContact(r).Type != umodels.UserTypeContact
}

// getWidgetInbox extracts inbox model from request context.
func getWidgetInbox(r *fastglue.Request) (imodels.Inbox, error) {
	val := r.RequestCtx.UserValue(ctxWidgetInbox)
	if val == nil {
		return imodels.Inbox{}, fmt.Errorf("widget middleware not applied: missing inbox in context")
	}
	inbox, ok := val.(imodels.Inbox)
	if !ok {
		return imodels.Inbox{}, fmt.Errorf("invalid inbox type in context")
	}
	return inbox, nil
}

// getWidgetConfig extracts parsed livechat config from request context.
func getWidgetConfig(r *fastglue.Request) (livechat.Config, error) {
	val := r.RequestCtx.UserValue(ctxWidgetConfig)
	if val == nil {
		return livechat.Config{}, fmt.Errorf("widget middleware not applied: missing config in context")
	}
	config, ok := val.(livechat.Config)
	if !ok {
		return livechat.Config{}, fmt.Errorf("invalid config type in context")
	}
	return config, nil
}
