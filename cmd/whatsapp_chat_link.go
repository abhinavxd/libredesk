package main

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/abhinavxd/libredesk/internal/envelope"
	whatsappChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/whatsapp"
	"github.com/zerodha/fastglue"
)

// chatLinkCacheTTL is how long the number Meta shows for an inbox is reused.
const chatLinkCacheTTL = time.Hour

type whatsAppChatLink struct {
	PhoneNumber        string `json:"phone_number"`
	DisplayPhoneNumber string `json:"display_phone_number"`
	VerifiedName       string `json:"verified_name"`
	Link               string `json:"link"`
}

type cachedChatLink struct {
	link    whatsAppChatLink
	fetched time.Time
	// config is the inbox config the link was fetched with, so a changed number is fetched again.
	config string
}

var whatsAppChatLinks sync.Map // inbox ID -> cachedChatLink

// whatsAppDigits keeps the digits of a phone number, which is the form wa.me links take.
func whatsAppDigits(phone string) string {
	var b strings.Builder
	for _, c := range phone {
		if c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// handleGetWhatsAppChatLink returns the wa.me link that opens a chat with a WhatsApp inbox's number.
func handleGetWhatsAppChatLink(r *fastglue.Request) error {
	app := r.Context.(*App)
	inboxID := idParam(r, "id")
	rec, err := app.inbox.GetDBRecord(inboxID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if rec.Channel != whatsappChannel.ChannelWhatsApp {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("api.whatsapp.error.notWhatsAppInbox"), nil))
	}
	if v, ok := whatsAppChatLinks.Load(inboxID); ok {
		c := v.(cachedChatLink)
		if time.Since(c.fetched) < chatLinkCacheTTL && c.config == string(rec.Config) {
			return r.SendEnvelope(c.link)
		}
	}
	if app.whatsappClient == nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("inbox.whatsapp.chatLink.error.unavailable"), nil))
	}
	cfg, err := whatsAppConfigForInbox(app, inboxID)
	if err != nil {
		app.lo.Error("error reading whatsapp inbox config", "inbox_id", inboxID, "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	ctx, cancel := context.WithTimeout(context.Background(), whatsappChannel.MetaCallTimeout)
	defer cancel()
	pn, err := app.whatsappClient.GetPhoneNumber(ctx, cfg.Account())
	if err != nil {
		app.lo.Warn("error fetching whatsapp phone number", "inbox_id", inboxID, "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("inbox.whatsapp.chatLink.error.unavailable"), nil))
	}
	digits := whatsAppDigits(pn.DisplayPhoneNumber)
	if digits == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("inbox.whatsapp.chatLink.error.unavailable"), nil))
	}
	link := whatsAppChatLink{
		PhoneNumber:        digits,
		DisplayPhoneNumber: pn.DisplayPhoneNumber,
		VerifiedName:       pn.VerifiedName,
		Link:               "https://wa.me/" + digits,
	}
	whatsAppChatLinks.Store(inboxID, cachedChatLink{link: link, fetched: time.Now(), config: string(rec.Config)})
	return r.SendEnvelope(link)
}
