package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/attachment"
	"github.com/abhinavxd/libredesk/internal/conversation"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	whatsappChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/whatsapp"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/abhinavxd/libredesk/internal/whatsapp"
	wtmodels "github.com/abhinavxd/libredesk/internal/whatsapp/template/models"
	"github.com/valyala/fasthttp"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/fastglue"
)

const (
	whatsAppDefaultContactName = "Contact"
	// Retry window for a status whose message row is missing. Older events reference a wamid that will never exist locally.
	// Must exceed whatsAppReclaimMinIdle, since the first retry only happens after that idle period.
	whatsAppStatusNotFoundGrace = 30 * time.Minute

	whatsAppMediaAttemptTimeout = 3 * time.Minute
	whatsAppMediaMaxAttempts    = 3
	whatsAppMediaRetryDelay     = 2 * time.Second
)

var (
	errNoEnabledWhatsAppInbox = errors.New("no enabled whatsapp inbox for event")

	// whatsAppConversationLocks serializes the open-conversation lookup + create per contact and inbox, across webhook ingest and agent-initiated creates.
	whatsAppConversationLocks = &keyedLock{entries: make(map[string]*keyedLockEntry)}
)

func lockWhatsAppConversation(contactID, inboxID int) func() {
	return whatsAppConversationLocks.lock(strconv.Itoa(contactID) + ":" + strconv.Itoa(inboxID))
}

func handleWhatsAppWebhookVerify(r *fastglue.Request) error {
	app := r.Context.(*App)

	inboxID, err := inboxIDFromPath(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "invalid inbox id", nil, envelope.InputError)
	}

	mode := string(r.RequestCtx.QueryArgs().Peek("hub.mode"))
	token := string(r.RequestCtx.QueryArgs().Peek("hub.verify_token"))
	challenge := string(r.RequestCtx.QueryArgs().Peek("hub.challenge"))

	if mode != "subscribe" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "invalid hub.mode", nil, envelope.InputError)
	}

	cfg, err := whatsAppConfigForInbox(app, inboxID)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "inbox not found", nil, envelope.NotFoundError)
	}

	if cfg.WebhookVerifyToken == "" || token != cfg.WebhookVerifyToken {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "verify token mismatch", nil, envelope.PermissionError)
	}

	r.RequestCtx.SetStatusCode(fasthttp.StatusOK)
	r.RequestCtx.SetBodyString(challenge)
	return nil
}

func handleWhatsAppWebhookEvent(r *fastglue.Request) error {
	app := r.Context.(*App)

	inboxID, err := inboxIDFromPath(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "invalid inbox id", nil, envelope.InputError)
	}

	body := append([]byte(nil), r.RequestCtx.PostBody()...)

	cfg, err := whatsAppConfigForInbox(app, inboxID)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "inbox not found", nil, envelope.NotFoundError)
	}
	appSecret := cfg.AppSecret
	if appSecret == "" {
		app.lo.Error("whatsapp webhook rejected: app secret not configured", "inbox_id", inboxID)
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "webhook app secret not configured", nil, envelope.PermissionError)
	}
	signature := string(r.RequestCtx.Request.Header.Peek("X-Hub-Signature-256"))
	if !whatsapp.VerifySignature(body, signature, appSecret) {
		app.lo.Warn("whatsapp webhook signature verification failed", "inbox_id", inboxID)
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "invalid signature", nil, envelope.PermissionError)
	}

	ingester := app.ingester()
	if ingester == nil {
		// A webhook can arrive before the first inbox save has started the pipeline.
		if err := ensureWhatsAppIngester(app); err != nil {
			app.lo.Error("error starting whatsapp ingester on demand", "inbox_id", inboxID, "error", err)
		}
		ingester = app.ingester()
	}
	if ingester == nil {
		app.lo.Error("whatsapp ingester not initialized", "inbox_id", inboxID)
		return r.SendErrorEnvelope(fasthttp.StatusServiceUnavailable, "whatsapp ingester unavailable", nil, envelope.GeneralError)
	}
	if err := ingester.Enqueue(inboxID, body); err != nil {
		app.lo.Error("error enqueuing whatsapp webhook to durable stream, asking meta to retry", "inbox_id", inboxID, "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusServiceUnavailable, "busy, retry shortly", nil, envelope.GeneralError)
	}

	return r.SendEnvelope(map[string]string{"status": "ok"})
}

