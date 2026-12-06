package main

import (
	"context"
	"sync"
	"time"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/conversation"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	whatsappChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/whatsapp"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// whatsAppTypingInterval is how often the typing indicator is renewed while an agent keeps typing.
// Meta shows it for up to 25 seconds.
const whatsAppTypingInterval = 20 * time.Second

// scheduledMessageSender returns the sender whose scheduled replies the user may change: their own, or any for admins.
func scheduledMessageSender(app *App, r *fastglue.Request) (int, string, string, error) {
	var (
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		cuuid = r.RequestCtx.UserValue("cuuid").(string)
	)
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return 0, "", "", err
	}
	if _, err := enforceConversationAccess(app, cuuid, user); err != nil {
		return 0, "", "", err
	}
	senderID := user.ID
	if user.HasAdminRole() {
		senderID = 0
	}
	return senderID, cuuid, uuid, nil
}

// handleCancelScheduledMessage deletes a reply scheduled for later.
func handleCancelScheduledMessage(r *fastglue.Request) error {
	app := r.Context.(*App)
	senderID, cuuid, uuid, err := scheduledMessageSender(app, r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.conversation.CancelScheduledMessage(cuuid, uuid, senderID); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleSendScheduledMessageNow sends a scheduled reply right away.
func handleSendScheduledMessageNow(r *fastglue.Request) error {
	app := r.Context.(*App)
	senderID, cuuid, uuid, err := scheduledMessageSender(app, r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.conversation.SendScheduledMessageNow(cuuid, uuid, senderID); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleSetMessageReaction puts the business's reaction on a WhatsApp message, or removes it with an empty emoji.
func handleSetMessageReaction(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		uuid  = r.RequestCtx.UserValue("uuid").(string)
		cuuid = r.RequestCtx.UserValue("cuuid").(string)
		req   struct {
			Emoji string `json:"emoji"`
		}
	)
	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}
	if !conversation.ValidReaction(req.Emoji) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("conversation.reaction.error.invalid"), nil, envelope.InputError)
	}
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	conv, err := enforceConversationAccess(app, cuuid, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if conv.InboxChannel != whatsappChannel.ChannelWhatsApp {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("conversation.reaction.error.onlyWhatsApp"), nil, envelope.InputError)
	}
	target, err := app.conversation.GetReactionTarget(cuuid, uuid)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if target.Private || target.SourceID == "" || (target.Type != cmodels.MessageIncoming && target.Type != cmodels.MessageOutgoing) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("conversation.reaction.error.notDelivered"), nil, envelope.InputError)
	}
	if !app.conversation.ReactionWindowOpen(target) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("conversation.whatsapp.error.windowClosed"), nil, envelope.InputError)
	}
	if err := sendWhatsAppReaction(app, target, req.Emoji); err != nil {
		app.lo.Error("error sending whatsapp reaction", "message_uuid", uuid, "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusBadGateway, app.i18n.Ts("conversation.reaction.error.send", "error", err.Error()), nil, envelope.GeneralError)
	}
	if err := app.conversation.SetAgentReaction(target, user.ID, req.Emoji); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

func sendWhatsAppReaction(app *App, target conversation.ReactionTarget, emoji string) error {
	if app.whatsappClient == nil {
		return envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	cfg, err := whatsAppConfigForInbox(app, target.InboxID)
	if err != nil {
		return err
	}
	toPhone, err := app.user.GetChannelIdentity(target.ContactID, whatsappChannel.ChannelWhatsApp)
	if err != nil {
		return err
	}
	if toPhone == "" {
		return envelope.NewError(envelope.InputError, app.i18n.T("conversation.whatsapp.error.contactNoPhone"), nil)
	}
	ctx, cancel := context.WithTimeout(context.Background(), whatsappChannel.MetaCallTimeout)
	defer cancel()
	_, err = app.whatsappClient.SendReaction(ctx, cfg.Account(), toPhone, target.SourceID, emoji)
	return err
}

// whatsAppTypingNotifier sends Meta's typing indicator while agents type a WhatsApp reply, at most
// once per whatsAppTypingInterval per conversation.
type whatsAppTypingNotifier struct {
	app  *App
	mu   sync.Mutex
	last map[string]time.Time
}

func newWhatsAppTypingNotifier(app *App) *whatsAppTypingNotifier {
	return &whatsAppTypingNotifier{app: app, last: make(map[string]time.Time)}
}

// Typing is the conversation manager's typing hook. It returns at once; the Meta call runs in the background.
func (n *whatsAppTypingNotifier) Typing(conversationUUID string) {
	if n.app.whatsappClient == nil || !n.claim(conversationUUID, time.Now()) {
		return
	}
	go n.send(conversationUUID)
}

// claim reports whether an indicator is due for the conversation and records it as sent.
func (n *whatsAppTypingNotifier) claim(conversationUUID string, now time.Time) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if at, ok := n.last[conversationUUID]; ok && now.Sub(at) < whatsAppTypingInterval {
		return false
	}
	// Forget conversations nobody has typed in for a while, so the map stays small.
	if len(n.last) > 1000 {
		for k, at := range n.last {
			if now.Sub(at) >= whatsAppTypingInterval {
				delete(n.last, k)
			}
		}
	}
	n.last[conversationUUID] = now
	return true
}

func (n *whatsAppTypingNotifier) send(conversationUUID string) {
	inboxID, sourceID := n.app.conversation.WhatsAppTypingTarget(conversationUUID)
	if sourceID == "" {
		return
	}
	cfg, err := whatsAppConfigForInbox(n.app, inboxID)
	if err != nil {
		n.app.lo.Error("error fetching inbox config for whatsapp typing indicator", "inbox_id", inboxID, "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), whatsappChannel.MetaCallTimeout)
	defer cancel()
	if err := n.app.whatsappClient.SendTypingIndicator(ctx, cfg.Account(), sourceID); err != nil {
		n.app.lo.Warn("error sending whatsapp typing indicator", "conversation_uuid", conversationUUID, "error", err)
	}
}
