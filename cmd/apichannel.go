package main

import (
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/abhinavxd/libredesk/internal/attachment"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/apichannel"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/valyala/fasthttp"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/fastglue"
)

const (
	apiDefaultContactName  = "Contact"
	maxAPIMessageLength    = 20000
	maxAPIIdentifierLength = 500
	maxAPIAttachments      = 10
)

var apiInboxLocks = &keyedLock{entries: make(map[string]*keyedLockEntry)}

type apiInboundContact struct {
	Identifier  string `json:"identifier"`
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	Email       string `json:"email"`
	PhoneNumber string `json:"phone_number"`
}

type apiInboundAttachment struct {
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Data        string `json:"data"`
}

type apiInboundMessage struct {
	Contact apiInboundContact `json:"contact"`
	// MessageID is the message's id in the external system. A message posted twice with the
	// same id is stored once.
	MessageID   string                 `json:"message_id"`
	Content     string                 `json:"content"`
	Attachments []apiInboundAttachment `json:"attachments"`
}

// initAPIInbox builds an API inbox.
func initAPIInbox(inboxRecord imodels.Inbox) (inbox.Inbox, error) {
	var cfg apichannel.Config
	if err := json.Unmarshal(inboxRecord.Config, &cfg); err != nil {
		return nil, fmt.Errorf("unmarshalling api config for inbox %q: %w", inboxRecord.Name, err)
	}
	lo := initLogger("api_inbox")
	inb := apichannel.New(apichannel.Opts{
		ID:          inboxRecord.ID,
		Name:        inboxRecord.Name,
		Config:      cfg,
		Lo:          lo,
		DialControl: initSSRFControl(),
	})
	lo.Info("inbox initialized", "inbox_id", inboxRecord.ID, "channel", inboxRecord.Channel)
	return inb, nil
}

func apiInboundURLFromRoot(root, inboxUUID string) string {
	if root == "" {
		return ""
	}
	return strings.TrimRight(root, "/") + "/api/v1/channels/api/" + inboxUUID + "/messages"
}

