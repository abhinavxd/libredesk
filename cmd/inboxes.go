package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/mail"
	"net/url"
	"reflect"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	activitylog "github.com/abhinavxd/libredesk/internal/activity_log"
	almodels "github.com/abhinavxd/libredesk/internal/activity_log/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/httputil"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/email"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/email/oauth"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
	whatsappChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/whatsapp"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/media"
	wtmodels "github.com/abhinavxd/libredesk/internal/whatsapp/template/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

const (
	minLauncherIconScale = 40
	maxLauncherIconScale = 100
)

var hexColorRegex = regexp.MustCompile(`^#([A-Fa-f0-9]{6}|[A-Fa-f0-9]{3})$`)

var emailHeaderNameRegex = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// csatTemplateLocks serializes CSAT template reconciliation per inbox. EnsureReserved reads then creates.
var csatTemplateLocks = &keyedLock{entries: make(map[string]*keyedLockEntry)}

// handleGetInboxes returns all inboxes
func handleGetInboxes(r *fastglue.Request) error {
	var app = r.Context.(*App)
	inboxes, err := app.inbox.GetAll()
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	rootURL, _ := app.setting.GetAppRootURL()
	for i := range inboxes {
		if err := inboxes[i].ClearPasswords(); err != nil {
			app.lo.Error("error clearing inbox passwords from response", "error", err)
			return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
		}
		setComputedInboxFieldsWithRoot(app, &inboxes[i], rootURL)
	}
	return r.SendEnvelope(inboxes)
}

