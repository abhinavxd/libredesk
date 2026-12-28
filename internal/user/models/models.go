package models

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	rmodels "github.com/abhinavxd/libredesk/internal/role/models"
	tmodels "github.com/abhinavxd/libredesk/internal/team/models"
	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
)

const (
	UserModel = "user"

	SystemUserEmail = "System"

	// User types
	UserTypeAgent       = "agent"
	UserTypeContact     = "contact"
	UserTypeVisitor     = "visitor"
	UserTypeAIAssistant = "ai_assistant"

	// User availability statuses
	Online  = "online"
	Offline = "offline"
	// Away due to inactivity
	Away = "away"
	// Away due to manual setting from sidebar
	AwayManual         = "away_manual"
	AwayAndReassigning = "away_and_reassigning"
)

// ContactPolicy controls whether contact resolution may modify a matched contact.
type ContactPolicy int

const (
	// ContactReuse resolves to the existing contact without modifying it.
	ContactReuse ContactPolicy = iota
	// ContactSync also updates name/email and enriches external_user_id on a match.
	ContactSync
)

type UserCompact struct {
	ID                 int         `db:"id" json:"id"`
	Type               string      `db:"type" json:"type"`
	FirstName          string      `db:"first_name" json:"first_name"`
	LastName           string      `db:"last_name" json:"last_name"`
	Email              null.String `db:"email" json:"email"`
	Enabled            bool        `db:"enabled" json:"enabled"`
	AvatarURL          null.String `db:"avatar_url" json:"avatar_url"`
	ExternalUserID     null.String `db:"external_user_id" json:"external_user_id"`
	AvailabilityStatus string      `db:"availability_status" json:"availability_status"`
	CreatedAt          time.Time   `db:"created_at" json:"created_at"`
	UpdatedAt          time.Time   `db:"updated_at" json:"updated_at"`

	Total int `db:"total" json:"-"`
}

type User struct {
	ID                     int                  `db:"id" json:"id"`
	CreatedAt              time.Time            `db:"created_at" json:"created_at"`
	UpdatedAt              time.Time            `db:"updated_at" json:"updated_at"`
	FirstName              string               `db:"first_name" json:"first_name"`
	LastName               string               `db:"last_name" json:"last_name"`
	Email                  null.String          `db:"email" json:"email"`
	Type                   string               `db:"type" json:"type"`
	AvailabilityStatus     string               `db:"availability_status" json:"availability_status"`
	PhoneNumberCountryCode null.String          `db:"phone_number_country_code" json:"phone_number_country_code"`
	PhoneNumber            null.String          `db:"phone_number" json:"phone_number"`
	AvatarURL              null.String          `db:"avatar_url" json:"avatar_url"`
	Enabled                bool                 `db:"enabled" json:"enabled"`
	Password               null.String          `db:"password" json:"-"`
	LastActiveAt           null.Time            `db:"last_active_at" json:"last_active_at"`
	LastLoginAt            null.Time            `db:"last_login_at" json:"last_login_at"`
	Roles                  pq.StringArray       `db:"roles" json:"roles"`
	Permissions            pq.StringArray       `db:"permissions" json:"permissions"`
	Country                null.String          `db:"country" json:"country"`
	Meta                   json.RawMessage      `db:"meta" json:"meta"`
	CustomAttributes       json.RawMessage      `db:"custom_attributes" json:"custom_attributes"`
	Preferences            *Preferences         `db:"preferences" json:"preferences,omitempty"`
	ExternalUserID         null.String          `db:"external_user_id" json:"external_user_id"`
	Teams                  tmodels.TeamsCompact `db:"teams" json:"teams"`
	ContactChannelID       int                  `db:"contact_channel_id" json:"contact_channel_id,omitempty"`
	NewPassword            string               `db:"-" json:"new_password,omitempty"`
	SendWelcomeEmail       bool                 `db:"-" json:"send_welcome_email,omitempty"`
	InboxID                int                  `json:"-"`
	SourceChannel          null.String          `json:"-"`
	SourceChannelID        null.String          `json:"-"`

	// API Key fields
	APIKey           null.String `db:"api_key" json:"api_key"`
	APIKeyLastUsedAt null.Time   `db:"api_key_last_used_at" json:"api_key_last_used_at"`
	APISecret        null.String `db:"api_secret" json:"-"`

	ChannelIdentities ChannelIdentities `db:"channel_identities" json:"channel_identities,omitempty"`
}

