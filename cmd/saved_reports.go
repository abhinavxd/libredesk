package main

import (
	"strconv"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	rmodels "github.com/abhinavxd/libredesk/internal/report/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/zerodha/fastglue"
)

type sendReportReq struct {
	WithSummary bool `json:"with_summary"`
}

// handleGetSavedReports returns the saved reports the agent may open.
func handleGetSavedReports(r *fastglue.Request) error {
	app := r.Context.(*App)
	user, err := reportReader(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	reports, err := app.report.SavedReports(r.RequestCtx, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(reports)
}

func handleGetSavedReport(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, user, err := savedReportRequest(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	report, err := app.report.SavedReport(r.RequestCtx, id, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(report)
}

func handleCreateSavedReport(r *fastglue.Request) error {
	user, err := reportReader(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return saveReport(r, 0 /** id **/, user)
}

func handleUpdateSavedReport(r *fastglue.Request) error {
	id, user, err := savedReportRequest(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return saveReport(r, id, user)
}

func handleDeleteSavedReport(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, user, err := savedReportRequest(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.report.DeleteReport(r.RequestCtx, id, user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

func handleUpdateReportSchedule(r *fastglue.Request) error {
	var (
		app      = r.Context.(*App)
		schedule rmodels.Schedule
	)
	id, user, err := savedReportRequest(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := r.Decode(&schedule, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	report, err := app.report.SaveSchedule(r.RequestCtx, id, schedule, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(report)
}

func handleDeleteReportSchedule(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, user, err := savedReportRequest(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.report.DeleteSchedule(r.RequestCtx, id, user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleSendSavedReport emails a report to the signed-in agent now.
func handleSendSavedReport(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req sendReportReq
	)
	id, user, err := savedReportRequest(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	if err := app.report.SendReport(r.RequestCtx, id, req.WithSummary, user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// saveReport creates a report, or updates the one with the given ID, from the request's body.
func saveReport(r *fastglue.Request, id int, user umodels.User) error {
	var (
		app    = r.Context.(*App)
		report rmodels.SavedReport
	)
	if err := r.Decode(&report, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	report.ID = id
	saved, err := app.report.SaveReport(r.RequestCtx, report, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(saved)
}

// savedReportRequest returns the report ID in the URL and the agent, who needs access to reports.
func savedReportRequest(r *fastglue.Request) (int, umodels.User, error) {
	app := r.Context.(*App)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id <= 0 {
		return 0, umodels.User{}, envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	user, err := reportReader(r)
	return id, user, err
}

// reportReader returns the signed-in agent, or an error when they cannot see any report but their own.
func reportReader(r *fastglue.Request) (umodels.User, error) {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
	)
	user, err := app.user.GetAgent(auser.ID, "" /** email **/)
	if err != nil {
		return user, err
	}
	_, err = app.report.Limit(rmodels.Query{}, user)
	return user, err
}