// handleGetInbox returns an inbox by ID
func handleGetInbox(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		id, _ = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	)
	inbox, err := app.inbox.GetDBRecord(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if inbox.Channel == livechat.ChannelLiveChat {
		var config livechat.Config
		if err := json.Unmarshal(inbox.Config, &config); err != nil {
			app.lo.Error("error parsing live chat config", "id", id, "error", err)
			return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
		}
		inbox.Config, err = json.Marshal(config)
		if err != nil {
			app.lo.Error("error encoding live chat config", "id", id, "error", err)
			return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
		}
	}
	if err := inbox.ClearPasswords(); err != nil {
		app.lo.Error("error clearing inbox passwords from response", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	setComputedInboxFields(app, &inbox)
	return r.SendEnvelope(inbox)
}

func makeInboxAuthStatusHook(app *App) email.AuthStatusCallback {
	return func(inboxID int, ok bool) {
		if ok {
			if _, flagged := app.inboxAuthErrors.LoadAndDelete(inboxID); flagged {
				app.lo.Info("inbox credentials recovered", "inbox_id", inboxID)
			}
			return
		}
		if _, flagged := app.inboxAuthErrors.LoadOrStore(inboxID, time.Now()); !flagged {
			app.lo.Error("inbox credentials rejected, messages will not be sent or received until they are updated", "inbox_id", inboxID)
		}
	}
}

func setComputedInboxFields(app *App, inb *imodels.Inbox) {
	root, _ := app.setting.GetAppRootURL()
	setComputedInboxFieldsWithRoot(app, inb, root)
}

func setComputedInboxFieldsWithRoot(app *App, inb *imodels.Inbox, rootURL string) {
	_, inb.TokenInvalid = app.inboxAuthErrors.Load(inb.ID)
	if inb.Channel != whatsappChannel.ChannelWhatsApp {
		return
	}
	url := whatsAppCallbackURLFromRoot(rootURL, inb.ID)
	if url == "" {
		return
	}
	inb.WebhookURL = url
}

func whatsAppCallbackURLFromRoot(root string, inboxID int) string {
	if root == "" {
		return ""
	}
	return strings.TrimRight(root, "/") + "/webhooks/whatsapp/" + strconv.Itoa(inboxID)
}

// isPublicWebhookURL reports whether root is a Meta-reachable webhook origin: an https URL with a non-loopback host.
func isPublicWebhookURL(root string) bool {
	u, err := url.Parse(strings.TrimSpace(root))
	if err != nil || u.Scheme != "https" {
		return false
	}
	switch u.Hostname() {
	case "", "localhost", "127.0.0.1", "::1":
		return false
	}
	return true
}

// subscribeWhatsAppWebhook best-effort points the WABA's webhook at this inbox. The manual Meta dashboard setup stays as fallback.
func subscribeWhatsAppWebhook(app *App, inboxID int) {
	cfg, err := whatsAppConfigForInbox(app, inboxID)
	if err != nil || app.whatsappClient == nil {
		return
	}
	root, _ := app.setting.GetAppRootURL()
	if !isPublicWebhookURL(root) {
		app.lo.Warn("whatsapp webhook not auto-registered: the app root URL must be a public HTTPS URL Meta can reach. Set it in Settings and re-save the inbox, otherwise inbound messages will not arrive", "inbox_id", inboxID, "root_url", root)
		return
	}
	callbackURL := whatsAppCallbackURLFromRoot(root, inboxID)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := app.whatsappClient.SubscribeWebhook(ctx, cfg.Account(), callbackURL, cfg.WebhookVerifyToken); err != nil {
		app.lo.Error("whatsapp webhook auto-registration failed. Configure it manually in the Meta dashboard or re-save the inbox, otherwise inbound messages will not arrive", "inbox_id", inboxID, "callback_url", callbackURL, "error", err)
		return
	}
	app.lo.Info("whatsapp webhook subscribed automatically", "inbox_id", inboxID, "callback_url", callbackURL)
}

func validateWhatsAppCredentials(r *fastglue.Request, app *App, inb imodels.Inbox) error {
	if inb.Channel != whatsappChannel.ChannelWhatsApp || app.whatsappClient == nil {
		return nil
	}
	var cfg whatsappChannel.Config
	if err := json.Unmarshal(inb.Config, &cfg); err != nil {
		return envelope.NewError(envelope.InputError, app.i18n.T("admin.inbox.whatsapp.error.invalidConfig"), nil)
	}
	if err := app.whatsappClient.ValidateCredentials(r.RequestCtx, cfg.Account()); err != nil {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("admin.inbox.whatsapp.error.credentialCheckFailed", "error", err.Error()), nil)
	}
	return nil
}

// requestAppOnlyToken requests a Microsoft client credentials token. Tests replace it.
var requestAppOnlyToken = oauth.ClientCredentialsToken

// checkAppOnlyCredentials requests a client credentials token so wrong Entra credentials fail on save rather than on
// the first poll. On update it runs only when the credentials changed, and an empty secret means the stored one.
// Exchange mailbox permissions are not checked here; they surface on the first IMAP poll.
func checkAppOnlyCredentials(app *App, configJSON, previousJSON json.RawMessage) error {
	var cfg imodels.Config
	if err := json.Unmarshal(configJSON, &cfg); err != nil {
		return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if !cfg.IsAppOnly() || cfg.OAuth == nil {
		return nil
	}
	creds := *cfg.OAuth
	if len(previousJSON) > 0 {
		var previous imodels.Config
		if err := json.Unmarshal(previousJSON, &previous); err == nil && previous.OAuth != nil {
			if creds.ClientSecret == "" {
				creds.ClientSecret = previous.OAuth.ClientSecret
			}
			if previous.IsAppOnly() && creds.TenantID == previous.OAuth.TenantID &&
				creds.ClientID == previous.OAuth.ClientID && creds.ClientSecret == previous.OAuth.ClientSecret {
				return nil
			}
		}
	}
	if creds.ClientSecret == "" {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "oauth.client_secret"), nil)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := requestAppOnlyToken(ctx, creds.ClientID, creds.ClientSecret, creds.TenantID); err != nil {
		safeErr := oauth.SafeTokenError(err)
		app.lo.Error("app-only credential check failed", "error", safeErr)
		return envelope.NewError(envelope.InputError, app.i18n.Ts("admin.inbox.oauth.appOnly.credentialCheckFailed", "error", safeErr.Error()), nil)
	}
	return nil
}

// ensureWhatsAppCSATTemplate reconciles the inbox's reserved CSAT template on Meta. A language change creates a fresh one. Approval arrives via webhook/sync.
func ensureWhatsAppCSATTemplate(app *App, inboxID int) {
	defer func() {
		if r := recover(); r != nil {
			app.lo.Error("recovered from panic in whatsapp csat template ensure", "inbox_id", inboxID, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	reconcileWhatsAppCSATTemplate(app, inboxID)
}

// handleCreateInbox creates a new inbox
func handleCreateInbox(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		inbox = imodels.Inbox{}
	)
	if err := r.Decode(&inbox, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), err.Error(), envelope.InputError)
	}

	// Trim whitespace from inbox fields and config.
	if err := trimInboxFields(&inbox, helpCenterRootURL(app)); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), err.Error(), envelope.InputError)
	}

	if err := validateInbox(app, inbox, false); err != nil {
		return sendErrorEnvelope(r, err)
	}

	if err := validateWhatsAppCredentials(r, app, inbox); err != nil {
		return sendErrorEnvelope(r, err)
	}

	if inbox.Channel == "email" {
		if err := checkAppOnlyCredentials(app, inbox.Config, nil); err != nil {
			return sendErrorEnvelope(r, err)
		}
	}

	createdInbox, err := app.inbox.Create(inbox)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if err := reloadInbox(app, createdInbox.ID); err != nil {
		app.lo.Error("error reloading inbox", "id", createdInbox.ID, "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
	}

	if createdInbox.Channel == whatsappChannel.ChannelWhatsApp {
		go postSaveWhatsAppTasks(app, createdInbox.ID)
	}

	// Clear passwords before returning.
	if err := createdInbox.ClearPasswords(); err != nil {
		app.lo.Error("error clearing inbox passwords from response", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	setComputedInboxFields(app, &createdInbox)

	return r.SendEnvelope(createdInbox)
}

// handleUpdateInbox updates an inbox
func handleUpdateInbox(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		inbox = imodels.Inbox{}
	)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest,
			app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}

	if err := r.Decode(&inbox, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), err.Error(), envelope.InputError)
	}

	// Trim whitespace from inbox fields and config.
	if err := trimInboxFields(&inbox, helpCenterRootURL(app)); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), err.Error(), envelope.InputError)
	}

	if err := validateInbox(app, inbox, true); err != nil {
		return sendErrorEnvelope(r, err)
	}

	previous, err := app.inbox.GetDBRecord(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	// Credentials arrive masked. The check must run on the merged config, before anything is persisted.
	if inbox.Channel == whatsappChannel.ChannelWhatsApp {
		merged, err := app.inbox.MergeWhatsAppSecrets(previous.Config, inbox.Config)
		if err != nil {
			return sendErrorEnvelope(r, err)
		}
		inbox.Config = merged
		if err := validateWhatsAppCredentials(r, app, inbox); err != nil {
			return sendErrorEnvelope(r, err)
		}
	}

	if inbox.Channel == "email" {
		if err := checkAppOnlyCredentials(app, inbox.Config, previous.Config); err != nil {
			return sendErrorEnvelope(r, err)
		}
	}

	saved, err := app.inbox.Update(id, inbox)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	logInboxChanges(r, saved.Before, saved.After)
	updatedInbox := saved.After
	if err := reloadInbox(app, id); err != nil {
		app.lo.Error("error reloading inbox", "id", id, "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
	}

	if updatedInbox.Channel == whatsappChannel.ChannelWhatsApp {
		go postSaveWhatsAppTasks(app, id)
	}

	// Clear passwords before returning.
	if err := updatedInbox.ClearPasswords(); err != nil {
		app.lo.Error("error clearing inbox passwords from response", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	setComputedInboxFields(app, &updatedInbox)

	return r.SendEnvelope(updatedInbox)
}

// handleToggleInbox toggles an inbox
func handleToggleInbox(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
	)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest,
			app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}

	toggledInbox, err := app.inbox.Toggle(r.RequestCtx, id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	toggleKey := "activityLog.inboxDisabled"
	if toggledInbox.Enabled {
		toggleKey = "activityLog.inboxEnabled"
	}
	app.activityLog.Record(almodels.InboxUpdated, activityActor(r), almodels.TargetInbox, id, toggleKey,
		"name", toggledInbox.Name,
		"id", fmt.Sprintf("#%d", id))

	if err := reloadInbox(app, id); err != nil {
		app.lo.Error("error reloading inbox", "id", id, "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
	}

	// Clear passwords before returning
	if err := toggledInbox.ClearPasswords(); err != nil {
		app.lo.Error("error clearing inbox passwords from response", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	setComputedInboxFields(app, &toggledInbox)

	return r.SendEnvelope(toggledInbox)
}

// handleDeleteInbox deletes an inbox
func handleDeleteInbox(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		id, _ = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	)
	deleted, recErr := app.inbox.GetDBRecord(id)
	changed, err := app.inbox.SoftDelete(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if changed && recErr == nil {
		app.activityLog.Record(almodels.InboxDeleted, activityActor(r), almodels.TargetInbox, id, "activityLog.inboxDeleted",
			"name", deleted.Name,
			"id", fmt.Sprintf("#%d", id))
	}
	if err := reloadInbox(app, id); err != nil {
		app.lo.Error("error reloading inbox", "id", id, "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
	}
	if changed && recErr == nil && deleted.Channel == whatsappChannel.ChannelWhatsApp {
		go repointWhatsAppWebhookAfterDelete(app, deleted)
	}
	return r.SendEnvelope(true)
}

// handleVerifySendForInboxAlias starts send-as verification for an inbox alias.
func handleVerifySendForInboxAlias(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}
	var request struct {
		Email string `json:"email"`
	}
	if err := r.Decode(&request, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), err.Error(), envelope.InputError)
	}
	if err := app.inbox.StartAliasVerification(r.RequestCtx, id, request.Email); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(map[string]string{"status": imodels.AliasVerificationPending})
}

// repointWhatsAppWebhookAfterDelete moves a shared WABA's callback to a surviving inbox, else Meta keeps posting every WABA event to the deleted inbox's dead URL.
func repointWhatsAppWebhookAfterDelete(app *App, deleted imodels.Inbox) {
	defer func() {
		if r := recover(); r != nil {
			app.lo.Error("recovered from panic in whatsapp webhook repoint", "inbox_id", deleted.ID, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	cfg, err := whatsAppConfigFromRecord(deleted)
	if err != nil || cfg.WABAID == "" {
		return
	}
	if err := forEachEnabledWhatsAppInbox(app, func(rec imodels.Inbox, c whatsappChannel.Config) bool {
		if rec.ID == deleted.ID || c.WABAID != cfg.WABAID {
			return true
		}
		subscribeWhatsAppWebhook(app, rec.ID)
		return false
	}); err != nil {
		app.lo.Error("error repointing whatsapp webhook after delete", "inbox_id", deleted.ID, "waba_id", cfg.WABAID, "error", err)
	}
}

func postSaveWhatsAppTasks(app *App, inboxID int) {
	defer func() {
		if r := recover(); r != nil {
			app.lo.Error("recovered from panic in whatsapp post-save tasks", "inbox_id", inboxID, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	subscribeWhatsAppWebhook(app, inboxID)
	ensureWhatsAppCSATTemplate(app, inboxID)
}

// reconcileWhatsAppRootURL re-registers every enabled WhatsApp inbox's webhook callback and CSAT template, both of which embed the root URL.
func reconcileWhatsAppRootURL(app *App) {
	defer func() {
		if r := recover(); r != nil {
			app.lo.Error("recovered from panic in whatsapp root url reconcile", "panic", r, "stack", string(debug.Stack()))
		}
	}()
	inboxes, err := app.inbox.GetAll()
	if err != nil {
		app.lo.Error("error listing inboxes for whatsapp root url reconcile", "error", err)
		return
	}
	for _, inb := range inboxes {
		if inb.Channel != inbox.ChannelWhatsApp || !inb.Enabled {
			continue
		}
		subscribeWhatsAppWebhook(app, inb.ID)
		ensureWhatsAppCSATTemplate(app, inb.ID)
	}
}

func reconcileWhatsAppCSATTemplate(app *App, inboxID int) {
	if app.whatsappTemplate == nil {
		return
	}
	defer csatTemplateLocks.lock(strconv.Itoa(inboxID))()
	desired, ok := whatsAppCSATTemplate(app, inboxID)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := app.whatsappTemplate.EnsureReserved(ctx, desired); err != nil {
		app.lo.Warn("error provisioning whatsapp csat template", "inbox_id", inboxID, "error", err)
		return
	}
	app.lo.Info("whatsapp csat template reconciled", "inbox_id", inboxID, "name", desired.Name)
}

func whatsAppCSATTemplate(app *App, inboxID int) (wtmodels.Template, bool) {
	cfg, err := whatsAppConfigForInbox(app, inboxID)
	if err != nil {
		app.lo.Warn("error reading whatsapp config for csat template", "inbox_id", inboxID, "error", err)
		return wtmodels.Template{}, false
	}
	if strings.TrimSpace(cfg.CSATTemplateBody) == "" || strings.TrimSpace(cfg.CSATTemplateLanguage) == "" || strings.TrimSpace(cfg.CSATTemplateButtonText) == "" {
		return wtmodels.Template{}, false
	}
	root, err := app.setting.GetAppRootURL()
	if err != nil || root == "" {
		return wtmodels.Template{}, false
	}
	base := strings.TrimRight(root, "/")
	buttons, err := json.Marshal([]map[string]any{{
		"type":    "URL",
		"text":    cfg.CSATTemplateButtonText,
		"url":     base + "/csat/{{1}}",
		"example": []string{base + "/csat/example"},
	}})
	if err != nil {
		return wtmodels.Template{}, false
	}
	return wtmodels.Template{
		InboxID:     inboxID,
		Name:        wtmodels.CSATTemplateName(inboxID),
		Language:    cfg.CSATTemplateLanguage,
		Category:    wtmodels.CategoryUtility,
		BodyContent: cfg.CSATTemplateBody,
		Buttons:     buttons,
	}, true
}

// validateInbox validates the inbox
func validateInbox(app *App, inbox imodels.Inbox, isUpdate bool) error {
	if inbox.Channel == "email" {
		var cfg imodels.Config
		if len(inbox.Config) > 0 {
			if err := json.Unmarshal(inbox.Config, &cfg); err == nil && cfg.ReplyTo != "" {
				if _, err := mail.ParseAddress(cfg.ReplyTo); err != nil {
					return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidEmail"), nil)
				}
			}
		}
	}
	if len(inbox.Config) == 0 {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "config"), nil)
	}
	if inbox.Name == "" {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "name"), nil)
	}
	if inbox.Channel == "" {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "channel"), nil)
	}

	// Live credential check against Meta runs in the handler where request context is available.
	if inbox.Channel == whatsappChannel.ChannelWhatsApp {
		var cfg whatsappChannel.Config
		if err := json.Unmarshal(inbox.Config, &cfg); err != nil {
			return envelope.NewError(envelope.InputError, app.i18n.T("admin.inbox.whatsapp.error.invalidConfig"), nil)
		}
		if cfg.PhoneNumberID == "" || cfg.WABAID == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.required", "name", "`phone_number_id`, `waba_id`"), nil)
		}
		if cfg.WebhookVerifyToken == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.required", "name", "`webhook_verify_token`"), nil)
		}
		// On edit secrets arrive masked/empty and the config merge restores them.
		if !isUpdate {
			if cfg.AccessToken == "" {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.required", "name", "`access_token`"), nil)
			}
			if cfg.AppSecret == "" {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.required", "name", "`app_secret`"), nil)
			}
		}
	}

	// Validate livechat-specific configuration
	if inbox.Channel == livechat.ChannelLiveChat {
		var config livechat.Config
		if err := json.Unmarshal(inbox.Config, &config); err != nil {
			return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidValue"), nil)
		}
		if err := validateLiveChatSessionDuration(app, config.SessionDuration); err != nil {
			return err
		}
		if err := validateWidgetFeatures(app, config); err != nil {
			return err
		}
		if err := validateCaptcha(app, config); err != nil {
			return err
		}
		// ShowOfficeHoursAfterAssignment cannot be enabled if ShowOfficeHoursInChat is disabled
		if config.ShowOfficeHoursAfterAssignment && !config.ShowOfficeHoursInChat {
			return envelope.NewError(envelope.InputError, "`show_office_hours_after_assignment` cannot be enabled when `show_office_hours_in_chat` is disabled", nil)
		}
		// Validate continuity settings - required when linked email inbox is set.
		if inbox.LinkedEmailInboxID.Valid && inbox.LinkedEmailInboxID.Int > 0 {
			if config.Continuity.OfflineThreshold == "" {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "offline_threshold"), nil)
			}
			if config.Continuity.MinEmailInterval == "" {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "min_email_interval"), nil)
			}
			if config.Continuity.MaxMessagesPerEmail == 0 {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "max_messages_per_email"), nil)
			}
		}
		if config.Continuity.OfflineThreshold != "" {
			d, err := time.ParseDuration(config.Continuity.OfflineThreshold)
			if err != nil {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("validation.invalidDuration", "name", "offline_threshold"), nil)
			}
			if d < time.Minute {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("validation.minDuration", "name", "offline_threshold", "min", "1m"), nil)
			}
		}
		if config.Continuity.MinEmailInterval != "" {
			d, err := time.ParseDuration(config.Continuity.MinEmailInterval)
			if err != nil {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("validation.invalidDuration", "name", "min_email_interval"), nil)
			}
			if d < time.Minute {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("validation.minDuration", "name", "min_email_interval", "min", "1m"), nil)
			}
		}
		if config.Continuity.MaxMessagesPerEmail != 0 {
			if config.Continuity.MaxMessagesPerEmail < 1 || config.Continuity.MaxMessagesPerEmail > 100 {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("validation.minmaxNumber", "min", "1", "max", "100"), nil)
			}
		}

		for _, replies := range [][]string{config.Visitors.QuickReplies, config.Users.QuickReplies} {
			if err := validateQuickReplies(app, replies); err != nil {
				return err
			}
		}

		for _, branding := range []livechat.Branding{config.Branding.Light, config.Branding.Dark} {
			if branding.Colors.Primary == "" {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "primary color"), nil)
			}
			if !hexColorRegex.MatchString(branding.Colors.Primary) {
				return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidColor"), nil)
			}
			if branding.Launcher.Color != "" && !hexColorRegex.MatchString(branding.Launcher.Color) {
				return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidColor"), nil)
			}
			if branding.HomeScreen.Background.ImageURL != "" && !httputil.IsValidAssetURL(branding.HomeScreen.Background.ImageURL) {
				return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidUrl"), nil)
			}
			for _, u := range []string{branding.LogoURL, branding.Launcher.LogoURL} {
				if u != "" && !httputil.IsValidAssetURL(u) {
					return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidUrl"), nil)
				}
			}
		}

		if config.Theme != livechat.ThemeSystem && config.Theme != livechat.ThemeLight && config.Theme != livechat.ThemeDark {
			return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidValue"), nil)
		}

		// Validate launcher position.
		if config.Launcher.Position != "left" && config.Launcher.Position != "right" {
			return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidValue"), nil)
		}

		if config.Launcher.IconScale < minLauncherIconScale || config.Launcher.IconScale > maxLauncherIconScale {
			return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidValue"), nil)
		}

		// Validate launcher spacing: clamp to a sane range so a fat-fingered value doesn't push the launcher off-screen.
		if config.Launcher.Spacing.Side < 0 || config.Launcher.Spacing.Side > 200 ||
			config.Launcher.Spacing.Bottom < 0 || config.Launcher.Spacing.Bottom > 200 {
			return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidValue"), nil)
		}

		for _, ha := range config.HomeApps {
			if ha.URL != "" && !httputil.IsValidHTTPURL(ha.URL) {
				return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidUrl"), nil)
			}
			if ha.ImageURL != "" && !httputil.IsValidAssetURL(ha.ImageURL) {
				return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidUrl"), nil)
			}
		}

		if config.WebsiteURL != "" && !httputil.IsValidHTTPURL(config.WebsiteURL) {
			return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidUrl"), nil)
		}

		// Validate trusted domains.
		// Valid formats: example.com, *.example.com, sub.example.com, example.com:8080
		for _, domain := range config.TrustedDomains {
			d := strings.TrimSpace(domain)
			if d == "" {
				continue
			}
			if strings.Contains(d, "://") || strings.Contains(d, "/") || strings.Contains(d, " ") {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("validation.invalidDomain", "domain", d), nil)
			}
			// Wildcard must be at the start followed by a dot.
			if strings.Contains(d, "*") && !strings.HasPrefix(d, "*.") {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("validation.invalidDomain", "domain", d), nil)
			}
		}

		// Validate blocked IPs entries.
		for _, entry := range config.BlockedIPs {
			if !httputil.ValidateIPOrCIDR(entry) {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("validation.invalidIPOrCIDR", "entry", entry), nil)
			}
		}

		// Validate linked email inbox if specified
		if inbox.LinkedEmailInboxID.Valid {
			linkedInbox, err := app.inbox.GetDBRecord(int(inbox.LinkedEmailInboxID.Int))
			if err != nil {
				return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
			}
			// Ensure linked inbox is an email channel
			if linkedInbox.Channel != "email" {
				return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
			}
			// Ensure linked inbox is enabled
			if !linkedInbox.Enabled {
				return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)

			}
		}
	}

	// Validate email channel config.
	if inbox.Channel == "email" {
		if err := validateEmailConfig(app, inbox.Config, isUpdate); err != nil {
			return err
		}
	}
	return nil
}

