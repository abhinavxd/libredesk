package main

import (
	"context"
	metaChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/meta"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/brand"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

const (
	maxPageSize = 500
	maxIDsParam = 200
)

// initHandlers initializes the HTTP routes and handlers for the application.
func initHandlers(g *fastglue.Fastglue, hub *ws.Hub) {
	// Authentication.
	g.POST("/api/v1/auth/login", rateLimit(sessionLogin(handleLogin), "auth"))
	g.POST("/api/v1/auth/login/2fa", rateLimit(sessionLogin(handleTwoFactorLogin), "auth"))
	g.POST("/api/v1/auth/logout", auth(handleLogout))
	g.GET("/api/v1/oidc/{id}/login", rateLimit(handleOIDCLogin, "auth"))
	g.GET("/api/v1/oidc/{id}/finish", rateLimit(sessionLogin(handleOIDCCallback), "auth"))

	// i18n.
	g.GET("/api/v1/lang", handleGetAvailableLanguages)
	g.GET("/api/v1/lang/{lang}", handleGetI18nLang)

	// Public config for app initialization.
	g.GET("/api/v1/config", handleGetConfig)

	// Media - supports both authenticated access and signed URLs.
	g.GET("/uploads/{uuid}", authOrSignedURL(handleServeMedia))
	g.POST("/api/v1/media", auth(handleMediaUpload))

	// Settings.
	g.GET("/api/v1/settings/general", auth(handleGetGeneralSettings))
	g.PUT("/api/v1/settings/general", perm(clearsHCCache(handleUpdateGeneralSettings), "general_settings:manage"))
	g.GET("/api/v1/settings/notifications/email", perm(handleGetEmailNotificationSettings, "notification_settings:manage"))
	g.PUT("/api/v1/settings/notifications/email", perm(handleUpdateEmailNotificationSettings, "notification_settings:manage"))

	// OpenID connect single sign-on.
	g.GET("/api/v1/oidc", perm(handleGetAllOIDC, "oidc:manage"))
	g.POST("/api/v1/oidc", perm(handleCreateOIDC, "oidc:manage"))
	g.GET("/api/v1/oidc/{id}", perm(handleGetOIDC, "oidc:manage"))
	g.PUT("/api/v1/oidc/{id}", perm(handleUpdateOIDC, "oidc:manage"))
	g.DELETE("/api/v1/oidc/{id}", perm(handleDeleteOIDC, "oidc:manage"))

	// Conversations.
	g.GET("/api/v1/conversations/all", perm(handleGetAllConversations, "conversations:read_all"))
	g.GET("/api/v1/conversations/unassigned", perm(handleGetUnassignedConversations, "conversations:read_unassigned"))
	g.GET("/api/v1/conversations/assigned", perm(handleGetAssignedConversations, "conversations:read_assigned"))
	g.GET("/api/v1/conversations/mentioned", perm(handleGetMentionedConversations, "conversations:read"))
	g.GET("/api/v1/conversations/sidebar-counts", perm(handleGetSidebarCounts, "conversations:read"))
	g.GET("/api/v1/teams/{id}/conversations/unassigned", perm(handleGetTeamUnassignedConversations, "conversations:read_team_inbox"))
	g.GET("/api/v1/views/{id}/conversations", perm(handleGetViewConversations, "conversations:read"))
	g.GET("/api/v1/views/{id}/count", perm(handleGetViewCount, "conversations:read"))
	g.GET("/api/v1/conversations/{uuid}", perm(handleGetConversation, "conversations:read"))
	g.GET("/api/v1/conversations/{uuid}/participants", perm(handleGetConversationParticipants, "conversations:read"))
	g.PUT("/api/v1/conversations/{uuid}/assignee/user", perm(handleUpdateUserAssignee, "conversations:update_user_assignee"))
	g.PUT("/api/v1/conversations/{uuid}/assignee/team", perm(handleUpdateTeamAssignee, "conversations:update_team_assignee"))
	g.PUT("/api/v1/conversations/{uuid}/assignee/user/remove", perm(handleRemoveUserAssignee, "conversations:update_user_assignee"))
	g.PUT("/api/v1/conversations/{uuid}/assignee/team/remove", perm(handleRemoveTeamAssignee, "conversations:update_team_assignee"))
	g.PUT("/api/v1/conversations/{uuid}/priority", perm(handleUpdateConversationPriority, "conversations:update_priority"))
	g.PUT("/api/v1/conversations/{uuid}/status", perm(handleUpdateConversationStatus, "conversations:update_status"))
	g.PUT("/api/v1/conversations/{uuid}/last-seen", perm(handleUpdateConversationAssigneeLastSeen, "conversations:read"))
	g.PUT("/api/v1/conversations/{uuid}/mark-unread", perm(handleMarkConversationAsUnread, "conversations:read"))
	g.POST("/api/v1/conversations/{uuid}/tags", perm(handleUpdateConversationtags, "conversations:update_tags"))
	g.GET("/api/v1/conversations/{uuid}/page-visits", perm(handleGetContactPageVisits, "conversations:read"))
	g.GET("/api/v1/conversations/{cuuid}/messages/{uuid}", perm(handleGetMessage, "messages:read"))
	g.GET("/api/v1/conversations/{uuid}/messages", perm(handleGetMessages, "messages:read"))
	g.GET("/api/v1/conversations/{uuid}/transcript", perm(handleDownloadConversationTranscript, "messages:read"))
	g.POST("/api/v1/conversations/{cuuid}/messages", auth(idempotent(handleSendMessage)))
	g.PUT("/api/v1/conversations/{cuuid}/messages/{uuid}/retry", perm(handleRetryMessage, "messages:write"))
	g.DELETE("/api/v1/conversations/{cuuid}/messages/{uuid}/schedule", perm(handleCancelScheduledMessage, "messages:write"))
	g.POST("/api/v1/conversations/{cuuid}/messages/{uuid}/send-now", perm(handleSendScheduledMessageNow, "messages:write"))
	g.PUT("/api/v1/conversations/{cuuid}/messages/{uuid}/reaction", perm(handleSetMessageReaction, "messages:write"))
	g.DELETE("/api/v1/conversations/{cuuid}/messages/{uuid}", perm(handleDeleteMessage, "messages:write_private"))
	g.POST("/api/v1/conversations", perm(idempotent(handleCreateConversation), "conversations:write"))
	g.POST("/api/v1/whatsapp/messages", perm(idempotent(handleWhatsAppSend), "messages:write"))
	// Model Context Protocol endpoint for AI assistants, off unless [mcp] enabled = true.
	g.POST("/api/v1/mcp", auth(idempotent(handleMCP)))
	g.GET("/api/v1/mcp", auth(handleMCP))
	g.PUT("/api/v1/conversations/{uuid}/custom-attributes", auth(handleUpdateConversationCustomAttributes))
	g.PUT("/api/v1/conversations/{uuid}/contacts/custom-attributes", auth(handleUpdateContactCustomAttributes))
	// Draft endpoints
	g.GET("/api/v1/drafts", auth(handleGetAllDrafts))
	g.POST("/api/v1/conversations/{uuid}/draft", auth(handleUpsertConversationDraft))
	g.DELETE("/api/v1/conversations/{uuid}/draft", auth(handleDeleteConversationDraft))

	// Search.
	g.GET("/api/v1/conversations/search", perm(handleSearchConversations, "conversations:read"))
	g.GET("/api/v1/messages/search", perm(handleSearchMessages, "messages:read"))
	g.GET("/api/v1/contacts/search", perm(handleSearchContacts, "contacts:read"))

	// New paginated search bar routes with better filter support and pagination.
	g.GET("/api/v1/search/conversations", perm(handlePaginatedSearchConversations, "conversations:read"))
	g.GET("/api/v1/search/messages", perm(handlePaginatedSearchMessages, "messages:read"))

	// Views.
	g.GET("/api/v1/views/me", perm(handleGetUserViews, "view:manage"))
	g.POST("/api/v1/views/me", perm(handleCreateUserView, "view:manage"))
	g.PUT("/api/v1/views/me/{id}", perm(handleUpdateUserView, "view:manage"))
	g.DELETE("/api/v1/views/me/{id}", perm(handleDeleteUserView, "view:manage"))

	g.GET("/api/v1/views/shared", auth(handleGetSharedViews))

	g.GET("/api/v1/shared-views", perm(handleGetAllSharedViews, "shared_views:manage"))
	g.GET("/api/v1/shared-views/{id}", perm(handleGetSharedView, "shared_views:manage"))
	g.POST("/api/v1/shared-views", perm(handleCreateSharedView, "shared_views:manage"))
	g.PUT("/api/v1/shared-views/{id}", perm(handleUpdateSharedView, "shared_views:manage"))
	g.DELETE("/api/v1/shared-views/{id}", perm(handleDeleteSharedView, "shared_views:manage"))

	// Status and priority.
	g.GET("/api/v1/statuses", auth(handleGetStatuses))
	g.POST("/api/v1/statuses", perm(handleCreateStatus, "status:manage"))
	g.PUT("/api/v1/statuses/{id}", perm(handleUpdateStatus, "status:manage"))
	g.DELETE("/api/v1/statuses/{id}", perm(handleDeleteStatus, "status:manage"))
	g.GET("/api/v1/priorities", auth(handleGetPriorities))

	// Tags.
	g.GET("/api/v1/tags", auth(handleGetTags))
	g.POST("/api/v1/tags", perm(handleCreateTag, "tags:manage"))
	g.PUT("/api/v1/tags/{id}", perm(handleUpdateTag, "tags:manage"))
	g.DELETE("/api/v1/tags/{id}", perm(handleDeleteTag, "tags:manage"))
	g.POST("/api/v1/tags/import", perm(handleImportTags, "tags:manage"))
	g.GET("/api/v1/tags/import/status", perm(handleGetTagImportStatus, "tags:manage"))

	// Macros.
	g.GET("/api/v1/macros", auth(handleGetMacros))
	g.GET("/api/v1/macros/compact", perm(handleGetMacrosCompact, "macros:manage"))
	g.GET("/api/v1/macros/search", auth(handleSearchMacros))
	g.GET("/api/v1/macros/{id}", auth(handleGetMacro))
	g.POST("/api/v1/macros", perm(handleCreateMacro, "macros:manage"))
	g.PUT("/api/v1/macros/{id}", perm(handleUpdateMacro, "macros:manage"))
	g.DELETE("/api/v1/macros/{id}", perm(handleDeleteMacro, "macros:manage"))
	g.POST("/api/v1/conversations/{uuid}/macros/{id}/apply", auth(handleApplyMacro))

	// Agents.
	g.GET("/api/v1/agents/me", auth(handleGetCurrentAgent))
	g.PUT("/api/v1/agents/me", auth(clearsHCCache(handleUpdateCurrentAgent)))
	g.GET("/api/v1/agents/me/teams", auth(handleGetCurrentAgentTeams))
	g.PUT("/api/v1/agents/me/availability", auth(handleUpdateAgentAvailability))
	g.DELETE("/api/v1/agents/me/avatar", auth(clearsHCCache(handleDeleteCurrentAgentAvatar)))
	g.GET("/api/v1/agents/me/2fa", auth(handleGetTwoFactorStatus))
	g.POST("/api/v1/agents/me/2fa/setup", auth(handleBeginTwoFactorSetup))
	g.POST("/api/v1/agents/me/2fa/enable", rateLimit(auth(handleEnableTwoFactor), "auth"))
	g.POST("/api/v1/agents/me/2fa/disable", rateLimit(auth(handleDisableTwoFactor), "auth"))
	g.POST("/api/v1/agents/me/2fa/recovery-codes", rateLimit(auth(handleRegenerateRecoveryCodes), "auth"))

	g.GET("/api/v1/agents/compact", auth(handleGetAgentsCompact))
	g.GET("/api/v1/agents", perm(handleGetAgents, "users:manage"))
	g.GET("/api/v1/agents/{id}", perm(handleGetAgent, "users:manage"))
	g.POST("/api/v1/agents", perm(handleCreateAgent, "users:manage"))
	g.PUT("/api/v1/agents/{id}", perm(clearsHCCache(sessionChange(handleUpdateAgent)), "users:manage"))
	g.DELETE("/api/v1/agents/{id}", perm(clearsHCCache(sessionChange(handleDeleteAgent)), "users:manage"))
	g.POST("/api/v1/agents/import", perm(clearsHCCache(handleImportAgents), "users:manage"))
	g.GET("/api/v1/agents/import/status", perm(handleGetAgentImportStatus, "users:manage"))
	g.POST("/api/v1/agents/{id}/api-key", perm(handleGenerateAPIKey, "users:manage"))
	g.DELETE("/api/v1/agents/{id}/api-key", perm(handleRevokeAPIKey, "users:manage"))
	g.DELETE("/api/v1/agents/{id}/2fa", perm(handleResetAgentTwoFactor, "users:manage"))
	g.POST("/api/v1/agents/reset-password", rateLimit(tryAuth(handleResetPassword), "auth"))
	g.POST("/api/v1/agents/set-password", rateLimit(tryAuth(sessionChange(handleSetPassword)), "auth"))

	// Contacts.
	g.GET("/api/v1/contacts", perm(handleGetContacts, "contacts:read_all"))
	g.POST("/api/v1/contacts", perm(handleCreateContact, "contacts:write"))
	g.GET("/api/v1/contacts/{id}", perm(handleGetContact, "contacts:read"))
	g.PUT("/api/v1/contacts/{id}", perm(handleUpdateContact, "contacts:write"))
	g.PUT("/api/v1/contacts/{id}/block", perm(handleBlockContact, "contacts:block"))
	g.DELETE("/api/v1/contacts/{id}", perm(handleDeleteContact, "contacts:delete"))
	g.GET("/api/v1/contacts/{id}/export", perm(handleExportContact, "contacts:export"))
	g.POST("/api/v1/contacts/{id}/merge", perm(handleMergeContact, "contacts:delete"))

	// Contact notes.
	g.GET("/api/v1/contacts/{id}/marketing", perm(handleGetContactMarketing, "contacts:read"))
	g.PUT("/api/v1/contacts/{id}/consent", perm(handleSetContactConsent, "contacts:write"))
	g.PUT("/api/v1/contacts/{id}/tags", perm(handleSetContactTags, "contacts:write"))
	g.POST("/api/v1/contacts/import", perm(handleImportContacts, "contacts:import"))
	g.GET("/api/v1/contacts/import", perm(handleGetContactImportStatus, "contacts:import"))

	// Contact segments.
	g.GET("/api/v1/contact-segments", perm(handleGetSegments, "campaigns:manage"))
	g.POST("/api/v1/contact-segments", perm(handleCreateSegment, "campaigns:manage"))
	g.POST("/api/v1/contact-segments/preview", perm(handlePreviewSegment, "campaigns:manage"))
	g.GET("/api/v1/contact-segments/{id}", perm(handleGetSegment, "campaigns:manage"))
	g.PUT("/api/v1/contact-segments/{id}", perm(handleUpdateSegment, "campaigns:manage"))
	g.DELETE("/api/v1/contact-segments/{id}", perm(handleDeleteSegment, "campaigns:manage"))
	g.GET("/api/v1/contact-segments/{id}/contacts", perm(handleGetSegmentContacts, "campaigns:manage"))
	g.GET("/api/v1/contact-segments/{id}/export", perm(handleExportSegment, "campaigns:manage"))
	g.GET("/api/v1/campaigns", perm(handleGetCampaigns, "campaigns:manage"))
	g.POST("/api/v1/campaigns", perm(handleCreateCampaign, "campaigns:manage"))
	g.POST("/api/v1/campaigns/reach", perm(handleCampaignReach, "campaigns:manage"))
	g.GET("/api/v1/campaigns/{id}", perm(handleGetCampaign, "campaigns:manage"))
	g.PUT("/api/v1/campaigns/{id}", perm(handleUpdateCampaign, "campaigns:manage"))
	g.DELETE("/api/v1/campaigns/{id}", perm(handleDeleteCampaign, "campaigns:manage"))
	g.POST("/api/v1/campaigns/{id}/schedule", perm(handleScheduleCampaign, "campaigns:manage"))
	g.POST("/api/v1/campaigns/{id}/{action}", perm(handleCampaignAction, "campaigns:manage"))
	g.GET("/api/v1/campaigns/{id}/recipients", perm(handleGetCampaignRecipients, "campaigns:manage"))
	g.GET("/api/v1/campaigns/{id}/export", perm(handleExportCampaign, "campaigns:manage"))
	g.GET("/api/v1/settings/marketing", perm(handleGetMarketingSettings, "campaigns:manage"))
	g.PUT("/api/v1/settings/marketing", perm(handleUpdateMarketingSettings, "campaigns:manage"))

	g.GET("/api/v1/contacts/{id}/notes", perm(handleGetContactNotes, "contact_notes:read"))
	g.POST("/api/v1/contacts/{id}/notes", perm(handleCreateContactNote, "contact_notes:write"))
	g.DELETE("/api/v1/contacts/{id}/notes/{note_id}", perm(handleDeleteContactNote, "contact_notes:delete"))

	// Teams.
	g.GET("/api/v1/teams/compact", auth(handleGetTeamsCompact))
	g.GET("/api/v1/teams", perm(handleGetTeams, "teams:manage"))
	g.GET("/api/v1/teams/{id}", perm(handleGetTeam, "teams:manage"))
	g.POST("/api/v1/teams", perm(handleCreateTeam, "teams:manage"))
	g.PUT("/api/v1/teams/{id}", perm(handleUpdateTeam, "teams:manage"))
	g.DELETE("/api/v1/teams/{id}", perm(handleDeleteTeam, "teams:manage"))

	// Automations.
	g.GET("/api/v1/automations/rules", perm(handleGetAutomationRules, "automations:manage"))
	g.GET("/api/v1/automations/rules/{id}", perm(handleGetAutomationRule, "automations:manage"))
	g.POST("/api/v1/automations/rules", perm(handleCreateAutomationRule, "automations:manage"))
	g.PUT("/api/v1/automations/rules/{id}/toggle", perm(handleToggleAutomationRule, "automations:manage"))
	g.PUT("/api/v1/automations/rules/{id}", perm(handleUpdateAutomationRule, "automations:manage"))
	g.PUT("/api/v1/automations/rules/weights", perm(handleUpdateAutomationRuleWeights, "automations:manage"))
	g.PUT("/api/v1/automations/rules/execution-mode", perm(handleUpdateAutomationRuleExecutionMode, "automations:manage"))
	g.DELETE("/api/v1/automations/rules/{id}", perm(handleDeleteAutomationRule, "automations:manage"))

	// Inboxes.
	g.GET("/api/v1/inboxes", auth(handleGetInboxes))
	g.GET("/api/v1/inboxes/{id}/campaign-stats", perm(handleCampaignStats, "inboxes:manage"))
	g.GET("/api/v1/inboxes/{id}", perm(handleGetInbox, "inboxes:manage"))
	g.GET("/api/v1/inboxes/{id}/api-credentials", perm(handleGetAPIInboxCredentials, "inboxes:manage"))
	g.GET("/api/v1/inboxes/{id}/whatsapp/chat-link", perm(handleGetWhatsAppChatLink, "inboxes:manage"))
	g.POST("/api/v1/inboxes", perm(handleCreateInbox, "inboxes:manage"))
	g.PUT("/api/v1/inboxes/{id}/toggle", perm(handleToggleInbox, "inboxes:manage"))
	g.PUT("/api/v1/inboxes/{id}", perm(handleUpdateInbox, "inboxes:manage"))
	g.DELETE("/api/v1/inboxes/{id}", perm(handleDeleteInbox, "inboxes:manage"))
	g.POST("/api/v1/inboxes/{id}/aliases/verify", perm(handleVerifySendForInboxAlias, "inboxes:manage"))

	// OAuth endpoints for email inboxes.
	g.POST("/api/v1/inboxes/oauth/{provider}/authorize", perm(handleOAuthAuthorize, "inboxes:manage"))
	g.GET("/api/v1/inboxes/oauth/{provider}/callback", perm(handleOAuthCallback, "inboxes:manage"))

	// Roles.
	g.GET("/api/v1/roles", auth(handleGetRoles))
	g.GET("/api/v1/roles/{id}", perm(handleGetRole, "roles:manage"))
	g.POST("/api/v1/roles", perm(handleCreateRole, "roles:manage"))
	g.PUT("/api/v1/roles/{id}", perm(handleUpdateRole, "roles:manage"))
	g.DELETE("/api/v1/roles/{id}", perm(handleDeleteRole, "roles:manage"))

	// Webhooks.
	g.GET("/api/v1/webhooks/compact", auth(handleGetWebhooksCompact))
	g.GET("/api/v1/webhooks", perm(handleGetWebhooks, "webhooks:manage"))
	g.GET("/api/v1/webhooks/{id}", perm(handleGetWebhook, "webhooks:manage"))
	g.POST("/api/v1/webhooks", perm(handleCreateWebhook, "webhooks:manage"))
	g.PUT("/api/v1/webhooks/{id}", perm(handleUpdateWebhook, "webhooks:manage"))
	g.DELETE("/api/v1/webhooks/{id}", perm(handleDeleteWebhook, "webhooks:manage"))
	g.PUT("/api/v1/webhooks/{id}/toggle", perm(handleToggleWebhook, "webhooks:manage"))
	g.POST("/api/v1/webhooks/{id}/test", perm(handleTestWebhook, "webhooks:manage"))
	g.GET("/api/v1/webhooks/{id}/deliveries", perm(handleGetWebhookDeliveries, "webhooks:manage"))
	g.POST("/api/v1/webhooks/{id}/deliveries/{delivery_id}/retry", perm(handleRetryWebhookDelivery, "webhooks:manage"))

	// Context Links.
	g.GET("/api/v1/context-links", perm(handleGetContextLinks, "context_links:manage"))
	g.GET("/api/v1/context-links/active", auth(handleGetActiveContextLinks))
	g.GET("/api/v1/context-links/{id}", perm(handleGetContextLink, "context_links:manage"))
	g.POST("/api/v1/context-links", perm(handleCreateContextLink, "context_links:manage"))
	g.PUT("/api/v1/context-links/{id}", perm(handleUpdateContextLink, "context_links:manage"))
	g.DELETE("/api/v1/context-links/{id}", perm(handleDeleteContextLink, "context_links:manage"))
	g.PUT("/api/v1/context-links/{id}/toggle", perm(handleToggleContextLink, "context_links:manage"))
	g.GET("/api/v1/context-links/{id}/url", auth(handleGetContextLinkURL))

	// Reports.
	g.GET("/api/v1/reports/overview/sla", perm(handleOverviewSLA, "reports:manage"))
	g.GET("/api/v1/reports/overview/counts", perm(handleOverviewCounts, "reports:manage"))
	g.GET("/api/v1/reports/overview/charts", perm(handleOverviewCharts, "reports:manage"))
	g.GET("/api/v1/reports/overview/csat", perm(handleOverviewCSAT, "reports:manage"))
	g.GET("/api/v1/reports/overview/messages", perm(handleOverviewMessageVolume, "reports:manage"))
	g.GET("/api/v1/reports/overview/tags", perm(handleOverviewTagDistribution, "reports:manage"))
	g.GET("/api/v1/reports/overview/heatmap", perm(handleOverviewHeatmap, "reports:manage"))
	g.GET("/api/v1/reports/breakdown", perm(handleReportBreakdown, "reports:manage"))
	g.GET("/api/v1/reports/whatsapp-costs", perm(handleWhatsAppCosts, "reports:manage"))
	g.GET("/api/v1/reports/whatsapp-costs/rates", perm(handleGetWhatsAppRates, "reports:manage"))
	g.PUT("/api/v1/reports/whatsapp-costs/rates", perm(handleUpdateWhatsAppRates, "reports:manage"))

	// Templates.
	g.GET("/api/v1/templates", perm(handleGetTemplates, "templates:manage"))
	g.GET("/api/v1/templates/{id}", perm(handleGetTemplate, "templates:manage"))
	g.POST("/api/v1/templates", perm(handleCreateTemplate, "templates:manage"))
	g.PUT("/api/v1/templates/{id}", perm(handleUpdateTemplate, "templates:manage"))
	g.DELETE("/api/v1/templates/{id}", perm(handleDeleteTemplate, "templates:manage"))

	// Business hours.
	g.GET("/api/v1/business-hours", auth(handleGetBusinessHours))
	g.GET("/api/v1/business-hours/{id}", perm(handleGetBusinessHour, "business_hours:manage"))
	g.POST("/api/v1/business-hours", perm(handleCreateBusinessHours, "business_hours:manage"))
	g.PUT("/api/v1/business-hours/{id}", perm(handleUpdateBusinessHours, "business_hours:manage"))
	g.DELETE("/api/v1/business-hours/{id}", perm(handleDeleteBusinessHour, "business_hours:manage"))

	// SLAs.
	g.GET("/api/v1/sla", auth(handleGetSLAs))
	g.GET("/api/v1/sla/{id}", perm(handleGetSLA, "sla:manage"))
	g.POST("/api/v1/sla", perm(handleCreateSLA, "sla:manage"))
	g.PUT("/api/v1/sla/{id}", perm(handleUpdateSLA, "sla:manage"))
	g.DELETE("/api/v1/sla/{id}", perm(handleDeleteSLA, "sla:manage"))

	// AI completions.
	g.GET("/api/v1/ai/prompts", auth(handleGetAIPrompts))
	g.GET("/api/v1/ai/prompts/{id}", perm(handleGetAIPrompt, "ai:manage"))
	g.POST("/api/v1/ai/prompts", perm(handleCreateAIPrompt, "ai:manage"))
	g.PUT("/api/v1/ai/prompts/{id}", perm(handleUpdateAIPrompt, "ai:manage"))
	g.DELETE("/api/v1/ai/prompts/{id}", perm(handleDeleteAIPrompt, "ai:manage"))
	g.POST("/api/v1/ai/completion", auth(handleAICompletion))

	// AI provider config (completion / embedding).
	g.GET("/api/v1/ai/config/{type}", perm(handleGetAIConfig, "ai:manage"))
	g.PUT("/api/v1/ai/config/{type}", perm(handleUpdateAIConfig, "ai:manage"))
	g.POST("/api/v1/ai/config/{type}/test", perm(handleTestAIConfig, "ai:manage"))

	// AI custom tools.
	g.GET("/api/v1/ai/tools", perm(handleGetAITools, "ai:manage"))
	g.GET("/api/v1/ai/tools/{id}", perm(handleGetAITool, "ai:manage"))
	g.POST("/api/v1/ai/tools", perm(handleCreateAITool, "ai:manage"))
	g.PUT("/api/v1/ai/tools/{id}", perm(handleUpdateAITool, "ai:manage"))
	g.DELETE("/api/v1/ai/tools/{id}", perm(handleDeleteAITool, "ai:manage"))

	// AI knowledge base snippets.
	g.GET("/api/v1/ai/snippets", perm(handleGetAISnippets, "ai:manage"))
	g.POST("/api/v1/ai/snippets", perm(handleCreateAISnippet, "ai:manage"))
	g.POST("/api/v1/ai/snippets/import-url", perm(handleImportAISnippetFromURL, "ai:manage"))
	g.PUT("/api/v1/ai/snippets/{id}", perm(handleUpdateAISnippet, "ai:manage"))
	g.DELETE("/api/v1/ai/snippets/{id}", perm(handleDeleteAISnippet, "ai:manage"))

	// AI assistant: reply drafting + copilot chat.
	g.POST("/api/v1/ai/generate-reply", auth(handleAIGenerateReply))
	g.POST("/api/v1/ai/summarize", perm(handleAISummarizeConversation, "messages:write_private"))
	g.POST("/api/v1/ai/suggest-tags", auth(handleAISuggestTags))
	g.POST("/api/v1/ai/copilot", auth(handleAICopilot))
	g.POST("/api/v1/ai/tool-runs/{id}/approve", auth(handleApproveAIToolRun))
	g.POST("/api/v1/ai/tool-runs/{id}/decline", auth(handleDeclineAIToolRun))
	g.GET("/api/v1/ai/copilot/messages", auth(handleGetCopilotMessages))
	g.DELETE("/api/v1/ai/copilot/messages", auth(handleClearCopilotMessages))

	// Autonomous AI agents (assistants).
	g.GET("/api/v1/ai/assistants/compact", auth(handleGetAIAssistantsCompact))
	g.GET("/api/v1/ai/assistants", perm(handleGetAIAssistants, "ai:manage"))
	g.GET("/api/v1/ai/assistants/{id}", perm(handleGetAIAssistant, "ai:manage"))
	g.POST("/api/v1/ai/assistants", perm(handleCreateAIAssistant, "ai:manage"))
	g.PUT("/api/v1/ai/assistants/{id}", perm(clearsHCCache(handleUpdateAIAssistant), "ai:manage"))
	g.DELETE("/api/v1/ai/assistants/{id}", perm(clearsHCCache(handleDeleteAIAssistant), "ai:manage"))
	g.POST("/api/v1/ai/assistants/{id}/preview", perm(handleAIAssistantPreview, "ai:manage"))
	g.GET("/api/v1/ai/assistants/{id}/stats", perm(handleGetAIAssistantStats, "ai:manage"))

	// External bots act on the conversations assigned to them with their own token.
	g.POST("/api/v1/bot/conversations/{uuid}/actions", handleBotAction)

	// AI FAQ learning: review queue for suggestions mined from resolved conversations + on/off setting.
	g.GET("/api/v1/ai/faq-suggestions", perm(handleGetAIFaqSuggestions, "ai:manage"))
	g.POST("/api/v1/ai/faq-suggestions/{id}/approve", perm(handleApproveAIFaqSuggestion, "ai:manage"))
	g.POST("/api/v1/ai/faq-suggestions/{id}/reject", perm(handleRejectAIFaqSuggestion, "ai:manage"))
	g.GET("/api/v1/ai/faq-learning", perm(handleGetAIFaqLearning, "ai:manage"))
	g.PUT("/api/v1/ai/faq-learning", perm(handleUpdateAIFaqLearning, "ai:manage"))

	// Help centers.
	g.GET("/api/v1/help-centers", perm(handleGetHelpCenters, "help_center:manage"))
	g.GET("/api/v1/help-centers/locales", perm(handleGetHelpCenterLocales, "help_center:manage"))
	g.GET("/api/v1/help-centers/{id}", perm(handleGetHelpCenter, "help_center:manage"))
	g.GET("/api/v1/help-centers/{id}/tree", perm(handleGetHelpCenterTree, "help_center:manage"))
	g.POST("/api/v1/help-centers", perm(clearsHCCache(handleCreateHelpCenter), "help_center:manage"))
	g.PUT("/api/v1/help-centers/{id}", perm(clearsHCCache(handleUpdateHelpCenter), "help_center:manage"))
	g.POST("/api/v1/help-centers/{id}/preview", perm(handleHelpCenterPreview, "help_center:manage"))
	g.PUT("/api/v1/help-centers/{id}/toggle", perm(clearsHCCache(handleToggleHelpCenterActive), "help_center:manage"))
	g.DELETE("/api/v1/help-centers/{id}", perm(clearsHCCache(handleDeleteHelpCenter), "help_center:manage"))
	g.GET("/api/v1/help-centers/{hc_id}/collections", perm(handleGetCollections, "help_center:manage"))
	g.POST("/api/v1/help-centers/{hc_id}/collections", perm(clearsHCCache(handleCreateCollection), "help_center:manage"))
	g.PUT("/api/v1/help-centers/{hc_id}/collections/{id}", perm(clearsHCCache(handleUpdateCollection), "help_center:manage"))
	g.DELETE("/api/v1/help-centers/{hc_id}/collections/{id}", perm(clearsHCCache(handleDeleteCollection), "help_center:manage"))
	g.PUT("/api/v1/help-centers/{hc_id}/collection-sort-order", perm(clearsHCCache(handleUpdateCollectionSortOrders), "help_center:manage"))
	g.PUT("/api/v1/collections/{id}/toggle", perm(clearsHCCache(handleToggleCollection), "help_center:manage"))
	g.PUT("/api/v1/collections/{col_id}/article-sort-order", perm(clearsHCCache(handleUpdateArticleSortOrders), "help_center:manage"))
	g.GET("/api/v1/collections/{col_id}/articles/{id}", perm(handleGetArticle, "help_center:manage"))
	g.POST("/api/v1/collections/{col_id}/articles", perm(clearsHCCache(handleCreateArticle), "help_center:manage"))
	g.DELETE("/api/v1/collections/{col_id}/articles/{id}", perm(clearsHCCache(handleDeleteArticle), "help_center:manage"))
	g.PUT("/api/v1/articles/{id}", perm(clearsHCCache(handleUpdateArticle), "help_center:manage"))
	g.PUT("/api/v1/articles/{id}/collection", perm(clearsHCCache(handleMoveArticle), "help_center:manage"))
	g.PUT("/api/v1/articles/{id}/status", perm(clearsHCCache(handleUpdateArticleStatus), "help_center:manage"))
	g.GET("/api/v1/help-centers/{id}/linkable-articles", perm(handleGetLinkableArticles, "help_center:manage"))
	g.PUT("/api/v1/articles/{id}/link-translation", perm(clearsHCCache(handleLinkArticleTranslation), "help_center:manage"))
	g.PUT("/api/v1/articles/{id}/unlink-translation", perm(clearsHCCache(handleUnlinkArticleTranslation), "help_center:manage"))
	g.GET("/api/v1/help-centers/{id}/insights", perm(handleGetHelpCenterInsights, "help_center:manage"))

	// Public help center JSON API.
	g.GET("/api/v1/public/help-centers/{slug}/tree", rateLimit(handleGetPublicHelpCenterTree, "public"))
	g.GET("/api/v1/public/help-centers/{slug}/articles/{article_slug}", rateLimit(handleGetPublicHelpCenterArticle, "public"))
	g.GET("/api/v1/public/help-centers/{slug}/search", rateLimit(handlePublicHelpCenterSearch, "public"))
	g.POST("/api/v1/public/help-centers/{slug}/articles/{article_slug}/feedback", rateLimit(handleHelpCenterArticleFeedback, "public"))

	// Custom attributes.
	g.GET("/api/v1/custom-attributes", auth(handleGetCustomAttributes))
	g.POST("/api/v1/custom-attributes", perm(handleCreateCustomAttribute, "custom_attributes:manage"))
	g.GET("/api/v1/custom-attributes/{id}", perm(handleGetCustomAttribute, "custom_attributes:manage"))
	g.PUT("/api/v1/custom-attributes/{id}", perm(handleUpdateCustomAttribute, "custom_attributes:manage"))
	g.DELETE("/api/v1/custom-attributes/{id}", perm(handleDeleteCustomAttribute, "custom_attributes:manage"))

	// Actvity logs.
	g.GET("/api/v1/activity-logs", perm(handleGetActivityLogs, "activity_logs:manage"))

	// CSAT.
	g.POST("/api/v1/csat/{uuid}/response", rateLimit(handleSubmitCSATResponse, "public"))

	// User notifications.
	g.GET("/api/v1/notifications", auth(handleGetUserNotifications))
	g.GET("/api/v1/notifications/stats", auth(handleGetUserNotificationStats))
	g.PUT("/api/v1/notifications/{id}/read", auth(handleMarkNotificationAsRead))
	g.PUT("/api/v1/notifications/read-all", auth(handleMarkAllNotificationsAsRead))
	g.DELETE("/api/v1/notifications/{id}", auth(handleDeleteNotification))
	g.DELETE("/api/v1/notifications", auth(handleDeleteAllNotifications))
	g.GET("/api/v1/notifications/preferences", auth(handleGetNotificationPreferences))
	g.PUT("/api/v1/notifications/preferences", auth(handleUpdateNotificationPreferences))
	g.POST("/api/v1/notifications/push-subscriptions", auth(handleCreatePushSubscription))
	g.DELETE("/api/v1/notifications/push-subscriptions", auth(handleDeletePushSubscription))
	g.POST("/api/v1/notifications/push-subscriptions/test", auth(handleTestPushNotification))

	// WebSocket.
	g.GET("/ws", auth(func(r *fastglue.Request) error {
		return handleWS(r, hub)
	}))

	// Live chat widget websocket.
	g.GET("/widget/ws", rateLimit(handleWidgetWS, "widget"))

	// Widget APIs.
	g.GET("/api/v1/widget/chat/settings/launcher", rateLimit(validateWidgetInbox(handleGetChatLauncherSettings), "widget"))
	g.GET("/api/v1/widget/chat/settings", rateLimit(validateWidgetInbox(handleGetChatSettings), "widget"))
	g.POST("/api/v1/widget/chat/campaigns/next", rateLimit(optionalWidgetAuth(handleWidgetCampaign), "widget"))
	g.POST("/api/v1/widget/chat/campaigns/event", rateLimit(optionalWidgetAuth(handleWidgetCampaignEvent), "widget"))
	g.GET("/api/v1/widget/chat/help", rateLimit(optionalWidgetAuth(handleWidgetHelp), "widget"))
	g.GET("/api/v1/widget/chat/help/search", rateLimit(optionalWidgetAuth(handleWidgetHelpSearch), "widget"))
	g.GET("/api/v1/widget/chat/help/articles/{article_slug}", rateLimit(optionalWidgetAuth(handleWidgetHelpArticle), "widget"))
	g.POST("/api/v1/widget/chat/auth/exchange", rateLimit(validateWidgetInbox(handleAuthExchange), "widget"))
	g.GET("/api/v1/widget/chat/auth/me", rateLimit(widgetAuth(handleWidgetAuthMe), "widget"))
	g.POST("/api/v1/widget/chat/conversations/init", rateLimit(widgetAuth(handleChatInit), "widget"))
	g.GET("/api/v1/widget/chat/conversations", rateLimit(widgetAuth(handleGetConversations), "widget"))
	g.POST("/api/v1/widget/chat/conversations/{uuid}/update-last-seen", rateLimit(widgetAuth(handleChatUpdateLastSeen), "widget"))
	g.GET("/api/v1/widget/chat/conversations/{uuid}", rateLimit(widgetAuth(handleChatGetConversation), "widget"))
	g.GET("/api/v1/widget/chat/conversations/{uuid}/transcript", rateLimit(widgetAuth(handleWidgetTranscript), "widget"))
	g.POST("/api/v1/widget/chat/conversations/{uuid}/message", rateLimit(widgetAuth(handleChatSendMessage), "widget"))
	g.POST("/api/v1/widget/chat/conversations/{uuid}/handoff-form", rateLimit(widgetAuth(handleChatSubmitHandoffForm), "widget"))
	g.POST("/api/v1/widget/media/upload", rateLimit(widgetAuth(handleWidgetMediaUpload), "widget"))

	// WhatsApp.
	g.GET("/webhooks/whatsapp/{inbox_id}", rateLimit(handleWhatsAppWebhookVerify, "public"))
	g.POST("/webhooks/whatsapp/{inbox_id}", handleWhatsAppWebhookEvent)

	// API inboxes: an external system posts its customers' messages with the inbox token.
	g.POST("/api/v1/channels/api/{uuid}/messages", handleAPIInboundMessage)

	// Telegram (webhook mode).
	g.POST("/webhooks/telegram/{inbox_id}", handleTelegramWebhook)

	// Facebook Messenger and Instagram.
	g.GET("/webhooks/messenger/{inbox_id}", rateLimit(handleMetaWebhookVerify(metaChannel.ChannelMessenger), "public"))
	g.POST("/webhooks/messenger/{inbox_id}", handleMetaWebhookEvent(metaChannel.ChannelMessenger))
	g.GET("/webhooks/instagram/{inbox_id}", rateLimit(handleMetaWebhookVerify(metaChannel.ChannelInstagram), "public"))
	g.POST("/webhooks/instagram/{inbox_id}", handleMetaWebhookEvent(metaChannel.ChannelInstagram))

	g.GET("/api/v1/whatsapp/contacts/{contact_id}/open-conversation", perm(handleGetWhatsAppOpenConversation, "conversations:read"))

	// WhatsApp templates.
	g.GET("/api/v1/whatsapp/templates", auth(handleListWhatsAppTemplates))
	g.GET("/api/v1/whatsapp/templates/{id}", perm(handleGetWhatsAppTemplate, "inboxes:manage"))
	g.POST("/api/v1/whatsapp/templates", perm(handleCreateWhatsAppTemplate, "inboxes:manage"))
	g.PUT("/api/v1/whatsapp/templates/{id}", perm(handleUpdateWhatsAppTemplate, "inboxes:manage"))
	g.DELETE("/api/v1/whatsapp/templates/{id}", perm(handleDeleteWhatsAppTemplate, "inboxes:manage"))
	g.POST("/api/v1/whatsapp/templates/sync", perm(handleSyncWhatsAppTemplates, "inboxes:manage"))

	// getAndHead registers both methods: uptime checkers and link validators probe with HEAD.
	getAndHead := func(path string, h fastglue.FastRequestHandler) {
		g.GET(path, h)
		g.HEAD(path, h)
	}

	// Frontend pages.
	getAndHead("/", helpCenterHostHome(notAuthPage(serveIndexPage)))
	g.GET("/widget", validateWidgetInbox(serveWidgetIndexPage))
	g.GET("/inboxes/{all:*}", authPage(serveIndexPage))
	g.GET("/teams/{all:*}", authPage(serveIndexPage))
	g.GET("/views/{all:*}", authPage(serveIndexPage))
	g.GET("/admin/{all:*}", authPage(serveIndexPage))
	g.GET("/contacts/{all:*}", authPage(serveIndexPage))
	g.GET("/reports/{all:*}", authPage(serveIndexPage))
	g.GET("/campaigns/{all:*}", authPage(serveIndexPage))
	g.GET("/account/{all:*}", authPage(serveIndexPage))
	g.GET("/reset-password", notAuthPage(serveIndexPage))
	g.GET("/set-password", notAuthPage(serveIndexPage))

	// Assets and static files.
	// FIXME: Reduce the number of routes.
	g.GET("/widget.js", serveWidgetJS)
	g.GET("/assets/{all:*}", serveFrontendStaticFiles)
	g.GET("/widget/assets/{all:*}", serveWidgetStaticFiles)
	g.GET("/images/{all:*}", serveFrontendStaticFiles)
	g.GET("/manifest.webmanifest", serveManifest)
	g.GET("/sw.js", serveServiceWorker)
	g.GET("/static/public/static/fonts.css", serveBrandFontsCSS)
	g.GET("/static/public/{all:*}", serveStaticFiles)

	// Public pages.
	getAndHead("/robots.txt", rateLimit(handleRobotsTxt, "public"))
	getAndHead("/sitemap.xml", rateLimit(handleSitemapIndex, "public"))
	getAndHead("/hc/{slug}", rateLimit(handleRedirectHelpCenterHome, "public"))
	getAndHead("/hc/{slug}/{locale}", rateLimit(cachedHCPage(handleShowHelpCenterHome), "public"))
	getAndHead("/hc/{slug}/{locale}/sitemap.xml", rateLimit(handleHelpCenterSitemap, "public"))
	getAndHead("/hc/{slug}/{locale}/search", rateLimit(cachedHCNoIndexPage(handleHelpCenterSearch), "public"))
	getAndHead("/hc/{slug}/{locale}/collections/{collection_slug}", rateLimit(cachedHCPage(handleShowHelpCenterCollection), "public"))
	getAndHead("/hc/{slug}/{locale}/articles/{article_slug}", rateLimit(countArticleView(cachedHCPage(handleShowHelpCenterArticle)), "public"))

	g.GET("/csat/{uuid}", rateLimit(handleShowCSAT, "public"))
	g.GET("/csat/{uuid}/widget", rateLimit(handleShowCSATWidget, "public"))
	g.POST("/csat/{uuid}", rateLimit(handleUpdateCSATResponse, "public"))

	// Health check.
	g.GET("/health", handleHealthCheck)
}

// serveIndexPage serves the main index page of the application.
func serveIndexPage(r *fastglue.Request) error {
	app := r.Context.(*App)

	// Prevent caching of the index page.
	r.RequestCtx.Response.Header.Add("Cache-Control", "no-store, no-cache, must-revalidate, post-check=0, pre-check=0")
	r.RequestCtx.Response.Header.Add("Pragma", "no-cache")
	r.RequestCtx.Response.Header.Add("Expires", "-1")

	r.RequestCtx.Response.Header.Set("Content-Security-Policy", "frame-ancestors 'self'")
	r.RequestCtx.Response.Header.Set("X-Frame-Options", "SAMEORIGIN")

	// Serve the index.html file from the embedded filesystem.
	file, err := app.fs.Get(path.Join(frontendDir, "index.html"))
	if err != nil {
		return r.SendErrorEnvelope(http.StatusNotFound, app.i18n.T("validation.notFoundFile"), nil, envelope.NotFoundError)
	}
	r.RequestCtx.Response.Header.Set("Content-Type", "text/html")
	r.RequestCtx.Response.SetBodyRaw(file.ReadBytes())

	// Set CSRF cookie if not already set.
	if err := app.auth.SetCSRFCookie(r); err != nil {
		app.lo.Error("error setting csrf cookie", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	return nil
}

// serveWidgetIndexPage serves the widget index page of the application.
func serveWidgetIndexPage(r *fastglue.Request) error {
	app := r.Context.(*App)

	// Prevent caching of the index page.
	r.RequestCtx.Response.Header.Add("Cache-Control", "no-store, no-cache, must-revalidate, post-check=0, pre-check=0")
	r.RequestCtx.Response.Header.Add("Pragma", "no-cache")
	r.RequestCtx.Response.Header.Add("Expires", "-1")

	// CSP headers if trusted domains is set.
	if config, err := getWidgetConfig(r); err == nil && len(config.TrustedDomains) > 0 {
		csp := "frame-ancestors 'self' " + strings.Join(config.TrustedDomains, " ")
		r.RequestCtx.Response.Header.Set("Content-Security-Policy", csp)
	}

	// Serve the index.html file from the embedded filesystem.
	file, err := app.fs.Get(path.Join(widgetDir, "index.html"))
	if err != nil {
		return r.SendErrorEnvelope(http.StatusNotFound, app.i18n.T("validation.notFoundFile"), nil, envelope.NotFoundError)
	}
	r.RequestCtx.Response.Header.Set("Content-Type", "text/html")
	r.RequestCtx.Response.SetBodyRaw(file.ReadBytes())

	return nil
}

// serveStaticFiles serves static assets from the filesystem.
func serveStaticFiles(r *fastglue.Request) error {
	app := r.Context.(*App)

	filePath := string(r.RequestCtx.Path())

	file, err := app.fs.Get(filePath)
	if err != nil {
		return r.SendErrorEnvelope(http.StatusNotFound, app.i18n.T("validation.notFoundFile"), nil, envelope.NotFoundError)
	}

	body := file.ReadBytes()
	ext := filepath.Ext(filePath)
	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = http.DetectContentType(body)
	}
	r.RequestCtx.Response.Header.Set("Content-Type", contentType)
	r.RequestCtx.Response.Header.Set("Cache-Control", "public, max-age=86400")
	r.RequestCtx.Response.SetBodyRaw(body)
	return nil
}

var brandFontsCSS = brand.Current().CSS()

// serveBrandFontsCSS serves fonts.css, generated from the font in brand/brand.json.
func serveBrandFontsCSS(r *fastglue.Request) error {
	r.RequestCtx.Response.Header.Set("Content-Type", "text/css; charset=utf-8")
	r.RequestCtx.Response.Header.Set("Cache-Control", "public, max-age=86400")
	r.RequestCtx.Response.SetBodyString(brandFontsCSS)
	return nil
}

// serveFrontendStaticFiles serves static assets from the embedded filesystem.
func serveFrontendStaticFiles(r *fastglue.Request) error {
	app := r.Context.(*App)

	// Get the requested file path.
	filePath := string(r.RequestCtx.Path())

	// Fetch and serve the file from the embedded filesystem.
	finalPath := filepath.Join(frontendDir, filePath)
	file, err := app.fs.Get(finalPath)
	if err != nil {
		return r.SendErrorEnvelope(http.StatusNotFound, app.i18n.T("validation.notFoundFile"), nil, envelope.NotFoundError)
	}

	body := file.ReadBytes()
	ext := filepath.Ext(filePath)
	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = http.DetectContentType(body)
	}
	r.RequestCtx.Response.Header.Set("Content-Type", contentType)
	r.RequestCtx.Response.SetBodyRaw(body)
	return nil
}

func serveManifest(r *fastglue.Request) error {
	return serveMainFrontendFile(r, "manifest.webmanifest", "application/manifest+json", "no-cache")
}

func serveServiceWorker(r *fastglue.Request) error {
	r.RequestCtx.Response.Header.Set("Service-Worker-Allowed", "/")
	return serveMainFrontendFile(r, "sw.js", "application/javascript", "no-cache")
}

func serveMainFrontendFile(r *fastglue.Request, name, contentType, cacheControl string) error {
	app := r.Context.(*App)
	file, err := app.fs.Get(filepath.Join(frontendDir, name))
	if err != nil {
		return r.SendErrorEnvelope(http.StatusNotFound, app.i18n.T("validation.notFoundFile"), nil, envelope.NotFoundError)
	}
	r.RequestCtx.Response.Header.Set("Content-Type", contentType)
	r.RequestCtx.Response.Header.Set("Cache-Control", cacheControl)
	r.RequestCtx.SetBody(file.ReadBytes())
	return nil
}

// serveWidgetStaticFiles serves widget static assets from the embedded filesystem.
func serveWidgetStaticFiles(r *fastglue.Request) error {
	app := r.Context.(*App)

	filePath := string(r.RequestCtx.Path())
	finalPath := filepath.Join(widgetDir, strings.TrimPrefix(filePath, "/widget"))

	file, err := app.fs.Get(finalPath)
	if err != nil {
		return r.SendErrorEnvelope(http.StatusNotFound, app.i18n.T("validation.notFoundFile"), nil, envelope.NotFoundError)
	}

	body := file.ReadBytes()
	ext := filepath.Ext(filePath)
	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = http.DetectContentType(body)
	}
	r.RequestCtx.Response.Header.Set("Content-Type", contentType)
	r.RequestCtx.Response.SetBodyRaw(body)
	return nil
}