// prepareAPIInbox checks an API inbox's webhook URL and creates its token and secret the
// first time.
func prepareAPIInbox(app *App, inb *imodels.Inbox) error {
	var cfg apichannel.Config
	if len(inb.Config) > 0 {
		if err := json.Unmarshal(inb.Config, &cfg); err != nil {
			return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidValue"), nil)
		}
	}
	cfg.WebhookURL = strings.TrimSpace(cfg.WebhookURL)
	if !apichannel.ValidateWebhookURL(cfg.WebhookURL) {
		return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidUrl"), nil)
	}
	if cfg.InboundToken == "" || strings.Contains(cfg.InboundToken, stringutil.PasswordDummy) {
		cfg.InboundToken = apichannel.NewSecret("ldapi_")
	}
	if cfg.WebhookSecret == "" || strings.Contains(cfg.WebhookSecret, stringutil.PasswordDummy) {
		cfg.WebhookSecret = apichannel.NewSecret("whsec_")
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	inb.Config = b
	return nil
}

// apiInboxConfig returns an API inbox's config with its secrets in clear.
func apiInboxConfig(app *App, identifier any) (imodels.Inbox, apichannel.Config, error) {
	var cfg apichannel.Config
	rec, err := app.inbox.GetDBRecord(identifier)
	if err != nil || rec.Channel != apichannel.ChannelAPI {
		return rec, cfg, envelope.NewError(envelope.NotFoundError, app.i18n.T("validation.notFoundInbox"), nil)
	}
	if err := json.Unmarshal(rec.Config, &cfg); err != nil {
		app.lo.Error("error decoding api inbox config", "inbox_id", rec.ID, "error", err)
		return rec, cfg, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return rec, cfg, nil
}

// handleGetAPIInboxCredentials returns what an external system needs to use an API inbox.
func handleGetAPIInboxCredentials(r *fastglue.Request) error {
	app := r.Context.(*App)
	rec, cfg, err := apiInboxConfig(app, r.RequestCtx.UserValue("id"))
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	root, _ := app.setting.GetAppRootURL()
	return r.SendEnvelope(map[string]string{
		"inbound_url":    apiInboundURLFromRoot(root, rec.UUID),
		"inbound_token":  cfg.InboundToken,
		"webhook_secret": cfg.WebhookSecret,
	})
}

// handleAPIInboundMessage stores a customer's message an external system posts to an API
// inbox, creating the contact and conversation as needed.
func handleAPIInboundMessage(r *fastglue.Request) error {
	app := r.Context.(*App)
	rec, cfg, err := apiInboxConfig(app, r.RequestCtx.UserValue("uuid"))
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, app.i18n.T("validation.notFoundInbox"), nil, envelope.NotFoundError)
	}
	token, _ := strings.CutPrefix(string(r.RequestCtx.Request.Header.Peek("Authorization")), "Bearer ")
	if cfg.InboundToken == "" || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), []byte(cfg.InboundToken)) != 1 {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, app.i18n.T("globals.terms.unAuthorized"), nil, envelope.UnauthorizedError)
	}
	if !rec.Enabled {
		return r.SendErrorEnvelope(fasthttp.StatusConflict, app.i18n.T("admin.inbox.api.disabled"), nil, envelope.ConflictError)
	}

	var req apiInboundMessage
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}
	req.Contact.Identifier = strings.TrimSpace(req.Contact.Identifier)
	req.Content = strings.TrimSpace(req.Content)
	req.MessageID = strings.TrimSpace(req.MessageID)
	if req.Contact.Identifier == "" || utf8.RuneCountInString(req.Contact.Identifier) > maxAPIIdentifierLength {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("globals.messages.required", "name", "`contact.identifier`"), nil, envelope.InputError)
	}
	if req.Content == "" && len(req.Attachments) == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("globals.messages.required", "name", "`content`"), nil, envelope.InputError)
	}
	if utf8.RuneCountInString(req.Content) > maxAPIMessageLength || len(req.MessageID) > 255 || len(req.Attachments) > maxAPIAttachments {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("validation.invalidValue"), nil, envelope.InputError)
	}
	attachments, err := decodeAPIAttachments(app, req.Attachments)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	convUUID, msgUUID, err := processAPIInboundMessage(app, rec, req, attachments)
	if err != nil {
		var envErr envelope.Error
		if errors.As(err, &envErr) {
			return sendErrorEnvelope(r, err)
		}
		app.lo.Error("error processing api inbox message", "inbox_id", rec.ID, "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
	}
	return r.SendEnvelope(map[string]string{"conversation_uuid": convUUID, "message_uuid": msgUUID})
}

func decodeAPIAttachments(app *App, in []apiInboundAttachment) (attachment.Attachments, error) {
	maxBytes := int64(app.consts.Load().(*constants).MaxFileUploadSizeMB) * 1024 * 1024
	var out attachment.Attachments
	for _, a := range in {
		data, err := base64.StdEncoding.DecodeString(a.Data)
		if err != nil || len(data) == 0 {
			return nil, envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidValue"), nil)
		}
		if maxBytes > 0 && int64(len(data)) > maxBytes {
			return nil, envelope.NewError(envelope.InputError, app.i18n.Ts("media.fileSizeTooLarge", "size", fmt.Sprintf("%dMB", maxBytes/1024/1024)), nil)
		}
		name := stringutil.SanitizeFilename(strings.TrimSpace(a.Name))
		if name == "" {
			name = "file"
		}
		contentType := strings.TrimSpace(a.ContentType)
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		out = append(out, attachment.Attachment{
			Name:        name,
			ContentType: contentType,
			Content:     data,
			Size:        len(data),
			Disposition: attachment.DispositionAttachment,
		})
	}
	return out, nil
}

