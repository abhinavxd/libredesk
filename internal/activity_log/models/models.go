package models

import (
	"time"
)

const (
	AgentLogin                  = "agent_login"
	AgentLogout                 = "agent_logout"
	AgentAway                   = "agent_away"
	AgentAwayReassigned         = "agent_away_reassigned"
	AgentOnline                 = "agent_online"
	AgentPasswordSet            = "agent_password_set"
	AgentRolePermissionsChanged = "agent_role_permissions_changed"
	ContactDeleted              = "contact_deleted"
	ContactDataExported         = "contact_data_exported"
	AgentCreated                = "agent_created"
	AgentsImported              = "agents_imported"
	AgentUpdated                = "agent_updated"
	AgentDeleted                = "agent_deleted"
	AgentAPIKeyGenerated        = "agent_api_key_generated"
	AgentAPIKeyRevoked          = "agent_api_key_revoked"
	RoleDeleted                 = "role_deleted"
	OIDCUpdated                 = "oidc_updated"
	InboxUpdated                = "inbox_updated"
	InboxDeleted                = "inbox_deleted"
	AutomationRuleUpdated       = "automation_rule_updated"
	AutomationRuleDeleted       = "automation_rule_deleted"
	SLAUpdated                  = "sla_updated"
	SLADeleted                  = "sla_deleted"
	BusinessHoursUpdated        = "business_hours_updated"
	SettingsUpdated             = "settings_updated"
	WebhookCreated              = "webhook_created"
	WebhookUpdated              = "webhook_updated"
	AISettingsUpdated           = "ai_settings_updated"
	AIToolCreated               = "ai_tool_created"
	AIToolUpdated               = "ai_tool_updated"
	PrivateNoteDeleted          = "private_note_deleted"
	ContactBlocked              = "contact_blocked"
)

// Target model types recorded on entries about admin objects.
const (
	TargetRole           = "role"
	TargetOIDC           = "oidc"
	TargetInbox          = "inbox"
	TargetAutomationRule = "automation_rule"
	TargetSLA            = "sla"
	TargetBusinessHours  = "business_hours"
	TargetSetting        = "setting"
	TargetWebhook        = "webhook"
	TargetAIProvider     = "ai_provider"
	TargetAITool         = "ai_tool"
	TargetConversation   = "conversation"
)

type ActivityLog struct {
	ID                  int64     `db:"id" json:"id"`
	CreatedAt           time.Time `db:"created_at" json:"created_at"`
	UpdatedAt           time.Time `db:"updated_at" json:"updated_at"`
	ActivityType        string    `db:"activity_type" json:"activity_type"`
	ActivityDescription string    `db:"activity_description" json:"activity_description"`
	ActorID             int       `db:"actor_id" json:"actor_id"`
	TargetModelType     string    `db:"target_model_type" json:"target_model_type"`
	TargetModelID       int       `db:"target_model_id" json:"target_model_id"`
	IP                  string    `db:"ip" json:"ip"`

	Total int `db:"total" json:"-"`
}
