package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	almodels "github.com/abhinavxd/libredesk/internal/activity_log/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	smodels "github.com/abhinavxd/libredesk/internal/sla/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// handleGetSLAs returns all SLAs.
func handleGetSLAs(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
	)
	slas, err := app.sla.GetAll()
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, err.Error(), nil, "")
	}
	return r.SendEnvelope(slas)
}

// handleGetSLA returns the SLA with the given ID.
func handleGetSLA(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
	)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}

	sla, err := app.sla.Get(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(sla)
}

// handleCreateSLA creates a new SLA.
func handleCreateSLA(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		sla smodels.SLAPolicy
	)

	if err := r.Decode(&sla, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), err.Error(), envelope.InputError)
	}

	if err := validateSLA(app, &sla); err != nil {
		return sendErrorEnvelope(r, err)
	}

	createdSLA, err := app.sla.Create(sla.Name, sla.Description, sla.FirstResponseTime, sla.ResolutionTime, sla.NextResponseTime, sla.Notifications)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	return r.SendEnvelope(createdSLA)
}

// handleUpdateSLA updates the SLA with the given ID.
func handleUpdateSLA(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		sla smodels.SLAPolicy
	)

	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}

	if err := r.Decode(&sla, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), err.Error(), envelope.InputError)
	}

	if err := validateSLA(app, &sla); err != nil {
		return sendErrorEnvelope(r, err)
	}

	before, err := app.sla.Get(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	updatedSLA, err := app.sla.Update(id, sla.Name, sla.Description, sla.FirstResponseTime, sla.ResolutionTime, sla.NextResponseTime, sla.Notifications)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	logSLAChanges(r, before, updatedSLA)

	return r.SendEnvelope(updatedSLA)
}

// handleDeleteSLA deletes the SLA with the given ID.
func handleDeleteSLA(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
	)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}

	name, err := app.sla.Delete(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	app.activityLog.Record(almodels.SLADeleted, activityActor(r), almodels.TargetSLA, id, "activityLog.slaDeleted",
		"name", name,
		"id", fmt.Sprintf("#%d", id))

	return r.SendEnvelope(true)
}

// validateSLA validates the SLA policy and returns an envelope.Error if any validation fails.
func validateSLA(app *App, sla *smodels.SLAPolicy) error {
	if sla.Name == "" {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "`name`"), nil)
	}
	if sla.FirstResponseTime.String == "" && sla.NextResponseTime.String == "" && sla.ResolutionTime.String == "" {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "At least one of `first_response_time`, `next_response_time`, or `resolution_time` must be provided."), nil)
	}

	// Validate notifications if any.
	for _, n := range sla.Notifications {
		if n.Type == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "`type`"), nil)
		}
		if n.TimeDelayType == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "`time_delay_type`"), nil)
		}
		if n.Metric == "" {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "`metric`"), nil)
		}
		if n.TimeDelayType != "immediately" {
			if n.TimeDelay == "" {
				return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "`time_delay`"), nil)
			}
			// Validate time delay duration.
			td, err := time.ParseDuration(n.TimeDelay)
			if err != nil {
				return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidDuration"), nil)
			}
			if td.Minutes() < 1 {
				return envelope.NewError(envelope.InputError, app.i18n.T("sla.minimumDurationOneMinute"), nil)
			}
		}
		if len(n.Recipients) == 0 {
			return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.empty", "name", "`recipients`"), nil)
		}
	}

	// Validate first response time duration string if not empty.
	if sla.FirstResponseTime.String != "" {
		frt, err := time.ParseDuration(sla.FirstResponseTime.String)
		if err != nil {
			return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidDuration"), nil)
		}
		if frt.Minutes() < 1 {
			return envelope.NewError(envelope.InputError, app.i18n.T("sla.minimumDurationOneMinute"), nil)
		}
	}

	// Validate resolution time duration string if not empty.
	if sla.ResolutionTime.String != "" {
		rt, err := time.ParseDuration(sla.ResolutionTime.String)
		if err != nil {
			return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidDuration"), nil)
		}
		if rt.Minutes() < 1 {
			return envelope.NewError(envelope.InputError, app.i18n.T("sla.minimumDurationOneMinute"), nil)
		}
		// Compare with first response time if both are present.
		if sla.FirstResponseTime.String != "" {
			frt, _ := time.ParseDuration(sla.FirstResponseTime.String)
			if frt > rt {
				return envelope.NewError(envelope.InputError, app.i18n.T("sla.firstResponseTimeAfterResolution"), nil)
			}
		}
	}

	// Validate next response time duration string if not empty.
	if sla.NextResponseTime.String != "" {
		nrt, err := time.ParseDuration(sla.NextResponseTime.String)
		if err != nil {
			return envelope.NewError(envelope.InputError, app.i18n.T("validation.invalidDuration"), nil)
		}
		if nrt.Minutes() < 1 {
			return envelope.NewError(envelope.InputError, app.i18n.T("sla.minimumDurationOneMinute"), nil)
		}
	}

	return nil
}

// logSLAChanges records the targets and breach alerts that differ between two versions of an SLA policy.
func logSLAChanges(r *fastglue.Request, before, after smodels.SLAPolicy) {
	var (
		app     = r.Context.(*App)
		changes = app.activityLog.NewChanges()
	)
	changes.Value(app.i18n.T("globals.terms.name"), before.Name, after.Name)
	changes.Secret(app.i18n.T("globals.terms.description"), before.Description, after.Description)
	changes.Value(app.i18n.T("admin.sla.firstResponseTime"), before.FirstResponseTime.String, after.FirstResponseTime.String)
	changes.Value(app.i18n.T("admin.sla.nextResponseTime"), before.NextResponseTime.String, after.NextResponseTime.String)
	changes.Value(app.i18n.T("admin.sla.resolutionTime"), before.ResolutionTime.String, after.ResolutionTime.String)
	changes.List(app.i18n.Tc("globals.terms.notification", 2), describeSLANotifications(before.Notifications), describeSLANotifications(after.Notifications))
	if changes.Empty() {
		return
	}
	app.activityLog.Record(almodels.SLAUpdated, activityActor(r), almodels.TargetSLA, after.ID, "activityLog.slaUpdated",
		"name", after.Name,
		"id", fmt.Sprintf("#%d", after.ID),
		"changes", changes.String())
}

// describeSLANotifications renders each alert as "type metric delay_type delay recipients".
func describeSLANotifications(notifications smodels.SlaNotifications) []string {
	out := make([]string, 0, len(notifications))
	for _, n := range notifications {
		parts := []string{n.Type, n.Metric, n.TimeDelayType, n.TimeDelay, strings.Join(n.Recipients, ", ")}
		out = append(out, strings.Join(strings.Fields(strings.Join(parts, " ")), " "))
	}
	return out
}