func validateQuickReplies(app *App, replies []string) error {
	if len(replies) > 6 {
		return envelope.NewError(envelope.InputError, app.i18n.T("admin.inbox.livechat.quickReplies.limit"), nil)
	}
	for _, reply := range replies {
		if strings.TrimSpace(reply) == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "quick reply"), nil)
		}
		if utf8.RuneCountInString(reply) > 120 {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.maxLength", "max", "120"), nil)
		}
	}
	return nil
}

func validateLiveChatSessionDuration(app *App, value string) error {
	if value == "" {
		return nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidDuration"), nil)
	}
	if duration < time.Hour {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("validation.minDuration", "name", "session_duration", "min", "1h"), nil)
	}
	return nil
}

// validateEmailConfig validates the email inbox configuration.
func validateEmailConfig(app *App, configJSON json.RawMessage, isUpdate bool) error {
	var cfg imodels.Config
	if err := json.Unmarshal(configJSON, &cfg); err != nil {
		return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	for _, header := range cfg.OriginalSenderHeaders {
		if !emailHeaderNameRegex.MatchString(header) {
			return envelope.NewError(envelope.InputError, app.i18n.T("admin.inbox.originalSenderHeader.invalid"), nil)
		}
	}

	// Validate auth_type.
	if cfg.AuthType != "" && cfg.AuthType != imodels.AuthTypePassword && cfg.AuthType != imodels.AuthTypeOAuth2 && cfg.AuthType != imodels.AuthTypeOAuth2App {
		return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Validate OAuth config if auth_type is oauth2 or oauth2_app.
	if cfg.AuthType == imodels.AuthTypeOAuth2 || cfg.AuthType == imodels.AuthTypeOAuth2App {
		if cfg.OAuth == nil {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "oauth"), nil)
		}
		if cfg.OAuth.Provider != string(oauth.ProviderGoogle) && cfg.OAuth.Provider != string(oauth.ProviderMicrosoft) {
			return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		if cfg.OAuth.ClientID == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "oauth.client_id"), nil)
		}
	}

	if cfg.IsAppOnly() {
		if err := validateAppOnlyConfig(app, cfg, isUpdate); err != nil {
			return err
		}
	}

	// Validate SMTP configs.
	for i, smtp := range cfg.SMTP {
		if smtp.Host == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "smtp.host"), nil)
		}
		if smtp.Port <= 0 {
			return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidPortValue"), nil)
		}
		// Validate auth_protocol for password auth.
		if !cfg.UsesXOAUTH2() {
			validAuthProtocols := map[string]bool{"": true, "none": true, "plain": true, "login": true, "cram": true}
			if !validAuthProtocols[cfg.SMTP[i].AuthProtocol] {
				return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
			}
		}
	}

	// Validate IMAP configs.
	for _, imap := range cfg.IMAP {
		if imap.Host == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "imap.host"), nil)
		}
		if imap.Port <= 0 {
			return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		if imap.Mailbox == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "imap.mailbox"), nil)
		}
		// Validate tls_type.
		validTLSTypes := map[string]bool{"none": true, "starttls": true, "tls": true}
		if !validTLSTypes[imap.TLSType] {
			return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	}

	return nil
}

