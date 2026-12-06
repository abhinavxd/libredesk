package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/report"
	rmodels "github.com/abhinavxd/libredesk/internal/report/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

const whatsAppRatesSetting = "whatsapp.rates"

// whatsAppRates reads the configured price per message; unset rates price everything at zero.
func whatsAppRates(app *App) rmodels.WhatsAppRates {
	rates := rmodels.WhatsAppRates{Currency: "USD"}
	b, err := app.setting.Get(whatsAppRatesSetting)
	if err != nil || len(b) == 0 {
		return rates
	}
	if err := json.Unmarshal(b, &rates); err != nil {
		app.lo.Error("error reading whatsapp rates", "error", err)
	}
	if rates.Currency == "" {
		rates.Currency = "USD"
	}
	return rates
}

func handleGetWhatsAppRates(r *fastglue.Request) error {
	return r.SendEnvelope(whatsAppRates(r.Context.(*App)))
}

func handleUpdateWhatsAppRates(r *fastglue.Request) error {
	app := r.Context.(*App)
	var rates rmodels.WhatsAppRates
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &rates); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}
	if !report.ValidateWhatsAppRates(&rates) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("report.whatsappCosts.error.invalidRates"), nil, envelope.InputError)
	}
	if err := app.setting.Update(map[string]any{whatsAppRatesSetting: rates}); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(rates)
}

// handleWhatsAppCosts estimates what Meta charges for the WhatsApp messages sent over the last days.
func handleWhatsAppCosts(r *fastglue.Request) error {
	var (
		app        = r.Context.(*App)
		args       = r.RequestCtx.QueryArgs()
		days, _    = strconv.Atoi(string(args.Peek("days")))
		inboxID, _ = strconv.Atoi(string(args.Peek("inbox_id")))
	)
	rep, err := app.report.GetWhatsAppCosts(days, inboxID, app.setting.GetAppTimezone(), whatsAppRates(app))
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if string(args.Peek("format")) != "csv" {
		return r.SendEnvelope(rep)
	}

	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"inbox_id", "inbox", "category", "messages", "billable", "rate", "estimated_cost", "currency"})
	for _, row := range rep.Inboxes {
		_ = w.Write([]string{
			strconv.Itoa(row.InboxID), csvSafe(row.InboxName), csvSafe(row.Category), strconv.Itoa(row.Messages),
			strconv.Itoa(row.Billable), strconv.FormatFloat(rep.Rates.For(row.Category), 'f', -1, 64),
			strconv.FormatFloat(row.Cost, 'f', 4, 64), rep.Currency,
		})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		app.lo.Error("error writing whatsapp costs csv", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
	}
	if days < 0 {
		days = 0
	}
	r.RequestCtx.Response.Header.Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="libredesk-whatsapp-costs-%dd-%s.csv"`, days, time.Now().Format("20060102")))
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	r.RequestCtx.SetContentType("text/csv; charset=utf-8")
	r.RequestCtx.SetBody(buf.Bytes())
	return nil
}
