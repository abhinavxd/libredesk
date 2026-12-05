package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/attachment"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/inbox"
	metaChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/meta"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/valyala/fasthttp"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/fastglue"
)

const (
	metaDefaultContactName = "Contact"
	metaEventTimeout       = 2 * time.Minute
	maxMetaWebhookBody     = 4 << 20
)

// metaUpdateKeptFields keep their stored value when an update leaves them empty or masked; the
// verify token too, so saving the inbox never breaks the webhook set up in Meta.
var metaUpdateKeptFields = append([]string{"verify_token"}, inbox.MetaSecretFields...)

var metaLocks = &keyedLock{entries: make(map[string]*keyedLockEntry)}

// newMetaClient returns a Graph API client. meta.api_url, for tests, points it elsewhere.
func newMetaClient() *metaChannel.Client {
	return metaChannel.NewClient(strings.TrimSpace(ko.String("meta.api_url")))
}

func warnMetaAPIURL() {
	if u := strings.TrimSpace(ko.String("meta.api_url")); u != "" {
		log.Printf("WARNING: meta api_url is overridden to %s, no message will reach Messenger or Instagram", u)
	}
}

// initMetaInbox builds a Messenger or Instagram inbox. Its events arrive on the webhook.
func initMetaInbox(app *App, rec imodels.Inbox) (inbox.Inbox, error) {
	lo := initLogger(rec.Channel + "_inbox")
	cfg, err := metaConfig(rec)
	if err != nil {
		return nil, err
	}
	opts := metaChannel.Opts{
		ID:      rec.ID,
		Name:    rec.Name,
		Channel: rec.Channel,
		Config:  cfg,
		Lo:      lo,
		Client:  newMetaClient(),
	}
	if app != nil {
		opts.SignedURL = app.media.GetSignedURL
		opts.AuthStatus = makeInboxAuthStatusHook(app)
	}
	inb, err := metaChannel.New(opts)
	if err != nil {
		return nil, fmt.Errorf("initializing `%s` inbox: `%s` error: %w", rec.Channel, rec.Name, err)
	}
	lo.Info("inbox initialized", "inbox_id", rec.ID, "channel", rec.Channel, "page_id", cfg.PageID)
	return inb, nil
}

func metaConfig(rec imodels.Inbox) (metaChannel.Config, error) {
	var cfg metaChannel.Config
	if err := json.Unmarshal(rec.Config, &cfg); err != nil {
		return cfg, fmt.Errorf("decoding %s config for inbox %q: %w", rec.Channel, rec.Name, err)
	}
	return cfg, nil
}

func metaWebhookURLFromRoot(root, channel string, inboxID int) string {
	if root == "" {
		return ""
	}
	return strings.TrimRight(root, "/") + "/webhooks/" + channel + "/" + strconv.Itoa(inboxID)
}

// metaInboxFromPath loads the inbox a webhook URL names, which must be of the given channel.
func metaInboxFromPath(r *fastglue.Request, channel string) (imodels.Inbox, metaChannel.Config, error) {
	app := r.Context.(*App)
	inboxID, err := inboxIDFromPath(r)
	if err != nil {
		return imodels.Inbox{}, metaChannel.Config{}, err
	}
	return metaInboxByID(app, inboxID, channel)
}

// metaInboxByID loads a Messenger or Instagram inbox and its config.
func metaInboxByID(app *App, inboxID int, channel string) (imodels.Inbox, metaChannel.Config, error) {
	rec, err := app.inbox.GetDBRecord(inboxID)
	if err != nil {
		return rec, metaChannel.Config{}, err
	}
	if rec.Channel != channel {
		return rec, metaChannel.Config{}, fmt.Errorf("inbox %d is not a %s inbox", inboxID, channel)
	}
	cfg, err := metaConfig(rec)
	return rec, cfg, err
}

// handleMetaWebhookVerify answers Meta's check when the callback URL is saved in the app.
func handleMetaWebhookVerify(channel string) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		args := r.RequestCtx.QueryArgs()
		if string(args.Peek("hub.mode")) != "subscribe" {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "invalid hub.mode", nil, envelope.InputError)
		}
		_, cfg, err := metaInboxFromPath(r, channel)
		if err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusNotFound, "inbox not found", nil, envelope.NotFoundError)
		}
		if cfg.VerifyToken == "" || subtle.ConstantTimeCompare(args.Peek("hub.verify_token"), []byte(cfg.VerifyToken)) != 1 {
			return r.SendErrorEnvelope(fasthttp.StatusForbidden, "verify token mismatch", nil, envelope.PermissionError)
		}
		r.RequestCtx.SetStatusCode(fasthttp.StatusOK)
		r.RequestCtx.SetBodyString(string(args.Peek("hub.challenge")))
		return nil
	}
}