// validateAppOnlyConfig validates a Microsoft client credentials (app-only) email config.
// The client secret may be empty on update, which keeps the stored one.
func validateAppOnlyConfig(app *App, cfg imodels.Config, isUpdate bool) error {
	if cfg.OAuth.Provider != string(oauth.ProviderMicrosoft) {
		return envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	switch strings.ToLower(cfg.OAuth.TenantID) {
	case "":
		return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "oauth.tenant_id"), nil)
	case "common", "organizations", "consumers":
		return envelope.NewError(envelope.InputError, app.i18n.T("admin.inbox.oauth.appOnly.tenantRequired"), nil)
	}
	if !isUpdate && cfg.OAuth.ClientSecret == "" {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "oauth.client_secret"), nil)
	}
	for _, imap := range cfg.IMAP {
		if imap.Username == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "imap.username"), nil)
		}
	}
	for _, smtp := range cfg.SMTP {
		if smtp.Username == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "smtp.username"), nil)
		}
	}
	return nil
}

// trimInboxFields normalizes the inbox and its channel settings before validation.
func trimInboxFields(inb *imodels.Inbox, root string) error {
	inb.Name = strings.TrimSpace(inb.Name)
	inb.From = strings.TrimSpace(inb.From)
	inb.FromNameTemplate = strings.TrimSpace(inb.FromNameTemplate)

	if inb.Channel == livechat.ChannelLiveChat && root != "" && strings.Contains(string(inb.Config), root+media.PublicURI+"/") {
		var cfg livechat.Config
		if err := json.Unmarshal(inb.Config, &cfg); err != nil {
			return err
		}
		rewriteWidgetImages(&cfg, func(u string) string { return uploadPath(root, u) })
		raw, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		inb.Config = raw
	}

	// Trim email config fields if this is an email channel.
	if inb.Channel == inbox.ChannelEmail && len(inb.Config) > 0 {
		var cfg imodels.Config
		if err := json.Unmarshal(inb.Config, &cfg); err != nil {
			return err
		}
		trimEmailConfig(&cfg)
		trimmedConfig, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		inb.Config = trimmedConfig
	}

	if inb.Channel == whatsappChannel.ChannelWhatsApp && len(inb.Config) > 0 {
		var cfg whatsappChannel.Config
		if err := json.Unmarshal(inb.Config, &cfg); err != nil {
			return err
		}
		cfg.PhoneNumberID = strings.TrimSpace(cfg.PhoneNumberID)
		cfg.WABAID = strings.TrimSpace(cfg.WABAID)
		cfg.AccessToken = strings.TrimSpace(cfg.AccessToken)
		cfg.AppSecret = strings.TrimSpace(cfg.AppSecret)
		cfg.WebhookVerifyToken = strings.TrimSpace(cfg.WebhookVerifyToken)
		cfg.APIVersion = strings.TrimSpace(cfg.APIVersion)
		trimmedConfig, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		inb.Config = trimmedConfig
	}
	return nil
}

