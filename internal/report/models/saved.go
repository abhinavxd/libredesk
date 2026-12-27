package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
)

const (
	VisibilityAll  = "all"
	VisibilityTeam = "team"
	VisibilityUser = "user"

	CardNumbers = "numbers"
	CardLine    = "line"
	CardBars    = "bars"
	CardTable   = "table"
	CardHeatmap = "heatmap"
	CardList    = "list"

	FrequencyDaily   = "daily"
	FrequencyWeekly  = "weekly"
	FrequencyMonthly = "monthly"

	RoleUser      = "user"
	RoleAssistant = "assistant"
)

// Filters are written like the filters in a report page's link, such as {"range": "last7", "teams": "3"}.
type Filters map[string]string

// Card is one block of a saved report or of an answer from the AI.
type Card struct {
	Title   string   `json:"title"`
	Type    string   `json:"type"`
	Metrics []string `json:"metrics"`
	Group   string   `json:"group"`
	Wide    bool     `json:"wide"`
	// Filters replace the ones of the report the card is in.
	Filters Filters `json:"filters,omitempty"`
}

type Cards []Card

// SavedReport is a named set of cards with the filters it opens with.
type SavedReport struct {
	ID         int       `db:"id" json:"id"`
	CreatedAt  time.Time `db:"created_at" json:"created_at"`
	UpdatedAt  time.Time `db:"updated_at" json:"updated_at"`
	Name       string    `db:"name" json:"name"`
	Filters    Filters   `db:"filters" json:"filters"`
	Cards      Cards     `db:"cards" json:"cards"`
	Visibility string    `db:"visibility" json:"visibility"`
	UserID     int       `db:"user_id" json:"user_id"`
	TeamID     null.Int  `db:"team_id" json:"team_id"`
	Owner      string    `db:"owner" json:"owner"`
	Frequency  string    `db:"frequency" json:"frequency"`
	CanEdit    bool      `db:"-" json:"can_edit"`
	// Schedule is only filled for people who can edit the report.
	Schedule *Schedule `db:"-" json:"schedule"`
}

// Schedule says when a saved report is emailed and to whom.
type Schedule struct {
	ReportID     int           `db:"report_id" json:"-"`
	Frequency    string        `db:"frequency" json:"frequency"`
	Weekday      int           `db:"weekday" json:"weekday"`
	MonthDay     int           `db:"month_day" json:"month_day"`
	Hour         int           `db:"hour" json:"hour"`
	RecipientIDs pq.Int64Array `db:"recipient_ids" json:"recipient_ids"`
	WithSummary  bool          `db:"with_summary" json:"with_summary"`
	NextRunAt    time.Time     `db:"next_run_at" json:"next_run_at"`
	LastRunAt    null.Time     `db:"last_run_at" json:"last_run_at"`
	LastError    string        `db:"last_error" json:"last_error"`
}

// Chat is a conversation with the AI about reports.
type Chat struct {
	ID        int           `db:"id" json:"id"`
	CreatedAt time.Time     `db:"created_at" json:"created_at"`
	UpdatedAt time.Time     `db:"updated_at" json:"updated_at"`
	Title     string        `db:"title" json:"title"`
	Messages  []ChatMessage `db:"-" json:"messages,omitempty"`
	// Running says an answer is being written, and Steps what it has looked up so far.
	Running bool    `db:"-" json:"running"`
	Steps   Sources `db:"-" json:"steps"`
	Error   string  `db:"-" json:"error"`
}

// ChatMessage is a question, or an answer with its charts and the lookups behind it.
type ChatMessage struct {
	ID        int       `db:"id" json:"id"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
	Role      string    `db:"role" json:"role"`
	Content   string    `db:"content" json:"content"`
	Cards     Cards     `db:"cards" json:"cards"`
	Sources   Sources   `db:"sources" json:"sources"`
}

// Source is one lookup the AI made for an answer.
type Source struct {
	Tool    string   `json:"tool"`
	Metrics []string `json:"metrics,omitempty"`
	Group   string   `json:"group,omitempty"`
	GroupID string   `json:"group_id,omitempty"`
	Filters Filters  `json:"filters,omitempty"`
	// Count is how many conversations the lookup read or found.
	Count int `json:"count,omitempty"`
}

type Sources []Source

func (f *Filters) Scan(src any) error          { return scanJSON(src, f) }
func (f Filters) Value() (driver.Value, error) { return jsonValue(f, len(f) == 0, "{}") }
func (c *Cards) Scan(src any) error            { return scanJSON(src, c) }
func (c Cards) Value() (driver.Value, error)   { return jsonValue(c, len(c) == 0, "[]") }
func (s *Sources) Scan(src any) error          { return scanJSON(src, s) }
func (s Sources) Value() (driver.Value, error) { return jsonValue(s, len(s) == 0, "[]") }

func scanJSON(src, dest any) error {
	raw, ok := src.([]byte)
	if !ok {
		return fmt.Errorf("unexpected JSON column type %T", src)
	}
	return json.Unmarshal(raw, dest)
}

// jsonValue writes a value for a JSONB column, with an empty document in place of null.
func jsonValue(value any, isEmpty bool, empty string) (driver.Value, error) {
	if isEmpty {
		return empty, nil
	}
	raw, err := json.Marshal(value)
	return string(raw), err
}
