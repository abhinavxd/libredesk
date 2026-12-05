package main

import (
	"strings"

	amodels "github.com/abhinavxd/libredesk/internal/aiagent/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// handleBotAction lets an external bot reply on a conversation assigned to it, and hand it to
// a human or resolve it. The bot authenticates with its token: Authorization: Bearer <token>.
func handleBotAction(r *fastglue.Request) error {
	app := r.Context.(*App)
	header := string(r.RequestCtx.Request.Header.Peek("Authorization"))
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || strings.TrimSpace(token) == "" {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, app.i18n.T("auth.invalidOrExpiredSession"), nil, envelope.UnauthorizedError)
	}
	var req amodels.BotAction
	if err := r.Decode(&req, "json"); err != nil || (strings.TrimSpace(req.Reply) == "" && req.Action == "") {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}
	uuid, _ := r.RequestCtx.UserValue("uuid").(string)
	if err := app.aiAgent.BotAct(strings.TrimSpace(token), uuid, req); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}