// trimEmailConfig trims whitespace from email configuration fields.
// Passwords and secrets are intentionally NOT trimmed.
func trimEmailConfig(cfg *imodels.Config) {
	cfg.ReplyTo = strings.TrimSpace(cfg.ReplyTo)
	for i := range cfg.OriginalSenderHeaders {
		cfg.OriginalSenderHeaders[i] = strings.TrimSpace(cfg.OriginalSenderHeaders[i])
	}

	// Trim IMAP configs.
	for i := range cfg.IMAP {
		cfg.IMAP[i].Host = strings.TrimSpace(cfg.IMAP[i].Host)
		cfg.IMAP[i].Username = strings.TrimSpace(cfg.IMAP[i].Username)
		cfg.IMAP[i].Mailbox = strings.TrimSpace(cfg.IMAP[i].Mailbox)
	}

	// Trim SMTP configs.
	for i := range cfg.SMTP {
		cfg.SMTP[i].Host = strings.TrimSpace(cfg.SMTP[i].Host)
		cfg.SMTP[i].Username = strings.TrimSpace(cfg.SMTP[i].Username)
		cfg.SMTP[i].HelloHostname = strings.TrimSpace(cfg.SMTP[i].HelloHostname)
	}

	// Trim OAuth config.
	if cfg.OAuth != nil {
		cfg.OAuth.Provider = strings.TrimSpace(cfg.OAuth.Provider)
		cfg.OAuth.ClientID = strings.TrimSpace(cfg.OAuth.ClientID)
		cfg.OAuth.TenantID = strings.TrimSpace(cfg.OAuth.TenantID)
	}
}