// ChannelIdentity is a per-channel identifier (e.g. a WhatsApp phone) linked to a contact.
type ChannelIdentity struct {
	Channel           string         `db:"channel" json:"channel"`
	Identifier        string         `db:"identifier" json:"identifier"`
	ChannelAccountIDs pq.StringArray `db:"channel_account_ids" json:"channel_account_ids,omitempty"`
}

type Preferences struct {
	// 0 sends replies immediately.
	UndoSendSeconds int `json:"undo_send_seconds"`
	// Fields left out of ConversationList use the frontend's defaults.
	ConversationList ConversationListDisplay `json:"conversation_list,omitzero"`
}

// PreferencesUpdate holds the preferences to change, fields left out keep their saved value.
type PreferencesUpdate struct {
	UndoSendSeconds  *int                     `json:"undo_send_seconds,omitempty"`
	ConversationList *ConversationListDisplay `json:"conversation_list,omitempty"`
}

type ConversationListDisplay struct {
	Layout    string `json:"layout,omitempty"`
	CardStyle string `json:"card_style,omitempty"`
	// Card is the agent's own card, shown when CardStyle is custom and kept while a template is picked.
	Card     *ListCard    `json:"card,omitempty"`
	OpenChat string       `json:"open_chat,omitempty"`
	Compact  *bool        `json:"compact,omitempty"`
	Columns  []ListColumn `json:"columns,omitzero"`
}

type ListCard struct {
	// Top fields show next to the contact name, and Bottom fields under the message.
	Top          []string `json:"top"`
	Bottom       []string `json:"bottom"`
	Compact      bool     `json:"compact"`
	HideSubject  bool     `json:"hide_subject"`
	Picture      string   `json:"picture"`
	HideAssignee bool     `json:"hide_assignee"`
}

type ListColumn struct {
	Key   string `json:"key"`
	Width int    `json:"width,omitempty"`
}

type ChannelIdentities []ChannelIdentity

func (c *ChannelIdentities) Scan(src interface{}) error {
	if src == nil {
		*c = nil
		return nil
	}
	switch v := src.(type) {
	case []byte:
		return json.Unmarshal(v, c)
	default:
		return fmt.Errorf("unsupported type for ChannelIdentities: %T", src)
	}
}

func (p *Preferences) Scan(src any) error {
	b, ok := src.([]byte)
	if !ok {
		return fmt.Errorf("unsupported type for Preferences: %T", src)
	}
	return json.Unmarshal(b, p)
}

// ChatUser is a user with limited fields for live chat.
type ChatUser struct {
	ID                 int         `db:"id" json:"id"`
	FirstName          string      `db:"first_name" json:"first_name"`
	LastName           string      `db:"last_name" json:"last_name"`
	AvatarURL          null.String `db:"avatar_url" json:"avatar_url"`
	AvailabilityStatus string      `db:"availability_status" json:"availability_status"`
	Type               string      `db:"type" json:"type"`
	ActiveAt           null.Time   `db:"active_at" json:"active_at"`
	Expectation        string      `db:"expectation" json:"expectation,omitempty"`
}

type Note struct {
	ID        int         `db:"id" json:"id"`
	CreatedAt time.Time   `db:"created_at" json:"created_at"`
	UpdatedAt time.Time   `db:"updated_at" json:"updated_at"`
	ContactID int         `db:"contact_id" json:"contact_id"`
	Note      string      `db:"note" json:"note"`
	UserID    int         `db:"user_id" json:"user_id"`
	FirstName string      `db:"first_name" json:"first_name"`
	LastName  string      `db:"last_name" json:"last_name"`
	AvatarURL null.String `db:"avatar_url" json:"avatar_url"`
}

type OfflineUser struct {
	ID   int    `db:"id"`
	Type string `db:"type"`
}

func (u *User) FullName() string {
	return u.FirstName + " " + u.LastName
}

func (u *User) HasAdminRole() bool {
	return slices.Contains(u.Roles, rmodels.RoleAdmin)
}

func (u *User) IsSystemUser() bool {
	return u.Email.String == SystemUserEmail
}
