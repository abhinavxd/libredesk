package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	authzModels "github.com/abhinavxd/libredesk/internal/authz/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	whatsappChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/whatsapp"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// whatsAppSendRequest sends one WhatsApp message to a phone number or contact, in the contact's open
// conversation in the inbox or in a new one.
type whatsAppSendRequest struct {
	InboxID                int               `json:"inbox_id"`
	ContactID              int               `json:"contact_id"`
	PhoneNumber            string            `json:"phone_number"`
	PhoneNumberCountryCode string            `json:"phone_number_country_code"`
	FirstName              string            `json:"first_name"`
	LastName               string            `json:"last_name"`
	Message                string            `json:"message"`
	Attachments            []int             `json:"attachments"`
	WhatsAppTemplateID     int               `json:"whatsapp_template_id"`
	WhatsAppTemplateParams map[string]string `json:"whatsapp_template_params"`
	WhatsAppInteractive    map[string]any    `json:"whatsapp_interactive"`
	ScheduledAt            *time.Time        `json:"scheduled_at"`
}

type whatsAppSendResponse struct {
	ConversationUUID    string          `json:"conversation_uuid"`
	ConversationCreated bool            `json:"conversation_created"`
	ContactID           int             `json:"contact_id"`
	Message             cmodels.Message `json:"message"`
}

// validateWhatsAppSendRequest checks the fields that do not need the database.
func validateWhatsAppSendRequest(app *App, req *whatsAppSendRequest) error {
	req.Message = strings.TrimSpace(req.Message)
	req.PhoneNumber = strings.TrimSpace(req.PhoneNumber)
	req.PhoneNumberCountryCode = strings.ToUpper(strings.TrimSpace(req.PhoneNumberCountryCode))
	req.FirstName = strings.TrimSpace(req.FirstName)

	required := func(name string) error {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.required", "name", "`"+name+"`"), nil)
	}
	if req.InboxID <= 0 {
		return required("inbox_id")
	}
	if req.ContactID <= 0 {
		if req.PhoneNumber == "" {
			return required("phone_number")
		}
		if req.PhoneNumberCountryCode == "" {
			return required("phone_number_country_code")
		}
	}
	if req.WhatsAppTemplateID <= 0 && req.Message == "" && len(req.Attachments) == 0 {
		return envelope.NewError(envelope.InputError, app.i18n.T("api.whatsapp.error.nothingToSend"), nil)
	}
	if req.WhatsAppTemplateID > 0 && req.WhatsAppInteractive != nil {
		return envelope.NewError(envelope.InputError, app.i18n.T("api.whatsapp.error.templateWithInteractive"), nil)
	}
	return nil
}

// handleWhatsAppSend sends a WhatsApp message from an integration.
func handleWhatsAppSend(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		req   whatsAppSendRequest
	)
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	resp, err := whatsAppSend(app, user, req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(resp)
}