// logInboxChanges records the inbox fields and credentials that differ between two decrypted loads of an inbox.
func logInboxChanges(r *fastglue.Request, before, after imodels.Inbox) {
	var (
		app     = r.Context.(*App)
		changes = app.activityLog.NewChanges()
	)
	changes.Value(app.i18n.T("globals.terms.name"), before.Name, after.Name)
	changes.Bool(app.i18n.T("globals.terms.enabled"), before.Enabled, after.Enabled)
	changes.Value(app.i18n.T("globals.terms.fromEmailAddress"), before.From, after.From)
	changes.List(app.i18n.Tc("globals.terms.emailAlias", 2), aliasEmails(before.Aliases), aliasEmails(after.Aliases))
	changes.Value(app.i18n.T("admin.inbox.fromNameTemplate"), before.FromNameTemplate, after.FromNameTemplate)
	changes.Bool(app.i18n.T("admin.inbox.promptTagsOnReply"), before.PromptTagsOnReply, after.PromptTagsOnReply)
	changes.Value(app.i18n.T("admin.inbox.livechat.conversationContinuity"), linkedEmailInboxID(before), linkedEmailInboxID(after))
	changes.Bool(app.i18n.T("admin.inbox.csatSurveys"), before.CSATEnabled, after.CSATEnabled)
	changes.Int(app.i18n.T("admin.inbox.whatsapp.reopenWindow"), before.ReopenWindowHours, after.ReopenWindowHours)
	changes.Secret(app.i18n.T("globals.terms.secret"), before.Secret.String, after.Secret.String)

	switch after.Channel {
	case "email":
		addEmailConfigChanges(app, changes, before.Config, after.Config)
	case whatsappChannel.ChannelWhatsApp:
		addWhatsAppConfigChanges(app, changes, before.Config, after.Config)
	default:
		changes.SecretChanged(app.i18n.T("activityLog.field.otherSettings"), !jsonEqual(before.Config, after.Config))
	}

	if changes.Empty() {
		return
	}
	app.activityLog.Record(almodels.InboxUpdated, activityActor(r), almodels.TargetInbox, after.ID, "activityLog.inboxUpdated",
		"name", after.Name,
		"id", fmt.Sprintf("#%d", after.ID),
		"changes", changes.String())
}

