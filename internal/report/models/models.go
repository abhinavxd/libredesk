package models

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
