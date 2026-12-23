package main

import (
	"encoding/json"
	"net/mail"
	"strconv"
	"strings"

	almodels "github.com/abhinavxd/libredesk/internal/activity_log/models"
	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/httputil"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/setting/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

type portalHelpCenterOption struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	IsActive bool   `json:"is_active"`
}

// handleGetGeneralSettings fetches general settings, this endpoint is not behind auth as it has no sensitive data and is required for the app to function.
func handleGetGeneralSettings(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
	)
	out, err := app.setting.GetByPrefix("app")
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	// Unmarshal to set the app.update to the settings, so the frontend can show that an update is available.
	var settings map[string]interface{}
	if err := json.Unmarshal(out, &settings); err != nil {
		app.lo.Error("error unmarshalling settings", "err", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	// Set the app.update to the settings, adding `app` prefix to the key to match the settings structure in db.
	settings["app.update"] = app.update
	// Set app version.
	settings["app.version"] = versionString
	// Set restart required flag.
	settings["app.restart_required"] = app.restartRequired
	return r.SendEnvelope(settings)
}

// handleUpdateGeneralSettings updates general settings.
func handleUpdateGeneralSettings(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req = models.General{}
	)

	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}

	// Trim whitespace from string fields.
	req.SiteName = strings.TrimSpace(req.SiteName)
	req.FaviconURL = strings.TrimSpace(req.FaviconURL)
	req.LogoURL = strings.TrimSpace(req.LogoURL)
	req.Timezone = strings.TrimSpace(req.Timezone)
	if req.Timezone != "" && !stringutil.IsValidTimezone(req.Timezone) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid timezone.", nil, envelope.InputError)
	}
	// Trim whitespace and trailing slash from root URL.
	req.RootURL = strings.TrimRight(strings.TrimSpace(req.RootURL), "/")
	if !httputil.IsValidHTTPURL(req.RootURL) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("admin.general.rootURL.valid"), nil, envelope.InputError)
	}

	app.Lock()
	oldLang := ko.String("app.lang")
	oldRootURL := ko.String("app.root_url")
	app.Unlock()

	var before models.General
	out, err := app.setting.GetByPrefix("app")
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := json.Unmarshal(out, &before); err != nil {
		app.lo.Error("error decoding general settings", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}

	if err := app.setting.Update(req); err != nil {
		return sendErrorEnvelope(r, err)
	}

	logGeneralSettingsChanges(r, before, req)
	// Reload the settings and templates.
	if err := reloadSettings(app); err != nil {
		app.lo.Error("error reloading settings", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}

	// Check if language changed and reload i18n if needed.
	app.Lock()
	newLang := ko.String("app.lang")
	if oldLang != newLang {
		app.lo.Info("language changed, reloading i18n", "old_lang", oldLang, "new_lang", newLang)
		app.i18n = initI18n(app.fs)
		if app.portalForm != nil {
			app.portalForm.SetI18n(app.i18n)
		}
		app.lo.Info("reloaded i18n", "old_lang", oldLang, "new_lang", newLang)
	}
	app.Unlock()

	if err := reloadTemplates(app); err != nil {
		app.lo.Error("error reloading templates", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}

	if strings.TrimRight(oldRootURL, "/") != req.RootURL {
		go reconcileWhatsAppRootURL(app)
	}

	return r.SendEnvelope(true)
}

// handleGetSecuritySettings returns the agent sign-in security settings.
func handleGetSecuritySettings(r *fastglue.Request) error {
	app := r.Context.(*App)
	return r.SendEnvelope(models.Security{RequireTwoFactor: app.requireTwoFactor.Load()})
}

// handleUpdateSecuritySettings saves the agent sign-in security settings.
func handleUpdateSecuritySettings(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		req   = models.Security{}
	)
	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}

	wasRequired := app.requireTwoFactor.Load()
	// The admin turning on required two-factor must already use it, so the change cannot sign them out.
	turningOn := req.RequireTwoFactor && !wasRequired
	if turningOn {
		status, err := app.twoFactor.Status(auser.ID)
		if err != nil {
			return sendErrorEnvelope(r, err)
		}
		if !status.Enabled {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("twoFactor.enableBeforeRequiring"), nil, envelope.InputError)
		}
		// Leave the requirement off if signout fails so the next save retries it.
		if err := signOutAgentsWithoutTwoFactor(app, r); err != nil {
			return sendErrorEnvelope(r, err)
		}
	}

	if err := app.setting.Update(req); err != nil {
		return sendErrorEnvelope(r, err)
	}
	// Only a security save can change the running policy. A general settings reload may hold an older value.
	app.requireTwoFactor.Store(req.RequireTwoFactor)

	if turningOn {
		app.lo.Info("two-factor authentication required for agents", "admin_id", auser.ID)
	}
	if wasRequired && !req.RequireTwoFactor {
		app.lo.Info("two-factor authentication no longer required for agents", "admin_id", auser.ID)
	}
	return r.SendEnvelope(req)
}