// whatsAppSend finds or creates the contact and its open conversation in the inbox, then queues
// the message like an agent reply.
func whatsAppSend(app *App, user umodels.User, req whatsAppSendRequest) (whatsAppSendResponse, error) {
	var resp whatsAppSendResponse
	if err := validateWhatsAppSendRequest(app, &req); err != nil {
		return resp, err
	}
	if !slices.Contains(user.Permissions, authzModels.PermMessagesWrite) {
		return resp, envelope.NewError(envelope.PermissionError, app.i18n.T("status.deniedPermission"), nil)
	}

	inbox, err := app.inbox.GetDBRecord(req.InboxID)
	if err != nil {
		return resp, err
	}
	if inbox.Channel != whatsappChannel.ChannelWhatsApp {
		return resp, envelope.NewError(envelope.InputError, app.i18n.T("api.whatsapp.error.notWhatsAppInbox"), nil)
	}
	if !inbox.Enabled {
		return resp, envelope.NewError(envelope.InputError, app.i18n.T("status.disabledInbox"), nil)
	}
	if req.ContactID <= 0 && !slices.Contains(user.Permissions, authzModels.PermContactsWrite) {
		return resp, envelope.NewError(envelope.PermissionError, app.i18n.T("status.deniedPermission"), nil)
	}

	firstName := req.FirstName
	if firstName == "" {
		firstName = req.PhoneNumber
	}
	contactID, err := resolveWhatsAppContact(app, createConversationRequest{
		ContactID:              req.ContactID,
		PhoneNumber:            req.PhoneNumber,
		PhoneNumberCountryCode: req.PhoneNumberCountryCode,
		FirstName:              firstName,
		LastName:               req.LastName,
	})
	if err != nil {
		return resp, err
	}
	contact, err := app.user.GetContactOrVisitor(contactID, "")
	if err != nil {
		return resp, err
	}
	if !contact.Enabled {
		return resp, envelope.NewError(envelope.InputError, app.i18n.T("admin.inbox.api.contactBlocked"), nil)
	}

	media, err := getUnassociatedMedia(app, req.Attachments, user.ID)
	if err != nil {
		return resp, err
	}

	// The lock keeps an incoming message, or a concurrent call, from opening a second conversation.
	unlock := lockWhatsAppConversation(contactID, req.InboxID)
	defer unlock()

	resp.ContactID = contactID
	_, openUUID, lookupErr := app.conversation.GetLatestOpenConversationForContact(contactID, req.InboxID)
	switch {
	case lookupErr == nil:
		accessible, err := accessibleConversationUUID(app, openUUID, user)
		if err != nil {
			return resp, err
		}
		if accessible == "" {
			return resp, envelope.NewError(envelope.ConflictError, app.i18n.T("conversation.whatsapp.error.conversationExistsNoAccess"), nil)
		}
		resp.ConversationUUID = openUUID
	case errors.Is(lookupErr, sql.ErrNoRows):
		_, uuid, err := app.conversation.CreateConversation(contactID, req.InboxID, "", time.Now(), "", false, nil, nil, 0, 0)
		if err != nil {
			app.lo.Error("error creating conversation", "error", err)
			return resp, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		resp.ConversationUUID, resp.ConversationCreated = uuid, true
	default:
		return resp, lookupErr
	}

	meta := map[string]any{"sent_via_api": true}
	content := req.Message
	if req.WhatsAppTemplateID > 0 {
		meta["whatsapp_template_id"] = req.WhatsAppTemplateID
		if len(req.WhatsAppTemplateParams) > 0 {
			meta["whatsapp_template_params"] = req.WhatsAppTemplateParams
		}
		content = ""
	} else {
		content = app.conversation.RenderStaffTemplate(resp.ConversationUUID, user.ID, content)
		if req.WhatsAppInteractive != nil {
			meta["whatsapp_interactive"] = req.WhatsAppInteractive
		}
	}

	var sendErr error
	if req.ScheduledAt != nil {
		resp.Message, sendErr = app.conversation.QueueScheduledReply(media, req.InboxID, user.ID, contactID, resp.ConversationUUID, content, nil, nil, nil, "", meta, *req.ScheduledAt)
	} else {
		resp.Message, sendErr = app.conversation.QueueReply(media, req.InboxID, user.ID, contactID, resp.ConversationUUID, content, nil, nil, nil, "", meta)
	}
	if sendErr != nil {
		if resp.ConversationCreated {
			if err := app.conversation.DeleteConversation(resp.ConversationUUID); err != nil {
				app.lo.Error("error deleting conversation", "conversation_uuid", resp.ConversationUUID, "error", err)
			}
		}
		if _, ok := sendErr.(envelope.Error); ok {
			return whatsAppSendResponse{}, sendErr
		}
		app.lo.Error("error queueing whatsapp api message", "conversation_uuid", resp.ConversationUUID, "error", sendErr)
		return whatsAppSendResponse{}, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.errorSendingMessage"), nil)
	}

	if resp.ConversationCreated {
		if c, err := app.conversation.GetConversation(0, resp.ConversationUUID, ""); err == nil {
			app.webhook.TriggerEvent(wmodels.EventConversationCreated, c)
		}
	}
	rootURL, _ := app.setting.GetAppRootURL()
	resolveAttachmentCIDs(&resp.Message, rootURL)
	return resp, nil
}
