// Package models holds the types of WhatsApp campaigns.
package models

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/volatiletech/null/v9"
)

// Campaign statuses.
const (
	StatusDraft     = "draft"
	StatusScheduled = "scheduled"
	StatusRunning   = "running"
	StatusPaused    = "paused"
	StatusCompleted = "completed"
	StatusCancelled = "cancelled"
)

// Recipient statuses as stored. Queued means the message was handed to the outbound queue;
// what happened next is read from the message.
const (
	RecipientPending = "pending"
	RecipientSending = "sending"
	RecipientQueued  = "queued"
	RecipientSkipped = "skipped"
	RecipientFailed  = "failed"
)

// Delivery states shown in reports, worked out from the recipient and its message.
const (
	StatePending   = "pending"
	StateQueued    = "queued"
	StateSent      = "sent"
	StateDelivered = "delivered"
	StateRead      = "read"
	StateFailed    = "failed"
	StateSkipped   = "skipped"
)

// Consent modes: who a campaign may reach.
const (
	ConsentModeGranted    = "granted"
	ConsentModeNotRevoked = "not_revoked"
)

// Reasons stored on skipped and failed recipients. The UI translates them; any other reason
// is an error message shown as is.
const (
	ReasonNoWhatsApp   = "no_whatsapp"
	ReasonNoConsent    = "no_consent"
	ReasonRevoked      = "revoked"
	ReasonCancelled    = "cancelled"
	ReasonInterrupted  = "interrupted"
	ReasonUnavailable  = "contact_unavailable"
	ReasonMissingValue = "missing_value"
)

// Params maps a template parameter key (body:1, header:1, button_url_0) to its value, which may
// hold contact variables such as {{first_name}}.
type Params map[string]string

// Value implements driver.Valuer.
func (p Params) Value() (driver.Value, error) {
	if p == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(p)
}

// Scan implements sql.Scanner.
func (p *Params) Scan(src any) error {
	var b []byte
	switch v := src.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	case nil:
		*p = Params{}
		return nil
	default:
		return errors.New("params: unsupported type")
	}
	out := Params{}
	if err := json.Unmarshal(b, &out); err != nil {
		return err
	}
	*p = out
	return nil
}

// Campaign is one template sent to the contacts of a segment.
type Campaign struct {
	ID               int         `db:"id" json:"id"`
	CreatedAt        time.Time   `db:"created_at" json:"created_at"`
	UpdatedAt        time.Time   `db:"updated_at" json:"updated_at"`
	Name             string      `db:"name" json:"name"`
	InboxID          int         `db:"inbox_id" json:"inbox_id"`
	InboxName        string      `db:"inbox_name" json:"inbox_name"`
	SegmentID        null.Int    `db:"segment_id" json:"segment_id"`
	SegmentName      null.String `db:"segment_name" json:"segment_name"`
	TemplateID       null.Int    `db:"template_id" json:"template_id"`
	TemplateName     null.String `db:"template_name" json:"template_name"`
	TemplateLanguage null.String `db:"template_language" json:"template_language"`
	TemplateParams   Params      `db:"template_params" json:"template_params"`
	Status           string      `db:"status" json:"status"`
	ConsentMode      string      `db:"consent_mode" json:"consent_mode"`
	RatePerMinute    int         `db:"rate_per_minute" json:"rate_per_minute"`
	ScheduledAt      null.Time   `db:"scheduled_at" json:"scheduled_at"`
	StartedAt        null.Time   `db:"started_at" json:"started_at"`
	FinishedAt       null.Time   `db:"finished_at" json:"finished_at"`
	AudienceReady    bool        `db:"audience_ready" json:"audience_ready"`
	CreatedBy        null.Int    `db:"created_by" json:"created_by"`
	CreatedByName    null.String `db:"created_by_name" json:"created_by_name"`
	LastError        string      `db:"last_error" json:"last_error"`
	Recipients       int         `db:"recipients" json:"recipients"`
	Processed        int         `db:"processed" json:"processed"`
}

// Stats counts the recipients of a campaign by delivery state. Sent includes delivered and read,
// and delivered includes read, as in the funnel a report shows.
type Stats struct {
	Total     int `json:"total"`
	Pending   int `json:"pending"`
	Queued    int `json:"queued"`
	Sent      int `json:"sent"`
	Delivered int `json:"delivered"`
	Read      int `json:"read"`
	Replied   int `json:"replied"`
	Failed    int `json:"failed"`
	Skipped   int `json:"skipped"`
}

// Recipient is one contact of a campaign as reports show it.
type Recipient struct {
	ID               int64       `db:"id" json:"id"`
	ContactID        int         `db:"contact_id" json:"contact_id"`
	FirstName        string      `db:"first_name" json:"first_name"`
	LastName         string      `db:"last_name" json:"last_name"`
	WAID             string      `db:"wa_id" json:"wa_id"`
	State            string      `db:"state" json:"state"`
	Reason           string      `db:"reason" json:"reason"`
	ConversationUUID null.String `db:"conversation_uuid" json:"conversation_uuid"`
	SentAt           null.Time   `db:"sent_at" json:"sent_at"`
	DeliveredAt      null.String `db:"delivered_at" json:"delivered_at"`
	ReadAt           null.String `db:"read_at" json:"read_at"`
	Replied          bool        `db:"replied" json:"replied"`
	Total            int         `db:"total" json:"-"`
}

// Claim is a recipient the worker is about to send to.
type Claim struct {
	ID        int64  `db:"id"`
	ContactID int    `db:"contact_id"`
	WAID      string `db:"wa_id"`
}

// Reach counts a segment's contacts for a campaign: all of them, those with WhatsApp, and
// those the campaign would send to.
type Reach struct {
	Total        int `db:"total" json:"total"`
	WithWhatsApp int `db:"with_whatsapp" json:"with_whatsapp"`
	Eligible     int `db:"eligible" json:"eligible"`
}

// Contact is what a send needs to know about a recipient.
type Contact struct {
	ID                  int             `db:"id"`
	FirstName           string          `db:"first_name"`
	LastName            string          `db:"last_name"`
	Email               string          `db:"email"`
	Country             string          `db:"country"`
	Consent             string          `db:"marketing_consent"`
	Available           bool            `db:"available"`
	CustomAttributesRaw json.RawMessage `db:"custom_attributes"`
	WAID                string          `db:"-"`
}