func aliasEmails(aliases imodels.EmailAliases) []string {
	emails := make([]string, len(aliases))
	for i, alias := range aliases {
		emails[i] = alias.Email
	}
	return emails
}

func linkedEmailInboxID(inbox imodels.Inbox) string {
	if !inbox.LinkedEmailInboxID.Valid {
		return ""
	}
	return fmt.Sprintf("#%d", inbox.LinkedEmailInboxID.Int)
}

// addEmailConfigChanges adds IMAP, SMTP and OAuth app changes of an email inbox, comparing servers by position.
func addEmailConfigChanges(app *App, changes *activitylog.Changes, beforeRaw, afterRaw json.RawMessage) {
	var before, after imodels.Config
	if json.Unmarshal(beforeRaw, &before) != nil || json.Unmarshal(afterRaw, &after) != nil {
		changes.SecretChanged(app.i18n.T("activityLog.field.otherSettings"), !jsonEqual(beforeRaw, afterRaw))
		return
	}

	changes.Value(app.i18n.T("admin.inbox.replyToAddress"), before.ReplyTo, after.ReplyTo)
	changes.Bool(app.i18n.T("admin.inbox.enablePlusAddressing"), before.EnablePlusAddressing, after.EnablePlusAddressing)
	changes.Bool(app.i18n.T("admin.inbox.allowAutoGenerated"), before.AllowAutoGenerated, after.AllowAutoGenerated)
	changes.Bool(app.i18n.T("admin.inbox.ccOnAutomatedReplies"), before.CCOnAutomatedReplies, after.CCOnAutomatedReplies)
	changes.List(app.i18n.Tc("admin.inbox.originalSenderHeader", 2), before.OriginalSenderHeaders, after.OriginalSenderHeaders)
	otherChanged := before.AuthType != after.AuthType
	for i := range max(len(before.IMAP), len(after.IMAP)) {
		var b, a imodels.IMAPConfig
		if i < len(before.IMAP) {
			b = before.IMAP[i]
		}
		if i < len(after.IMAP) {
			a = after.IMAP[i]
		}
		changes.Value(app.i18n.T("activityLog.field.imapHost"), b.Host, a.Host)
		changes.Int(app.i18n.T("activityLog.field.imapPort"), b.Port, a.Port)
		changes.Value(app.i18n.T("activityLog.field.imapUsername"), b.Username, a.Username)
		changes.Secret(app.i18n.T("activityLog.field.imapPassword"), b.Password, a.Password)
		changes.Value(app.i18n.T("activityLog.field.imapMailbox"), b.Mailbox, a.Mailbox)

		b.Host, b.Port, b.Username, b.Password, b.Mailbox = a.Host, a.Port, a.Username, a.Password, a.Mailbox
		if b != a {
			otherChanged = true
		}
	}

	for i := range max(len(before.SMTP), len(after.SMTP)) {
		var b, a imodels.SMTPConfig
		if i < len(before.SMTP) {
			b = before.SMTP[i]
		}
		if i < len(after.SMTP) {
			a = after.SMTP[i]
		}
		changes.Value(app.i18n.T("activityLog.field.smtpHost"), b.Host, a.Host)
		changes.Int(app.i18n.T("activityLog.field.smtpPort"), b.Port, a.Port)
		changes.Value(app.i18n.T("activityLog.field.smtpUsername"), b.Username, a.Username)
		changes.Secret(app.i18n.T("activityLog.field.smtpPassword"), b.Password, a.Password)

		b.Host, b.Port, b.Username, b.Password = a.Host, a.Port, a.Username, a.Password
		if b != a {
			otherChanged = true
		}
	}

	var beforeOAuth, afterOAuth imodels.OAuthConfig
	if before.OAuth != nil {
		beforeOAuth = *before.OAuth
	}
	if after.OAuth != nil {
		afterOAuth = *after.OAuth
	}
	changes.Secret(app.i18n.T("globals.terms.clientID"), beforeOAuth.ClientID, afterOAuth.ClientID)
	changes.Secret(app.i18n.T("globals.terms.clientSecret"), beforeOAuth.ClientSecret, afterOAuth.ClientSecret)
	beforeOAuth.ClientID, beforeOAuth.ClientSecret = afterOAuth.ClientID, afterOAuth.ClientSecret
	changes.SecretChanged(app.i18n.T("activityLog.field.otherSettings"), otherChanged || beforeOAuth != afterOAuth)
}

// addWhatsAppConfigChanges adds changes to the access token and app secret of a WhatsApp inbox.
func addWhatsAppConfigChanges(app *App, changes *activitylog.Changes, beforeRaw, afterRaw json.RawMessage) {
	var before, after map[string]any
	if json.Unmarshal(beforeRaw, &before) != nil || json.Unmarshal(afterRaw, &after) != nil {
		changes.SecretChanged(app.i18n.T("activityLog.field.otherSettings"), !jsonEqual(beforeRaw, afterRaw))
		return
	}
	beforeToken, _ := before["access_token"].(string)
	afterToken, _ := after["access_token"].(string)
	changes.Secret(app.i18n.T("globals.terms.accessToken"), beforeToken, afterToken)
	beforeSecret, _ := before["app_secret"].(string)
	afterSecret, _ := after["app_secret"].(string)
	changes.Secret(app.i18n.T("globals.terms.appSecret"), beforeSecret, afterSecret)
	for _, key := range []string{"access_token", "app_secret"} {
		delete(before, key)
		delete(after, key)
	}
	changes.SecretChanged(app.i18n.T("activityLog.field.otherSettings"), !reflect.DeepEqual(before, after))
}
