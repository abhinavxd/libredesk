package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	almodels "github.com/abhinavxd/libredesk/internal/activity_log/models"
	businessHours "github.com/abhinavxd/libredesk/internal/business_hours"
	models "github.com/abhinavxd/libredesk/internal/business_hours/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// handleGetBusinessHours returns all business hours.
func handleGetBusinessHours(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
	)
	businessHours, err := app.businessHours.GetAll()
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, err.Error(), nil, "")
	}
	return r.SendEnvelope(businessHours)
}

// handleGetBusinessHour returns the business hour with the given id.
func handleGetBusinessHour(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
	)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	businessHour, err := app.businessHours.Get(id)
	if err != nil {
		if err == businessHours.ErrBusinessHoursNotFound {
			return r.SendErrorEnvelope(fasthttp.StatusNotFound, err.Error(), nil, envelope.NotFoundError)
		}
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, "")
	}
	return r.SendEnvelope(businessHour)
}

// handleCreateBusinessHours creates a new business hour.
func handleCreateBusinessHours(r *fastglue.Request) error {
	var (
		app           = r.Context.(*App)
		businessHours = models.BusinessHours{}
	)
	if err := r.Decode(&businessHours, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	if businessHours.Name == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("globals.messages.empty", "name", "`name`"), nil, envelope.InputError)
	}

	createdBusinessHours, err := app.businessHours.Create(businessHours.Name, businessHours.Description, businessHours.IsAlwaysOpen, businessHours.Hours, businessHours.Holidays)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	return r.SendEnvelope(createdBusinessHours)
}

// handleDeleteBusinessHour deletes the business hour with the given id.
func handleDeleteBusinessHour(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
	)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	if err = app.businessHours.Delete(id); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleUpdateBusinessHours updates the business hour with the given id.
func handleUpdateBusinessHours(r *fastglue.Request) error {
	var (
		app           = r.Context.(*App)
		businessHours = models.BusinessHours{}
	)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	if err := r.Decode(&businessHours, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), err.Error(), envelope.InputError)
	}
	if businessHours.Name == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	before, err := app.businessHours.Get(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	updatedBusinessHours, err := app.businessHours.Update(id, businessHours.Name, businessHours.Description, businessHours.IsAlwaysOpen, businessHours.Hours, businessHours.Holidays)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	logBusinessHoursChanges(r, before, updatedBusinessHours)
	return r.SendEnvelope(updatedBusinessHours)
}

// logBusinessHoursChanges records the working days and holidays that differ between two versions of business hours.
func logBusinessHoursChanges(r *fastglue.Request, before, after models.BusinessHours) {
	var (
		app     = r.Context.(*App)
		changes = app.activityLog.NewChanges()
	)
	changes.Value(app.i18n.T("globals.terms.name"), before.Name, after.Name)
	changes.Secret(app.i18n.T("globals.terms.description"), before.Description.String, after.Description.String)
	changes.Bool(app.i18n.T("admin.businessHours.alwaysOpen24x7"), before.IsAlwaysOpen, after.IsAlwaysOpen)
	changes.List(app.i18n.Tc("globals.terms.hour", 2), describeWorkingHours(before.Hours), describeWorkingHours(after.Hours))
	changes.List(app.i18n.Tc("globals.terms.holiday", 2), describeHolidays(before.Holidays), describeHolidays(after.Holidays))
	if changes.Empty() {
		return
	}
	app.activityLog.Record(almodels.BusinessHoursUpdated, activityActor(r), almodels.TargetBusinessHours, after.ID, "activityLog.businessHoursUpdated",
		"name", after.Name,
		"id", fmt.Sprintf("#%d", after.ID),
		"changes", changes.String())
}

// describeWorkingHours renders each working day as "Day open-close", sorted by day name.
func describeWorkingHours(raw []byte) []string {
	var hours map[string]models.WorkingHours
	if err := json.Unmarshal(raw, &hours); err != nil {
		return nil
	}
	out := make([]string, 0, len(hours))
	for day, h := range hours {
		out = append(out, fmt.Sprintf("%s %s-%s", day, h.Open, h.Close))
	}
	slices.Sort(out)
	return out
}

// describeHolidays renders each holiday as "name (date)".
func describeHolidays(raw []byte) []string {
	var holidays []models.Holiday
	if err := json.Unmarshal(raw, &holidays); err != nil {
		return nil
	}
	out := make([]string, 0, len(holidays))
	for _, h := range holidays {
		out = append(out, fmt.Sprintf("%s (%s)", h.Name, h.Date))
	}
	return out
}