// handleMetaWebhookEvent receives Messenger or Instagram events. A signed delivery is stored in
// the inbound queue and processed in the background; if it cannot be stored or processed the
// answer is 503 so Meta delivers again. Messages are stored once by their id.
func handleMetaWebhookEvent(channel string) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		app := r.Context.(*App)
		rec, cfg, err := metaInboxFromPath(r, channel)
		if err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusNotFound, "inbox not found", nil, envelope.NotFoundError)
		}
		body := r.RequestCtx.PostBody()
		if len(body) > maxMetaWebhookBody {
			return r.SendErrorEnvelope(fasthttp.StatusRequestEntityTooLarge, "payload too large", nil, envelope.InputError)
		}
		if !metaChannel.VerifySignature(body, string(r.RequestCtx.Request.Header.Peek("X-Hub-Signature-256")), cfg.AppSecret) {
			app.lo.Warn("meta webhook signature verification failed", "inbox_id", rec.ID, "channel", channel)
			return r.SendErrorEnvelope(fasthttp.StatusForbidden, "invalid signature", nil, envelope.PermissionError)
		}
		var payload metaChannel.WebhookPayload
		if err := json.Unmarshal(body, &payload); err != nil {
			app.lo.Warn("dropping unparseable meta webhook", "inbox_id", rec.ID, "error", err)
			return r.SendEnvelope(map[string]string{"status": "ignored"})
		}
		if metaChannel.ChannelForObject(payload.Object) != channel {
			return r.SendEnvelope(map[string]string{"status": "ignored"})
		}

		// fasthttp reuses the body buffer once the handler returns.
		job := inboundJob{Kind: inboundKindMeta, Channel: channel, InboxID: rec.ID, Body: append([]byte(nil), body...)}
		if err := enqueueOrProcess(app, job); err != nil {
			app.lo.Error("error processing meta event, asking meta to retry", "inbox_id", rec.ID, "channel", channel, "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusServiceUnavailable, "retry later", nil, envelope.GeneralError)
		}
		return r.SendEnvelope(map[string]string{"status": "ok"})
	}
}

// processMetaDelivery stores the events of one signed webhook delivery. An error means the
// delivery should be retried; events already stored are skipped on the next attempt.
func processMetaDelivery(ctx context.Context, app *App, channel string, inboxID int, body []byte) error {
	rec, cfg, err := metaInboxByID(app, inboxID, channel)
	if err != nil {
		// The inbox was deleted or changed since the delivery was accepted.
		app.lo.Warn("dropping meta delivery for a missing inbox", "inbox_id", inboxID, "channel", channel, "error", err)
		return nil
	}
	var payload metaChannel.WebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		app.lo.Warn("dropping unparseable meta webhook", "inbox_id", inboxID, "error", err)
		return nil
	}
	for _, entry := range payload.Entry {
		target, targetCfg, ok := metaInboxForEntry(app, rec, cfg, channel, entry.ID)
		if !ok {
			app.lo.Debug("meta event for an account without an inbox", "channel", channel, "account_id", entry.ID)
			continue
		}
		for _, ev := range entry.Messaging {
			if err := processMetaEvent(ctx, app, target, targetCfg, ev); err != nil {
				return fmt.Errorf("inbox %d: %w", target.ID, err)
			}
		}
	}
	return nil
}

// metaInboxForEntry finds the inbox of the page or Instagram account an entry belongs to. One
// Meta app sends the events of all its pages to the same callback URL, so an entry may belong
// to another inbox of the same app.
func metaInboxForEntry(app *App, rec imodels.Inbox, cfg metaChannel.Config, channel, accountID string) (imodels.Inbox, metaChannel.Config, bool) {
	if accountID == cfg.AccountID(channel) {
		return rec, cfg, true
	}
	inboxes, err := app.inbox.GetAll()
	if err != nil {
		return rec, cfg, false
	}
	for _, other := range inboxes {
		if other.Channel != channel || !other.Enabled {
			continue
		}
		otherCfg, err := metaConfig(other)
		if err != nil || otherCfg.AccountID(channel) != accountID || subtle.ConstantTimeCompare([]byte(otherCfg.AppSecret), []byte(cfg.AppSecret)) != 1 {
			continue
		}
		return other, otherCfg, true
	}
	return rec, cfg, false
}

