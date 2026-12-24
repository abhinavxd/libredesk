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
	EventConversationCreated           WebhookEvent = "conversation.created"
	EventConversationStatusChanged     WebhookEvent = "conversation.status_changed"
	EventConversationPriorityChanged   WebhookEvent = "conversation.priority_changed"
	EventConversationTagsChanged       WebhookEvent = "conversation.tags_changed"
	EventConversationAttributesChanged WebhookEvent = "conversation.attributes_changed"
	EventConversationAssigned          WebhookEvent = "conversation.assigned"
	EventConversationTeamAssigned      WebhookEvent = "conversation.team_assigned"
	EventConversationTeamUnassigned    WebhookEvent = "conversation.team_unassigned"
	EventConversationUnassigned        WebhookEvent = "conversation.unassigned"

	// Message events
	EventMessageCreated WebhookEvent = "message.created"
	EventMessageUpdated WebhookEvent = "message.updated"
	EventMessageDeleted WebhookEvent = "message.deleted"

	// Contact events
	EventContactCreated           WebhookEvent = "contact.created"
	EventContactUpdated           WebhookEvent = "contact.updated"
	EventContactAttributesChanged WebhookEvent = "contact.attributes_changed"
	EventContactDeleted           WebhookEvent = "contact.deleted"
	EventContactBlocked           WebhookEvent = "contact.blocked"
	EventContactMessageUnread     WebhookEvent = "contact.message_unread"

	// SLA events
	EventSLAApplied  WebhookEvent = "sla.applied"
	EventSLABreached WebhookEvent = "sla.breached"

	// CSAT events
	EventCSATSubmitted WebhookEvent = "csat.submitted"

	// AI events
	EventAIHandedOff WebhookEvent = "ai.handed_off"

	// Test event
	EventWebhookTest WebhookEvent = "webhook.test"
)
