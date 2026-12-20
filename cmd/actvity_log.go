package main

import (
	"bytes"
	"encoding/json"
	"reflect"

	activitylog "github.com/abhinavxd/libredesk/internal/activity_log"
	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/httputil"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/zerodha/fastglue"
)

// handleGetActivityLogs returns activity logs from the database.
func handleGetActivityLogs(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		order   = string(r.RequestCtx.QueryArgs().Peek("order"))
		orderBy = string(r.RequestCtx.QueryArgs().Peek("order_by"))
		filters = string(r.RequestCtx.QueryArgs().Peek("filters"))
	)
	// The table displays timestamps in the browser timezone. API clients can omit it to use the workspace timezone.
	location := string(r.RequestCtx.QueryArgs().Peek("timezone"))
	if !stringutil.IsValidTimezone(location) {
		location = app.setting.GetAppTimezone()
	}
	page, pageSize := getPagination(r)
	logs, total, err := app.activityLog.GetAll(order, orderBy, filters, page, pageSize, location)
	if err != nil {
		return sendErrorEnvelope(r, err)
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

// jsonEqual reports whether two JSON documents hold the same data, ignoring key order and whitespace.
func jsonEqual(a, b []byte) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var av, bv any
	if err := json.Unmarshal(a, &av); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &bv); err != nil {
		return false
	}
	return reflect.DeepEqual(av, bv)
}
