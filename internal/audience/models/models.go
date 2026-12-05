// Package models holds the types of the audience package.
package models

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/volatiletech/null/v9"
)

// Marketing consent of a contact.
const (
	ConsentUnknown = "unknown"
	ConsentGranted = "granted"
	ConsentRevoked = "revoked"
)

// Where a consent change came from.
const (
	ConsentSourceAgent   = "agent"
	ConsentSourceImport  = "import"
	ConsentSourceKeyword = "keyword"
	ConsentSourceAPI     = "api"
)

// ValidConsent reports whether s is a consent status.
func ValidConsent(s string) bool {
	return s == ConsentUnknown || s == ConsentGranted || s == ConsentRevoked
}

// Rules decide which contacts belong to a segment. With Match "any" a contact needs one
// condition, otherwise all of them. No conditions match every contact.
type Rules struct {
	Match      string      `json:"match"`
	Conditions []Condition `json:"conditions"`
}

// Condition is one test on a contact. Key is only used by the "attribute" field.
type Condition struct {
	Field string     `json:"field"`
	Op    string     `json:"op"`
	Key   string     `json:"key,omitempty"`
	Value FlexString `json:"value"`
}

// Value implements driver.Valuer to store rules as JSONB.
func (r Rules) Value() (driver.Value, error) {
	if r.Conditions == nil {
		r.Conditions = []Condition{}
	}
	return json.Marshal(r)
}

// Scan implements sql.Scanner.
func (r *Rules) Scan(src any) error {
	var b []byte
	switch v := src.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	case nil:
		*r = Rules{}
		return nil
	default:
		return errors.New("rules: unsupported type")
	}
	return json.Unmarshal(b, r)
}

// FlexString takes a JSON string, number or boolean, so the UI can send "30" or 30.
type FlexString string

// UnmarshalJSON implements json.Unmarshaler.
func (f *FlexString) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*f = FlexString(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err == nil {
		*f = FlexString(n.String())
		return nil
	}
	var v bool
	if err := json.Unmarshal(b, &v); err == nil {
		*f = FlexString(strconv.FormatBool(v))
		return nil
	}
	if string(b) == "null" {
		*f = ""
		return nil
	}
	return errors.New("value must be a string or a number")
}

// Segment is a saved group of contacts.
type Segment struct {
	ID          int       `db:"id" json:"id"`
	CreatedAt   time.Time `db:"created_at" json:"created_at"`
	UpdatedAt   time.Time `db:"updated_at" json:"updated_at"`
	Name        string    `db:"name" json:"name"`
	Description string    `db:"description" json:"description"`
	Rules       Rules     `db:"rules" json:"rules"`
}

// Member is a contact as segment lists and exports show it.
type Member struct {
	ID                     int         `db:"id" json:"id"`
	CreatedAt              time.Time   `db:"created_at" json:"created_at"`
	FirstName              string      `db:"first_name" json:"first_name"`
	LastName               string      `db:"last_name" json:"last_name"`
	Email                  null.String `db:"email" json:"email"`
	PhoneNumber            null.String `db:"phone_number" json:"phone_number"`
	PhoneNumberCountryCode null.String `db:"phone_number_country_code" json:"phone_number_country_code"`
	Country                null.String `db:"country" json:"country"`
	WhatsApp               null.String `db:"whatsapp" json:"whatsapp"`
	MarketingConsent       string      `db:"marketing_consent" json:"marketing_consent"`
	Tags                   []string    `db:"-" json:"tags"`
	TagsRaw                []byte      `db:"tags" json:"-"`
	Total                  int         `db:"total" json:"-"`
}

// ConsentEvent is one change of a contact's consent.
type ConsentEvent struct {
	ID        int         `db:"id" json:"id"`
	CreatedAt time.Time   `db:"created_at" json:"created_at"`
	Status    string      `db:"status" json:"status"`
	Source    string      `db:"source" json:"source"`
	ActorID   null.Int    `db:"actor_id" json:"actor_id"`
	ActorName null.String `db:"actor_name" json:"actor_name"`
	Note      string      `db:"note" json:"note"`
}

// Consent is a contact's current consent with its history, newest first.
type Consent struct {
	Status    string         `db:"marketing_consent" json:"status"`
	UpdatedAt null.Time      `db:"marketing_consent_at" json:"updated_at"`
	History   []ConsentEvent `db:"-" json:"history"`
}

// Tag is a tag on a contact.
type Tag struct {
	ID   int    `db:"id" json:"id"`
	Name string `db:"name" json:"name"`
}

// KeywordSettings are the words that unsubscribe or resubscribe a contact when they are a
// whole message, with the optional replies sent back.
type KeywordSettings struct {
	OptOutKeywords []string `json:"marketing.opt_out_keywords"`
	OptInKeywords  []string `json:"marketing.opt_in_keywords"`
	OptOutReply    string   `json:"marketing.opt_out_reply"`
	OptInReply     string   `json:"marketing.opt_in_reply"`
}