// serveWidgetJS serves the widget JavaScript file.
func serveWidgetJS(r *fastglue.Request) error {
	app := r.Context.(*App)

	r.RequestCtx.Response.Header.Set("Content-Type", "application/javascript")
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	r.RequestCtx.Response.Header.Set("Pragma", "no-cache")
	r.RequestCtx.Response.Header.Set("Expires", "0")

	file, err := app.fs.Get("static/widget.js")
	if err != nil {
		return r.SendErrorEnvelope(http.StatusNotFound, app.i18n.T("validation.notFoundFile"), nil, envelope.NotFoundError)
	}

	r.RequestCtx.Response.SetBodyRaw(file.ReadBytes())
	return nil
}

// getIDsParam parses a comma separated list of positive IDs from a query param.
func getIDsParam(r *fastglue.Request, name string) []int {
	raw := strings.TrimSpace(string(r.RequestCtx.QueryArgs().Peek(name)))
	if raw == "" {
		return nil
	}
	var ids []int
	for part := range strings.SplitSeq(raw, ",") {
		id, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || id <= 0 {
			continue
		}
		ids = append(ids, id)
		if len(ids) == maxIDsParam {
			break
		}
	}
	return ids
}

// getPagination extracts page and page_size from query params with defaults.
func getPagination(r *fastglue.Request) (page, pageSize int) {
	page, _ = strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("page")))
	pageSize, _ = strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("page_size")))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 30
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}
	return page, pageSize
}