// processMetaEvent stores a customer's message or button tap. Echoes of the page's own
// messages, deliveries and reads are ignored.
func processMetaEvent(ctx context.Context, app *App, rec imodels.Inbox, cfg metaChannel.Config, ev metaChannel.Messaging) error {
	channel := rec.Channel
	sender := ev.Sender.ID
	if sender == "" || sender == cfg.PageID || sender == cfg.InstagramID {
		return nil
	}
	var (
		mid  string
		text string
		atts []metaChannel.Attachment
	)
	switch {
	case ev.Message != nil:
		m := ev.Message
		if m.IsEcho || m.IsDeleted {
			return nil
		}
		mid, text, atts = m.MID, m.Text, m.Attachments
		if m.IsUnsupported && text == "" && len(atts) == 0 {
			text = "[" + app.i18n.T("admin.inbox.meta.unsupportedMessage") + "]"
		}
	case ev.Postback != nil:
		mid, text = ev.Postback.MID, ev.Postback.Title
		if mid == "" {
			mid = "postback:" + sender + ":" + strconv.FormatInt(ev.Timestamp, 10)
		}
	default:
		return nil
	}
	if mid == "" {
		return nil
	}
	sourceID := channel + ":" + mid

	defer metaLocks.lock(channel + ":" + strconv.Itoa(rec.ID) + ":" + sender)()
	if exists, err := app.conversation.MessageExists(sourceID); err != nil {
		return fmt.Errorf("checking duplicate: %w", err)
	} else if exists {
		return nil
	}
	if !rec.Enabled {
		return nil
	}

	contactID, err := upsertMetaContact(ctx, app, channel, cfg, sender)
	if err != nil {
		return fmt.Errorf("resolving contact: %w", err)
	}
	contact, err := app.user.GetContactOrVisitor(contactID, "")
	if err != nil {
		return fmt.Errorf("checking contact: %w", err)
	}
	if !contact.Enabled {
		return nil
	}

	attachments, extra := fetchMetaAttachments(ctx, app, atts)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	content := strings.TrimSpace(strings.Join(append([]string{text}, extra...), "\n"))
	preview := content
	if preview == "" && len(attachments) > 0 {
		preview = attachments[0].Name
	}

	convID, convUUID, isNew, err := contactConversation(app, rec, contactID, preview)
	if err != nil {
		return err
	}
	msg := cmodels.Message{
		Channel:          channel,
		ConversationID:   convID,
		ConversationUUID: convUUID,
		SenderID:         contactID,
		SenderType:       cmodels.SenderTypeContact,
		Type:             cmodels.MessageIncoming,
		Status:           cmodels.MessageStatusReceived,
		InboxID:          rec.ID,
		Content:          content,
		ContentType:      cmodels.ContentTypeText,
		SourceID:         null.StringFrom(sourceID),
		Attachments:      attachments,
	}
	if err := storeMetaMessage(app, msg, isNew); err != nil {
		return fmt.Errorf("processing %s message: %w", channel, err)
	}
	return nil
}

// storeMetaMessage stores a message with its attachments and runs the incoming message hooks.
var storeMetaMessage = func(app *App, msg cmodels.Message, isNew bool) error {
	_, err := app.conversation.ProcessIncomingChannelMessage(msg, isNew)
	return err
}

// upsertMetaContact finds or creates the contact of a page-scoped id. The name is asked to Meta
// while the contact still has the default name; without it the contact keeps the default.
func upsertMetaContact(ctx context.Context, app *App, channel string, cfg metaChannel.Config, sender string) (int, error) {
	contact := umodels.User{Type: umodels.UserTypeContact, FirstName: metaDefaultContactName}
	id, err := app.user.UpsertContactByChannelIdentity(channel, sender, &contact)
	if err != nil {
		return 0, err
	}
	stored, err := app.user.GetContactOrVisitor(id, "")
	if err != nil || stored.FirstName != metaDefaultContactName || stored.LastName != "" {
		return id, nil
	}
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	p, err := newMetaClient().Profile(pctx, channel, cfg.AccessToken, sender)
	if err != nil {
		app.lo.Warn("could not fetch the profile of a meta contact", "channel", channel, "error", err)
		return id, nil
	}
	first, last := p.FirstName, p.LastName
	if first == "" {
		name := p.Name
		if name == "" && p.Username != "" {
			name = "@" + p.Username
		}
		if name != "" {
			first, last, _ = strings.Cut(name, " ")
		}
	}
	if first != "" {
		if err := app.user.UpdateContactNameIfDefault(id, first, last, metaDefaultContactName); err != nil {
			app.lo.Error("error updating meta contact name", "user_id", id, "error", err)
		}
	}
	return id, nil
}

