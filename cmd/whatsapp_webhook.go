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
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/abhinavxd/libredesk/internal/attachment"
	"github.com/abhinavxd/libredesk/internal/conversation"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	whatsappChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/whatsapp"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/user"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/abhinavxd/libredesk/internal/whatsapp"
	wtmodels "github.com/abhinavxd/libredesk/internal/whatsapp/template/models"
	"github.com/valyala/fasthttp"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/fastglue"
)

const (
	whatsAppDefaultContactName  = "Contact"
	whatsAppMaxIdentifierLength = 1000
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

	// Apply receipts before identity changes that share their timestamp.
	messages := payload.ExtractMessages()
	statuses := payload.ExtractStatuses()
	slices.SortStableFunc(messages, func(a, b whatsapp.ParsedMessage) int {
		return a.Timestamp.Compare(b.Timestamp)
	})
	slices.SortStableFunc(statuses, func(a, b whatsapp.ParsedStatus) int {
		return a.Timestamp.Compare(b.Timestamp)
	})

	// Defer events linked to a failed change or receipt until the next delivery.
	deferred := make(map[string]bool)
	deferIDs := func(ids ...string) {
		for _, id := range ids {
			if id != "" {
				deferred[id] = true
			}
		}
	}
	// A skipped event can introduce another address for the same sender.
	deferIfRelated := func(ids ...string) bool {
		for _, id := range ids {
			if deferred[id] {
				deferIDs(ids...)
				return true
			}
		}
		return false
	}
	applyReceipt := func(st whatsapp.ParsedStatus) {
		if deferIfRelated(st.RecipientUserID, st.RecipientParentUserID) {
			return
		}
		if err := applyWhatsAppReceipt(app, st); err != nil {
			if errors.Is(err, conversation.ErrMessageNotFound) && time.Since(st.Timestamp) > whatsAppStatusNotFoundGrace {
				app.lo.Warn("dropping whatsapp status for unknown message", "wa_message_id", st.MessageID, "status", st.Status, "event_at", st.Timestamp)
			} else {
				app.lo.Error("error applying whatsapp status update", "wa_message_id", st.MessageID, "status", st.Status, "error", err)
				errs = append(errs, err)
				deferIDs(st.RecipientUserID, st.RecipientParentUserID)
			}
		}
	}

	ingestMessages := func(messages []whatsapp.ParsedMessage) {
		for _, msg := range messages {
			if deferIfRelated(msg.From, msg.FromUserID, msg.FromParentUserID) {
				continue
			}
			if err := ingestWhatsAppMessage(ctx, app, inboxID, msg); err != nil {
				app.lo.Error("error ingesting whatsapp message", "inbox_id", inboxID, "wa_message_id", msg.ID, "error", err)
				errs = append(errs, err)
			}
		}
	}

	// Only a change with no known owner needs another lookup after earlier messages establish the sender.
	applyChange := func(msg whatsapp.ParsedMessage) (unknownOwner bool) {
		ids := []string{msg.From, msg.SystemNewWAID, msg.SystemPreviousUserID, msg.SystemNewUserID,
			msg.SystemPreviousParentUserID, msg.SystemNewParentUserID}
		if deferIfRelated(ids...) {
			return false
		}
		if err := ingestWhatsAppMessage(ctx, app, inboxID, msg); err != nil {
			if errors.Is(err, user.ErrUnknownChannelIdentity) {
				return true
			}
			errs = append(errs, fmt.Errorf("applying whatsapp identity change: %w", err))
			deferIDs(ids...)
		}
		return false
	}

	start := 0
	for i, msg := range messages {
		if msg.Type != "system" {
			continue
		}
		for len(statuses) > 0 && !statuses[0].Timestamp.After(msg.Timestamp) {
			applyReceipt(statuses[0])
			statuses = statuses[1:]
		}
		// A known replacement can identify the old sender before a delayed text creates a duplicate.
		unknownOwner := applyChange(msg)
		ingestMessages(messages[start:i])
		if unknownOwner && i > start {
			applyChange(msg)
		}
		start = i + 1
	}
	for _, st := range statuses {
		applyReceipt(st)
	}
	ingestMessages(messages[start:])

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

// applyWhatsAppReceipt links BSUIDs only when the receipt matches the sending account and message.
func applyWhatsAppReceipt(app *App, st whatsapp.ParsedStatus) error {
	id, err := app.conversation.ApplyWhatsAppMessageStatus(st)
	if err != nil || id == 0 || st.WABAID == "" || (st.RecipientUserID == "" && st.RecipientParentUserID == "") {
		return err
	}
	if ing := app.ingester(); ing != nil {
		ing.identityMu.Lock()
		defer ing.identityMu.Unlock()
	}
	for _, identifier := range []string{st.RecipientUserID, st.RecipientParentUserID} {
		if whatsapp.IsBSUID(identifier) {
			if err := app.user.LinkChannelReceipt(id, whatsappChannel.ChannelWhatsApp, identifier, st.WABAID, st.Timestamp); err != nil {
				return err
			}
		}
	}
	return nil
}

func ingestWhatsAppMessage(ctx context.Context, app *App, inboxID int, m whatsapp.ParsedMessage) error {
	// Retries cannot recover a missing message ID or sender.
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
		// Lock sender IDs in the same order across deliveries to avoid deadlocks.
		keys := slices.Clone(identities)
		slices.Sort(keys)
		for _, identifier := range keys {
			defer ing.lockSender(identifier)()
		}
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

	// A duplicate may carry retired IDs, so repair the original reply window before matching the sender.
	if exists, err := app.conversation.AdvanceWhatsAppWindowForMessage(m.ID, m.Timestamp); err != nil {
		return fmt.Errorf("repairing duplicate: %w", err)
	} else if exists {
		return nil
	}

	contactID, err := upsertWhatsAppContact(app, inboxID, m, identities, cfg.WABAID)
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

// A number change may disclose only the new BSUID, leaving the old phone unsafe for replies.
func applyWhatsAppSystemEvent(app *App, m whatsapp.ParsedMessage) error {
	var oldPhone, newPhone string
	switch m.SystemType {
	case "user_changed_number":
		oldPhone, newPhone = m.From, m.SystemNewWAID
	case "user_changed_user_id":
		userChanged := m.SystemPreviousUserID != "" && m.SystemNewUserID != "" && m.SystemPreviousUserID != m.SystemNewUserID
		parentChanged := m.SystemPreviousParentUserID != "" && m.SystemNewParentUserID != "" && m.SystemPreviousParentUserID != m.SystemNewParentUserID
		if !userChanged && !parentChanged {
			return nil
		}
	default:
		return nil
	}

	// Oversized identifiers would trigger a database error on every retry.
	if len(oldPhone) > maxPhoneNumberLength || len(newPhone) > maxPhoneNumberLength {
		app.lo.Warn("dropping whatsapp change with an oversized phone number", "wa_message_id", m.ID)
		return nil
	}
	for _, id := range []string{m.SystemPreviousUserID, m.SystemNewUserID, m.SystemPreviousParentUserID, m.SystemNewParentUserID} {
		if utf8.RuneCountInString(id) > whatsAppMaxIdentifierLength {
			app.lo.Warn("dropping whatsapp change with an oversized identifier", "wa_message_id", m.ID)
			return nil
		}
	}

	// A hidden number has no lock key, so pause contact matching during the change.
	if ing := app.ingester(); ing != nil {
		ing.identityMu.Lock()
		defer ing.identityMu.Unlock()
	}
	return app.user.UpdateChannelIdentities(whatsappChannel.ChannelWhatsApp, user.ChannelIdentityChange{
		OldPhone: oldPhone, NewPhone: newPhone,
		OldUserID: m.SystemPreviousUserID, NewUserID: m.SystemNewUserID,
		OldParentUserID: m.SystemPreviousParentUserID, NewParentUserID: m.SystemNewParentUserID,
		AccountID: m.WABAID, ChangedAt: m.Timestamp,
	})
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

// whatsAppSenderIdentities lists each address once, in phone, BSUID and parent BSUID order.
func whatsAppSenderIdentities(m whatsapp.ParsedMessage) []string {
	var out []string
	for _, id := range []string{m.From, m.FromUserID, m.FromParentUserID} {
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// upsertWhatsAppContact matches the sender by phone or BSUID and links any missing identifiers.
func upsertWhatsAppContact(app *App, inboxID int, m whatsapp.ParsedMessage, identities []string, wabaID string) (int, error) {
	if ing := app.ingester(); ing != nil {
		ing.identityMu.Lock()
		defer ing.identityMu.Unlock()
	}

	// Route delayed messages to the previous owner without restoring retired IDs.
	if id, err := app.user.ResolveDelayedChannelSender(whatsappChannel.ChannelWhatsApp, identities, m.Timestamp, m.From); err != nil {
		return 0, err
	} else if id != 0 {
		return id, registerWhatsAppAccount(app, id, identities, wabaID)
	}
	first, last := splitName(m.ContactName)
	contact := umodels.User{
		Type:      umodels.UserTypeContact,
		FirstName: first,
		LastName:  last,
	}

	owners, err := app.user.GetChannelIdentityOwners(whatsappChannel.ChannelWhatsApp, identities, inboxID)
	if err != nil {
		return 0, err
	}
	var id int
	known := make(map[string]bool, len(identities))
	if len(owners) == 0 {
		id, err = app.user.UpsertContactByChannelIdentity(whatsappChannel.ChannelWhatsApp, identities[0], &contact, m.Timestamp)
		if err != nil {
			return 0, err
		}
		known[identities[0]] = true
	} else {
		id = owners[0].ContactID
		for _, owner := range owners {
			if owner.ContactID != id {
				// Conflicting identifiers must stay on their original contacts.
				app.lo.Warn("whatsapp identities belong to different contacts", "user_id", id, "other_user_id", owner.ContactID)
				return id, nil
			}
			// An earlier message can establish ownership before a delayed number change.
			known[owner.Identifier] = m.Timestamp.IsZero() || !owner.ValidFrom.Time.After(m.Timestamp)
		}
	}
	for _, identifier := range identities {
		if known[identifier] {
			continue
		}
		linkedID, err := app.user.ActivateChannelIdentity(id, whatsappChannel.ChannelWhatsApp, identifier, m.Timestamp)
		if err != nil {
			return 0, err
		}
		if linkedID != id {
			app.lo.Warn("whatsapp identity already belongs to another contact", "user_id", id, "other_user_id", linkedID)
		}
	}

	if err := registerWhatsAppAccount(app, id, identities, wabaID); err != nil {
		return 0, err
	}

	if m.ContactUsername != "" {
		if err := app.user.UpdateChannelUsername(id, whatsappChannel.ChannelWhatsApp, m.ContactUsername, m.Timestamp); err != nil {
			return 0, err
		}
	}
	if err := app.user.SetContactPhoneIfMissing(id, m.From, "" /** countryCode **/); err != nil {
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

// Only identifiers still active on this contact can accept replies through the receiving account.
func registerWhatsAppAccount(app *App, id int, identities []string, wabaID string) error {
	for _, identifier := range identities {
		if !whatsapp.IsBSUID(identifier) {
			continue
		}
		if err := app.user.RegisterChannelAccount(id, whatsappChannel.ChannelWhatsApp, identifier, wabaID); err != nil {
			return err
		}
	}
	return nil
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