// getOptionalPagination reads page/page_size, returning pageSize 0 (fetch everything) when absent.
func getOptionalPagination(r *fastglue.Request) (page, pageSize int) {
	page, _ = strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("page")))
	pageSize, _ = strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("page_size")))
	if page < 1 {
		page = 1
	}
	if pageSize < 0 {
		pageSize = 0
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}
	return page, pageSize
}

// sendErrorEnvelope sends a standardized error response to the client.
func sendErrorEnvelope(r *fastglue.Request, err error) error {
	e, ok := err.(envelope.Error)
	if !ok {
		app := r.Context.(*App)
		app.lo.Error("non-envelope error reached sendErrorEnvelope", "path", string(r.RequestCtx.Path()), "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError,
			app.i18n.T("globals.messages.somethingWentWrong"), nil, fastglue.ErrorType(envelope.GeneralError))
	}
	return r.SendErrorEnvelope(e.Code, e.Error(), e.Data, fastglue.ErrorType(e.ErrorType))
}

// healthCheckTimeout bounds the database ping, so a hung connection fails the check instead of stalling it.
const healthCheckTimeout = 3 * time.Second

// handleHealthCheck handles the health check endpoint. It reports healthy only while the database
// and Redis (sessions, cache, queues) answer.
func handleHealthCheck(r *fastglue.Request) error {
	app := r.Context.(*App)

	ctx, cancel := context.WithTimeout(context.Background(), healthCheckTimeout)
	defer cancel()
	if err := app.db.PingContext(ctx); err != nil {
		app.lo.Error("health check: database unreachable", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusServiceUnavailable, "database unreachable", nil, envelope.GeneralError)
	}
	if app.redis != nil {
		if err := app.redis.Ping(ctx).Err(); err != nil {
			app.lo.Error("health check: redis unreachable", "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusServiceUnavailable, "redis unreachable", nil, envelope.GeneralError)
		}
	}
	return r.SendEnvelope(true)
}
