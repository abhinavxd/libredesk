package report

import (
	"sort"
	"strings"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/report/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
)

// MaxWhatsAppRate bounds a configured price per message, to catch a total typed in by mistake.
const MaxWhatsAppRate = 100

// ValidateWhatsAppRates normalizes the rates and rejects negative or absurd values.
func ValidateWhatsAppRates(r *models.WhatsAppRates) bool {
	r.Currency = strings.ToUpper(strings.TrimSpace(r.Currency))
	if len(r.Currency) != 3 {
		return false
	}
	for _, c := range r.Currency {
		if c < 'A' || c > 'Z' {
			return false
		}
	}
	for _, v := range []float64{r.Marketing, r.Utility, r.Authentication, r.Service} {
		if v < 0 || v > MaxWhatsAppRate || v != v {
			return false
		}
	}
	return true
}

// GetWhatsAppCosts adds up the outgoing WhatsApp messages Meta priced over the last days (0 is today),
// and estimates what they cost at the given rates.
func (m *Manager) GetWhatsAppCosts(days, inboxID int, timezone string, rates models.WhatsAppRates) (models.WhatsAppCostReport, error) {
	var rows []costRow
	if err := m.db.Select(&rows, m.q.GetWhatsAppCosts, stringutil.NormalizeTimezone(timezone), clampDays(days), inboxID); err != nil {
		m.lo.Error("error fetching whatsapp costs", "error", err)
		return models.WhatsAppCostReport{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return buildWhatsAppCostReport(rows, rates), nil
}

type costRow = struct {
	InboxID   int    `db:"inbox_id"`
	InboxName string `db:"inbox_name"`
	Day       string `db:"day"`
	Category  string `db:"category"`
	Messages  int    `db:"messages"`
	Billable  int    `db:"billable"`
}

func buildWhatsAppCostReport(rows []costRow, rates models.WhatsAppRates) models.WhatsAppCostReport {
	out := models.WhatsAppCostReport{
		Currency:   rates.Currency,
		Rates:      rates,
		Categories: []models.WhatsAppCostCategory{},
		Inboxes:    []models.WhatsAppCostInbox{},
		Days:       []models.WhatsAppCostDay{},
	}
	categories := map[string]*models.WhatsAppCostCategory{}
	type inboxKey struct {
		id       int
		category string
	}
	inboxes := map[inboxKey]*models.WhatsAppCostInbox{}
	days := map[string]*models.WhatsAppCostDay{}

	for _, r := range rows {
		cost := float64(r.Billable) * rates.For(r.Category)

		c := categories[r.Category]
		if c == nil {
			c = &models.WhatsAppCostCategory{Category: r.Category, Rate: rates.For(r.Category)}
			categories[r.Category] = c
		}
		c.Messages += r.Messages
		c.Billable += r.Billable
		c.Cost += cost

		k := inboxKey{r.InboxID, r.Category}
		ib := inboxes[k]
		if ib == nil {
			ib = &models.WhatsAppCostInbox{InboxID: r.InboxID, InboxName: r.InboxName, Category: r.Category}
			inboxes[k] = ib
		}
		ib.Messages += r.Messages
		ib.Billable += r.Billable
		ib.Cost += cost

		d := days[r.Day]
		if d == nil {
			d = &models.WhatsAppCostDay{Day: r.Day}
			days[r.Day] = d
		}
		d.Messages += r.Messages
		d.Billable += r.Billable
		d.Cost += cost

		out.Total.Messages += r.Messages
		out.Total.Billable += r.Billable
		out.Total.Cost += cost
	}

	for _, c := range categories {
		c.Cost = roundCost(c.Cost)
		out.Categories = append(out.Categories, *c)
	}
	sort.Slice(out.Categories, func(i, j int) bool {
		if out.Categories[i].Cost != out.Categories[j].Cost {
			return out.Categories[i].Cost > out.Categories[j].Cost
		}
		return out.Categories[i].Category < out.Categories[j].Category
	})
	for _, ib := range inboxes {
		ib.Cost = roundCost(ib.Cost)
		out.Inboxes = append(out.Inboxes, *ib)
	}
	sort.Slice(out.Inboxes, func(i, j int) bool {
		a, b := out.Inboxes[i], out.Inboxes[j]
		if a.InboxName != b.InboxName {
			return a.InboxName < b.InboxName
		}
		return a.Category < b.Category
	})
	for _, d := range days {
		d.Cost = roundCost(d.Cost)
		out.Days = append(out.Days, *d)
	}
	sort.Slice(out.Days, func(i, j int) bool { return out.Days[i].Day < out.Days[j].Day })
	out.Total.Cost = roundCost(out.Total.Cost)
	return out
}

// roundCost keeps four decimals: per-message rates are fractions of a cent.
func roundCost(v float64) float64 {
	if v < 0 {
		return -roundCost(-v)
	}
	return float64(int64(v*10000+0.5)) / 10000
}