// processWhatsAppPayload applies every message/status/template event in one delivery. Returning an error retries the whole delivery.
func processWhatsAppPayload(ctx context.Context, app *App, inboxID int, payload *whatsapp.WebhookPayload) error {
	var errs []error

	for _, msg := range payload.ExtractMessages() {
		if err := ingestWhatsAppMessage(ctx, app, inboxID, msg); err != nil {
			app.lo.Error("error ingesting whatsapp message", "inbox_id", inboxID, "wa_message_id", msg.ID, "error", err)
			errs = append(errs, err)
		}
	}

	for _, st := range payload.ExtractStatuses() {
		if err := app.conversation.ApplyWhatsAppStatus(st.MessageID, st.Status, st.Timestamp, st.UserMsg, st.ErrorCode); err != nil {
			if errors.Is(err, conversation.ErrMessageNotFound) && time.Since(st.Timestamp) > whatsAppStatusNotFoundGrace {
				app.lo.Warn("dropping whatsapp status for unknown message", "wa_message_id", st.MessageID, "status", st.Status, "event_at", st.Timestamp)
			} else {
				app.lo.Error("error applying whatsapp status update", "wa_message_id", st.MessageID, "status", st.Status, "error", err)
				errs = append(errs, err)
			}
		}
	}

	templateUpdates := payload.ExtractTemplateStatusUpdates()
	if app.whatsappTemplate != nil && len(templateUpdates) > 0 {
		wabaInboxes, err := whatsAppInboxIDsByWABA(app)
		if err != nil {
			app.lo.Error("error listing inboxes for template status updates", "error", err)
			errs = append(errs, err)
			wabaInboxes = map[string][]int{}
		}
		for _, ts := range templateUpdates {
			ids := wabaInboxes[ts.WABAID]
			if ts.WABAID == "" {
				ids = []int{inboxID}
			}
			for _, ibID := range ids {
				if err := app.whatsappTemplate.HandleStatusUpdate(ibID, ts.MetaTemplateID, ts.TemplateName, ts.Language, ts.Event, ts.Reason); err != nil {
					app.lo.Error("error applying template status update", "inbox_id", ibID, "name", ts.TemplateName, "event", ts.Event, "error", err)
					errs = append(errs, err)
					continue
				}
				// An edit skipped while the template was under review can now be applied.
				if ts.TemplateName == wtmodels.CSATTemplateName(ibID) {
					go ensureWhatsAppCSATTemplate(app, ibID)
				}
			}
		}
	}

	return errors.Join(errs...)
}

