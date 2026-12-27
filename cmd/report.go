package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	authzmodels "github.com/abhinavxd/libredesk/internal/authz/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/report"
	rmodels "github.com/abhinavxd/libredesk/internal/report/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// handleReportMetrics returns totals, trends and a breakdown for the requested metrics.
func handleReportMetrics(r *fastglue.Request) error {
	app := r.Context.(*App)
	query, _, err := reportAccess(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	report, err := app.report.Metrics(r.RequestCtx, query)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(report)
}

// handleReportConversations lists the conversations behind a metric, as JSON or as a CSV file.
func handleReportConversations(r *fastglue.Request) error {
	query, user, err := reportAccess(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return sendReportConversations(r, query, user)
}

// handleReportLive returns the unresolved work right now.
func handleReportLive(r *fastglue.Request) error {
	app := r.Context.(*App)
	query, _, err := reportAccess(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	live, err := app.report.Live(r.RequestCtx, query)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(live)
}

func handleReportHelpCenter(r *fastglue.Request) error {
	app := r.Context.(*App)
	helpCenterID, _ := strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("help_center_id")))
	report, err := app.report.HelpCenter(r.RequestCtx, reportQuery(r), helpCenterID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(report)
}

// handleReportAgent returns one agent's report, the same one the agent sees.
func handleReportAgent(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id <= 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	query, user, err := reportAccess(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	// A lead sees the work done in their own teams, also of someone who has left them.
	if slices.Contains(user.Permissions, authzmodels.PermReportsManage) {
		query.TeamIDs = nil
	}
	report, err := app.report.Personal(r.RequestCtx, query, id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(report)
}

// handleMyReport returns the signed-in agent's own numbers.
func handleMyReport(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
	)
	user, err := app.user.GetAgent(auser.ID, "" /** email **/)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	query := reportQuery(r)
	if err := app.report.CheckWords(query, user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	query.TeamIDs = nil
	report, err := app.report.Personal(r.RequestCtx, query, auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(report)
}

// handleMyReportConversations lists the conversations behind one of the signed-in agent's own numbers.
func handleMyReportConversations(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		query = reportQuery(r)
	)
	user, err := app.user.GetAgent(auser.ID, "" /** email **/)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.report.CheckWords(query, user); err != nil {
		return sendErrorEnvelope(r, err)
	}
	query.AgentIDs, query.TeamIDs = []int{auser.ID}, nil
	return sendReportConversations(r, query, user)
}

// sendReportConversations writes one page of conversations, or every row up to the export limit as CSV.
func sendReportConversations(r *fastglue.Request, query rmodels.Query, user umodels.User) error {
	var (
		app    = r.Context.(*App)
		export = string(r.RequestCtx.QueryArgs().Peek("format")) == "csv"
	)
	if export {
		query.Page, query.PageSize = 1, report.MaxExportRows
	}
	list, err := app.report.Conversations(r.RequestCtx, query, user)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if !export {
		return r.SendEnvelope(list)
	}
	content, err := report.WriteCSV(report.ConversationRows(list, query.Timezone))
	if err != nil {
		app.lo.Error("error writing report CSV", "error", err)
		return sendErrorEnvelope(r, err)
	}
	r.RequestCtx.Response.Header.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="conversations-%s-to-%s.csv"`, query.From, query.To))
	return r.SendBytes(fasthttp.StatusOK, "text/csv; charset=utf-8", content)
}

// reportAccess returns the request's query, limited to what the agent may see, and the agent.
func reportAccess(r *fastglue.Request) (rmodels.Query, umodels.User, error) {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
		query = reportQuery(r)
	)
	user, err := app.user.GetAgent(auser.ID, "" /** email **/)
	if err != nil {
		return query, user, err
	}
	query, err = app.report.Limit(query, user)
	return query, user, err
}

// reportQuery reads the report filters shared by every report endpoint.
func reportQuery(r *fastglue.Request) rmodels.Query {
	var (
		app  = r.Context.(*App)
		args = r.RequestCtx.QueryArgs()
		text = func(name string) string { return strings.TrimSpace(string(args.Peek(name))) }
		list = func(name string) []string {
			return slices.DeleteFunc(strings.Split(text(name), ","), func(v string) bool { return v == "" })
		}
		ids = func(name string) []int {
			var out []int
			for _, value := range list(name) {
				if id, err := strconv.Atoi(value); err == nil && id >= 0 {
					out = append(out, id)
				}
			}
			return out
		}
	)
	page, pageSize := getPagination(r)
	return rmodels.Query{
		Metrics: list("metrics"), From: text("from"), To: text("to"), Timezone: app.setting.GetAppTimezone(),
		Compare: args.GetBool("compare"), Bucket: text("bucket"), Group: text("group"), GroupID: text("group_id"), At: text("at"), BusinessHours: args.GetBool("business_hours"),
		AgentIDs: ids("agent_ids"), TeamIDs: ids("team_ids"), InboxIDs: ids("inbox_ids"), TagIDs: ids("tag_ids"), PriorityIDs: ids("priority_ids"), Channels: list("channels"), Words: list("words"),
		Page: page, PageSize: pageSize,
	}
}

// handleOverviewCounts retrieves general dashboard counts for all users.
func handleOverviewCounts(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
	)
	counts, err := app.report.GetOverViewCounts()
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(counts)
}

// handleOverviewCharts retrieves general dashboard chart data.
func handleOverviewCharts(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		days, _ = strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("days")))
	)
	charts, err := app.report.GetOverviewChart(days, app.setting.GetAppTimezone())
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(charts)
}

// handleOverviewSLA retrieves SLA data for the dashboard.
func handleOverviewSLA(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		days, _ = strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("days")))
	)
	sla, err := app.report.GetOverviewSLA(days, app.setting.GetAppTimezone())
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(sla)
}

// handleOverviewCSAT retrieves CSAT metrics for the dashboard.
func handleOverviewCSAT(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		days, _ = strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("days")))
	)
	csat, err := app.report.GetOverviewCSAT(days, app.setting.GetAppTimezone())
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(csat)
}

// handleOverviewMessageVolume retrieves message volume metrics for the dashboard.
func handleOverviewMessageVolume(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		days, _ = strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("days")))
	)
	volume, err := app.report.GetOverviewMessageVolume(days, app.setting.GetAppTimezone())
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(volume)
}

// handleOverviewTagDistribution retrieves tag distribution metrics for the dashboard.
func handleOverviewTagDistribution(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		days, _ = strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("days")))
	)
	tags, err := app.report.GetOverviewTagDistribution(days, app.setting.GetAppTimezone())
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(tags)
}
