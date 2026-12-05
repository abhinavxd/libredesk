package models

import (
	"time"

	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
)

// FAQ suggestion review states.
const (
	FAQStatusPending  = "pending"
	FAQStatusApproved = "approved"
	FAQStatusRejected = "rejected"
)

// Assistant kinds.
const (
	KindLLM     = "llm"
	KindWebhook = "webhook"
)

// BotAction is what an external bot asks for, in its webhook response or through the API: a
// reply to the customer, and optionally handing the conversation to a human or resolving it.
type BotAction struct {
	Reply  string `json:"reply"`
	Action string `json:"action"`
	Reason string `json:"reason"`
}

// Bot actions.
const (
	BotActionHandoff = "handoff"
	BotActionResolve = "resolve"
)

// Tone and response-length presets shape the customer-facing voice.
var (
	Tones           = []string{"friendly", "professional", "neutral", "casual"}
	ResponseLengths = []string{"concise", "balanced", "detailed"}
)

// Assistant is one AI assistant: a persona plus the ai_assistant user that carries its identity.
type Assistant struct {
	ID               int            `db:"id" json:"id"`
	CreatedAt        time.Time      `db:"created_at" json:"created_at"`
	UpdatedAt        time.Time      `db:"updated_at" json:"updated_at"`
	UserID           int            `db:"user_id" json:"user_id"`
	Name             string         `db:"name" json:"name"`
	AvatarURL        null.String    `db:"avatar_url" json:"avatar_url"`
	Description      string         `db:"description" json:"description"`
	Instructions     string         `db:"instructions" json:"instructions"`
	Guardrails       string         `db:"guardrails" json:"guardrails"`
	Expectation      string         `db:"expectation" json:"expectation"`
	Tone             string         `db:"tone" json:"tone"`
	ResponseLength   string         `db:"response_length" json:"response_length"`
	MaxTurns         int            `db:"max_turns" json:"max_turns"`
	FallbackTeamID   null.Int       `db:"fallback_team_id" json:"fallback_team_id"`
	CitationsEnabled bool           `db:"citations_enabled" json:"citations_enabled"`
	HandoffEnabled   bool           `db:"handoff_enabled" json:"handoff_enabled"`
	Languages        pq.StringArray `db:"languages" json:"languages"`
	Enabled          bool           `db:"enabled" json:"enabled"`
	ToolIDs          []int          `db:"-" json:"tool_ids"`

	// Kind is KindLLM for an assistant that answers with a language model, or KindWebhook for an
	// external bot that answers through its webhook.
	Kind       string `db:"kind" json:"kind"`
	WebhookURL string `db:"webhook_url" json:"webhook_url"`
	// WebhookSecret signs what is sent to an external bot and BotToken lets the bot call the
	// API. Both are only returned for a single assistant. On save, an empty secret keeps the
	// current one.
	WebhookSecret string `db:"-" json:"webhook_secret,omitempty"`
	BotToken      string `db:"-" json:"bot_token,omitempty"`
	// RegenerateToken, when set on a save request, replaces an external bot's API token.
	RegenerateToken bool `db:"-" json:"regenerate_token,omitempty"`

	// RemoveAvatar, when set on a save request, clears the assistant's current avatar.
	RemoveAvatar bool `db:"-" json:"remove_avatar"`
}

// PreviewSource is one knowledge item a preview reply was grounded in.
type PreviewSource struct {
	ID    int     `json:"id"`
	Type  string  `json:"type"`
	Title string  `json:"title"`
	Score float64 `json:"score"`
	URL   string  `json:"url,omitempty"`
}

// RecentConversation is a summary row of a contact's past conversation, fed to the assistant as context.
type RecentConversation struct {
	UUID            string    `db:"uuid"`
	ReferenceNumber string    `db:"reference_number"`
	CreatedAt       time.Time `db:"created_at"`
	Subject         string    `db:"subject"`
	Status          string    `db:"status"`
}

// StatWindow holds the raw counts scanned for one time window.
type StatWindow struct {
	Conversations int     `db:"conversations"`
	Replies       int     `db:"replies"`
	Handoffs      int     `db:"handoffs"`
	Resolves      int     `db:"resolves"`
	Reopened      int     `db:"reopened"`
	CSATCount     int     `db:"csat_count"`
	CSATAvg       float64 `db:"csat_avg"`
	CSATPositive  float64 `db:"csat_positive"`
}

// AssistantStats is the computed window summary with derived rates and trend deltas vs the previous equal window.
type AssistantStats struct {
	RangeDays      int                `json:"range_days"`
	Conversations  int                `json:"conversations"`
	Replies        int                `json:"replies"`
	Handoffs       int                `json:"handoffs"`
	Resolved       int                `json:"resolved"`
	Reopened       int                `json:"reopened"`
	ResolutionRate float64            `json:"resolution_rate"`
	HandoffRate    float64            `json:"handoff_rate"`
	ReopenRate     float64            `json:"reopen_rate"`
	Depth          float64            `json:"depth"`
	CSATCount      int                `json:"csat_count"`
	CSATAvg        float64            `json:"csat_avg"`
	CSATPositive   float64            `json:"csat_positive"`
	Trends         map[string]float64 `json:"trends"`
}

// FAQSuggestion is a candidate Q&A mined from a resolved conversation, awaiting review.
type FAQSuggestion struct {
	ID                          int       `db:"id" json:"id"`
	CreatedAt                   time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                   time.Time `db:"updated_at" json:"updated_at"`
	ConversationID              int       `db:"conversation_id" json:"conversation_id"`
	Question                    string    `db:"question" json:"question"`
	Answer                      string    `db:"answer" json:"answer"`
	Status                      string    `db:"status" json:"status"`
	ReviewedByID                null.Int  `db:"reviewed_by_id" json:"reviewed_by_id"`
	ReviewedAt                  null.Time `db:"reviewed_at" json:"reviewed_at"`
	ConversationUUID            string    `db:"conversation_uuid" json:"conversation_uuid"`
	ConversationReferenceNumber string    `db:"reference_number" json:"conversation_reference_number"`
}
