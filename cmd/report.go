package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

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

// handleOverviewHeatmap returns conversations created or resolved per day and hour.
func handleOverviewHeatmap(r *fastglue.Request) error {
	var (
		app        = r.Context.(*App)
		args       = r.RequestCtx.QueryArgs()
		metric     = string(args.Peek("metric"))
		days, _    = strconv.Atoi(string(args.Peek("days")))
		inboxID, _ = strconv.Atoi(string(args.Peek("inbox_id")))
	)
	cells, err := app.report.GetOverviewHeatmap(metric, days, inboxID, app.setting.GetAppTimezone())
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(cells)
}

// handleReportBreakdown returns conversation metrics per agent, team, inbox or tag, as JSON or,
// with format=csv, as a CSV file.
func handleReportBreakdown(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		args    = r.RequestCtx.QueryArgs()
		groupBy = string(args.Peek("group_by"))
		days, _ = strconv.Atoi(string(args.Peek("days")))
	)
	rows, err := app.report.GetBreakdown(groupBy, days, app.setting.GetAppTimezone())
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if string(args.Peek("format")) != "csv" {
		return r.SendEnvelope(rows)
	}

	var buf bytes.Buffer
	// A byte order mark lets spreadsheet apps read the file as UTF-8.
	buf.WriteString("\ufeff")
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{
		"id", "name", "conversations", "resolved", "open", "replies",
		"avg_first_response_seconds", "avg_resolution_seconds", "csat_average", "csat_responses",
	})
	for _, row := range rows {
		name := row.Name
		if row.ID == 0 {
			name = app.i18n.T("globals.terms.unassigned")
		}
		_ = w.Write([]string{
			strconv.FormatInt(row.ID, 10), csvSafe(name), strconv.Itoa(row.Conversations), strconv.Itoa(row.Resolved),
			strconv.Itoa(row.Open), strconv.Itoa(row.Replies), strconv.FormatInt(row.AvgFirstResponseSeconds, 10),
			strconv.FormatInt(row.AvgResolutionSeconds, 10), strconv.FormatFloat(row.CSATAverage, 'f', 2, 64),
			strconv.Itoa(row.CSATResponses),
		})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		app.lo.Error("error writing report csv", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
	}
	if days < 0 {
		days = 0
	}
	r.RequestCtx.Response.Header.Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="libredesk-%s-%dd-%s.csv"`, groupBy, days, time.Now().Format("20060102")))
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	r.RequestCtx.SetContentType("text/csv; charset=utf-8")
	r.RequestCtx.SetBody(buf.Bytes())
	return nil
}

// csvSafe keeps a spreadsheet from running a name as a formula (CSV injection).
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