// handleGetEmailNotificationSettings fetches email notification settings.
func handleGetEmailNotificationSettings(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		notif = models.EmailNotification{}
	)

	out, err := app.setting.GetByPrefix("notification.email")
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	// Unmarshal and filter out password.
	if err := json.Unmarshal(out, &notif); err != nil {
		app.lo.Error("error decoding notification settings", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	if notif.Password != "" {
		notif.Password = strings.Repeat(stringutil.PasswordDummy, 10)
	}
	return r.SendEnvelope(notif)
}

// handleUpdateEmailNotificationSettings updates email notification settings.
func handleUpdateEmailNotificationSettings(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req = models.EmailNotification{}
		cur = models.EmailNotification{}
	)

	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}

	// Trim whitespace from string fields (Password intentionally NOT trimmed).
	req.Host = strings.TrimSpace(req.Host)
	req.Username = strings.TrimSpace(req.Username)
	req.EmailAddress = strings.TrimSpace(req.EmailAddress)
	req.HelloHostname = strings.TrimSpace(req.HelloHostname)
	req.IdleTimeout = strings.TrimSpace(req.IdleTimeout)
	req.WaitTimeout = strings.TrimSpace(req.WaitTimeout)

	out, err := app.setting.GetByPrefix("notification.email")
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if err := json.Unmarshal(out, &cur); err != nil {
		app.lo.Error("error decoding notification settings", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}

	// Make sure it's a valid from email address.
	if _, err := mail.ParseAddress(req.EmailAddress); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("validation.invalidFromAddress"), nil, envelope.InputError)
	}

	// Retain current password if not changed.
	if req.Password == "" {
		req.Password = cur.Password
	}

	if err := app.setting.Update(req); err != nil {
		return sendErrorEnvelope(r, err)
	}

	logEmailNotificationSettingsChanges(r, cur, req)

	// Email notification settings require app restart to take effect.
	app.Lock()
	app.restartRequired = true
	app.Unlock()

	return r.SendEnvelope(true)
}

func handleGetPortalSettings(r *fastglue.Request) error {
	var (
		app    = r.Context.(*App)
		portal = models.Portal{}
	)
	out, err := app.setting.GetByPrefix("portal")
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := json.Unmarshal(out, &portal); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	portal.MaxAttachments, portal.MaxAttachmentSizeMB = portalAttachmentLimits(app.consts.Load().(*constants))
	return r.SendEnvelope(portal)
}

// handleGetPortalHelpCenters lists selector values without exposing help center configuration.
func handleGetPortalHelpCenters(r *fastglue.Request) error {
	app := r.Context.(*App)
	helpCenters, err := app.helpcenter.GetAllHelpCenters()
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	options := make([]portalHelpCenterOption, 0, len(helpCenters))
	for _, hc := range helpCenters {
		options = append(options, portalHelpCenterOption{ID: hc.ID, Name: hc.Name, IsActive: hc.IsActive})
	}
	return r.SendEnvelope(options)
}

func handleUpdatePortalSettings(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req = models.Portal{}
	)
	if err := r.Decode(&req, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
	}
	if req.MaxAttachments < 1 || req.MaxAttachments > portalMaxAttachments {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("validation.minmaxNumber", "min", "1", "max", strconv.Itoa(portalMaxAttachments)), nil /** data **/, envelope.InputError)
	}
	maxSizeMB := app.consts.Load().(*constants).MaxFileUploadSizeMB
	if req.MaxAttachmentSizeMB < 1 || req.MaxAttachmentSizeMB > maxSizeMB {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("validation.minmaxNumber", "min", "1", "max", strconv.Itoa(maxSizeMB)), nil /** data **/, envelope.InputError)
	}

	req.StatusInProgress = strings.TrimSpace(req.StatusInProgress)
	req.StatusAwaitingReply = strings.TrimSpace(req.StatusAwaitingReply)
	req.StatusResolved = strings.TrimSpace(req.StatusResolved)
	req.ReplyTimeMessage = strings.TrimSpace(req.ReplyTimeMessage)

	// A disabled inbox or deleted help center must not stop an admin from turning the portal off.
	if req.Enabled && req.InboxID != 0 {
		inboxRecord, err := app.inbox.GetDBRecord(req.InboxID)
		if err != nil || !inboxRecord.Enabled || inboxRecord.Channel != inbox.ChannelEmail {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("portal.invalidInbox"), nil, envelope.InputError)
		}
	}
	needsArticleHelpCenter := req.Enabled && req.InboxID > 0 && req.TicketsFromArticleOnly
	if req.HelpCenterID == 0 && needsArticleHelpCenter {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("admin.portal.activeHelpCenterRequired"), nil, envelope.InputError)
	}
	if req.Enabled && req.HelpCenterID != 0 {
		hc, err := app.helpcenter.GetHelpCenterByID(req.HelpCenterID)
		if err != nil {
			return sendErrorEnvelope(r, err)
		}
		if needsArticleHelpCenter && !hc.IsActive {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("admin.portal.activeHelpCenterRequired"), nil, envelope.InputError)
		}
	}

	if err := app.setting.Update(req); err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := reloadSettings(app); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	return r.SendEnvelope(true)
}

