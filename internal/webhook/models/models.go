package models

import (
	"time"

	"github.com/lib/pq"
)

// Webhook represents a webhook configuration
type Webhook struct {
	ID        int            `db:"id" json:"id"`
	CreatedAt time.Time      `db:"created_at" json:"created_at"`
	UpdatedAt time.Time      `db:"updated_at" json:"updated_at"`
	Name      string         `db:"name" json:"name"`
	URL       string         `db:"url" json:"url"`
	Events    pq.StringArray `db:"events" json:"events"`
	Secret    string         `db:"secret" json:"secret"`
	IsActive  bool           `db:"is_active" json:"is_active"`
}

// WebhookCompact is a minimal webhook representation for dropdowns.
type WebhookCompact struct {
	ID   int    `db:"id" json:"id"`
	Name string `db:"name" json:"name"`
}

// WebhookEvent represents an event that can trigger a webhook
type WebhookEvent string

const (
	// Conversation events
	EventConversationCreated       WebhookEvent = "conversation.created"
	EventConversationStatusChanged WebhookEvent = "conversation.status_changed"
	EventConversationTagsChanged   WebhookEvent = "conversation.tags_changed"
	EventConversationAssigned      WebhookEvent = "conversation.assigned"
	EventConversationUnassigned    WebhookEvent = "conversation.unassigned"

	// Message events
	EventMessageCreated WebhookEvent = "message.created"
	EventMessageUpdated WebhookEvent = "message.updated"

	// Test event
	EventWebhookTest WebhookEvent = "webhook.test"
)

// Delivery statuses.
const (
	DeliveryStatusPending   = "pending"
	DeliveryStatusDelivered = "delivered"
	DeliveryStatusFailed    = "failed"
	DeliveryStatusCancelled = "cancelled"
)

// Delivery is one stored delivery of an event to a webhook, with the outcome of its last attempt.
type Delivery struct {
	Total          int        `db:"total" json:"-"`
	ID             int64      `db:"id" json:"id"`
	UUID           string     `db:"uuid" json:"uuid"`
	CreatedAt      time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at" json:"updated_at"`
	WebhookID      int        `db:"webhook_id" json:"webhook_id"`
	Event          string     `db:"event" json:"event"`
	Body           string     `db:"body" json:"body"`
	Status         string     `db:"status" json:"status"`
	Attempts       int        `db:"attempts" json:"attempts"`
	NextAttemptAt  time.Time  `db:"next_attempt_at" json:"next_attempt_at"`
	LastStatusCode *int       `db:"last_status_code" json:"last_status_code"`
	LastError      string     `db:"last_error" json:"last_error"`
	LastResponse   string     `db:"last_response" json:"last_response"`
	DeliveredAt    *time.Time `db:"delivered_at" json:"delivered_at"`
}
