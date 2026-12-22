package main

import (
	"encoding/json"
	"net/mail"
	"strconv"
	"strings"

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

	if err := app.setting.Update(req); err != nil {
		return sendErrorEnvelope(r, err)
	}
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