// fetchMetaAttachments downloads the files of a message. Locations, shared posts and files that
// cannot be downloaded become lines of text, so nothing the customer sent is lost.
func fetchMetaAttachments(ctx context.Context, app *App, atts []metaChannel.Attachment) (attachment.Attachments, []string) {
	var (
		files attachment.Attachments
		lines []string
	)
	if len(atts) == 0 {
		return nil, nil
	}
	maxBytes := int64(app.consts.Load().(*constants).MaxFileUploadSizeMB) * 1024 * 1024
	if maxBytes <= 0 || maxBytes > metaChannel.MaxDownloadBytes {
		maxBytes = metaChannel.MaxDownloadBytes
	}
	client := newMetaClient()
	for _, a := range atts {
		switch a.Type {
		case "image", "video", "audio", "file":
		case "location":
			if c := a.Payload.Coordinates; c != nil {
				lines = append(lines, fmt.Sprintf("[location] https://maps.google.com/?q=%f,%f", c.Lat, c.Long))
			}
			continue
		default:
			if a.Payload.URL != "" {
				lines = append(lines, "["+a.Type+"] "+a.Payload.URL)
			}
			continue
		}
		if a.Payload.URL == "" {
			continue
		}
		dlCtx, cancel := context.WithTimeout(ctx, time.Minute)
		body, contentType, err := client.Download(dlCtx, a.Payload.URL, maxBytes)
		cancel()
		if err != nil || len(body) == 0 {
			app.lo.Warn("could not download meta attachment, storing its link", "type", a.Type, "error", err)
			lines = append(lines, "["+a.Type+"] "+a.Payload.URL)
			continue
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		files = append(files, attachment.Attachment{
			Name:        metaAttachmentName(a, contentType),
			ContentType: contentType,
			Content:     body,
			Size:        len(body),
			Disposition: attachment.DispositionAttachment,
		})
	}
	return files, lines
}

func metaAttachmentName(a metaChannel.Attachment, contentType string) string {
	if u, err := url.Parse(a.Payload.URL); err == nil {
		if name := path.Base(u.Path); name != "" && name != "." && name != "/" && strings.Contains(name, ".") {
			return name
		}
	}
	kind := a.Type
	if kind == "file" {
		kind = "document"
	}
	return defaultMediaFilename(kind, contentType)
}

// prepareMetaInbox checks the page token with Meta, fills in the page and Instagram account and
// generates the webhook verify token.
func prepareMetaInbox(r *fastglue.Request, app *App, inb *imodels.Inbox) error {
	cfg, err := metaConfig(*inb)
	if err != nil {
		return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidValue"), nil)
	}
	cfg.PageID = strings.TrimSpace(cfg.PageID)
	cfg.AccessToken = strings.TrimSpace(cfg.AccessToken)
	cfg.AppSecret = strings.TrimSpace(cfg.AppSecret)
	for field, v := range map[string]string{"page_id": cfg.PageID, "access_token": cfg.AccessToken, "app_secret": cfg.AppSecret} {
		if v == "" || strings.Contains(v, stringutil.PasswordDummy) {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.required", "name", "`"+field+"`"), nil)
		}
	}
	if strings.TrimSpace(cfg.VerifyToken) == "" {
		token, err := stringutil.RandomAlphanumeric(32)
		if err != nil {
			return envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		cfg.VerifyToken = token
	}

	ctx, cancel := context.WithTimeout(r.RequestCtx, 20*time.Second)
	defer cancel()
	page, err := newMetaClient().Page(ctx, cfg.AccessToken, cfg.PageID)
	if err != nil {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("admin.inbox.meta.error.tokenRejected", "error", err.Error()), nil)
	}
	cfg.PageName = page.Name
	inb.From = page.Name
	if inb.Channel == metaChannel.ChannelInstagram {
		if page.Instagram == nil || page.Instagram.ID == "" {
			return envelope.NewError(envelope.InputError, app.i18n.T("admin.inbox.meta.error.noInstagram"), nil)
		}
		cfg.InstagramID = page.Instagram.ID
		cfg.InstagramUsername = page.Instagram.Username
		if cfg.InstagramUsername != "" {
			inb.From = "@" + cfg.InstagramUsername
		}
	} else {
		cfg.InstagramID, cfg.InstagramUsername = "", ""
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	inb.Config = raw
	return nil
}

// subscribeMetaPage subscribes the app to the page's messages. Meta also needs the callback URL
// saved in the app, which only the admin can do.
func subscribeMetaPage(app *App, inboxID int) {
	rec, err := app.inbox.GetDBRecord(inboxID)
	if err != nil || !metaChannel.IsChannel(rec.Channel) || !rec.Enabled {
		return
	}
	cfg, err := metaConfig(rec)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(app.ctx, 30*time.Second)
	defer cancel()
	if err := newMetaClient().Subscribe(ctx, cfg.AccessToken, cfg.PageID); err != nil {
		app.lo.Error("could not subscribe the app to the page's messages; check the token's pages_messaging permission", "inbox_id", inboxID, "channel", rec.Channel, "error", err)
		return
	}
	app.lo.Info("app subscribed to the page's messages", "inbox_id", inboxID, "channel", rec.Channel)
}