func ingestWhatsAppMessage(ctx context.Context, app *App, inboxID int, m whatsapp.ParsedMessage) error {
	// A redelivery carries the same payload, so retrying a malformed message can never succeed.
	if m.ID == "" {
		app.lo.Warn("dropping whatsapp message without an id", "inbox_id", inboxID, "type", m.Type)
		return nil
	}

	// Reactions and sync/welcome events would otherwise land as placeholder rows and reset the 24h window.
	switch m.Type {
	case "reaction", "ephemeral", "request_welcome":
		return nil
	case "system":
		return applyWhatsAppSystemEvent(app, m)
	}

	identities := whatsAppSenderIdentities(m)
	if len(identities) == 0 {
		app.lo.Warn("dropping whatsapp message without a sender", "inbox_id", inboxID, "wa_message_id", m.ID, "type", m.Type)
		return nil
	}

	if ing := app.ingester(); ing != nil {
		unlock := ing.lockSender(whatsAppSenderLockKey(m))
		defer unlock()
	}

	// Meta posts all events of an app to one callback URL, so the URL's inbox ID is not authoritative.
	inbRec, cfg, err := resolveWhatsAppInbox(app, inboxID, m.PhoneNumberID)
	if errors.Is(err, errNoEnabledWhatsAppInbox) {
		// Retrying cannot fix a disabled/unmatched inbox, so drop instead of poisoning the delivery.
		app.lo.Warn("dropping whatsapp message: no enabled inbox for event", "url_inbox_id", inboxID, "phone_number_id", m.PhoneNumberID, "wa_message_id", m.ID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("resolving inbox: %w", err)
	}
	inboxID = inbRec.ID

	app.lo.Debug("ingesting whatsapp message", "wa_message_id", m.ID, "type", m.Type, "media_id", m.MediaID, "mime", m.MediaMimeType, "context_id", m.ContextID)

	contactID, err := upsertWhatsAppContact(app, m, identities)
	if err != nil {
		return fmt.Errorf("resolving contact: %w", err)
	}
	contact, err := app.user.GetContactOrVisitor(contactID, "" /** email **/)
	if err != nil {
		return fmt.Errorf("checking contact: %w", err)
	}
	if !contact.Enabled {
		return nil
	}

	// Skip the media download up front when the message is already ingested (retries, Meta redeliveries).
	if exists, err := app.conversation.AdvanceWhatsAppWindowForMessage(m.ID, m.Timestamp); err != nil {
		return fmt.Errorf("repairing duplicate: %w", err)
	} else if exists {
		return nil
	}

	attachments, err := fetchWhatsAppAttachments(ctx, app, cfg, m)
	if err != nil {
		return fmt.Errorf("downloading whatsapp media: %w", err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	defer lockWhatsAppConversation(contactID, inboxID)()

	isNewConversation := false
	conversationID, conversationUUID, err := app.conversation.GetLatestOpenConversationForContact(contactID, inboxID)
	if errors.Is(err, sql.ErrNoRows) && inbRec.ReopenWindowHours > 0 {
		// Reuse a recently-resolved conversation. The message insert hook reopens it.
		conversationID, conversationUUID, err = app.conversation.GetReopenableConversationForContact(contactID, inboxID, inbRec.ReopenWindowHours)
	}
	if errors.Is(err, sql.ErrNoRows) {
		conversationID, conversationUUID, err = app.conversation.CreateConversation(
			contactID,
			inboxID,
			textPreview(m), /** last_message **/
			time.Now(),     /** last_message_at **/
			"",             /** subject **/
			false,          /** append_ref_num_to_subject **/
			nil,            /** meta **/
			nil,            /** custom_attributes **/
			0,              /** max_conversations **/
			0,              /** rate_limit_window **/
		)
		if err != nil {
			return fmt.Errorf("creating conversation: %w", err)
		}
		isNewConversation = true
	} else if err != nil {
		return fmt.Errorf("looking up conversation: %w", err)
	}

	content, contentType := textPreview(m), cmodels.ContentTypeText

	// The "[image]"-style placeholder only stays when the media download failed.
	if m.Text == "" && m.Caption == "" && len(attachments) > 0 {
		content = ""
	}

	msg := cmodels.Message{
		Channel:          whatsappChannel.ChannelWhatsApp,
		ConversationID:   conversationID,
		ConversationUUID: conversationUUID,
		SenderID:         contactID,
		SenderType:       cmodels.SenderTypeContact,
		Type:             cmodels.MessageIncoming,
		Status:           cmodels.MessageStatusReceived,
		InboxID:          inboxID,
		Content:          content,
		ContentType:      contentType,
		SourceID:         null.StringFrom(m.ID),
		Attachments:      attachments,
		Meta:             buildInboundMeta(app, m),
	}

	if _, err := app.conversation.ProcessIncomingWhatsAppMessage(msg, isNewConversation, m.Timestamp); err != nil {
		return fmt.Errorf("processing whatsapp message: %w", err)
	}
	return nil
}

// whatsAppIdentityChangeLock serializes identity-change events. Successive changes for one customer come from different sender identifiers, so the per-sender lock cannot order them.
const whatsAppIdentityChangeLock = "whatsapp:identity-change"

// applyWhatsAppSystemEvent repoints a contact's wa_id or BSUID when the customer moves to a new number or user ID, so their replies keep threading to the same contact.
// Meta regenerates the BSUID on a number change too, so user_changed_number can carry both changes. Each old identifier is renamed in place on whichever contact holds it. A new identifier whose old one is not stored (a contact known by only its phone number or only its BSUID) is linked to the contact the event resolves to. Every step is a no-op once done, so a redelivery finishes what is left.
func applyWhatsAppSystemEvent(app *App, m whatsapp.ParsedMessage) error {
	var changes [][2]string
	switch m.SystemType {
	case "user_changed_number":
		changes = [][2]string{{m.From, m.SystemNewWAID}, {m.SystemPreviousUserID, m.SystemNewUserID}}
	case "user_changed_user_id":
		changes = [][2]string{{m.SystemPreviousUserID, m.SystemNewUserID}}
	default:
		return nil
	}

	if ing := app.ingester(); ing != nil {
		unlock := ing.lockSender(whatsAppIdentityChangeLock)
		defer unlock()
	}

	// The contact is whoever holds an old identifier. Only when none is left (a redelivery) do the new ones decide: while an old one exists, a new one may belong to someone else.
	contactID, err := whatsAppContactByIdentities(app, changes, 0)
	if err != nil {
		return err
	}
	if contactID == 0 {
		if contactID, err = whatsAppContactByIdentities(app, changes, 1); err != nil {
			return err
		}
	}
	if contactID == 0 {
		app.lo.Warn("whatsapp identity change for an unknown contact", "type", m.SystemType)
		return nil
	}

	for _, c := range changes {
		oldID, newID := c[0], c[1]
		if newID == "" || oldID == newID {
			continue
		}
		oldOwner, err := whatsAppContactByIdentity(app, oldID)
		if err != nil {
			return err
		}
		if oldOwner == 0 {
			linkedID, err := app.user.LinkChannelIdentity(contactID, whatsappChannel.ChannelWhatsApp, newID)
			if err != nil {
				return err
			}
			if linkedID != contactID {
				app.lo.Warn("whatsapp identity change not applied, new identity already belongs to another contact", "user_id", contactID, "other_user_id", linkedID)
			}
			continue
		}
		renamedID, err := app.user.UpdateChannelIdentity(whatsappChannel.ChannelWhatsApp, oldID, newID)
		if err != nil {
			return fmt.Errorf("repointing whatsapp identity: %w", err)
		}
		if renamedID != 0 {
			app.lo.Info("whatsapp contact identity changed", "contact_id", renamedID, "old", oldID, "new", newID)
			continue
		}
		newOwner, err := whatsAppContactByIdentity(app, newID)
		if err != nil {
			return err
		}
		if newOwner != oldOwner {
			app.lo.Warn("whatsapp identity change not applied, new identity already belongs to another contact", "user_id", oldOwner, "other_user_id", newOwner)
			continue
		}
		// A message from the new identifier arrived before this event and linked it already. Drop the retired one so replies stop going to it.
		if err := app.user.DeleteChannelIdentity(oldOwner, whatsappChannel.ChannelWhatsApp, oldID); err != nil {
			return err
		}
		app.lo.Info("whatsapp contact identity changed", "contact_id", oldOwner, "old", oldID, "new", newID)
	}
	return nil
}

// whatsAppContactByIdentities returns the contact of the first identifier at index i of the changes that resolves, phone number first, or 0.
func whatsAppContactByIdentities(app *App, changes [][2]string, i int) (int, error) {
	for _, c := range changes {
		id, err := whatsAppContactByIdentity(app, c[i])
		if err != nil || id != 0 {
			return id, err
		}
	}
	return 0, nil
}

// whatsAppContactByIdentity returns 0 when no contact has the identifier.
func whatsAppContactByIdentity(app *App, identifier string) (int, error) {
	if identifier == "" {
		return 0, nil
	}
	id, err := app.user.GetContactIDByChannelIdentity(whatsappChannel.ChannelWhatsApp, identifier)
	if err != nil {
		if envErr, ok := err.(envelope.Error); ok && envErr.ErrorType == envelope.NotFoundError {
			return 0, nil
		}
		return 0, err
	}
	return id, nil
}

// buildInboundMeta returns nil when there's nothing to record.
func buildInboundMeta(app *App, m whatsapp.ParsedMessage) json.RawMessage {
	patch := map[string]any{}

	if m.Type == "unsupported" {
		patch["wa_unsupported"] = true
	}

	if len(patch) == 0 {
		return nil
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		app.lo.Error("error marshalling whatsapp inbound meta", "wa_message_id", m.ID, "error", err)
		return nil
	}
	return raw
}

// fetchWhatsAppAttachments returns (nil, nil) on a permanent (4xx) failure so a placeholder is stored. Any other error propagates for a queue retry.
func fetchWhatsAppAttachments(ctx context.Context, app *App, cfg whatsappChannel.Config, m whatsapp.ParsedMessage) (attachment.Attachments, error) {
	if m.MediaID == "" || app.whatsappClient == nil {
		return nil, nil
	}
	acc := cfg.Account()

	var (
		info whatsapp.MediaInfo
		body []byte
		err  error
	)
	maxBytes := int64(app.consts.Load().(*constants).MaxFileUploadSizeMB) * 1024 * 1024
	for attempt := 1; ; attempt++ {
		dlCtx, cancel := context.WithTimeout(ctx, whatsAppMediaAttemptTimeout)
		info, err = app.whatsappClient.GetMediaURL(dlCtx, acc, m.MediaID)
		if err == nil {
			// Meta will not send a smaller file on a retry, so store a placeholder rather than retrying.
			if whatsapp.MediaExceedsCap(info, maxBytes) {
				cancel()
				app.lo.Warn("whatsapp media exceeds the configured upload limit, inserting placeholder",
					"media_id", m.MediaID, "file_size", info.FileSize, "max_bytes", maxBytes)
				return nil, nil
			}
			body, err = app.whatsappClient.DownloadMedia(dlCtx, acc, info.URL, maxBytes)
		}
		cancel()
		if err == nil {
			break
		}
		if errors.Is(err, whatsapp.ErrMediaTooLarge) {
			app.lo.Warn("whatsapp media exceeds the configured upload limit, inserting placeholder", "media_id", m.MediaID, "max_bytes", maxBytes)
			return nil, nil
		}
		if ctx.Err() != nil {
			return nil, nil
		}
		if attempt >= whatsAppMediaMaxAttempts {
			if isPermanentMediaError(err) {
				app.lo.Warn("whatsapp media permanently unavailable, inserting placeholder", "media_id", m.MediaID, "attempts", attempt, "error", err)
				return nil, nil
			}
			app.lo.Warn("error downloading whatsapp media, will retry job", "media_id", m.MediaID, "attempts", attempt, "error", err)
			return nil, err
		}
		app.lo.Warn("error downloading whatsapp media, retrying", "media_id", m.MediaID, "attempt", attempt, "error", err)
		select {
		case <-ctx.Done():
			return nil, nil
		case <-time.After(whatsAppMediaRetryDelay):
		}
	}

	if len(body) == 0 {
		app.lo.Warn("whatsapp media downloaded empty, inserting placeholder", "media_id", m.MediaID, "type", m.Type)
		return nil, nil
	}

	contentType := info.MimeType
	if contentType == "" {
		contentType = m.MediaMimeType
	}
	filename := m.Filename
	if filename == "" {
		filename = defaultMediaFilename(m.Type, contentType)
	}

	return attachment.Attachments{
		attachment.Attachment{
			Name:        filename,
			ContentType: contentType,
			Content:     body,
			Size:        len(body),
			Disposition: attachment.DispositionAttachment,
		},
	}, nil
}

func isPermanentMediaError(err error) bool {
	var me *whatsapp.MetaAPIError
	if errors.As(err, &me) {
		// 408 and 429 are 4xx but retryable. 401/403 recover once the operator replaces the token. 5xx are transient.
		if me.StatusCode == http.StatusRequestTimeout || me.StatusCode == http.StatusTooManyRequests ||
			me.StatusCode == http.StatusUnauthorized || me.StatusCode == http.StatusForbidden {
			return false
		}
		return me.StatusCode >= 400 && me.StatusCode < 500
	}
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) {
		return false
	}
	return true
}

func defaultMediaFilename(messageType, mime string) string {
	if i := strings.Index(mime, ";"); i >= 0 {
		mime = strings.TrimSpace(mime[:i])
	}
	ext := "bin"
	if i := strings.LastIndex(mime, "/"); i >= 0 && i+1 < len(mime) {
		ext = mime[i+1:]
	}
	switch messageType {
	case "image":
		return "image." + ext
	case "video":
		return "video." + ext
	case "audio", "voice":
		return "audio." + ext
	case "document":
		return "document." + ext
	case "sticker":
		return "sticker." + ext
	}
	return "attachment." + ext
}

// whatsAppSenderIdentities returns the sender's channel identifiers, phone number (wa_id) first, then the business-scoped user ID.
func whatsAppSenderIdentities(m whatsapp.ParsedMessage) []string {
	var out []string
	if m.From != "" {
		out = append(out, m.From)
	}
	if m.FromUserID != "" && m.FromUserID != m.From {
		out = append(out, m.FromUserID)
	}
	return out
}

// whatsAppSenderLockKey prefers the BSUID, which Meta sends on every message, so a sender's messages with and without a phone number share one lock.
func whatsAppSenderLockKey(m whatsapp.ParsedMessage) string {
	if m.FromUserID != "" {
		return m.FromUserID
	}
	return m.From
}

// upsertWhatsAppContact resolves the contact by any of its identities and links the ones it lacks, so a phone number that arrives after a BSUID-only message (or the reverse) lands on the same contact.
func upsertWhatsAppContact(app *App, m whatsapp.ParsedMessage, identities []string) (int, error) {
	first, last := splitName(m.ContactName)
	contact := umodels.User{
		Type:      umodels.UserTypeContact,
		FirstName: first,
		LastName:  last,
	}

	var (
		id      int
		missing []string
	)
	for _, identifier := range identities {
		contactID, err := app.user.GetContactIDByChannelIdentity(whatsappChannel.ChannelWhatsApp, identifier)
		if err != nil {
			if envErr, ok := err.(envelope.Error); !ok || envErr.ErrorType != envelope.NotFoundError {
				return 0, err
			}
			missing = append(missing, identifier)
			continue
		}
		if id == 0 {
			id = contactID
		} else if contactID != id {
			// The phone and the BSUID already belong to different contacts. Merging contacts is left to an agent; the message goes to the phone's contact.
			app.lo.Warn("whatsapp identities belong to different contacts", "user_id", id, "other_user_id", contactID)
		}
	}
	if id == 0 {
		var err error
		id, err = app.user.UpsertContactByChannelIdentity(whatsappChannel.ChannelWhatsApp, missing[0], &contact)
		if err != nil {
			return 0, err
		}
		missing = missing[1:]
	}
	for _, identifier := range missing {
		linkedID, err := app.user.LinkChannelIdentity(id, whatsappChannel.ChannelWhatsApp, identifier)
		if err != nil {
			return 0, err
		}
		if linkedID != id {
			app.lo.Warn("whatsapp identity already belongs to another contact", "user_id", id, "other_user_id", linkedID)
		}
	}

	// m.From is empty when Meta does not share the phone number. A BSUID is never stored as a phone.
	if err := app.user.SetContactPhoneIfMissing(id, m.From, ""); err != nil {
		app.lo.Error("error setting whatsapp contact phone", "user_id", id, "error", err)
	}
	// A contact created from a message without a profile name picks the real name up later.
	if m.ContactName != "" {
		if err := app.user.UpdateContactNameIfDefault(id, first, last, whatsAppDefaultContactName); err != nil {
			app.lo.Error("error updating whatsapp contact name", "user_id", id, "error", err)
		}
	}
	return id, nil
}

func splitName(name string) (string, string) {
	if name == "" {
		return whatsAppDefaultContactName, ""
	}
	first, last, _ := strings.Cut(name, " ")
	return first, last
}

func textPreview(m whatsapp.ParsedMessage) string {
	if m.Text != "" {
		return m.Text
	}
	if m.Caption != "" {
		return m.Caption
	}
	switch m.Type {
	case "image":
		return "[image]"
	case "video":
		return "[video]"
	case "audio", "voice":
		return "[audio]"
	case "document":
		return "[document]"
	case "sticker":
		return "[sticker]"
	case "unsupported":
		// Meta refuses to deliver some message types (e.g. animated stickers) to the Cloud API.
		return "[unsupported message: not delivered by WhatsApp]"
	}
	return "[whatsapp message]"
}

func inboxIDFromPath(r *fastglue.Request) (int, error) {
	raw, ok := r.RequestCtx.UserValue("inbox_id").(string)
	if !ok || raw == "" {
		return 0, fmt.Errorf("missing inbox_id")
	}
	return strconv.Atoi(raw)
}

// whatsAppInboxIDsByWABA maps each non-empty WABA id to its enabled WhatsApp inbox IDs.
func whatsAppInboxIDsByWABA(app *App) (map[string][]int, error) {
	out := map[string][]int{}
	if err := forEachEnabledWhatsAppInbox(app, func(rec imodels.Inbox, cfg whatsappChannel.Config) bool {
		if cfg.WABAID != "" {
			out[cfg.WABAID] = append(out[cfg.WABAID], rec.ID)
		}
		return true
	}); err != nil {
		return nil, err
	}
	return out, nil
}

func resolveWhatsAppInbox(app *App, urlInboxID int, phoneNumberID string) (imodels.Inbox, whatsappChannel.Config, error) {
	rec, urlErr := app.inbox.GetDBRecord(urlInboxID)
	var cfg whatsappChannel.Config
	if urlErr == nil {
		cfg, urlErr = whatsAppConfigFromRecord(rec)
	}
	if urlErr == nil && rec.Enabled && (phoneNumberID == "" || cfg.PhoneNumberID == phoneNumberID) {
		return rec, cfg, nil
	}

	// A bad URL inbox must not block routing by the payload's phone_number_id.
	if phoneNumberID != "" {
		var (
			found    bool
			foundRec imodels.Inbox
			foundCfg whatsappChannel.Config
		)
		if err := forEachEnabledWhatsAppInbox(app, func(r imodels.Inbox, c whatsappChannel.Config) bool {
			if c.PhoneNumberID != phoneNumberID {
				return true
			}
			foundRec, foundCfg, found = r, c, true
			return false
		}); err != nil {
			return imodels.Inbox{}, whatsappChannel.Config{}, err
		}
		if found {
			if foundRec.ID != urlInboxID {
				app.lo.Info("routing whatsapp message by phone_number_id", "url_inbox_id", urlInboxID, "resolved_inbox_id", foundRec.ID)
			}
			return foundRec, foundCfg, nil
		}
	}

	if urlErr != nil {
		return imodels.Inbox{}, whatsappChannel.Config{}, urlErr
	}
	return imodels.Inbox{}, whatsappChannel.Config{}, errNoEnabledWhatsAppInbox
}

// forEachEnabledWhatsAppInbox invokes fn with each enabled WhatsApp inbox's record and decoded config. Returning false stops iteration.
func forEachEnabledWhatsAppInbox(app *App, fn func(rec imodels.Inbox, cfg whatsappChannel.Config) bool) error {
	inboxes, err := app.inbox.GetAll()
	if err != nil {
		// GetAll fails wholesale when any single row cannot be decoded, so an empty result here is not "no inboxes".
		return fmt.Errorf("listing inboxes: %w", err)
	}
	for _, rec := range inboxes {
		if rec.Channel != whatsappChannel.ChannelWhatsApp || !rec.Enabled {
			continue
		}
		var cfg whatsappChannel.Config
		if err := json.Unmarshal(rec.Config, &cfg); err != nil {
			app.lo.Warn("skipping whatsapp inbox with unparseable config", "inbox_id", rec.ID, "error", err)
			continue
		}
		if !fn(rec, cfg) {
			return nil
		}
	}
	return nil
}

// whatsAppConfigForInbox prefers the running inbox's in-memory config. The DB fallback covers disabled or unregistered inboxes.
func whatsAppConfigForInbox(app *App, inboxID int) (whatsappChannel.Config, error) {
	if inb, err := app.inbox.Get(inboxID); err == nil {
		if wa, ok := inb.(interface{ Config() whatsappChannel.Config }); ok {
			return wa.Config(), nil
		}
	}
	rec, err := app.inbox.GetDBRecord(inboxID)
	if err != nil {
		return whatsappChannel.Config{}, err
	}
	return whatsAppConfigFromRecord(rec)
}

func whatsAppConfigFromRecord(rec imodels.Inbox) (whatsappChannel.Config, error) {
	if rec.Channel != whatsappChannel.ChannelWhatsApp {
		return whatsappChannel.Config{}, fmt.Errorf("inbox %d is not a whatsapp inbox", rec.ID)
	}
	var cfg whatsappChannel.Config
	if err := json.Unmarshal(rec.Config, &cfg); err != nil {
		return whatsappChannel.Config{}, fmt.Errorf("decoding whatsapp inbox config: %w", err)
	}
	return cfg, nil
}

// markWhatsAppMessageRead sends a read receipt to Meta for an inbound message. Best-effort, logs and swallows failures.
func markWhatsAppMessageRead(app *App, inboxID int, sourceID string) {
	if app.whatsappClient == nil || sourceID == "" {
		return
	}
	cfg, err := whatsAppConfigForInbox(app, inboxID)
	if err != nil {
		app.lo.Error("error fetching inbox config for whatsapp read receipt", "inbox_id", inboxID, "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), whatsappChannel.MetaCallTimeout)
	defer cancel()
	if err := app.whatsappClient.MarkRead(ctx, cfg.Account(), sourceID); err != nil {
		app.lo.Warn("error marking whatsapp message read", "inbox_id", inboxID, "source_id", sourceID, "error", err)
	}
}
