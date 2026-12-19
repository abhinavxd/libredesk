package main

import (
	activitylog "github.com/abhinavxd/libredesk/internal/activity_log"
	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/httputil"
	"github.com/zerodha/fastglue"
)

// handleGetActivityLogs returns activity logs from the database.
func handleGetActivityLogs(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		order   = string(r.RequestCtx.QueryArgs().Peek("order"))
		orderBy = string(r.RequestCtx.QueryArgs().Peek("order_by"))
		filters = string(r.RequestCtx.QueryArgs().Peek("filters"))
		total   = 0
	)
	page, pageSize := getPagination(r)
	logs, err := app.activityLog.GetAll(order, orderBy, filters, page, pageSize, app.setting.GetAppTimezone())
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if len(logs) > 0 {
		total = logs[0].Total
	}
	return r.SendEnvelope(envelope.PageResults{
		Results:    logs,
		Total:      total,
		PerPage:    pageSize,
		TotalPages: (total + pageSize - 1) / pageSize,
		Page:       page,
	})

}

// activityActor returns the logged-in agent and the client IP to record on an activity log entry.
func activityActor(r *fastglue.Request) activitylog.Actor {
	var (
		app      = r.Context.(*App)
		auser, _ = r.RequestCtx.UserValue("user").(amodels.User)
	)
	return activitylog.Actor{
		ID:    auser.ID,
		Email: auser.Email,
		IP:    httputil.ClientIP(r.RequestCtx, app.clientIPHeader),
	}
}