// logGeneralSettingsChanges records the general settings that change how the app behaves. Site name, logo and favicon are left out.
func logGeneralSettingsChanges(r *fastglue.Request, before, after models.General) {
	var (
		app     = r.Context.(*App)
		changes = app.activityLog.NewChanges()
	)
	changes.URL(app.i18n.T("globals.terms.rootURL"), before.RootURL, after.RootURL)
	changes.Value(app.i18n.T("globals.terms.language"), before.Lang, after.Lang)
	changes.Value(app.i18n.T("globals.terms.timezone"), before.Timezone, after.Timezone)
	changes.Value(app.i18n.T("globals.terms.businessHour"), before.BusinessHoursID, after.BusinessHoursID)
	changes.Int(app.i18n.T("admin.general.maxAllowedFileUploadSize"), before.MaxFileUploadSize, after.MaxFileUploadSize)
	changes.List(app.i18n.T("admin.general.allowedFileUploadExtensions"), before.AllowedFileUploadExtensions, after.AllowedFileUploadExtensions)
	changes.Bool(app.i18n.T("admin.general.blockAssignAwayReassigning"), before.BlockAssignAwayReassigning, after.BlockAssignAwayReassigning)
	changes.Bool(app.i18n.T("admin.general.showConversationSubject"), before.ShowConversationSubject, after.ShowConversationSubject)
	if changes.Empty() {
		return
	}
	app.activityLog.Record(almodels.SettingsUpdated, activityActor(r), almodels.TargetSetting, 0 /** target_model_id **/, "activityLog.generalSettingsUpdated",
		"changes", changes.String())
}

// logEmailNotificationSettingsChanges records the SMTP server and sender settings that differ, without writing the password.
func logEmailNotificationSettingsChanges(r *fastglue.Request, before, after models.EmailNotification) {
	var (
		app     = r.Context.(*App)
		changes = app.activityLog.NewChanges()
	)
	changes.Bool(app.i18n.T("globals.terms.enabled"), before.Enabled, after.Enabled)
	changes.Value(app.i18n.T("globals.terms.host"), before.Host, after.Host)
	changes.Int(app.i18n.T("globals.terms.port"), before.Port, after.Port)
	changes.Value(app.i18n.T("globals.terms.username"), before.Username, after.Username)
	changes.Secret(app.i18n.T("globals.terms.password"), before.Password, after.Password)
	changes.Value(app.i18n.T("globals.terms.fromEmailAddress"), before.EmailAddress, after.EmailAddress)
	changes.Value(app.i18n.T("globals.terms.tls"), before.TLSType, after.TLSType)
	changes.Bool(app.i18n.T("admin.inbox.skipTLSVerification"), before.TLSSkipVerify, after.TLSSkipVerify)
	changes.Value(app.i18n.T("admin.inbox.authProtocol"), before.AuthProtocol, after.AuthProtocol)
	changes.Value(app.i18n.T("admin.inbox.heloHostname"), before.HelloHostname, after.HelloHostname)
	changes.Int(app.i18n.T("admin.inbox.maxConnections"), before.MaxConns, after.MaxConns)
	changes.Int(app.i18n.T("admin.inbox.maxRetries"), before.MaxMsgRetries, after.MaxMsgRetries)
	changes.Value(app.i18n.T("admin.inbox.idleTimeout"), before.IdleTimeout, after.IdleTimeout)
	changes.Value(app.i18n.T("admin.inbox.waitTimeout"), before.WaitTimeout, after.WaitTimeout)
	if changes.Empty() {
		return
	}
	app.activityLog.Record(almodels.SettingsUpdated, activityActor(r), almodels.TargetSetting, 0 /** target_model_id **/, "activityLog.emailNotificationSettingsUpdated",
		"changes", changes.String())
}
