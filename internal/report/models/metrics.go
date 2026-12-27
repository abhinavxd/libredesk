package models

import (
	"time"

	"github.com/volatiletech/null/v9"
)

// Query selects the metrics to compute, the period and the conversations they cover.
type Query struct {
	Metrics []string
	// From and To are workspace dates such as 2026-12-24. Both days are included.
	From, To string
	Timezone string
	Compare  bool
	Bucket   string
	Group    string
	GroupID  string
	// At narrows a conversation list to one bucket of the trend, such as 2026-12-24T00:00.
	At            string
	BusinessHours bool
	// Statistic is the value of time metrics that the AI reads, and empty means the median.
	Statistic string

	// An ID of 0 matches conversations where that field is empty.
	AgentIDs    []int
	TeamIDs     []int
	InboxIDs    []int
	TagIDs      []int
	PriorityIDs []int
	Channels    []string
	// Words keep the conversations where a customer wrote any of them.
	Words []string

	Page     int
	PageSize int
}

// Stat is one measured value. Time metrics put the median in Value, rates put the percentage there.
type Stat struct {
	Value   *float64 `json:"value"`
	Average *float64 `json:"average,omitempty"`
	P90     *float64 `json:"p90,omitempty"`
	// Count is how many items the value was measured on, and Hits how many of them matched a rate's condition.
	Count *int `json:"count,omitempty"`
	Hits  *int `json:"hits,omitempty"`
}

// Metric is a metric's total with its trend over the period.
type Metric struct {
	Stat
	Kind           string `json:"kind"`
	Previous       *Stat  `json:"previous"`
	Series         []Stat `json:"series"`
	PreviousSeries []Stat `json:"previous_series"`
}

// Group is one row of a breakdown, such as an agent or an inbox.
type Group struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	AvatarURL string          `json:"avatar_url"`
	Type      string          `json:"type"`
	Values    map[string]Stat `json:"values"`
	Previous  map[string]Stat `json:"previous"`
}

// Report is the answer to a Query.
type Report struct {
	From            string            `json:"from"`
	To              string            `json:"to"`
	PreviousFrom    string            `json:"previous_from"`
	PreviousTo      string            `json:"previous_to"`
	Timezone        string            `json:"timezone"`
	Bucket          string            `json:"bucket"`
	Buckets         []string          `json:"buckets"`
	PreviousBuckets []string          `json:"previous_buckets"`
	Brackets        []int             `json:"brackets"`
	Metrics         map[string]Metric `json:"metrics"`
	Groups          []Group           `json:"groups"`
	// HasMoreGroups is set when only the largest groups are listed.
	HasMoreGroups bool `json:"has_more_groups"`
}

// Conversation is a row in the list behind a number.
type Conversation struct {
	UUID            string      `db:"uuid" json:"uuid"`
	ReferenceNumber string      `db:"reference_number" json:"reference_number"`
	Subject         string      `db:"subject" json:"subject"`
	Contact         string      `db:"contact" json:"contact"`
	Agent           string      `db:"agent" json:"agent"`
	Team            string      `db:"team" json:"team"`
	Inbox           string      `db:"inbox" json:"inbox"`
	Channel         string      `db:"channel" json:"channel"`
	Status          string      `db:"status" json:"status"`
	At              time.Time   `db:"at" json:"at"`
	Value           null.Int    `db:"value" json:"value"`
	Detail          null.String `db:"detail" json:"detail"`
	Events          int         `db:"events" json:"events"`
}

// ConversationList is one page of the conversations behind a number.
type ConversationList struct {
	Results []Conversation `json:"results"`
	Total   int            `json:"total"`
	// Events is the number the list was opened from. It is higher than the conversations when one of them counts more than once.
	Events int `json:"events"`
	// Hidden counts conversations the user may not open.
	Hidden  int    `json:"hidden"`
	Page    int    `json:"page"`
	PerPage int    `json:"per_page"`
	Unit    string `json:"unit"`
}

// LiveAgent is an agent's workload right now and their work today.
type LiveAgent struct {
	ID                 int             `db:"id" json:"id"`
	Name               string          `db:"name" json:"name"`
	AvatarURL          string          `db:"avatar_url" json:"avatar_url"`
	AvailabilityStatus string          `db:"availability_status" json:"availability_status"`
	Values             map[string]Stat `db:"-" json:"values"`
}

// Live is the state of the desk at one moment.
type Live struct {
	GeneratedAt time.Time       `json:"generated_at"`
	Totals      map[string]Stat `json:"totals"`
	Agents      []LiveAgent     `json:"agents"`
	Teams       []Group         `json:"teams"`
	Inboxes     []Group         `json:"inboxes"`
	Ages        []Group         `json:"ages"`
	Brackets    []int           `json:"brackets"`
}

// Personal is an agent's own report next to the average of their teammates.
type Personal struct {
	Report
	// Team is empty when the agent has fewer than two active teammates, since an average would expose one person's numbers.
	Team        map[string]Stat `json:"team"`
	TeamMembers int             `json:"team_members"`
}

// HelpCenter shows what visitors read, rate and search for.
type HelpCenter struct {
	// HelpCenters lists every help center to choose from.
	HelpCenters []HelpCenterOption `json:"help_centers"`
	Totals      HelpCenterTotals   `json:"totals"`
	Previous    *HelpCenterTotals  `json:"previous"`
	// HasPreviousSearches is false when searches of the earlier period are already deleted.
	HasPreviousSearches bool                `json:"has_previous_searches"`
	Articles            []HelpCenterArticle `json:"articles"`
	Searches            []HelpCenterSearch  `json:"searches"`
}

type HelpCenterOption struct {
	ID   int    `db:"id" json:"id"`
	Name string `db:"name" json:"name"`
}

type HelpCenterTotals struct {
	PublishedArticles      int `db:"published_articles" json:"published_articles"`
	Views                  int `db:"views" json:"views"`
	Helpful                int `db:"helpful" json:"helpful"`
	Votes                  int `db:"votes" json:"votes"`
	Searches               int `db:"searches" json:"searches"`
	SearchesWithoutResults int `db:"searches_without_results" json:"searches_without_results"`
}

type HelpCenterArticle struct {
	ID           int       `db:"id" json:"id"`
	Title        string    `db:"title" json:"title"`
	Locale       string    `db:"locale" json:"locale"`
	Status       string    `db:"status" json:"status"`
	ViewCount    int       `db:"view_count" json:"view_count"`
	UpdatedAt    time.Time `db:"updated_at" json:"updated_at"`
	Collection   string    `db:"collection" json:"collection"`
	HelpCenterID int       `db:"help_center_id" json:"help_center_id"`
	HelpCenter   string    `db:"help_center" json:"help_center"`
	Helpful      int       `db:"helpful" json:"helpful"`
	NotHelpful   int       `db:"not_helpful" json:"not_helpful"`
}

type HelpCenterSearch struct {
	Query          string `db:"query" json:"query"`
	Searches       int    `db:"searches" json:"searches"`
	WithoutResults int    `db:"without_results" json:"without_results"`
}