// processAPIInboundMessage stores one message and returns its conversation and message uuids.
// Posting the same message id again returns the stored message.
func processAPIInboundMessage(app *App, rec imodels.Inbox, req apiInboundMessage, attachments attachment.Attachments) (string, string, error) {
	identifier := apichannel.IdentityPrefix(rec.ID) + req.Contact.Identifier
	defer apiInboxLocks.lock(identifier)()

	var sourceID string
	if req.MessageID != "" {
		sourceID = "api:" + apichannel.IdentityPrefix(rec.ID) + req.MessageID
		if existing, err := app.conversation.GetMessageRefBySourceID(sourceID); err == nil {
			return existing.ConversationUUID, existing.UUID, nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return "", "", fmt.Errorf("checking duplicate: %w", err)
		}
	}

	first := strings.TrimSpace(req.Contact.FirstName)
	if first == "" {
		first = apiDefaultContactName
	}
	contact := umodels.User{
		Type:        umodels.UserTypeContact,
		FirstName:   first,
		LastName:    strings.TrimSpace(req.Contact.LastName),
		Email:       null.NewString(strings.ToLower(strings.TrimSpace(req.Contact.Email)), req.Contact.Email != ""),
		PhoneNumber: null.NewString(strings.TrimSpace(req.Contact.PhoneNumber), req.Contact.PhoneNumber != ""),
	}
	contactID, err := app.user.UpsertContactByChannelIdentity(apichannel.ChannelAPI, identifier, &contact)
	if err != nil {
		return "", "", err
	}
	if first != apiDefaultContactName {
		if err := app.user.UpdateContactNameIfDefault(contactID, first, contact.LastName, apiDefaultContactName); err != nil {
			app.lo.Error("error updating api contact name", "user_id", contactID, "error", err)
		}
	}
	stored, err := app.user.GetContactOrVisitor(contactID, "")
	if err != nil {
		return "", "", err
	}
	if !stored.Enabled {
		return "", "", envelope.NewError(envelope.PermissionError, app.i18n.T("admin.inbox.api.contactBlocked"), nil)
	}

	preview := req.Content
	if preview == "" && len(attachments) > 0 {
		preview = attachments[0].Name
	}
	convID, convUUID, isNew, err := contactConversation(app, rec, contactID, preview)
	if err != nil {
		return "", "", err
	}

	msg := cmodels.Message{
		Channel:          apichannel.ChannelAPI,
		ConversationID:   convID,
		ConversationUUID: convUUID,
		SenderID:         contactID,
		SenderType:       cmodels.SenderTypeContact,
		Type:             cmodels.MessageIncoming,
		Status:           cmodels.MessageStatusReceived,
		InboxID:          rec.ID,
		Content:          req.Content,
		ContentType:      cmodels.ContentTypeText,
		SourceID:         null.NewString(sourceID, sourceID != ""),
		Attachments:      attachments,
	}
	saved, err := app.conversation.ProcessIncomingChannelMessage(msg, isNew)
	if err != nil {
		return "", "", err
	}
	return convUUID, saved.UUID, nil
}

// contactConversation returns the contact's open conversation in the inbox, or the one it may
// reopen within the inbox's reopen window, or a new one.
func contactConversation(app *App, rec imodels.Inbox, contactID int, preview string) (int, string, bool, error) {
	convID, convUUID, err := app.conversation.GetLatestOpenConversationForContact(contactID, rec.ID)
	if errors.Is(err, sql.ErrNoRows) && rec.ReopenWindowHours > 0 {
		convID, convUUID, err = app.conversation.GetReopenableConversationForContact(contactID, rec.ID, rec.ReopenWindowHours)
	}
	if errors.Is(err, sql.ErrNoRows) {
		convID, convUUID, err = app.conversation.CreateConversation(contactID, rec.ID, preview, time.Now(), "", false, nil, nil, 0, 0)
		if err != nil {
			return 0, "", false, fmt.Errorf("creating conversation: %w", err)
		}
		return convID, convUUID, true, nil
	}
	if err != nil {
		return 0, "", false, fmt.Errorf("looking up conversation: %w", err)
	}
	return convID, convUUID, false, nil
}
