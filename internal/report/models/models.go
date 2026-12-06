package models

import "strings"

type OverviewSLA struct {
	FirstResponseMetCount          int     `json:"first_response_met_count" db:"first_response_met_count"`
	FirstResponseBreachedCount     int     `json:"first_response_breached_count" db:"first_response_breached_count"`
	AvgFirstResponseTimeSec        float64 `json:"avg_first_response_time_sec" db:"avg_first_response_time_sec"`
	NextResponseMetCount           int     `json:"next_response_met_count" db:"next_response_met_count"`
	NextResponseBreachedCount      int     `json:"next_response_breached_count" db:"next_response_breached_count"`
	AvgNextResponseTimeSec         float64 `json:"avg_next_response_time_sec" db:"avg_next_response_time_sec"`
	ResolutionMetCount             int     `json:"resolution_met_count" db:"resolution_met_count"`
	ResolutionBreachedCount        int     `json:"resolution_breached_count" db:"resolution_breached_count"`
	AvgResolutionTimeSec           float64 `json:"avg_resolution_time_sec" db:"avg_resolution_time_sec"`
	FirstResponseCompliancePercent float64 `json:"first_response_compliance_percent" db:"first_response_compliance_percent"`
	NextResponseCompliancePercent  float64 `json:"next_response_compliance_percent" db:"next_response_compliance_percent"`
	ResolutionCompliancePercent    float64 `json:"resolution_compliance_percent" db:"resolution_compliance_percent"`
}

// Heatmap holds the days covered, oldest first, and the hours that had any activity.
type Heatmap struct {
	Dates []string      `json:"dates"`
	Cells []HeatmapCell `json:"cells"`
}

// HeatmapCell is the number of conversations created or resolved in one hour of one day.
type HeatmapCell struct {
	Date  string `db:"date" json:"date"`
	Hour  int    `db:"hour" json:"hour"`
	Count int    `db:"count" json:"count"`
}

// BreakdownRow holds the conversation metrics of one agent, team, inbox or tag. ID 0 is the
// row of unassigned conversations when grouping by agent or team.
type BreakdownRow struct {
	ID                      int64   `db:"id" json:"id"`
	Name                    string  `db:"name" json:"name"`
	Conversations           int     `db:"conversations" json:"conversations"`
	Resolved                int     `db:"resolved" json:"resolved"`
	Open                    int     `db:"open" json:"open"`
	Replies                 int     `db:"replies" json:"replies"`
	AvgFirstResponseSeconds int64   `db:"avg_first_response_seconds" json:"avg_first_response_seconds"`
	AvgResolutionSeconds    int64   `db:"avg_resolution_seconds" json:"avg_resolution_seconds"`
	CSATAverage             float64 `db:"csat_average" json:"csat_average"`
	CSATResponses           int     `db:"csat_responses" json:"csat_responses"`
}

// WhatsAppRates is the price per billed message in each Meta pricing category, set by an admin.
type WhatsAppRates struct {
	Currency       string  `json:"currency"`
	Marketing      float64 `json:"marketing"`
	Utility        float64 `json:"utility"`
	Authentication float64 `json:"authentication"`
	Service        float64 `json:"service"`
}

// For returns the rate of a Meta pricing category. Variants such as marketing_lite or
// authentication_international take the rate of their base category; unknown ones are free.
func (r WhatsAppRates) For(category string) float64 {
	switch base, _, _ := strings.Cut(category, "_"); base {
	case "marketing":
		return r.Marketing
	case "utility":
		return r.Utility
	case "authentication":
		return r.Authentication
	case "service":
		return r.Service
	}
	return 0
}

// WhatsAppCostTotals adds up messages, billed messages and their estimated cost.
type WhatsAppCostTotals struct {
	Messages int     `json:"messages"`
	Billable int     `json:"billable"`
	Cost     float64 `json:"cost"`
}

// WhatsAppCostCategory is the total of one pricing category.
type WhatsAppCostCategory struct {
	Category string  `json:"category"`
	Rate     float64 `json:"rate"`
	Messages int     `json:"messages"`
	Billable int     `json:"billable"`
	Cost     float64 `json:"cost"`
}

// WhatsAppCostInbox is the total of one pricing category in one inbox.
type WhatsAppCostInbox struct {
	InboxID   int     `json:"inbox_id"`
	InboxName string  `json:"inbox_name"`
	Category  string  `json:"category"`
	Messages  int     `json:"messages"`
	Billable  int     `json:"billable"`
	Cost      float64 `json:"cost"`
}

// WhatsAppCostDay is the total of one day.
type WhatsAppCostDay struct {
	Day      string  `json:"day"`
	Messages int     `json:"messages"`
	Billable int     `json:"billable"`
	Cost     float64 `json:"cost"`
}

// WhatsAppCostReport estimates what Meta charges for the WhatsApp messages sent in a period.
type WhatsAppCostReport struct {
	Currency   string                 `json:"currency"`
	Rates      WhatsAppRates          `json:"rates"`
	Total      WhatsAppCostTotals     `json:"total"`
	Categories []WhatsAppCostCategory `json:"categories"`
	Inboxes    []WhatsAppCostInbox    `json:"inboxes"`
	Days       []WhatsAppCostDay      `json:"days"`
}
