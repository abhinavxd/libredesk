// Package conversation manages conversations and messages.
package conversation

import (
	"cmp"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	htmltemplate "html/template"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/abhinavxd/libredesk/internal/authz"
	authzmodels "github.com/abhinavxd/libredesk/internal/authz/models"
	"github.com/abhinavxd/libredesk/internal/automation"
	amodels "github.com/abhinavxd/libredesk/internal/automation/models"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	pmodels "github.com/abhinavxd/libredesk/internal/conversation/priority/models"
	smodels "github.com/abhinavxd/libredesk/internal/conversation/status/models"
	"github.com/abhinavxd/libredesk/internal/csat"
	csatModels "github.com/abhinavxd/libredesk/internal/csat/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	hcmodels "github.com/abhinavxd/libredesk/internal/helpcenter/models"
	"github.com/abhinavxd/libredesk/internal/inbox"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	mmodels "github.com/abhinavxd/libredesk/internal/media/models"
	notifier "github.com/abhinavxd/libredesk/internal/notification"
	nmodels "github.com/abhinavxd/libredesk/internal/notification/models"
	slaModels "github.com/abhinavxd/libredesk/internal/sla/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	tmodels "github.com/abhinavxd/libredesk/internal/team/models"
	"github.com/abhinavxd/libredesk/internal/template"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	wtmodels "github.com/abhinavxd/libredesk/internal/whatsapp/template/models"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/jmoiron/sqlx/types"
	"github.com/knadh/go-i18n"
	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

var (
	//go:embed queries.sql
	efs                             embed.FS
	errConversationNotFound         = errors.New("conversation not found")
	ErrConversationAlreadyAssigned  = errors.New("conversation already assigned")
	ErrAssigneeUnavailable          = errors.New("assignee is unavailable")
	ErrMessageNotFound              = errors.New("message not found")
	conversationsAllowedFields      = []string{"status_id", "priority_id", "assigned_team_id", "assigned_user_id", "inbox_id", "last_message_at", "last_interaction_at", "last_interaction_sender", "created_at", "waiting_since", "next_sla_deadline_at", "snoozed_until", "sla_policy_id"}
	conversationStatusAllowedFields = []string{"id", "name"}
	usersAllowedFields              = []string{"email", "external_user_id"}
	inboxesAllowedFields            = []string{"channel"}
)

const (
	conversationsListMaxPageSize = 500

	// A replacement SLA starts a new set of targets for the conversation.
	latestAppliedSLA = `FROM applied_slas WHERE conversation_id = conversations.id ORDER BY created_at DESC, id DESC LIMIT 1`

	automationNotifyEmailContent = `<p style="white-space: pre-line;">{{ .Message.Content }}</p>

<p>
<a href="{{ RootURL }}/inboxes/all/conversation/{{ .Conversation.UUID }}">#{{ .Conversation.ReferenceNumber }}</a>
</p>`
	newReplyEmailDelay = 5 * time.Minute
)

var ListFilterRenderers = dbutil.FieldRenderers{
	"conversations": {
		"tags":                 {Render: renderTagFilter},
		"created_at":           {Timestamp: "conversations.created_at"},
		"waiting_since":        {Timestamp: "conversations.waiting_since"},
		"snoozed_until":        {Timestamp: "conversations.snoozed_until"},
		"last_message_at":      {Timestamp: "conversations.last_message_at"},
		"last_interaction_at":  {Timestamp: "conversations.last_interaction_at"},
		"next_sla_deadline_at": {Timestamp: "conversations.next_sla_deadline_at"},
		"first_reply_at":       {Timestamp: "conversations.first_reply_at"},
		"last_resolved_at":     {Timestamp: "conversations.last_resolved_at"},
		"last_incoming_at": {Timestamp: `(SELECT MAX(created_at) FROM conversation_messages
			WHERE conversation_id = conversations.id AND type = 'incoming')`},
		"csat_responded_at": {Timestamp: `(SELECT MAX(response_timestamp) FROM csat_responses
			WHERE conversation_id = conversations.id)`},
		"last_ai_handoff_at": {Timestamp: `(SELECT MAX(created_at) FROM ai_agent_events
			WHERE conversation_id = conversations.id AND type = 'handoff')`},
		"first_response_breached_at": {Timestamp: "(SELECT first_response_breached_at " + latestAppliedSLA + ")"},
		"resolution_breached_at":     {Timestamp: "(SELECT resolution_breached_at " + latestAppliedSLA + ")"},
		"next_response_breached_at": {Timestamp: `(SELECT MAX(breached_at) FROM sla_events
			WHERE type = 'next_response' AND applied_sla_id = (SELECT id ` + latestAppliedSLA + `))`},
	},
}

var ListFilterAllowedFields = dbutil.AllowedFields{
	"conversations":         conversationsAllowedFields,
	"conversation_statuses": conversationStatusAllowedFields,
	"users":                 usersAllowedFields,
	"inboxes":               inboxesAllowedFields,
}

type notificationDispatcher interface {
	Send(nmodels.Notification) ([]nmodels.DeliveryResult, error)
}

type articleReferenceStore interface {
	GetArticleReferences([]int) ([]hcmodels.ArticleReference, error)
}

// Manager handles the operations related to conversations
type Manager struct {
	q                          queries
	inboxStore                 inboxStore
	userStore                  userStore
	teamStore                  teamStore
	mediaStore                 mediaStore
	statusStore                statusStore
	priorityStore              priorityStore
	slaStore                   slaStore
	articleReferenceStore      articleReferenceStore
	settingsStore              settingsStore
	csatStore                  csatStore
	webhookStore               webhookStore
	dispatcher                 notificationDispatcher
	lo                         *logf.Logger
	db                         *sqlx.DB
	i18n                       *i18n.I18n
	automation                 *automation.Engine
	wsHub                      *ws.Hub
	template                   *template.Manager
	whatsappTemplate           WhatsAppTemplateStore
	incomingMessageQueue       chan models.IncomingMessage
	outgoingMessageQueue       chan models.Message
	incomingProcessingMessages sync.Map
	outgoingProcessingMessages sync.Map
	closed                     bool
	closedMu                   sync.RWMutex
	wg                         sync.WaitGroup
	continuityConfig           ContinuityConfig
	subjectRefFormat           string
	aiAgent                    AIAgentEngine
	customAttributeStore       customAttributeStore
}

type savedAttributes struct {
	CustomAttributes json.RawMessage `db:"custom_attributes"`
	Changed          bool            `db:"changed"`
}

type replyNotificationGroup struct {
	nType      nmodels.NotificationType
	tmpl       string
	title      string
	recipients []umodels.User
}

// AIAgentEngine is notified when a conversation assigned to an AI assistant may need a response.
type AIAgentEngine interface {
	HandleConversationEvent(conversationID, assigneeUserID int)
	HandleConversationResolved(conversationID int)
	AssistantExpectation(userID int) string
}

// SetAIAgent wires the AI agent engine after construction to avoid an import cycle.
func (c *Manager) SetAIAgent(e AIAgentEngine) {
	c.aiAgent = e
}

// WidgetConversationView represents the conversation data for widget clients
type WidgetConversationView struct {
	UUID                  string      `json:"uuid"`
	Status                string      `json:"status"`
	Assignee              interface{} `json:"assignee"`
	BusinessHoursID       *int        `json:"business_hours_id,omitempty"`
	WorkingHoursUTCOffset *int        `json:"working_hours_utc_offset,omitempty"`
}

// WidgetConversationResponse represents the full conversation response for widget with messages
type WidgetConversationResponse struct {
	Conversation          models.ChatConversation `json:"conversation"`
	Messages              []models.ChatMessage    `json:"messages"`
	BusinessHoursID       *int                    `json:"business_hours_id,omitempty"`
	WorkingHoursUTCOffset *int                    `json:"working_hours_utc_offset,omitempty"`
}

type slaStore interface {
	ApplySLA(startTime time.Time, conversationID, assignedTeamID, slaID int) (slaModels.SLAPolicy, error)
	CreateNextResponseSLAEvent(conversationID, appliedSLAID, slaPolicyID, assignedTeamID int) (time.Time, error)
	SetLatestSLAEventMetAt(appliedSLAID int, metric string) (time.Time, error)
	EvaluateConversationSLA(conversationID int) error
}

type statusStore interface {
	Get(int) (smodels.Status, error)
}

type priorityStore interface {
	Get(int) (pmodels.Priority, error)
}

type teamStore interface {
	Get(int) (tmodels.Team, error)
	UserBelongsToTeam(userID, teamID int) (bool, error)
	GetMembers(int) ([]tmodels.TeamMember, error)
}

type userStore interface {
	Get(int, string, []string) (umodels.User, error)
	GetAgentCachedOrLoad(int) (umodels.User, error)
	GetSystemUser() (umodels.User, error)
	ResolveContact(user *umodels.User, policy umodels.ContactPolicy) error
	UpgradeVisitorToContact(visitorID int, email string) (bool, error)
	GetChannelRecipient(contactID int, channel, accountID string) (string, error)
	LinkChannelIdentity(contactID int, channel, identifier string) (int, error)
	SendContactWebhook(event wmodels.WebhookEvent, id int)
	SaveCustomAttributes(id int, attributes map[string]any, replace bool) error
	RemoveCustomAttribute(id int, key string) error
}

type mediaStore interface {
	Get(id int, uuid string) (mmodels.Media, error)
	GetBlob(name string) ([]byte, error)
	GetURL(uuid, contentType, fileName string) string
	GetSignedURL(name string) string
	GetThumbnailURL(uuid string) string
	LinkMessageMediaTx(tx *sqlx.Tx, messageID int, media []mmodels.Media, inlineUUIDs []string, uploadedBy int) error
	GetByModel(id int, model string) ([]mmodels.Media, error)
	GetByContentIDs(contentIDs []string, conversationUUID string) ([]mmodels.Media, error)
	GetDraftInlineMedia(uuid string, conversationID, userID int) (mmodels.Media, error)
	ContentIDExists(contentID, conversationUUID string) (bool, string, error)
	Upload(fileName, contentType string, content io.ReadSeeker) (string, string, error)
	UploadAndInsert(fileName, contentType, contentID string, modelType null.String, modelID null.Int, content io.ReadSeeker, fileSize int, disposition null.String, meta []byte, private bool) (mmodels.Media, error)
	Delete(name string) error
}

type inboxStore interface {
	Get(int) (inbox.Inbox, error)
	GetDBRecord(any) (imodels.Inbox, error)
	GetAll() ([]imodels.Inbox, error)
}

type settingsStore interface {
	GetAppRootURL() (string, error)
	GetByPrefix(prefix string) (types.JSONText, error)
	Get(key string) (types.JSONText, error)
}

type csatStore interface {
	Create(conversationID int) (csatModels.CSATResponse, error)
	Get(uuid string) (csatModels.CSATResponse, error)
	UpdateResponse(uuid string, score int, feedback string, meta json.RawMessage) error
	MakePublicURL(appBaseURL, uuid string) string
}

type webhookStore interface {
	HasSubscribers(event wmodels.WebhookEvent) bool
	TriggerEvent(event wmodels.WebhookEvent, data any)
	TriggerWebhook(webhookID int, event wmodels.WebhookEvent, data any)
}

type WhatsAppTemplateStore interface {
	GetByID(id int) (wtmodels.Template, error)
	GetByName(inboxID int, name string) (wtmodels.Template, error)
	GetApproved(inboxID int, name, language string) (wtmodels.Template, error)
}

// ContinuityConfig holds configuration for conversation continuity emails
type ContinuityConfig struct {
	BatchCheckInterval time.Duration
}

// Opts holds the options for creating a new Manager.
type Opts struct {
	DB                       *sqlx.DB
	Lo                       *logf.Logger
	OutgoingMessageQueueSize int
	IncomingMessageQueueSize int
	ContinuityConfig         *ContinuityConfig
	SubjectRefFormat         string
}

// New initializes a new conversation Manager.
func New(
	wsHub *ws.Hub,
	i18n *i18n.I18n,
	slaStore slaStore,
	statusStore statusStore,
	priorityStore priorityStore,
	inboxStore inboxStore,
	userStore userStore,
	teamStore teamStore,
	mediaStore mediaStore,
	settingsStore settingsStore,
	csatStore csatStore,
	automation *automation.Engine,
	template *template.Manager,
	webhook webhookStore,
	dispatcher notificationDispatcher,
	opts Opts) (*Manager, error) {

	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, opts.DB, efs); err != nil {
		return nil, err
	}

	// Default continuity config
	continuityConfig := ContinuityConfig{
		BatchCheckInterval: 5 * time.Minute,
	}

	// Override with provided config if available
	if opts.ContinuityConfig != nil {
		if opts.ContinuityConfig.BatchCheckInterval > 0 {
			continuityConfig.BatchCheckInterval = opts.ContinuityConfig.BatchCheckInterval
		}
	}

	subjectRefFormat := opts.SubjectRefFormat
	if subjectRefFormat == "" {
		subjectRefFormat = "#{ref}"
	} else if !strings.Contains(subjectRefFormat, "{ref}") {
		return nil, fmt.Errorf("conversation.subject_ref_format must contain {ref} placeholder")
	}

	c := &Manager{
		q:                          q,
		wsHub:                      wsHub,
		i18n:                       i18n,
		dispatcher:                 dispatcher,
		inboxStore:                 inboxStore,
		userStore:                  userStore,
		teamStore:                  teamStore,
		mediaStore:                 mediaStore,
		settingsStore:              settingsStore,
		csatStore:                  csatStore,
		webhookStore:               webhook,
		slaStore:                   slaStore,
		statusStore:                statusStore,
		priorityStore:              priorityStore,
		automation:                 automation,
		template:                   template,
		db:                         opts.DB,
		lo:                         opts.Lo,
		incomingMessageQueue:       make(chan models.IncomingMessage, opts.IncomingMessageQueueSize),
		outgoingMessageQueue:       make(chan models.Message, opts.OutgoingMessageQueueSize),
		outgoingProcessingMessages: sync.Map{},
		continuityConfig:           continuityConfig,
		subjectRefFormat:           subjectRefFormat,
	}

	return c, nil
}

// SetWhatsAppTemplateStore wires the WhatsApp template store after construction. Nil disables template sends.
func (m *Manager) SetWhatsAppTemplateStore(s WhatsAppTemplateStore) {
	m.whatsappTemplate = s
}

type queries struct {
	LockCampaignDelivery     *sqlx.Stmt `query:"lock-campaign-delivery"`
	CompleteCampaignDelivery *sqlx.Stmt `query:"complete-campaign-delivery"`
	AssignProactiveTeam      *sqlx.Stmt `query:"assign-proactive-team"`
	// Conversation queries.
	GetConversationUUID                 *sqlx.Stmt `query:"get-conversation-uuid"`
	GetConversationInboxContact         *sqlx.Stmt `query:"get-conversation-inbox-contact"`
	GetConversation                     *sqlx.Stmt `query:"get-conversation"`
	GetConversationListItem             *sqlx.Stmt `query:"get-conversation-list-item"`
	GetConversationsCreatedAfter        *sqlx.Stmt `query:"get-conversations-created-after"`
	GetUnassignedConversations          *sqlx.Stmt `query:"get-unassigned-conversations"`
	GetConversations                    string     `query:"get-conversations"`
	GetConversationsPageBase            string     `query:"get-conversations-page-base"`
	GetContactChatConversations         *sqlx.Stmt `query:"get-contact-chat-conversations"`
	GetContactPortalConversations       *sqlx.Stmt `query:"get-contact-portal-conversations"`
	MarkPortalConversationRead          *sqlx.Stmt `query:"mark-portal-conversation-read"`
	GetPortalReplyCC                    *sqlx.Stmt `query:"get-portal-reply-cc"`
	GetChatConversation                 *sqlx.Stmt `query:"get-chat-conversation"`
	GetContactPreviousConversations     *sqlx.Stmt `query:"get-contact-previous-conversations"`
	GetContactConversationsForAI        *sqlx.Stmt `query:"get-contact-conversations-for-ai"`
	GetConversationsByContactEmailForAI *sqlx.Stmt `query:"get-conversations-by-contact-email-for-ai"`
	GetConversationParticipants         *sqlx.Stmt `query:"get-conversation-participants"`
	GetConversationParticipantAgents    *sqlx.Stmt `query:"get-conversation-participant-agents"`
	GetUserActiveConversationsCount     *sqlx.Stmt `query:"get-user-active-conversations-count"`
	GetSidebarStandardCounts            *sqlx.Stmt `query:"get-sidebar-standard-counts"`
	GetConversationsCountBase           string     `query:"get-conversations-count-base"`
	StartConversationWaitingSince       *sqlx.Stmt `query:"start-conversation-waiting-since"`
	UpdateConversationReplyTimestamps   *sqlx.Stmt `query:"update-conversation-reply-timestamps"`
	UpdateConversationContactLastSeen   *sqlx.Stmt `query:"update-conversation-contact-last-seen"`
	UpsertUserLastSeen                  *sqlx.Stmt `query:"upsert-user-last-seen"`
	MarkConversationUnread              *sqlx.Stmt `query:"mark-conversation-unread"`
	UpdateConversationAssignedUser      *sqlx.Stmt `query:"update-conversation-assigned-user"`
	ClaimUnassignedConversation         *sqlx.Stmt `query:"claim-unassigned-conversation"`
	UpdateConversationAssignedTeam      *sqlx.Stmt `query:"update-conversation-assigned-team"`
	UpdateConversationCustomAttributes  *sqlx.Stmt `query:"update-conversation-custom-attributes"`
	MergeConversationCustomAttributes   *sqlx.Stmt `query:"merge-conversation-custom-attributes"`
	RemoveConversationCustomAttribute   *sqlx.Stmt `query:"remove-conversation-custom-attribute"`
	UpdateConversationSubject           *sqlx.Stmt `query:"update-conversation-subject"`
	UpdateConversationPriority          *sqlx.Stmt `query:"update-conversation-priority"`
	UpdateConversationStatus            *sqlx.Stmt `query:"update-conversation-status"`
	UpdateConversationLastMessage       *sqlx.Stmt `query:"update-conversation-last-message"`
	InsertConversationParticipant       *sqlx.Stmt `query:"insert-conversation-participant"`
	CheckConversationCap                *sqlx.Stmt `query:"check-conversation-cap"`
	LockCappedConversationContact       *sqlx.Stmt `query:"lock-capped-conversation-contact"`
	InsertConversation                  *sqlx.Stmt `query:"insert-conversation"`
	AddConversationTags                 *sqlx.Stmt `query:"add-conversation-tags"`
	SetConversationTags                 *sqlx.Stmt `query:"set-conversation-tags"`
	RemoveConversationTags              *sqlx.Stmt `query:"remove-conversation-tags"`
	GetConversationTags                 *sqlx.Stmt `query:"get-conversation-tags"`
	GetOpenConversationUUIDsByAssignee  *sqlx.Stmt `query:"get-open-conversation-uuids-by-assignee"`
	UnassignOpenConversation            *sqlx.Stmt `query:"unassign-open-conversation"`
	ReOpenConversation                  *sqlx.Stmt `query:"re-open-conversation"`
	UnsnoozeAll                         *sqlx.Stmt `query:"unsnooze-all"`
	DeleteConversation                  *sqlx.Stmt `query:"delete-conversation"`
	RemoveConversationAssignee          *sqlx.Stmt `query:"remove-conversation-assignee"`

	// Draft queries.
	UpsertConversationDraft *sqlx.Stmt `query:"upsert-conversation-draft"`
	GetAllUserDrafts        *sqlx.Stmt `query:"get-all-user-drafts"`
	DeleteConversationDraft *sqlx.Stmt `query:"delete-conversation-draft"`
	DeleteStaleDrafts       *sqlx.Stmt `query:"delete-stale-drafts"`

	// Message queries.
	GetMessage                         *sqlx.Stmt `query:"get-message"`
	GetCSATMessages                    *sqlx.Stmt `query:"get-csat-messages"`
	GetMessages                        string     `query:"get-messages"`
	GetContactUnreadPreviewMessages    *sqlx.Stmt `query:"get-contact-unread-preview-messages"`
	GetOutgoingPendingMessages         *sqlx.Stmt `query:"get-outgoing-pending-messages"`
	GetMessageSourceIDs                *sqlx.Stmt `query:"get-message-source-ids"`
	GetPreviousMessages                *sqlx.Stmt `query:"get-previous-messages"`
	GetEmailSenderMessage              *sqlx.Stmt `query:"get-email-sender-message"`
	GetAutomatedReplyMessage           *sqlx.Stmt `query:"get-automated-reply-message"`
	GetConversationUUIDFromMessageUUID *sqlx.Stmt `query:"get-conversation-uuid-from-message-uuid"`
	MessageExistsBySourceID            *sqlx.Stmt `query:"message-exists-by-source-id"`
	GetConversationByMessageID         *sqlx.Stmt `query:"get-conversation-by-message-id"`
	InsertMessage                      *sqlx.Stmt `query:"insert-message"`
	UpdateMessageStatus                *sqlx.Stmt `query:"update-message-status"`
	MarkMessagePendingForRetry         *sqlx.Stmt `query:"mark-message-pending-for-retry"`
	GetPendingHandoffPrompt            *sqlx.Stmt `query:"get-pending-handoff-prompt"`
	SubmitHandoffForm                  *sqlx.Stmt `query:"submit-handoff-form"`
	UpdateMessageSourceID              *sqlx.Stmt `query:"update-message-source-id"`
	UpdateMessageSourceIDByUUID        *sqlx.Stmt `query:"update-message-source-id-by-uuid"`
	ApplyWhatsAppMessageStatus         *sqlx.Stmt `query:"apply-whatsapp-message-status"`
	MergeMessageMetaByUUID             *sqlx.Stmt `query:"merge-message-meta-by-uuid"`
	GetWhatsAppInboundMessage          *sqlx.Stmt `query:"get-whatsapp-inbound-message"`
	GetWhatsAppReadReceiptTarget       *sqlx.Stmt `query:"get-whatsapp-read-receipt-target"`
	UpdateConversationLastInboundAt    *sqlx.Stmt `query:"update-conversation-last-inbound-at"`
	GetContactWindowInboundAt          *sqlx.Stmt `query:"get-contact-window-inbound-at"`
	GetLatestOpenConversationByContact *sqlx.Stmt `query:"get-latest-open-conversation-by-contact-inbox"`
	GetReopenableConversationByContact *sqlx.Stmt `query:"get-latest-reopenable-conversation-by-contact-inbox"`
	DeleteMessage                      *sqlx.Stmt `query:"delete-message"`
	DeletePrivateMessage               *sqlx.Stmt `query:"delete-private-message"`

	// Conversation continuity queries.
	GetOfflineLiveChatConversations *sqlx.Stmt `query:"get-offline-livechat-conversations"`
	GetUnreadMessages               *sqlx.Stmt `query:"get-unread-messages"`
	MarkMessagesContinuityEmailed   *sqlx.Stmt `query:"mark-messages-continuity-emailed"`
	UpdateContinuityEmailTracking   *sqlx.Stmt `query:"update-continuity-email-tracking"`

	// Mention queries.
	InsertMention *sqlx.Stmt `query:"insert-mention"`

	// Broadcast queries.
	GetActiveLivechatConversationsByAgent *sqlx.Stmt `query:"get-active-livechat-conversations-by-agent"`

	// WS list-subscribe authz.
	FilterAuthorizedListUUIDs          *sqlx.Stmt `query:"filter-authorized-list-uuids"`
	GetConversationUUIDsByContact      *sqlx.Stmt `query:"get-conversation-uuids-by-contact"`
	GetConversationUUIDsByContactInbox *sqlx.Stmt `query:"get-conversation-uuids-by-contact-inbox"`
}

// CreateConversation atomically enforces the contact's conversation cap when maxConversations is positive.
func (c *Manager) CreateConversation(contactID, inboxID int, lastMessage string, lastMessageAt time.Time, subject string, appendRefNumToSubject bool, meta, customAttributes map[string]any, maxConversations int, rateLimitWindow time.Duration) (int, string, error) {
	stmt := c.q.InsertConversation
	var tx *sqlx.Tx
	if maxConversations > 0 {
		var err error
		tx, err = c.db.Beginx()
		if err != nil {
			return 0, "", err
		}
		defer tx.Rollback()
		if err := c.lockCappedConversationContact(tx, contactID, maxConversations); err != nil {
			return 0, "", err
		}
		stmt = tx.Stmtx(stmt)
	}
	id, uuid, err := c.insertConversation(stmt, contactID, inboxID, lastMessage, lastMessageAt, subject, appendRefNumToSubject, meta, customAttributes, maxConversations, rateLimitWindow)
	if err != nil {
		return 0, "", err
	}
	if tx != nil {
		if err := tx.Commit(); err != nil {
			return 0, "", err
		}
	}
	if item, err := c.GetConversationListItem(uuid); err == nil {
		c.BroadcastNewConversation(&item)
	} else {
		c.lo.Error("error fetching conversation list item for broadcast", "uuid", uuid, "error", err)
	}
	return id, uuid, nil
}

// checkConversationCap rejects an already exhausted cap before uploading attachments.
func (c *Manager) checkConversationCap(contactID, maxConversations int, rateWindow time.Duration) error {
	if maxConversations <= 0 {
		return nil
	}
	var allowed bool
	if err := c.q.CheckConversationCap.Get(&allowed, contactID, time.Now().Add(-rateWindow), maxConversations); err != nil {
		return fmt.Errorf("checking conversation cap: %w", err)
	}
	if !allowed {
		return envelope.NewError(envelope.RateLimitError, c.i18n.T("globals.messages.tooManyRequests"), nil /** data **/)
	}
	return nil
}

// lockCappedConversationContact serializes the count and insert for one contact until the transaction ends.
func (c *Manager) lockCappedConversationContact(tx *sqlx.Tx, contactID, maxConversations int) error {
	if maxConversations <= 0 {
		return nil
	}
	var id int
	if err := tx.Stmtx(c.q.LockCappedConversationContact).Get(&id, contactID); err != nil {
		return fmt.Errorf("locking contact for conversation cap: %w", err)
	}
	return nil
}

// insertConversation stores conversation metadata through the caller's statement, including its rate limit.
func (c *Manager) insertConversation(stmt *sqlx.Stmt, contactID, inboxID int, lastMessage string, lastMessageAt time.Time, subject string, appendRefNumToSubject bool, meta, customAttributes map[string]any, maxConversations int, rateLimitWindow time.Duration) (int, string, error) {
	var (
		id     int
		uuid   string
		prefix string
	)

	if meta == nil {
		meta = map[string]any{}
	}
	if customAttributes == nil {
		customAttributes = map[string]any{}
	}

	metaJSON, err := json.Marshal(meta)
	if err != nil {
		c.lo.Error("error marshalling conversation meta", "error", err)
		return 0, "", err
	}
	customAttrsJSON, err := json.Marshal(customAttributes)
	if err != nil {
		c.lo.Error("error marshalling conversation custom attributes", "error", err)
		return 0, "", err
	}

	var since time.Time
	if maxConversations > 0 {
		since = time.Now().Add(-rateLimitWindow)
	}

	if err := stmt.QueryRow(contactID, models.StatusOpen, inboxID, lastMessage, lastMessageAt, subject, prefix, appendRefNumToSubject, metaJSON, customAttrsJSON, since, maxConversations, c.subjectRefFormat).Scan(&id, &uuid); err != nil {
		if err == sql.ErrNoRows {
			return 0, "", envelope.NewError(envelope.RateLimitError, c.i18n.T("globals.messages.tooManyRequests"), nil)
		}
		c.lo.Error("error inserting new conversation into the DB", "error", err)
		return 0, "", err
	}
	return id, uuid, nil
}

// GetConversation retrieves a conversation by its ID or UUID.
func (c *Manager) GetConversation(id int, uuid, refNum string) (models.Conversation, error) {
	var conversation models.Conversation
	var uuidParam any
	if uuid != "" {
		uuidParam = uuid
	}

	if err := c.q.GetConversation.Get(&conversation, id, uuidParam, refNum); err != nil {
		if err == sql.ErrNoRows {
			return conversation, envelope.NewError(envelope.NotFoundError,
				c.i18n.T("validation.notFoundConversation"), nil)
		}
		c.lo.Error("error fetching conversation", "error", err)
		return conversation, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Only email inboxes carry an address here. Other channels store a display name in inbox_mail.
	if conversation.InboxChannel == inbox.ChannelEmail && conversation.InboxMail != "" {
		var err error
		conversation.InboxMail, err = stringutil.ExtractEmail(conversation.InboxMail)
		if err != nil {
			c.lo.Error("error extracting email from inbox mail", "inbox_mail", conversation.InboxMail, "error", err)
		}
	}

	return conversation, nil
}

// GetContactPreviousConversations retrieves previous conversations for a contact with a configurable limit.
func (c *Manager) GetContactPreviousConversations(contactID int, limit int, user umodels.User) ([]models.PreviousConversation, error) {
	var conversations = make([]models.PreviousConversation, 0)
	args := append([]any{contactID, limit, user.ID}, readScopeArgs(user)...)
	if err := c.q.GetContactPreviousConversations.Select(&conversations, args...); err != nil {
		c.lo.Error("error fetching previous conversations", "error", err)
		return conversations, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return conversations, nil
}

// GetContactConversationsForAI returns recent conversations of a contact, excluding excludeID.
func (c *Manager) GetContactConversationsForAI(contactID, excludeID int) ([]models.AIConversationSummary, error) {
	conversations := make([]models.AIConversationSummary, 0)
	if err := c.q.GetContactConversationsForAI.Select(&conversations, contactID, excludeID); err != nil {
		c.lo.Error("error fetching contact conversations for ai", "error", err)
		return conversations, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return conversations, nil
}

// GetConversationsByContactEmailForAI returns recent conversations of the contact matching email exactly.
func (c *Manager) GetConversationsByContactEmailForAI(email string) ([]models.AIConversationSummary, error) {
	conversations := make([]models.AIConversationSummary, 0)
	if err := c.q.GetConversationsByContactEmailForAI.Select(&conversations, email); err != nil {
		c.lo.Error("error fetching conversations by contact email for ai", "error", err)
		return conversations, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return conversations, nil
}

// GetContactChatConversations retrieves chat conversations for a contact in a specific inbox.
func (c *Manager) GetContactChatConversations(contactID, inboxID int) ([]models.ChatConversation, error) {
	var conversations = make([]models.ChatConversation, 0)
	if err := c.q.GetContactChatConversations.Select(&conversations, contactID, inboxID); err != nil {
		c.lo.Error("error fetching conversations", "error", err)
		return conversations, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	for i := range conversations {
		if conversations[i].Assignee.ID == 0 {
			conversations[i].Assignee = nil
		}
		if conversations[i].Assignee != nil {
			c.SignAvatarURL(&conversations[i].Assignee.AvatarURL)
		}
		c.SignAvatarURL(&conversations[i].LastChatMessage.Author.AvatarURL)
		c.SignAttachmentURLs(conversations[i].LastChatMessage.Attachments)
	}
	return conversations, nil
}

// GetPortalReplyCC returns everyone else on the latest human email so a portal reply keeps them on the thread.
func (c *Manager) GetPortalReplyCC(conversationID int) ([]string, error) {
	cc := pq.StringArray{}
	if err := c.q.GetPortalReplyCC.Get(&cc, conversationID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		c.lo.Error("error fetching portal reply CC", "conversation_id", conversationID, "error", err)
		return nil, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil /** data **/)
	}
	return cc, nil
}

// GetContactPortalConversations returns one page of a contact's conversations and the total row count. The search matches the subject or reference number.
func (c *Manager) GetContactPortalConversations(contactID int, statusFilter, search string, page, pageSize int) ([]models.PortalConversation, int, error) {
	var conversations = make([]models.PortalConversation, 0)
	if page < 1 {
		page = 1
	}
	if err := c.q.GetContactPortalConversations.Select(&conversations, contactID, statusFilter, search, dbutil.ContainsPattern(search), pageSize, (page-1)*pageSize); err != nil {
		c.lo.Error("error fetching portal conversations", "contact_id", contactID, "error", err)
		return nil, 0, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	total := 0
	if len(conversations) > 0 {
		total = conversations[0].Total
	}
	return conversations, total, nil
}

// MarkPortalConversationRead advances the owning contact's read position through the latest displayed message.
func (c *Manager) MarkPortalConversationRead(conversationUUID string, contactID int, readAt time.Time) error {
	var lastSeenAt time.Time
	if err := c.q.MarkPortalConversationRead.Get(&lastSeenAt, conversationUUID, contactID, readAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		c.lo.Error("error marking portal conversation read", "conversation_uuid", conversationUUID, "error", err)
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil /** data **/)
	}
	c.BroadcastConversationUpdate(conversationUUID, map[string]any{"contact_last_seen_at": lastSeenAt.Format(time.RFC3339Nano)})
	return nil
}

func (c *Manager) GetContactUnreadPreviewMessages(contactID, inboxID, limit int) ([]models.ChatMessage, error) {
	var messages []models.Message
	if err := c.q.GetContactUnreadPreviewMessages.Select(&messages, contactID, inboxID, limit); err != nil {
		c.lo.Error("error fetching unread preview messages", "contact_id", contactID, "inbox_id", inboxID, "error", err)
		return nil, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	c.RenderMessagesArticleReferences(messages)
	previews := make([]models.ChatMessage, 0, len(messages))
	for _, message := range messages {
		c.SignAvatarURL(&message.Author.AvatarURL)
		c.SignAttachmentURLs(message.Attachments)
		author := message.Author
		if sender := message.ProactiveSender(); sender != "" {
			author.FirstName = sender
			author.LastName = ""
		}
		author.Email = null.String{}
		previews = append(previews, models.ChatMessage{
			ID:               message.ID,
			UUID:             message.UUID,
			Status:           message.Status,
			ConversationUUID: message.ConversationUUID,
			CreatedAt:        message.CreatedAt,
			Content:          message.Content,
			TextContent:      message.TextContent,
			ContentType:      message.ContentType,
			Author:           author,
			Attachments:      message.Attachments,
			Meta:             message.Meta,
		})
	}
	return previews, nil
}

// GetChatConversation retrieves a single chat conversation by UUID
func (c *Manager) GetChatConversation(conversationUUID string) (models.ChatConversation, error) {
	var conversation models.ChatConversation
	if err := c.q.GetChatConversation.Get(&conversation, conversationUUID); err != nil {
		c.lo.Error("error fetching chat conversation", "uuid", conversationUUID, "error", err)
		return conversation, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if conversation.Assignee.ID == 0 {
		conversation.Assignee = nil
	}
	if conversation.Assignee != nil {
		c.SignAvatarURL(&conversation.Assignee.AvatarURL)
	}
	c.SignAvatarURL(&conversation.LastChatMessage.Author.AvatarURL)
	c.SignAttachmentURLs(conversation.LastChatMessage.Attachments)
	return conversation, nil
}

// SignAvatarURL converts a raw /uploads/ avatar path to a signed URL.
func (c *Manager) SignAvatarURL(avatarURL *null.String) {
	if avatarURL == nil || !avatarURL.Valid || avatarURL.String == "" {
		return
	}
	if strings.HasPrefix(avatarURL.String, "/uploads/") {
		*avatarURL = null.StringFrom(c.mediaStore.GetSignedURL(strings.TrimPrefix(avatarURL.String, "/uploads/")))
	}
}

// GetConversationsCreatedAfter retrieves a batch of conversation refs created after the given time, keyset-paged by id.
func (c *Manager) GetConversationsCreatedAfter(after time.Time, afterID, limit int) ([]models.ConversationRef, error) {
	var refs = make([]models.ConversationRef, 0, limit)
	if err := c.q.GetConversationsCreatedAfter.Select(&refs, after, afterID, limit); err != nil {
		c.lo.Error("error fetching conversation refs", "error", err)
		return refs, err
	}
	return refs, nil
}

// UpdateUserLastSeen moves the user's last seen timestamp forward to the given message, or to now when messageUUID is empty.
func (c *Manager) UpdateUserLastSeen(conversationUUID string, userID int, messageUUID string) (models.ConversationReadState, error) {
	var state models.ConversationReadState
	if messageUUID != "" {
		if _, err := uuid.Parse(messageUUID); err != nil {
			return state, envelope.NewError(envelope.InputError, c.i18n.T("errors.parsingRequest"), nil)
		}
	}
	if err := c.q.UpsertUserLastSeen.Get(&state, userID, conversationUUID, messageUUID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return state, envelope.NewError(envelope.InputError, c.i18n.T("globals.messages.notFound"), nil)
		}
		c.lo.Error("error upserting user last seen", "user_id", userID, "conversation_uuid", conversationUUID, "error", err)
		return state, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return state, nil
}

// MarkAsUnread marks a conversation as unread for a specific user by setting last_seen to before the last message.
func (c *Manager) MarkAsUnread(uuid string, userID int) (models.ConversationReadState, error) {
	var state models.ConversationReadState
	if err := c.q.MarkConversationUnread.Get(&state, userID, uuid, pq.Array(nmodels.ReplyTypes)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return state, envelope.NewError(envelope.InputError, c.i18n.T("globals.messages.notFound"), nil)
		}
		c.lo.Error("error marking conversation as unread", "user_id", userID, "conversation_uuid", uuid, "error", err)
		return state, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return state, nil
}

// UpdateContactLastSeen updates the last seen timestamp of the contact in the conversation.
func (c *Manager) UpdateConversationContactLastSeen(uuid string) error {
	var lastSeenAt time.Time
	if err := c.q.UpdateConversationContactLastSeen.Get(&lastSeenAt, uuid); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		c.lo.Error("error updating contact last seen timestamp", "conversation_id", uuid, "error", err)
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Broadcast the property update to all subscribers.
	c.BroadcastConversationUpdate(uuid, map[string]any{"contact_last_seen_at": lastSeenAt.Format(time.RFC3339Nano)})
	return nil
}

// GetConversationParticipants retrieves the participants of a conversation.
func (c *Manager) GetConversationParticipants(uuid string) ([]models.ConversationParticipant, error) {
	conv := make([]models.ConversationParticipant, 0)
	if err := c.q.GetConversationParticipants.Select(&conv, uuid); err != nil {
		c.lo.Error("error fetching conversation", "error", err)
		return conv, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return conv, nil
}

// GetUnassignedConversations returns team inbox tickets for round robin assignment.
func (c *Manager) GetUnassignedConversations() ([]models.Conversation, error) {
	var conv []models.Conversation
	if err := c.q.GetUnassignedConversations.Select(&conv); err != nil {
		if err != sql.ErrNoRows {
			c.lo.Error("error fetching conversations", "error", err)
			return conv, err
		}
	}
	return conv, nil
}

// GetConversationUUID retrieves the UUID of a conversation by its ID.
func (c *Manager) GetConversationUUID(id int) (string, error) {
	var uuid string
	if err := c.q.GetConversationUUID.QueryRow(id).Scan(&uuid); err != nil {
		if err == sql.ErrNoRows {
			return uuid, err
		}
		c.lo.Error("fetching conversation from DB", "error", err)
		return uuid, err
	}
	return uuid, nil
}

// GetAllConversationsList retrieves all conversations with optional filtering, ordering, and pagination.
func (c *Manager) GetAllConversationsList(viewingUserID int, order, orderBy, filters string, page, pageSize int) ([]models.ConversationListItem, error) {
	return c.GetConversations(viewingUserID, 0, []int{}, []string{models.AllConversations}, order, orderBy, filters, page, pageSize)
}

// GetAssignedConversationsList retrieves conversations assigned to a specific user with optional filtering, ordering, and pagination.
func (c *Manager) GetAssignedConversationsList(viewingUserID, userID int, order, orderBy, filters string, page, pageSize int) ([]models.ConversationListItem, error) {
	return c.GetConversations(viewingUserID, userID, []int{}, []string{models.AssignedConversations}, order, orderBy, filters, page, pageSize)
}

// GetUnassignedConversationsList retrieves conversations assigned to a team the user is part of with optional filtering, ordering, and pagination.
func (c *Manager) GetUnassignedConversationsList(viewingUserID int, order, orderBy, filters string, page, pageSize int) ([]models.ConversationListItem, error) {
	return c.GetConversations(viewingUserID, 0, []int{}, []string{models.UnassignedConversations}, order, orderBy, filters, page, pageSize)
}

// GetTeamUnassignedConversationsList retrieves conversations assigned to a team with optional filtering, ordering, and pagination.
func (c *Manager) GetTeamUnassignedConversationsList(viewingUserID, teamID int, order, orderBy, filters string, page, pageSize int) ([]models.ConversationListItem, error) {
	return c.GetConversations(viewingUserID, 0, []int{teamID}, []string{models.TeamUnassignedConversations}, order, orderBy, filters, page, pageSize)
}

// GetMentionedConversationsList retrieves conversations where the user is mentioned (directly or via team).
func (c *Manager) GetMentionedConversationsList(viewingUserID int, order, orderBy, filters string, page, pageSize int) ([]models.ConversationListItem, error) {
	return c.GetConversations(viewingUserID, 0, []int{}, []string{models.MentionedConversations}, order, orderBy, filters, page, pageSize)
}

// InsertMentions inserts mentions for a message.
func (c *Manager) InsertMentions(conversationID, messageID, mentionedByUserID int, mentions []models.MentionInput) error {
	for _, mention := range mentions {
		var userID, teamID any
		switch mention.Type {
		case models.MentionTypeAgent:
			userID = mention.ID
		case models.MentionTypeTeam:
			teamID = mention.ID
		default:
			c.lo.Warn("invalid mention type, skipping", "type", mention.Type)
			continue
		}

		if _, err := c.q.InsertMention.Exec(conversationID, messageID, userID, teamID, mentionedByUserID); err != nil {
			c.lo.Error("error inserting mention", "error", err)
		}
	}
	return nil
}

func (c *Manager) GetViewConversationsList(viewingUserID, userID int, teamIDs []int, listType []string, order, orderBy, filters string, page, pageSize int) ([]models.ConversationListItem, error) {
	return c.GetConversations(viewingUserID, userID, teamIDs, listType, order, orderBy, filters, page, pageSize)
}

// GetConversations retrieves conversations list based on user ID, type, and optional filtering, ordering, and pagination.
// viewingUserID is used to calculate per-agent unread counts.
func (c *Manager) GetConversations(viewingUserID, userID int, teamIDs []int, listTypes []string, order, orderBy, filters string, page, pageSize int) ([]models.ConversationListItem, error) {
	var conversations = make([]models.ConversationListItem, 0)

	// Make the query.
	query, qArgs, err := c.makeConversationsListQuery(viewingUserID, userID, teamIDs, listTypes, c.q.GetConversations, order, orderBy, page, pageSize, filters)
	if err != nil {
		c.lo.Error("error making conversations query", "error", err)
		return conversations, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	tx, err := c.db.BeginTxx(context.Background(), &sql.TxOptions{
		ReadOnly: true,
	})
	defer tx.Rollback()
	if err != nil {
		c.lo.Error("error preparing get conversations query", "error", err)
		return conversations, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	if err := tx.Select(&conversations, query, qArgs...); err != nil {
		c.lo.Error("error fetching conversations", "error", err)
		return conversations, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return conversations, nil
}

// ReOpenConversation reopens a conversation if it's snoozed, resolved or closed.
func (c *Manager) ReOpenConversation(conversationUUID string, actor umodels.User) (bool, error) {
	var (
		conversationID int
		previousStatus string
	)
	if err := c.q.ReOpenConversation.QueryRow(conversationUUID).Scan(&conversationID, &previousStatus); err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		c.lo.Error("error reopening conversation", "uuid", conversationUUID, "error", err)
		return false, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Reopening revives any first response or resolution deadline the resolved status had nulled.
	if err := c.slaStore.EvaluateConversationSLA(conversationID); err != nil {
		c.lo.Error("error evaluating SLA after reopen", "uuid", conversationUUID, "error", err)
	}

	c.sendStatusReopenedWebhook(conversationUUID, previousStatus, actor.ID)

	c.BroadcastConversationUpdate(conversationUUID, map[string]any{"status": models.StatusOpen})
	// Reopening unassigns an agent who is away and reassigning.
	if conv, err := c.GetConversationListItem(conversationUUID); err == nil {
		c.retainAuthorizedSubscribers(&conv)
	}

	if err := c.RecordStatusChange(models.StatusOpen, conversationUUID, actor); err != nil {
		return true, err
	}
	return true, nil
}

// ActiveUserConversationsCount returns the count of active conversations for a user. i.e. conversations not closed or resolved status.
func (c *Manager) ActiveUserConversationsCount(userID int) (int, error) {
	var count int
	if err := c.q.GetUserActiveConversationsCount.Get(&count, userID); err != nil {
		c.lo.Error("error fetching active conversation count", "error", err)
		return count, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return count, nil
}

// UpdateConversationLastMessage updates the last message details for a conversation.
// Also conditionally updates last_interaction fields if messageType != 'activity' and !private.
func (c *Manager) UpdateConversationLastMessage(conversation int, conversationUUID, lastMessage, lastMessageSenderType, messageType string, private bool, lastMessageAt time.Time, senderID int) error {
	if _, err := c.q.UpdateConversationLastMessage.Exec(conversation, conversationUUID, lastMessage, lastMessageSenderType, lastMessageAt, messageType, private, senderID); err != nil {
		c.lo.Error("error updating conversation last message", "error", err)
		return err
	}
	return nil
}

// StartConversationWaitingSince stamps the waiting since timestamp only if the conversation isn't already waiting.
func (c *Manager) StartConversationWaitingSince(conversationUUID string, at time.Time) error {
	res, err := c.q.StartConversationWaitingSince.Exec(conversationUUID, at)
	if err != nil {
		c.lo.Error("error updating conversation waiting since", "error", err)
		return err
	}

	if rows, _ := res.RowsAffected(); rows > 0 {
		c.BroadcastConversationUpdate(conversationUUID, map[string]any{"waiting_since": at.Format(time.RFC3339)})
	}
	return nil
}

// UpdateConversationUserAssignee sets the assignee of a conversation to a specifc user.
func (c *Manager) UpdateConversationUserAssignee(uuid string, assigneeID int, actor umodels.User) error {
	previousConversation, err := c.GetConversation(0, uuid, "")
	if err != nil {
		return err
	}

	// Return early on a no-op write, else automation rules acting on the user assigned event re-trigger themselves.
	if previousConversation.AssignedUserID.Valid && previousConversation.AssignedUserID.Int == assigneeID {
		c.lo.Debug("no assignee update: conversation assignee unchanged", "uuid", uuid, "assignee_id", assigneeID)
		return nil
	}

	if err := c.ValidateUserAssignee(assigneeID); err != nil {
		return err
	}

	if err := c.updateAssignee(uuid, assigneeID, models.AssigneeTypeUser); err != nil {
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return c.afterUserAssignedHooks(uuid, assigneeID, actor, amodels.PreviousValues(previousConversation))
}

// ValidateUserAssignee rejects agents who are disabled, or away and reassigning while the general setting blocks them.
func (c *Manager) ValidateUserAssignee(assigneeID int) error {
	assignee, err := c.userStore.GetAgentCachedOrLoad(assigneeID)
	if err != nil {
		return err
	}
	if !assignee.Enabled {
		return envelope.NewError(envelope.InputError, c.i18n.T("conversation.assigneeDisabled"), nil)
	}
	if assignee.AvailabilityStatus == umodels.AwayAndReassigning && c.blocksAwayReassigningAssignees() {
		return envelope.NewError(envelope.InputError, c.i18n.T("conversation.error.agentAwayReassigning"), nil)
	}
	return nil
}

// blocksAwayReassigningAssignees reports whether the general setting blocks assigning to away and reassigning agents.
func (c *Manager) blocksAwayReassigningAssignees() bool {
	b, err := c.settingsStore.Get("app.block_assign_away_reassigning")
	if err != nil {
		return false
	}
	var block bool
	if err := json.Unmarshal(b, &block); err != nil {
		return false
	}
	return block
}

// ClaimUnassignedConversation atomically assigns a conversation only if still unassigned, still in expectedTeamID and the assignee is an enabled, non-away agent of that team.
func (c *Manager) ClaimUnassignedConversation(uuid string, assigneeID, expectedTeamID int, actor umodels.User) error {
	previousConversation, err := c.GetConversation(0, uuid, "")
	if err != nil {
		return err
	}
	prev, prevErr := c.GetConversationListItem(uuid)

	var available, claimed bool
	if err := c.q.ClaimUnassignedConversation.QueryRow(uuid, assigneeID, expectedTeamID).Scan(&available, &claimed); err != nil {
		c.lo.Error("error claiming unassigned conversation", "uuid", uuid, "error", err)
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if !claimed {
		if !available {
			return ErrAssigneeUnavailable
		}
		return ErrConversationAlreadyAssigned
	}

	c.broadcastReassignment(uuid, prev, prevErr)
	return c.afterUserAssignedHooks(uuid, assigneeID, actor, amodels.PreviousValues(previousConversation))
}

// afterUserAssignedHooks runs the side-effects shared by every user-assignment path.
func (c *Manager) afterUserAssignedHooks(uuid string, assigneeID int, actor umodels.User, previousValues map[string]string) error {
	conversation, err := c.GetConversation(0, uuid, "")
	if err != nil {
		return err
	}

	c.webhookStore.TriggerEvent(wmodels.EventConversationAssigned, map[string]any{
		"conversation_uuid": uuid,
		"assigned_to":       assigneeID,
		"actor_id":          actor.ID,
		"conversation":      conversation,
	})

	c.automation.EvaluateConversationUpdateRules(conversation, amodels.EventConversationUserAssigned, previousValues, actor)

	if assigneeID != actor.ID {
		if err := c.NotifyAssignment([]int{assigneeID}, conversation); err != nil {
			c.lo.Error("error sending assignment notification", "error", err)
		}
	}

	if err := c.RecordAssigneeUserChange(uuid, assigneeID, actor); err != nil {
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	agent, err := c.userStore.GetAgentCachedOrLoad(assigneeID)
	if err == nil {
		c.SignAvatarURL(&agent.AvatarURL)
		// Always send expectation (empty for humans) so it clears when the AI hands off to an agent.
		expectation := ""
		if c.aiAgent != nil {
			expectation = c.aiAgent.AssistantExpectation(assigneeID)
		}
		c.BroadcastConversationToWidget(uuid, conversation.ContactID, conversation.InboxID, map[string]any{
			"assignee": map[string]any{
				"id":                  agent.ID,
				"first_name":          agent.FirstName,
				"last_name":           agent.LastName,
				"avatar_url":          agent.AvatarURL,
				"availability_status": agent.AvailabilityStatus,
				"expectation":         expectation,
			},
		})
	}

	if c.aiAgent != nil {
		c.aiAgent.HandleConversationEvent(conversation.ID, assigneeID)
	}

	return nil
}

// UpdateConversationTeamAssignee sets the assignee of a conversation to a specific team and sets the assigned user id to NULL.
func (c *Manager) UpdateConversationTeamAssignee(uuid string, teamID int, actor umodels.User) error {
	conversation, err := c.GetConversation(0, uuid, "")
	if err != nil {
		return err
	}
	previousAssignedTeamID := conversation.AssignedTeamID.Int
	previousValues := amodels.PreviousValues(conversation)

	if err := c.updateAssignee(uuid, teamID, models.AssigneeTypeTeam); err != nil {
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Assignment succeeded, errors after this point are non-critical and must not skip the remaining side effects.
	if err := c.RecordAssigneeTeamChange(uuid, teamID, actor); err != nil {
		c.lo.Error("error recording team assignee change", "uuid", uuid, "error", err)
	}

	// Team changed?
	if previousAssignedTeamID != teamID {
		// Remove assigned user if team has changed.
		if err := c.RemoveConversationAssignee(uuid, models.AssigneeTypeUser, actor); err != nil {
			c.lo.Error("error removing conversation assignee after team change", "uuid", uuid, "error", err)
		}

		updatedConversation, err := c.GetConversation(0, uuid, "")
		if err != nil {
			c.lo.Error("error fetching conversation after team assignment", "uuid", uuid, "error", err)
		} else {
			c.webhookStore.TriggerEvent(wmodels.EventConversationTeamAssigned, map[string]any{
				"conversation_uuid": uuid,
				"assigned_team_id":  teamID,
				"actor_id":          actor.ID,
				"conversation":      updatedConversation,
			})
			c.applyTeamSLA(updatedConversation, teamID)
			c.automation.EvaluateConversationUpdateRules(updatedConversation, amodels.EventConversationTeamAssigned, previousValues, actor)
		}
	}

	// Broadcast conversation update to widget clients.
	c.BroadcastConversationToWidget(uuid, conversation.ContactID, conversation.InboxID, map[string]any{
		"assigned_team_id": teamID,
	})

	return nil
}

// applyTeamSLA applies the team's SLA policy to the conversation if the team has one, logging failures.
func (c *Manager) applyTeamSLA(conversation models.Conversation, teamID int) {
	team, err := c.teamStore.Get(teamID)
	if err != nil {
		c.lo.Error("error fetching team for SLA policy", "team_id", teamID, "error", err)
		return
	}
	if team.SLAPolicyID.Int <= 0 {
		return
	}
	systemUser, err := c.userStore.GetSystemUser()
	if err != nil {
		c.lo.Error("error fetching system user to apply team SLA policy", "error", err)
		return
	}
	if err := c.ApplySLA(conversation, team.SLAPolicyID.Int, systemUser); err != nil {
		c.lo.Error("error applying team SLA policy", "uuid", conversation.UUID, "sla_policy_id", team.SLAPolicyID.Int, "error", err)
	}
}

// broadcastReassignment broadcasts a reassignment to agents, given the conversation's prior list item.
func (c *Manager) broadcastReassignment(uuid string, prev models.ConversationListItem, prevErr error) {
	next, nextErr := c.GetConversationListItem(uuid)
	if nextErr != nil {
		c.lo.Error("error fetching conversation list item for assignee broadcast", "uuid", uuid, "error", nextErr)
		return
	}
	var prevPtr *models.ConversationListItem
	if prevErr == nil {
		prevPtr = &prev
	}
	c.BroadcastConvReassignment(prevPtr, &next)
}

// UpdateConversationPriority updates the priority of a conversation.
func (c *Manager) UpdateConversationPriority(uuid string, priorityID int, priority string, actor umodels.User) error {
	previousConversation, err := c.GetConversation(0, uuid, "")
	if err != nil {
		return err
	}

	if priorityID > 0 {
		p, err := c.priorityStore.Get(priorityID)
		if err != nil {
			return envelope.NewError(envelope.InputError, err.Error(), nil)
		}
		priority = p.Name
	}

	// Return early on a no-op write, else automation rules acting on the priority change event re-trigger themselves.
	if previousConversation.Priority.String == priority {
		c.lo.Debug("no priority update: conversation priority unchanged", "uuid", uuid, "priority", priority)
		return nil
	}

	if _, err := c.q.UpdateConversationPriority.Exec(uuid, priority); err != nil {
		c.lo.Error("error updating conversation priority", "error", err)
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	conversation, err := c.GetConversation(0, uuid, "")
	if err == nil {
		c.webhookStore.TriggerEvent(wmodels.EventConversationPriorityChanged, map[string]any{
			"conversation_uuid": uuid,
			"previous_priority": previousConversation.Priority,
			"new_priority":      priority,
			"actor_id":          actor.ID,
			"conversation":      conversation,
		})
		c.automation.EvaluateConversationUpdateRules(conversation, amodels.EventConversationPriorityChange, amodels.PreviousValues(previousConversation), actor)
	}

	// Record activity.
	if err := c.RecordPriorityChange(priority, uuid, actor); err != nil {
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	c.BroadcastConversationUpdate(uuid, map[string]any{"priority": priority})
	return nil
}

// UpdateConversationStatus updates the status of a conversation.
func (c *Manager) UpdateConversationStatus(uuid string, statusID int, status, snoozeDur string, actor umodels.User) error {
	// Fetch the status name if status ID is provided.
	if statusID > 0 {
		s, err := c.statusStore.Get(statusID)
		if err != nil {
			return envelope.NewError(envelope.InputError, err.Error(), nil)
		}
		status = s.Name
	}

	if status == models.StatusSnoozed && snoozeDur == "" {
		return envelope.NewError(envelope.InputError, c.i18n.T("validation.invalidSnoozeDuration"), nil)
	}

	// Parse the snooze duration if status is snoozed.
	snoozeUntil := time.Time{}
	if status == models.StatusSnoozed {
		duration, err := time.ParseDuration(snoozeDur)
		if err != nil || duration <= 0 {
			c.lo.Debug("error parsing snooze duration", "duration", snoozeDur, "error", err)
			return envelope.NewError(envelope.InputError, c.i18n.T("validation.invalidSnoozeDuration"), nil)
		}
		snoozeUntil = time.Now().Add(duration)
	}

	conversationBeforeChange, err := c.GetConversation(0, uuid, "")
	if err != nil {
		c.lo.Error("error fetching conversation before status change", "uuid", uuid, "error", err)
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	oldStatus := conversationBeforeChange.Status.String

	// Status not changed and not snoozed. Return early.
	if oldStatus == status && status != models.StatusSnoozed {
		c.lo.Debug("no status update: conversation status unchanged and not snoozed", "uuid", uuid, "old_status", oldStatus, "new_status", status)
		return nil
	}

	// Update the conversation status.
	if _, err := c.q.UpdateConversationStatus.Exec(uuid, status, snoozeUntil); err != nil {
		c.lo.Error("error updating conversation status", "error", err)
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Stamps a just-resolved resolution SLA immediately and recomputes the cached deadline.
	if err := c.slaStore.EvaluateConversationSLA(conversationBeforeChange.ID); err != nil {
		c.lo.Error("error evaluating SLA after status change", "uuid", uuid, "error", err)
	}

	// Fetch conversation for webhook and automation rules.
	conversation, err := c.GetConversation(0, uuid, "")
	if err != nil {
		c.lo.Error("error fetching conversation after status change", "uuid", uuid, "error", err)
	}

	// Trigger webhook for conversation status change
	var snoozeUntilStr string
	if !snoozeUntil.IsZero() {
		snoozeUntilStr = snoozeUntil.UTC().Format(time.RFC3339)
	}
	c.webhookStore.TriggerEvent(wmodels.EventConversationStatusChanged, map[string]any{
		"conversation_uuid": uuid,
		"previous_status":   oldStatus,
		"new_status":        status,
		"snooze_until":      snoozeUntilStr,
		"actor_id":          actor.ID,
		"conversation":      conversation,
	})

	// Record the status change as an activity.
	if err := c.RecordStatusChange(status, uuid, actor); err != nil {
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	agentData := map[string]any{"status": status}
	if oldStatus != models.StatusResolved && status == models.StatusResolved {
		resolvedAt := conversationBeforeChange.ResolvedAt.Time
		if resolvedAt.IsZero() {
			resolvedAt = time.Now()
		}
		agentData["resolved_at"] = resolvedAt.Format(time.RFC3339)
		if c.aiAgent != nil {
			c.aiAgent.HandleConversationResolved(conversationBeforeChange.ID)
		}
		// Send the CSAT survey here so every resolve path (agent UI, AI assistant, automation) triggers
		// it - a caller that resolves without going through the HTTP handler would otherwise skip it.
		// SendCSATReply is idempotent and no-ops when the contact has no email.
		if inb, err := c.inboxStore.GetDBRecord(conversationBeforeChange.InboxID); err != nil {
			c.lo.Error("error fetching inbox for CSAT on resolve", "conversation_uuid", uuid, "error", err)
		} else if inb.CSATEnabled {
			if senderID, err := c.surveySenderID(actor); err != nil {
				c.lo.Error("error fetching CSAT sender on resolve", "conversation_uuid", uuid, "error", err)
			} else if err := c.SendCSATReply(senderID, conversationBeforeChange); err != nil {
				c.lo.Error("error sending CSAT on resolve", "conversation_uuid", uuid, "error", err)
			}
		}
	}
	if status == models.StatusClosed {
		closedAt := time.Now()
		if conversation.ID != 0 && !conversation.ClosedAt.Time.IsZero() {
			closedAt = conversation.ClosedAt.Time
		}
		agentData["closed_at"] = closedAt.Format(time.RFC3339)
	}
	if status == models.StatusSnoozed {
		agentData["snoozed_until"] = snoozeUntil.Format(time.RFC3339)
	} else if oldStatus == models.StatusSnoozed {
		agentData["snoozed_until"] = nil
	}
	c.BroadcastConversationUpdate(uuid, agentData)

	if conversation.ID != 0 {
		c.automation.EvaluateConversationUpdateRules(conversation, amodels.EventConversationStatusChange, amodels.PreviousValues(conversationBeforeChange), actor)
	}

	// Broadcast conversation update to widget clients.
	c.BroadcastConversationToWidget(uuid, conversationBeforeChange.ContactID, conversationBeforeChange.InboxID, map[string]any{
		"status": status,
	})

	return nil
}

// SetConversationTags sets the tags associated with a conversation.
func (c *Manager) SetConversationTags(uuid string, action string, tagNames []string, actor umodels.User) error {
	// Get current tags list.
	prevTags, err := c.getConversationTags(uuid)
	if err != nil {
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if prevTags == nil {
		prevTags = []string{}
	}

	// Add specified tags, ignore existing ones.
	if action == amodels.ActionAddTags {
		if _, err := c.q.AddConversationTags.Exec(uuid, pq.Array(tagNames)); err != nil {
			c.lo.Error("error adding conversation tags", "error", err)
			return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	}

	// Set specified tags and remove all other existing ones.
	if action == amodels.ActionSetTags {
		if _, err := c.q.SetConversationTags.Exec(uuid, pq.Array(tagNames)); err != nil {
			c.lo.Error("error setting conversation tags", "error", err)
			return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	}

	// Delete specified tags, ignore all others.
	if action == amodels.ActionRemoveTags {
		if _, err := c.q.RemoveConversationTags.Exec(uuid, pq.Array(tagNames)); err != nil {
			c.lo.Error("error removing conversation tags", "error", err)
			return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	}

	// Get updated tags list.
	newTags, err := c.getConversationTags(uuid)
	if err != nil {
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Fetch conversation for webhook.
	conversation, err := c.GetConversation(0, uuid, "")
	if err != nil {
		c.lo.Error("error fetching conversation after tags change", "uuid", uuid, "error", err)
	}

	// Trigger webhook for conversation tags changed.
	if newTags == nil {
		newTags = []string{}
	}
	c.webhookStore.TriggerEvent(wmodels.EventConversationTagsChanged, map[string]any{
		"conversation_uuid": uuid,
		"previous_tags":     prevTags,
		"new_tags":          newTags,
		"actor_id":          actor.ID,
		"conversation":      conversation,
	})

	// Find actually removed tags.
	for _, tag := range prevTags {
		if slices.Contains(newTags, tag) {
			continue
		}
		// Record the removed tags as activities.
		if err := c.RecordTagRemoval(uuid, tag, actor); err != nil {
			return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	}

	// Find actually added tags.
	for _, tag := range newTags {
		if slices.Contains(prevTags, tag) {
			continue
		}
		// Record the added tags as activities.
		if err := c.RecordTagAddition(uuid, tag, actor); err != nil {
			return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	}

	c.BroadcastConversationUpdate(uuid, map[string]any{"tags": newTags})
	if c.automation != nil && (len(prevTags) != len(newTags) || slices.ContainsFunc(prevTags, func(tag string) bool { return !slices.Contains(newTags, tag) })) {
		c.automation.EvaluateConversationUpdateRulesByID(0 /** conversationID **/, uuid, amodels.EventConversationTagsChange, actor)
	}

	return nil
}

// GetMessageSourceIDs retrieves source IDs for messages in a conversation in descending order.
// So the oldest message will be the last in the list.
func (m *Manager) GetMessageSourceIDs(conversationID, limit int) ([]string, error) {
	var refs []string
	if err := m.q.GetMessageSourceIDs.Select(&refs, conversationID, limit); err != nil {
		m.lo.Error("error fetching message source IDs", "conversation_id", conversationID, "error", err)
		return refs, err
	}
	return refs, nil
}

// BuildEmailThreadingHeaders builds References and In-Reply-To headers for an outgoing email,
// excluding the message's own source ID.
func (m *Manager) BuildEmailThreadingHeaders(conversationID int, selfSourceID string) ([]string, string) {
	references, err := m.GetMessageSourceIDs(conversationID, 20)
	if err != nil {
		return nil, ""
	}
	slices.Reverse(references)
	references = stringutil.RemoveItemByValue(references, selfSourceID)
	var inReplyTo string
	if len(references) > 0 {
		inReplyTo = references[len(references)-1]
	}
	return references, inReplyTo
}

// PrepareTransientEmail resolves the inbox and reply headers before returning a function that sends the email outside the transcript.
func (m *Manager) PrepareTransientEmail(inboxID, conversationID int, conversationUUID string, to []string, subject, htmlContent string) (func() error, error) {
	inb, err := m.inboxStore.Get(inboxID)
	if err != nil {
		return nil, fmt.Errorf("fetching inbox: %w", err)
	}
	if inb.Channel() != inbox.ChannelEmail {
		return nil, fmt.Errorf("cannot send email through non-email inbox %d", inboxID)
	}
	inboxRecord, err := m.inboxStore.GetDBRecord(inboxID)
	if err != nil {
		return nil, fmt.Errorf("fetching inbox sender addresses: %w", err)
	}
	sender, err := m.resolveSendFrom(conversationUUID, inboxRecord, "" /* requested */)
	if err != nil {
		return nil, err
	}
	references, inReplyTo := m.BuildEmailThreadingHeaders(conversationID, "")
	msg := models.OutboundMessage{
		From:             m.emailFromAddress(inb, models.Message{}, sender),
		To:               to,
		Subject:          subject,
		Content:          htmlContent,
		ConversationUUID: conversationUUID,
		References:       references,
		InReplyTo:        inReplyTo,
	}
	return func() error { return inb.Send(msg) }, nil
}

// NotifyAssignment sends notifications (in-app, WebSocket, email) for an assigned conversation.
func (m *Manager) NotifyAssignment(userIDs []int, conversation models.Conversation) error {
	recipients := m.buildNotificationRecipients(userIDs, func(recipient umodels.User) (string, string, error) {
		content, subject, err := m.template.RenderStoredEmailTemplate(template.TmplConversationAssigned,
			m.template.BuildConversationData(conversation, recipient, umodels.User{} /** author **/))
		return subject, content, err
	})

	if _, err := m.dispatcher.Send(nmodels.Notification{
		Type:             nmodels.NotificationTypeAssignment,
		Recipients:       recipients,
		Title:            m.i18n.Ts("notification.conversationAssigned", "referenceNumber", conversation.ReferenceNumber),
		Body:             null.StringFrom(cmp.Or(conversation.Subject.String, conversation.LastMessage.String)),
		ConversationID:   null.IntFrom(conversation.ID),
		ConversationUUID: conversation.UUID,
	}); err != nil {
		return fmt.Errorf("sending assignment notification: %w", err)
	}
	return nil
}

// NotifyNewReply notifies the assigned agent and the other participating agents of an incoming reply.
func (m *Manager) NotifyNewReply(conversation models.Conversation, message models.Message, reopened bool) {
	assigneeType, assigneeTmpl, assigneeTitleKey := nmodels.NotificationTypeNewReply, template.TmplNewReply, "notification.newReply"
	if reopened {
		assigneeType, assigneeTmpl, assigneeTitleKey = nmodels.NotificationTypeConversationReopened, template.TmplConversationReopened, "notification.conversationReopened"
	}

	groups := []replyNotificationGroup{
		{
			nType:      assigneeType,
			tmpl:       assigneeTmpl,
			title:      m.i18n.Ts(assigneeTitleKey, "referenceNumber", conversation.ReferenceNumber),
			recipients: m.replyNotificationAssignee(conversation, message.SenderID, assigneeType),
		},
		{
			nType:      nmodels.NotificationTypeNewReplyParticipating,
			tmpl:       template.TmplNewReplyParticipating,
			title:      m.i18n.Ts("notification.newReply", "referenceNumber", conversation.ReferenceNumber),
			recipients: m.replyNotificationParticipants(conversation, message.SenderID),
		},
	}
	if !slices.ContainsFunc(groups, func(g replyNotificationGroup) bool { return len(g.recipients) > 0 }) {
		return
	}

	author, err := m.userStore.Get(message.SenderID, "", []string{})
	if err != nil {
		m.lo.Error("error fetching sender for new reply notification", "user_id", message.SenderID, "error", err)
		return
	}

	for _, group := range groups {
		m.sendReplyNotification(conversation, message, group, author)
	}
}

func (m *Manager) replyNotificationAssignee(conversation models.Conversation, senderID int, nType nmodels.NotificationType) []umodels.User {
	assigneeID := conversation.AssignedUserID.Int
	if assigneeID == 0 || assigneeID == senderID {
		return nil
	}
	agent, ok := m.notifiableAgent(assigneeID, conversation, nType, false /** participating **/)
	if !ok {
		return nil
	}
	return []umodels.User{agent}
}

func (m *Manager) replyNotificationParticipants(conversation models.Conversation, senderID int) []umodels.User {
	var participants []umodels.User
	if err := m.q.GetConversationParticipantAgents.Select(&participants, conversation.UUID); err != nil {
		m.lo.Error("error fetching participants for new reply notification", "conversation_uuid", conversation.UUID, "error", err)
		return nil
	}
	agents := make([]umodels.User, 0, len(participants))
	for _, participant := range participants {
		if participant.ID == senderID {
			continue
		}
		if agent, ok := m.notifiableAgent(participant.ID, conversation, nmodels.NotificationTypeNewReplyParticipating, true /** participating **/); ok {
			agents = append(agents, agent)
		}
	}
	return agents
}

func (m *Manager) notifiableAgent(userID int, conversation models.Conversation, nType nmodels.NotificationType, participating bool) (umodels.User, bool) {
	agent, err := m.userStore.GetAgentCachedOrLoad(userID)
	if err != nil {
		m.lo.Error("error fetching agent for new reply notification", "user_id", userID, "error", err)
		return umodels.User{}, false
	}
	if !notifier.CanReceiveReply(agent, nType, conversation.AssignedUserID, conversation.AssignedTeamID, participating) {
		return umodels.User{}, false
	}
	return agent, true
}

func (m *Manager) sendReplyNotification(conversation models.Conversation, message models.Message, group replyNotificationGroup, author umodels.User) {
	if len(group.recipients) == 0 {
		return
	}
	messageText := textWithoutQuotedReplies(message)
	if messageText == "" && len(message.Attachments) > 0 {
		messageText = m.i18n.Tc("globals.terms.attachment", len(message.Attachments))
	}
	candidateIDs := make([]int, len(group.recipients))
	for i, recipient := range group.recipients {
		candidateIDs[i] = recipient.ID
	}

	recipients := m.buildNotificationRecipients(candidateIDs, func(recipient umodels.User) (string, string, error) {
		data := m.template.BuildConversationData(conversation, recipient, author)
		data["Message"] = map[string]any{
			"UUID":    message.UUID,
			"Content": htmltemplate.HTML(strings.ReplaceAll(html.EscapeString(messageText), "\n", "<br>")),
		}
		content, subject, err := m.template.RenderStoredEmailTemplate(group.tmpl, data)
		return subject, content, err
	})
	for i := range recipients {
		if recipients[i].Email != nil {
			recipients[i].Email.Delay = newReplyEmailDelay
		}
	}

	if _, err := m.dispatcher.Send(nmodels.Notification{
		Type:             group.nType,
		Recipients:       recipients,
		Title:            group.title,
		Body:             null.StringFrom(cmp.Or(messageText, conversation.Subject.String)),
		ConversationID:   null.IntFrom(conversation.ID),
		MessageID:        null.IntFrom(message.ID),
		ConversationUUID: conversation.UUID,
		MessageUUID:      message.UUID,
	}); err != nil {
		m.lo.Error("error sending reply notification", "type", group.nType, "error", err)
	}
}

// NotifyMention sends notifications (in-app, WebSocket, email) for mentions.
// For team mentions, expands to all team members.
func (m *Manager) NotifyMention(conversationUUID string, message models.Message, mentions []models.MentionInput, mentionedByUserID int) {
	conversation, err := m.GetConversation(0, conversationUUID, "")
	if err != nil {
		m.lo.Error("error fetching conversation for mention notification", "uuid", conversationUUID, "error", err)
		return
	}

	// Get the user who made the mention.
	author, err := m.userStore.GetAgentCachedOrLoad(mentionedByUserID)
	if err != nil {
		m.lo.Error("error fetching author for mention notification", "user_id", mentionedByUserID, "error", err)
		return
	}

	// Collect all user IDs to notify (avoid duplicates).
	recipientIDMap := make(map[int]struct{})

	for _, mention := range mentions {
		if mention.Type == models.MentionTypeAgent {
			// Direct user mention.
			recipientIDMap[mention.ID] = struct{}{}
		} else if mention.Type == models.MentionTypeTeam {
			// Team mention - expand to all team members.
			members, err := m.teamStore.GetMembers(mention.ID)
			if err != nil {
				m.lo.Error("error fetching team members for mention notification", "team_id", mention.ID, "error", err)
				continue
			}
			for _, member := range members {
				recipientIDMap[member.ID] = struct{}{}
			}
		}
	}

	// Don't notify the person who made the mention.
	delete(recipientIDMap, mentionedByUserID)

	userIDs := make([]int, 0, len(recipientIDMap))
	for userID := range recipientIDMap {
		userIDs = append(userIDs, userID)
	}

	rootURL, err := m.settingsStore.GetAppRootURL()
	if err != nil {
		m.lo.Error("error fetching root URL for mention notification", "error", err)
	}
	messageContent := htmltemplate.HTML(absolutizeConversationReferenceLinks(message.Content, rootURL))

	recipients := m.buildNotificationRecipients(userIDs, func(recipient umodels.User) (string, string, error) {
		data := m.template.BuildConversationData(conversation, recipient, author)
		data["Message"] = map[string]any{
			"UUID":    message.UUID,
			"Content": messageContent,
		}
		data["MentionedBy"] = data["Author"]
		content, subject, err := m.template.RenderStoredEmailTemplate(template.TmplMentioned, data)
		return subject, content, err
	})

	if len(recipients) == 0 {
		return
	}

	if _, err := m.dispatcher.Send(nmodels.Notification{
		Type:             nmodels.NotificationTypeMention,
		Recipients:       recipients,
		Title:            m.i18n.Ts("notification.mentionedInConversation", "author", author.FullName(), "referenceNumber", conversation.ReferenceNumber),
		Body:             null.StringFrom(message.TextContent),
		ConversationID:   null.IntFrom(conversation.ID),
		MessageID:        null.IntFrom(message.ID),
		ActorID:          null.IntFrom(mentionedByUserID),
		ConversationUUID: conversation.UUID,
		MessageUUID:      message.UUID,
		ActorFirstName:   author.FirstName,
		ActorLastName:    author.LastName,
	}); err != nil {
		m.lo.Error("error sending mention notification", "error", err)
	}
}

// UnassignOpen unassigns every conversation of a user that is not in a resolved status, one at a time so each change is broadcast.
func (m *Manager) UnassignOpen(userID int) error {
	var uuids []string
	if err := m.q.GetOpenConversationUUIDsByAssignee.Select(&uuids, userID); err != nil {
		m.lo.Error("error fetching open conversations of user", "user_id", userID, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.errorUpdatingConversation"), nil)
	}
	if len(uuids) == 0 {
		return nil
	}
	systemUser, err := m.userStore.GetSystemUser()
	if err != nil {
		return err
	}
	for _, uuid := range uuids {
		if err := m.unassignIfStillOpen(uuid, userID, systemUser); err != nil {
			return err
		}
	}
	return nil
}

// unassignIfStillOpen clears the user assignee only if the conversation is still assigned to userID and unresolved, and reports the change only then.
func (m *Manager) unassignIfStillOpen(uuid string, userID int, actor umodels.User) error {
	prev, prevErr := m.GetConversationListItem(uuid)
	res, err := m.q.UnassignOpenConversation.Exec(uuid, userID)
	if err != nil {
		m.lo.Error("error unassigning open conversation", "uuid", uuid, "user_id", userID, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.errorUpdatingConversation"), nil)
	}
	// The conversation was reassigned or resolved after the list of open conversations was read.
	if rows, _ := res.RowsAffected(); rows == 0 {
		return nil
	}
	m.afterAssigneeRemoved(uuid, models.AssigneeTypeUser, actor, prev, prevErr)
	return nil
}

// ApplySLA applies the SLA policy to a conversation.
func (m *Manager) ApplySLA(conversation models.Conversation, policyID int, actor umodels.User) error {
	policy, err := m.slaStore.ApplySLA(conversation.CreatedAt, conversation.ID, conversation.AssignedTeamID.Int, policyID)
	if err != nil {
		m.lo.Error("error applying SLA to conversation", "conversation_id", conversation.ID, "policy_id", policyID, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	if updated, ferr := m.GetConversation(0, conversation.UUID, ""); ferr == nil {
		m.BroadcastConversationUpdate(conversation.UUID, map[string]any{
			"sla_policy_id":              updated.SLAPolicyID.Int,
			"sla_policy_name":            updated.SlaPolicyName.String,
			"applied_sla_id":             updated.AppliedSLAID.Int,
			"first_response_deadline_at": nullTimeOrNil(updated.FirstResponseDueAt),
			"resolution_deadline_at":     nullTimeOrNil(updated.ResolutionDueAt),
			"next_response_deadline_at":  nullTimeOrNil(updated.NextResponseDueAt),
			"next_response_met_at":       nullTimeOrNil(updated.NextResponseMetAt),
			"next_sla_deadline_at":       nullTimeOrNil(updated.NextSLADeadlineAt),
		})
		m.webhookStore.TriggerEvent(wmodels.EventSLAApplied, map[string]any{
			"conversation_uuid": conversation.UUID,
			"sla_policy_id":     policyID,
			"sla_policy_name":   policy.Name,
			"actor_id":          actor.ID,
			"conversation":      updated,
		})
	}

	return m.RecordSLASet(conversation.UUID, policy.Name, actor)
}

// ApplyAction applies an action to a conversation, this can be called from multiple packages across the app to perform actions on conversations.
// all actions are executed on behalf of the provided user if the user is not provided, system user is used.
func (m *Manager) ApplyAction(action amodels.RuleAction, conv models.Conversation, user umodels.User) error {
	if len(action.Value) == 0 && !slices.Contains([]string{amodels.ActionSendCSAT, amodels.ActionNotify,
		amodels.ActionUnassignUser, amodels.ActionUnassignTeam, amodels.ActionClearTags}, action.Type) {
		m.lo.Warn("empty value for action", "type", action.Type, "conversation_uuid", conv.UUID)
		return fmt.Errorf("empty value for action %s", action.Type)
	}

	// Fall back to system user if user is not provided.
	if user.ID == 0 {
		var err error
		if user, err = m.userStore.GetSystemUser(); err != nil {
			return fmt.Errorf("get system user: %w", err)
		}
	}

	m.lo.Debug("executing action",
		"type", action.Type,
		"value", action.Value,
		"conv_uuid", conv.UUID,
		"user_id", user.ID,
	)

	switch action.Type {
	case amodels.ActionUnassignUser:
		return m.UnassignConversationUser(conv.UUID, user)
	case amodels.ActionUnassignTeam:
		return m.RemoveConversationAssignee(conv.UUID, models.AssigneeTypeTeam, user)
	case amodels.ActionClearTags:
		return m.SetConversationTags(conv.UUID, amodels.ActionSetTags, []string{}, user)
	case amodels.ActionSetSubject:
		subject := strings.TrimSpace(action.Value[0])
		if subject == "" {
			return fmt.Errorf("set subject action requires a subject")
		}
		if _, err := m.q.UpdateConversationSubject.Exec(conv.UUID, subject); err != nil {
			return fmt.Errorf("updating conversation subject: %w", err)
		}
		m.BroadcastConversationUpdate(conv.UUID, map[string]any{"subject": subject})
		return nil
	case amodels.ActionSetContactAttribute, amodels.ActionRemoveContactAttribute,
		amodels.ActionSetConversationAttribute, amodels.ActionRemoveConversationAttribute:
		return m.applyCustomAttributeAction(action, conv, user)
	case amodels.ActionAssignTeam:
		teamID, err := strconv.Atoi(action.Value[0])
		if err != nil {
			return fmt.Errorf("invalid team ID %q: %w", action.Value[0], err)
		}
		return m.UpdateConversationTeamAssignee(conv.UUID, teamID, user)
	case amodels.ActionAssignUser:
		agentID, err := strconv.Atoi(action.Value[0])
		if err != nil {
			return fmt.Errorf("invalid agent ID %q: %w", action.Value[0], err)
		}
		return m.UpdateConversationUserAssignee(conv.UUID, agentID, user)
	case amodels.ActionSetPriority:
		priorityID, err := strconv.Atoi(action.Value[0])
		if err != nil {
			return fmt.Errorf("invalid priority ID %q: %w", action.Value[0], err)
		}
		return m.UpdateConversationPriority(conv.UUID, priorityID, "", user)
	case amodels.ActionSetStatus:
		statusID, err := strconv.Atoi(action.Value[0])
		if err != nil {
			return fmt.Errorf("invalid status ID %q: %w", action.Value[0], err)
		}
		return m.UpdateConversationStatus(conv.UUID, statusID, "", "", user)
	case amodels.ActionSendPrivateNote:
		_, err := m.SendPrivateNote([]mmodels.Media{}, user.ID, conv.UUID, m.RenderStaffTemplate(conv.UUID, user.ID, action.Value[0]), nil)
		if err != nil {
			return fmt.Errorf("sending private note: %w", err)
		}
	case amodels.ActionReply:
		var to, cc []string
		if conv.Contact.Email.String != "" {
			to = []string{conv.Contact.Email.String}
		}
		if conv.InboxChannel == inbox.ChannelEmail {
			if len(to) == 0 {
				return fmt.Errorf("auto-reply skipped: contact has no email for conversation: %s", conv.UUID)
			}
			inb, err := m.inboxStore.GetDBRecord(conv.InboxID)
			if err != nil {
				return fmt.Errorf("fetching inbox for reply action: %w", err)
			}
			to, cc, err = m.automatedEmailRecipients(conv, inb)
			if err != nil {
				return fmt.Errorf("getting recipients for reply action: %w", err)
			}
		}
		_, err := m.QueueReply(
			[]mmodels.Media{},
			conv.InboxID,
			user.ID,
			conv.ContactID,
			conv.UUID,
			m.RenderStaffTemplate(conv.UUID, user.ID, action.Value[0]),
			to,
			cc,
			nil, /** bcc **/
			"",  /** sendFrom **/
			map[string]any{"is_automated": true},
		)
		if err != nil {
			return fmt.Errorf("sending reply: %w", err)
		}
	case amodels.ActionSetSLA:
		slaID, err := strconv.Atoi(action.Value[0])
		if err != nil {
			return fmt.Errorf("invalid SLA ID %q: %w", action.Value[0], err)
		}
		return m.ApplySLA(conv, slaID, user)
	case amodels.ActionAddTags, amodels.ActionSetTags, amodels.ActionRemoveTags:
		return m.SetConversationTags(conv.UUID, action.Type, action.Value, user)
	case amodels.ActionSendCSAT:
		return m.SendCSATReply(user.ID, conv)
	case amodels.ActionSnooze:
		if len(action.Value) == 0 || strings.TrimSpace(action.Value[0]) == "" {
			return fmt.Errorf("snooze action requires a duration")
		}
		return m.UpdateConversationStatus(conv.UUID, 0, models.StatusSnoozed, strings.TrimSpace(action.Value[0]), user)
	case amodels.ActionTriggerWebhook:
		if len(action.Value) < 2 {
			return fmt.Errorf("trigger webhook action requires a webhook and an event name")
		}
		webhookID, err := strconv.Atoi(action.Value[0])
		if err != nil {
			return fmt.Errorf("invalid webhook ID %q: %w", action.Value[0], err)
		}
		if webhookID <= 0 {
			return fmt.Errorf("invalid webhook ID %q", action.Value[0])
		}
		eventName := strings.TrimSpace(action.Value[1])
		if eventName == "" {
			return fmt.Errorf("trigger webhook action requires an event name")
		}
		m.webhookStore.TriggerWebhook(webhookID, wmodels.WebhookEvent(eventName), map[string]any{
			"conversation": conv,
			"actor_id":     user.ID,
		})
		return nil
	case amodels.ActionNotify:
		subject := strings.TrimSpace(action.Subject)
		message := strings.TrimSpace(action.Message)
		if subject == "" || message == "" || len(action.Recipients) == 0 {
			return fmt.Errorf("notify action requires a subject, a message and at least one recipient")
		}
		return m.notifyAutomation(subject, message, action.Recipients, conv)
	default:
		return fmt.Errorf("unknown action: %s", action.Type)
	}
	return nil
}

func (m *Manager) notifyAutomation(subject, message string, entries []string, conv models.Conversation) error {
	userIDs := m.resolveNotifyRecipients(entries, conv)
	if len(userIDs) == 0 {
		m.lo.Debug("notify action: no recipients resolved", "conversation_uuid", conv.UUID)
		return nil
	}
	if len(userIDs) > amodels.MaxNotifyRecipients {
		m.lo.Warn("notify action: recipient cap reached, truncating", "original", len(userIDs), "cap", amodels.MaxNotifyRecipients, "conversation_uuid", conv.UUID)
		userIDs = userIDs[:amodels.MaxNotifyRecipients]
	}

	recipients := m.buildNotificationRecipients(userIDs, func(recipient umodels.User) (string, string, error) {
		data := m.template.BuildConversationData(conv, recipient, umodels.User{} /** author **/)
		data["Message"] = map[string]any{"Content": message}
		content, err := m.template.RenderNotificationEmail(automationNotifyEmailContent, data)
		return subject, content, err
	})

	if _, err := m.dispatcher.Send(nmodels.Notification{
		Type:             nmodels.NotificationTypeAutomation,
		Recipients:       recipients,
		Title:            subject,
		Body:             null.StringFrom(message),
		ConversationID:   null.IntFrom(conv.ID),
		ConversationUUID: conv.UUID,
	}); err != nil {
		return fmt.Errorf("sending automation notification: %w", err)
	}
	return nil
}

func (m *Manager) buildNotificationRecipients(userIDs []int, render func(recipient umodels.User) (subject, content string, err error)) []nmodels.Recipient {
	recipients := make([]nmodels.Recipient, 0, len(userIDs))
	for _, id := range userIDs {
		delivery := nmodels.Recipient{UserID: id}

		recipient, err := m.userStore.GetAgentCachedOrLoad(id)
		if err != nil {
			m.lo.Error("error fetching agent for email notification", "user_id", id, "error", err)
			recipients = append(recipients, delivery)
			continue
		}
		if !recipient.Enabled {
			continue
		}

		if recipient.Email.String != "" {
			subject, content, err := render(recipient)
			if err != nil {
				m.lo.Error("error rendering email notification", "user_id", id, "error", err)
			} else {
				delivery.Email = &nmodels.EmailNotification{
					Recipient: recipient.Email.String,
					Subject:   subject,
					Content:   content,
				}
			}
		}
		recipients = append(recipients, delivery)
	}
	return recipients
}

func (m *Manager) resolveNotifyRecipients(entries []string, conv models.Conversation) []int {
	seen := make(map[int]bool)
	ids := make([]int, 0, len(entries))
	addUser := func(id int) {
		if id <= 0 || seen[id] {
			return
		}
		seen[id] = true
		agent, err := m.userStore.GetAgentCachedOrLoad(id)
		if err != nil {
			m.lo.Error("notify: error fetching agent", "user_id", id, "error", err)
			return
		}
		if !agent.Enabled {
			m.lo.Debug("notify: agent disabled, skipping", "user_id", id)
			return
		}
		ids = append(ids, id)
	}
	addTeam := func(teamID int) {
		members, err := m.teamStore.GetMembers(teamID)
		if err != nil {
			m.lo.Error("notify: failed to get team members", "team_id", teamID, "error", err)
			return
		}
		for _, mm := range members {
			addUser(mm.ID)
		}
	}
	for _, e := range entries {
		kind, id := parseNotifyRecipient(e)
		switch kind {
		case amodels.NotifyRecipientAssignee:
			if conv.AssignedUserID.Valid {
				addUser(conv.AssignedUserID.Int)
			} else {
				m.lo.Debug("notify: assignee unset, skipping", "uuid", conv.UUID)
			}
		case amodels.NotifyRecipientAssignedTeam:
			if conv.AssignedTeamID.Valid {
				addTeam(conv.AssignedTeamID.Int)
			} else {
				m.lo.Debug("notify: assigned team unset, skipping", "uuid", conv.UUID)
			}
		case amodels.NotifyRecipientTeam:
			if id > 0 {
				addTeam(id)
			}
		case amodels.NotifyRecipientUser:
			addUser(id)
		default:
			m.lo.Warn("notify: unknown recipient kind", "entry", e, "uuid", conv.UUID)
		}
	}
	return ids
}

// UnassignConversationUser removes the assigned user and records the removal activity.
func (m *Manager) UnassignConversationUser(uuid string, actor umodels.User) error {
	conversation, err := m.GetConversation(0, uuid, "")
	if err != nil {
		return err
	}
	previousAssigneeID := conversation.AssignedUserID.Int

	if err := m.RemoveConversationAssignee(uuid, models.AssigneeTypeUser, actor); err != nil {
		return err
	}

	if previousAssigneeID > 0 {
		if err := m.RecordAssigneeUserRemoval(uuid, previousAssigneeID, actor); err != nil {
			m.lo.Error("error recording assignee removal", "uuid", uuid, "assignee_id", previousAssigneeID, "error", err)
		}
	}
	return nil
}

// RemoveConversationAssignee clears the assigned user or team, and does nothing when it is already empty.
func (m *Manager) RemoveConversationAssignee(uuid, typ string, actor umodels.User) error {
	prev, prevErr := m.GetConversationListItem(uuid)
	res, err := m.q.RemoveConversationAssignee.Exec(uuid, typ)
	if err != nil {
		m.lo.Error("error removing conversation assignee", "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.errorUpdatingConversation"), nil)
	}
	if removed, _ := res.RowsAffected(); removed == 0 {
		return nil
	}
	m.afterAssigneeRemoved(uuid, typ, actor, prev, prevErr)
	return nil
}

// afterAssigneeRemoved fires the webhook and broadcasts that follow a removed assignee, given the conversation's prior list item.
func (m *Manager) afterAssigneeRemoved(uuid, typ string, actor umodels.User, prev models.ConversationListItem, prevErr error) {
	// Trigger webhook for conversation unassigned from user.
	if typ == models.AssigneeTypeUser {
		conversation, err := m.GetConversation(0, uuid, "")
		if err != nil {
			m.lo.Error("error fetching conversation after unassignment", "uuid", uuid, "error", err)
		}
		m.webhookStore.TriggerEvent(wmodels.EventConversationUnassigned, map[string]any{
			"conversation_uuid": uuid,
			"actor_id":          actor.ID,
			"conversation":      conversation,
		})

		// Broadcast conversation update to widget clients when user assignee is removed.
		if conversation.ID != 0 {
			m.BroadcastConversationToWidget(uuid, conversation.ContactID, conversation.InboxID, map[string]any{
				"assignee": nil,
			})
		}
	} else {
		m.sendConversationWebhook(wmodels.EventConversationTeamUnassigned, 0 /** id **/, uuid, map[string]any{"actor_id": actor.ID})
	}

	m.broadcastReassignment(uuid, prev, prevErr)
}

// SendCSATReply sends a CSAT reply message to a conversation. No-op if one was already sent.
func (m *Manager) SendCSATReply(actorUserID int, conversation models.Conversation) error {
	inb, err := m.inboxStore.GetDBRecord(conversation.InboxID)
	if err != nil {
		m.lo.Error("error fetching inbox for CSAT", "conversation_uuid", conversation.UUID, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	isEmail := inb.Channel == inbox.ChannelEmail
	if isEmail && conversation.Contact.Email.String == "" {
		m.lo.Info("CSAT reply skipped: contact has no email for conversation: %s", "conversation_uuid", conversation.UUID)
		return nil
	}
	var to, cc []string
	if isEmail {
		to, cc, err = m.automatedEmailRecipients(conversation, inb)
		if err != nil {
			m.lo.Error("error getting CSAT recipients", "conversation_uuid", conversation.UUID, "error", err)
			return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	}

	csatResp, err := m.csatStore.Create(conversation.ID)
	if err != nil {
		if errors.Is(err, csat.ErrCSATAlreadyExists) {
			return nil
		}
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	if inb.Channel == inbox.ChannelWhatsApp {
		appRootURL, err := m.settingsStore.GetAppRootURL()
		if err != nil {
			return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		return m.sendWhatsAppCSAT(actorUserID, conversation, csatResp.UUID, m.csatStore.MakePublicURL(appRootURL, csatResp.UUID))
	}

	meta := map[string]any{
		"is_csat":      true,
		"is_automated": true,
		"csat_uuid":    csatResp.UUID,
	}

	var message string
	if isEmail {
		appRootURL, err := m.settingsStore.GetAppRootURL()
		if err != nil {
			return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		data, err := m.BuildTemplateData(conversation.UUID, actorUserID)
		if err != nil {
			m.lo.Error("error building CSAT template data", "conversation_uuid", conversation.UUID, "error", err)
			return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		data["CSATLink"] = m.csatStore.MakePublicURL(appRootURL, csatResp.UUID)
		data["CSATUUID"] = csatResp.UUID
		message, err = m.template.RenderStoredTemplate(template.TmplCSATRequest, data)
		if err != nil {
			m.lo.Error("error rendering CSAT template", "conversation_uuid", conversation.UUID, "error", err)
			return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	} else {
		// The widget renders the rating form from the meta, the text is what the agent view shows.
		message = m.i18n.T("globals.messages.pleaseRateConversation")
	}

	if _, err := m.QueueReply(nil /**media**/, conversation.InboxID, actorUserID, conversation.ContactID, conversation.UUID, message, to, cc, nil /** bcc **/, "" /** sendFrom **/, meta); err != nil {
		m.lo.Error("error sending CSAT reply", "conversation_uuid", conversation.UUID, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

func (m *Manager) UpdateCSATResponse(uuid string, rating int, feedback string, meta json.RawMessage) error {
	if err := m.csatStore.UpdateResponse(uuid, rating, feedback, meta); err != nil {
		return err
	}
	if response, err := m.csatStore.Get(uuid); err != nil {
		m.lo.Error("error fetching submitted CSAT response", "csat_uuid", uuid, "error", err)
	} else {
		m.sendConversationWebhook(wmodels.EventCSATSubmitted, response.ConversationID, "" /** uuid **/, map[string]any{
			"rating":       response.Rating,
			"feedback":     response.Feedback,
			"meta":         response.Meta,
			"submitted_at": response.ResponseTimestamp,
		})
		if m.automation != nil {
			m.automation.EvaluateConversationUpdateRulesByID(response.ConversationID, "" /** conversationUUID **/, amodels.EventConversationCSATSubmitted, umodels.User{} /** actor **/)
		}
	}
	var messages []models.Message
	if err := m.q.GetCSATMessages.Select(&messages, uuid); err != nil {
		m.lo.Error("error fetching CSAT messages for update", "csat_uuid", uuid, "error", err)
		return nil
	}
	for _, message := range messages {
		message.CensorCSATContentWithStatus(true /** csatSubmitted **/, uuid, rating, feedback)
		message.StripCSATUUID()
		m.BroadcastMessageUpdate(message.ConversationUUID, message.UUID, map[string]any{"meta": message.Meta})
	}
	return nil
}

// DeleteConversation deletes a conversation.
func (m *Manager) DeleteConversation(uuid string) error {
	res, err := m.q.DeleteConversation.Exec(uuid)
	if err != nil {
		m.lo.Error("error deleting conversation", "uuid", uuid, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	rows, _ := res.RowsAffected()
	m.lo.Info("deleted conversation", "uuid", uuid, "rows_affected", rows)
	return nil
}

// UpdateConversationCustomAttributes replaces the custom attributes of a conversation.
func (c *Manager) UpdateConversationCustomAttributes(uuid string, customAttributes map[string]any, actor umodels.User) error {
	jsonb, err := json.Marshal(customAttributes)
	if err != nil {
		c.lo.Error("error marshalling custom attributes", "error", err)
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	res, err := c.q.UpdateConversationCustomAttributes.Exec(uuid, jsonb)
	if err != nil {
		c.lo.Error("error updating conversation custom attributes", "error", err)
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if rows, _ := res.RowsAffected(); rows > 0 {
		c.sendAttributesChangedWebhook(uuid, customAttributes, actor.ID)
	}
	// Broadcast the custom attributes update.
	c.BroadcastConversationUpdate(uuid, map[string]any{"custom_attributes": customAttributes})
	if c.automation != nil {
		c.automation.EvaluateConversationUpdateRulesByID(0 /** conversationID **/, uuid, amodels.EventConversationAttributesChange, actor)
	}
	return nil
}

// MergeConversationCustomAttributes merges the given attributes into the saved ones and removes those sent as nil.
func (c *Manager) MergeConversationCustomAttributes(uuid string, customAttributes map[string]any, actor umodels.User) error {
	jsonb, err := json.Marshal(customAttributes)
	if err != nil {
		c.lo.Error("error marshalling custom attributes", "error", err)
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	var saved savedAttributes
	if err := c.q.MergeConversationCustomAttributes.Get(&saved, uuid, jsonb); err != nil {
		c.lo.Error("error merging conversation custom attributes", "error", err)
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if saved.Changed {
		c.sendAttributesChangedWebhook(uuid, saved.CustomAttributes, actor.ID)
	}
	c.BroadcastConversationUpdate(uuid, map[string]any{"custom_attributes": saved.CustomAttributes})
	if c.automation != nil {
		c.automation.EvaluateConversationUpdateRulesByID(0 /** conversationID **/, uuid, amodels.EventConversationAttributesChange, actor)
	}
	return nil
}

func (m *Manager) SendSLABreachedWebhook(conversationID int, breach slaModels.Breach) {
	m.sendConversationWebhook(wmodels.EventSLABreached, conversationID, "" /** uuid **/, map[string]any{
		"sla_policy_id": breach.SLAPolicyID,
		"metric":        breach.Metric,
		"deadline_at":   breach.DeadlineAt,
		"breached_at":   breach.BreachedAt,
	})
}

func (m *Manager) SendAIHandedOffWebhook(conversationUUID string, assistantID int, assistantName, reason string, actorID int) {
	m.sendConversationWebhook(wmodels.EventAIHandedOff, 0 /** id **/, conversationUUID, map[string]any{
		"assistant_id":   assistantID,
		"assistant_name": assistantName,
		"reason":         reason,
		"actor_id":       actorID,
	})
}

func (m *Manager) sendAttributesChangedWebhook(uuid string, attributes any, actorID int) {
	m.sendConversationWebhook(wmodels.EventConversationAttributesChanged, 0 /** id **/, uuid, map[string]any{
		"custom_attributes": attributes,
		"actor_id":          actorID,
	})
}

// sendStatusReopenedWebhook covers conversations that return to Open without an agent setting the status.
func (m *Manager) sendStatusReopenedWebhook(uuid, previousStatus string, actorID int) {
	m.sendConversationWebhook(wmodels.EventConversationStatusChanged, 0 /** id **/, uuid, map[string]any{
		"previous_status": previousStatus,
		"new_status":      models.StatusOpen,
		"snooze_until":    "",
		"actor_id":        actorID,
	})
}

// sendConversationWebhook adds the current conversation to the payload, and sends nothing if it no longer exists.
func (m *Manager) sendConversationWebhook(event wmodels.WebhookEvent, id int, uuid string, payload map[string]any) {
	if !m.webhookStore.HasSubscribers(event) {
		return
	}
	conversation, err := m.GetConversation(id, uuid, "" /** refNum **/)
	if err != nil {
		m.lo.Error("error fetching conversation for webhook", "conversation_id", id, "conversation_uuid", uuid, "event", event, "error", err)
		return
	}
	payload["conversation_uuid"] = conversation.UUID
	payload["conversation"] = conversation
	m.webhookStore.TriggerEvent(event, payload)
}

// addConversationParticipant adds a user as participant to a conversation.
func (c *Manager) addConversationParticipant(userID int, conversationUUID string) error {
	res, err := c.q.InsertConversationParticipant.Exec(userID, conversationUUID)
	if err != nil {
		c.lo.Error("error adding conversation participant", "user_id", userID, "conversation_uuid", conversationUUID, "error", err)
		return envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if rows, err := res.RowsAffected(); err == nil && rows == 0 {
		return nil
	}

	// New participant added - log activity only for contacts with a different email than the conversation contact.
	conversation, convErr := c.GetConversation(0, conversationUUID, "")
	if convErr == nil {
		user, userErr := c.userStore.Get(userID, "", []string{})
		if userErr == nil && user.Type == umodels.UserTypeContact && !strings.EqualFold(user.Email.String, conversation.Contact.Email.String) {
			participantName := user.Email.String
			if user.FirstName != "" {
				participantName = user.FirstName
				if user.LastName != "" {
					participantName += " " + user.LastName
				}
				participantName += " (" + user.Email.String + ")"
			}
			systemUser, sysErr := c.userStore.GetSystemUser()
			if sysErr == nil {
				c.InsertConversationActivity(models.ActivityParticipantAdded, conversationUUID, participantName, systemUser)
			}
		}
	}

	return nil
}

// surveySenderID returns the system user when a contact resolves their own ticket, because only an agent user can send the survey.
func (c *Manager) surveySenderID(actor umodels.User) (int, error) {
	if actor.Type != umodels.UserTypeContact {
		return actor.ID, nil
	}
	systemUser, err := c.userStore.GetSystemUser()
	return systemUser.ID, err
}

// getConversationTags retrieves the tags associated with a conversation.
func (c *Manager) getConversationTags(uuid string) ([]string, error) {
	var tags []string
	if err := c.q.GetConversationTags.Select(&tags, uuid); err != nil {
		c.lo.Error("error fetching conversation tags", "error", err)
		return tags, envelope.NewError(envelope.GeneralError, c.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return tags, nil
}

// makeConversationsListQuery filters tickets once for counting and pagination before loading page details.
func (c *Manager) makeConversationsListQuery(viewingUserID, userID int, teamIDs []int, listTypes []string, baseQuery, order, orderBy string, page, pageSize int, filtersJSON string) (string, []any, error) {
	includeMentions := slices.Contains(listTypes, models.MentionedConversations)
	qArgs := []any{viewingUserID, includeMentions}

	if orderBy == "" {
		orderBy = "conversations.last_message_at"
	}
	if order == "" {
		order = "DESC"
	}
	if filtersJSON == "" {
		filtersJSON = "[]"
	}

	if pageSize > conversationsListMaxPageSize {
		pageSize = conversationsListMaxPageSize
	}

	if len(listTypes) == 0 {
		return "", nil, fmt.Errorf("no conversation list types specified")
	}

	conditions, err := appendListTypeConditions(listTypes, viewingUserID, userID, teamIDs, &qArgs)
	if err != nil {
		return "", nil, err
	}

	pageBase := fmt.Sprintf(c.q.GetConversationsPageBase, orderBy, listTypeWhereClause(conditions))
	return dbutil.BuildCountedPaginatedQuery(baseQuery, pageBase, qArgs, dbutil.PaginationOptions{
		Order:        order,
		OrderBy:      orderBy,
		Page:         page,
		PageSize:     pageSize,
		Location:     c.FilterLocation(),
		ReuseMatches: true,
	}, filtersJSON, ListFilterAllowedFields, ListFilterRenderers)
}

// ValidateListFilters structurally validates a conversation view's filters payload.
func (c *Manager) ValidateListFilters(filtersJSON string) error {
	err := dbutil.ValidateFilters(filtersJSON, ListFilterAllowedFields, ListFilterRenderers)
	if err == nil {
		return nil
	}
	c.lo.Debug("error validating view filters", "error", err)
	if errors.Is(err, dbutil.ErrInvalidDuration) {
		return envelope.NewError(envelope.InputError, c.i18n.T("validation.invalidDuration"), nil)
	}
	if errors.Is(err, dbutil.ErrTooManyGroups) {
		return envelope.NewError(envelope.InputError, c.i18n.Ts("conversation.filters.tooManyGroups", "max", fmt.Sprintf("%d", dbutil.MaxFilterGroups)), nil)
	}
	return envelope.NewError(envelope.InputError, c.i18n.T("globals.messages.invalidFilters"), nil)
}

// ProcessCSATStatus processes messages and adds CSAT submission status for CSAT messages.
func (m *Manager) ProcessCSATStatus(messages []models.Message) {
	for i := range messages {
		msg := &messages[i]
		csatUUID := msg.ExtractCSATUUID()
		if csatUUID == "" {
			continue
		}

		var (
			isSubmitted bool
			rating      int
			feedback    string
		)
		csat, err := m.csatStore.Get(csatUUID)
		if err == nil && csat.ResponseTimestamp.Valid {
			isSubmitted = true
			rating = csat.Rating
			if csat.Feedback.Valid {
				feedback = csat.Feedback.String
			}
		}
		msg.CensorCSATContentWithStatus(isSubmitted, csatUUID, rating, feedback)
	}
}

// BuildWidgetConversationView builds the conversation view data for widget clients
func (m *Manager) BuildWidgetConversationView(conversation models.Conversation) (WidgetConversationView, error) {
	view := WidgetConversationView{
		UUID:     conversation.UUID,
		Status:   conversation.Status.String,
		Assignee: nil,
	}

	// Fetch assignee details if assigned
	if conversation.AssignedUserID.Int > 0 {
		assignee, err := m.userStore.GetAgentCachedOrLoad(conversation.AssignedUserID.Int)
		if err != nil {
			m.lo.Error("error fetching conversation assignee for widget", "conversation_uuid", conversation.UUID, "error", err)
		} else {
			// Convert assignee avatar URL to signed URL if needed
			if assignee.AvatarURL.Valid && assignee.AvatarURL.String != "" {
				avatarPath := assignee.AvatarURL.String
				if strings.HasPrefix(avatarPath, "/uploads/") {
					avatarUUID := strings.TrimPrefix(avatarPath, "/uploads/")
					assignee.AvatarURL = null.StringFrom(m.mediaStore.GetSignedURL(avatarUUID))
				}
			}

			expectation := ""
			if m.aiAgent != nil {
				expectation = m.aiAgent.AssistantExpectation(assignee.ID)
			}
			view.Assignee = map[string]any{
				"id":                  assignee.ID,
				"first_name":          assignee.FirstName,
				"last_name":           assignee.LastName,
				"avatar_url":          assignee.AvatarURL,
				"availability_status": assignee.AvailabilityStatus,
				"type":                assignee.Type,
				"active_at":           assignee.LastActiveAt,
				"expectation":         expectation,
			}
		}
	}

	// Calculate business hours info
	businessHoursID, utcOffset := m.calculateBusinessHoursInfo(conversation)
	if businessHoursID != nil {
		view.BusinessHoursID = businessHoursID
	}
	if utcOffset != nil {
		view.WorkingHoursUTCOffset = utcOffset
	}

	return view, nil
}

// BuildWidgetConversationResponse builds the full conversation response for widget including messages
func (m *Manager) BuildWidgetConversationResponse(conversation models.Conversation, includeMessages bool) (WidgetConversationResponse, error) {
	var resp = WidgetConversationResponse{}

	chatConversation, err := m.GetChatConversation(conversation.UUID)
	if err != nil {
		return resp, err
	}
	resp.Conversation = chatConversation

	// Build messages if requested
	if includeMessages {
		private := false
		// Fetch last 400 messages.
		messages, _, err := m.GetConversationMessages(conversation.UUID, 1, 400, &private, []string{models.MessageIncoming, models.MessageOutgoing})
		if err != nil {
			m.lo.Error("error fetching conversation messages", "conversation_uuid", conversation.UUID, "error", err)
			return resp, envelope.NewError(envelope.GeneralError, "Error fetching messages", nil)
		}

		m.ProcessCSATStatus(messages)

		// Generate signed URLs for all attachments.
		m.RenderMessagesArticleReferences(messages)
		chatMessages := make([]models.ChatMessage, 0, len(messages))
		for _, msg := range messages {
			m.SignAvatarURL(&msg.Author.AvatarURL)
			attachments := msg.Attachments
			m.SignAttachmentURLs(attachments)

			// Strip agent email from widget responses.
			author := msg.Author
			if sender := msg.ProactiveSender(); sender != "" {
				author.FirstName = sender
				author.LastName = ""
			}
			author.Email = null.String{}

			chatMessages = append(chatMessages, models.ChatMessage{
				ID:               msg.ID,
				UUID:             msg.UUID,
				Status:           msg.Status,
				CreatedAt:        msg.CreatedAt,
				Content:          msg.Content,
				TextContent:      msg.TextContent,
				ContentType:      msg.ContentType,
				ConversationUUID: msg.ConversationUUID,
				Meta:             msg.Meta,
				Author:           author,
				Attachments:      attachments,
			})
		}
		resp.Messages = chatMessages
	}

	// Calculate business hours info
	businessHoursID, utcOffset := m.calculateBusinessHoursInfo(conversation)
	resp.BusinessHoursID = businessHoursID
	resp.WorkingHoursUTCOffset = utcOffset

	return resp, nil
}

// calculateBusinessHoursInfo calculates business hours ID and UTC offset for a conversation
func (m *Manager) calculateBusinessHoursInfo(conversation models.Conversation) (*int, *int) {
	var (
		businessHoursID *int
		timezone        string
		utcOffset       *int
	)

	// Check if conversation is assigned to a team with business hours
	if conversation.AssignedTeamID.Valid {
		team, err := m.teamStore.Get(conversation.AssignedTeamID.Int)
		if err != nil {
			m.lo.Error("error fetching team for business hours info", "team_id", conversation.AssignedTeamID.Int, "error", err)
		} else if team.BusinessHoursID.Valid {
			businessHoursID = &team.BusinessHoursID.Int
			timezone = team.Timezone
		}
	}

	// Fallback to general settings if no team business hours or no timezone
	if businessHoursID == nil || timezone == "" {
		out, err := m.settingsStore.GetByPrefix("app")
		if err == nil {
			var settings map[string]any
			err := json.Unmarshal([]byte(out), &settings)
			if err != nil {
				m.lo.Error("error unmarshalling settings", "error", err)
			} else {
				if businessHoursID == nil {
					if bhIDStr, ok := settings["app.business_hours_id"].(string); ok && bhIDStr != "" {
						if bhID, err := strconv.Atoi(bhIDStr); err == nil {
							businessHoursID = &bhID
						}
					}
				}
				if timezone == "" {
					if tz, ok := settings["app.timezone"].(string); ok {
						timezone = tz
					}
				}
			}
		}
	}

	// Calculate UTC offset for the timezone
	if timezone != "" {
		loc, err := time.LoadLocation(timezone)
		if err != nil {
			m.lo.Error("error loading location for timezone", "timezone", timezone, "error", err)
		} else {
			_, offset := time.Now().In(loc).Zone()
			offsetMinutes := offset / 60
			utcOffset = &offsetMinutes
		}
	}

	return businessHoursID, utcOffset
}

func (c *Manager) formatRefMarker(ref string) string {
	return strings.ReplaceAll(c.subjectRefFormat, "{ref}", ref)
}

func (c *Manager) GetConversationListItem(uuid string) (models.ConversationListItem, error) {
	var item models.ConversationListItem
	if err := c.q.GetConversationListItem.Get(&item, uuid); err != nil {
		return item, err
	}
	return item, nil
}

func (c *Manager) AuthorizedConnectedAgentIDs(assignedUserID, assignedTeamID null.Int) []int {
	connected := c.wsHub.ConnectedUserIDs()
	if len(connected) == 0 {
		return nil
	}
	out := make([]int, 0, len(connected))
	for _, id := range connected {
		agent, err := c.userStore.GetAgentCachedOrLoad(id)
		if err != nil {
			continue
		}
		if !agent.Enabled {
			continue
		}
		if authz.CanReadAssignment(agent, assignedUserID, assignedTeamID) {
			out = append(out, id)
		}
	}
	return out
}

// FilterAuthorizedListUUIDs returns the subset of UUIDs the agent can read, mirroring the conversation read-permission chain.
func (c *Manager) FilterAuthorizedListUUIDs(agentID int, uuids []string) ([]string, error) {
	if len(uuids) == 0 {
		return nil, nil
	}
	user, err := c.userStore.GetAgentCachedOrLoad(agentID)
	if err != nil {
		return nil, err
	}
	if !user.Enabled {
		return nil, nil
	}
	var authorized []string
	err = c.q.FilterAuthorizedListUUIDs.Select(&authorized, append([]any{pq.Array(uuids), user.ID}, readScopeArgs(user)...)...)
	if err != nil {
		c.lo.Error("error filtering authorized list uuids", "agent_id", agentID, "error", err)
		return nil, err
	}
	return authorized, nil
}

// updateAssignee updates the team / user assignee of a conversation and broadcasts the reassignment to connected clients.
func (c *Manager) updateAssignee(uuid string, assigneeID int, assigneeType string) error {
	prev, prevErr := c.GetConversationListItem(uuid)
	switch assigneeType {
	case models.AssigneeTypeUser:
		if _, err := c.q.UpdateConversationAssignedUser.Exec(uuid, assigneeID); err != nil {
			c.lo.Error("error updating conversation assignee", "error", err)
			return fmt.Errorf("updating assignee: %w", err)
		}
	case models.AssigneeTypeTeam:
		if _, err := c.q.UpdateConversationAssignedTeam.Exec(uuid, assigneeID); err != nil {
			c.lo.Error("error updating conversation assignee", "error", err)
			return fmt.Errorf("updating assignee: %w", err)
		}
	default:
		return fmt.Errorf("invalid assignee type: %s", assigneeType)
	}
	c.broadcastReassignment(uuid, prev, prevErr)
	return nil
}

// filterLocation returns the configured app timezone for resolving date filters. The builder normalizes invalid/empty values to UTC.
func (c *Manager) FilterLocation() string {
	b, err := c.settingsStore.Get("app.timezone")
	if err != nil {
		return ""
	}
	var tz string
	if err := json.Unmarshal(b, &tz); err != nil {
		return ""
	}
	return tz
}

func parseNotifyRecipient(entry string) (string, int) {
	parts := strings.SplitN(strings.TrimSpace(entry), ":", 2)
	kind := strings.ToLower(strings.TrimSpace(parts[0]))
	if len(parts) == 1 {
		return kind, 0
	}
	id, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
	return kind, id
}

func nullTimeOrNil(t null.Time) any {
	if !t.Valid || t.Time.IsZero() {
		return nil
	}
	return t.Time.Format(time.RFC3339)
}

func renderTagFilter(operator, value string, paramIndex int) (string, []any, error) {
	switch operator {
	case "contains", "not contains":
		var tagIDs []int
		if err := json.Unmarshal([]byte(value), &tagIDs); err != nil {
			return "", nil, fmt.Errorf("invalid tag IDs in filter: %w", err)
		}
		if len(tagIDs) == 0 {
			return "", nil, nil
		}
		op := "IN"
		if operator == "not contains" {
			op = "NOT IN"
		}
		sql := fmt.Sprintf("conversations.id %s (SELECT DISTINCT conversation_id FROM conversation_tags WHERE tag_id = ANY($%d::int[]))", op, paramIndex)
		return sql, []any{pq.Array(tagIDs)}, nil
	case "set":
		return "EXISTS (SELECT 1 FROM conversation_tags WHERE conversation_id = conversations.id)", nil, nil
	case "not set":
		return "NOT EXISTS (SELECT 1 FROM conversation_tags WHERE conversation_id = conversations.id)", nil, nil
	default:
		return "", nil, fmt.Errorf("invalid operator for tags: %s", operator)
	}
}

// appendListTypeConditions returns the SQL conditions for the list types, appending their bind parameters to args.
func appendListTypeConditions(listTypes []string, viewingUserID, userID int, teamIDs []int, args *[]any) ([]string, error) {
	conditions := make([]string, 0, len(listTypes))
	for _, lt := range listTypes {
		switch lt {
		case models.AssignedConversations:
			*args = append(*args, userID)
			conditions = append(conditions, fmt.Sprintf("conversations.assigned_user_id = $%d", len(*args)))
		case models.UnassignedConversations:
			conditions = append(conditions, "conversations.assigned_user_id IS NULL AND conversations.assigned_team_id IS NULL")
		case models.TeamUnassignedConversations:
			conditions = append(conditions, fmt.Sprintf("(conversations.assigned_team_id IN (%s) AND conversations.assigned_user_id IS NULL)", appendTeamIDArgs(teamIDs, args)))
		case models.TeamAllConversations:
			conditions = append(conditions, fmt.Sprintf("(conversations.assigned_team_id IN (%s))", appendTeamIDArgs(teamIDs, args)))
		case models.AllConversations:
			// No conditions needed for all conversations.
		case models.MentionedConversations:
			// Filter to only conversations where user is mentioned (directly or via team)
			*args = append(*args, viewingUserID)
			conditions = append(conditions, fmt.Sprintf(`conversations.id IN (
				SELECT cm.conversation_id
				FROM conversation_mentions cm
				WHERE cm.mentioned_user_id = $%d
				   OR EXISTS(
					   SELECT 1 FROM team_members tm
					   WHERE tm.team_id = cm.mentioned_team_id AND tm.user_id = $%d
				   )
			)`, len(*args), len(*args)))
		default:
			return nil, fmt.Errorf("unknown conversation type: %s", lt)
		}
	}
	return conditions, nil
}

// appendTeamIDArgs appends team IDs to args and returns their placeholders, or NULL when there are none.
func appendTeamIDArgs(teamIDs []int, args *[]any) string {
	if len(teamIDs) == 0 {
		return "NULL"
	}
	placeholders := make([]string, len(teamIDs))
	for i, id := range teamIDs {
		*args = append(*args, id)
		placeholders[i] = fmt.Sprintf("$%d", len(*args))
	}
	return strings.Join(placeholders, ",")
}

// listTypeWhereClause ORs the conditions into an AND (...) clause for the base query.
func listTypeWhereClause(conditions []string) string {
	if len(conditions) == 0 {
		return ""
	}
	return "AND (" + strings.Join(conditions, " OR ") + ")"
}

func textWithoutQuotedReplies(message models.Message) string {
	if message.ContentType == models.ContentTypeHTML {
		return stringutil.HTML2TextNoQuotes(message.Content)
	}
	return stringutil.TrimPlainTextQuotes(strings.TrimSpace(message.TextContent))
}

// readScopeArgs returns the agent's team IDs and read permissions in the argument order the read-permission queries expect.
func readScopeArgs(user umodels.User) []any {
	return []any{
		pq.Array(user.Teams.IDs()),
		slices.Contains(user.Permissions, authzmodels.PermConversationsRead),
		slices.Contains(user.Permissions, authzmodels.PermConversationsReadAll),
		slices.Contains(user.Permissions, authzmodels.PermConversationsReadAssigned),
		slices.Contains(user.Permissions, authzmodels.PermConversationsReadTeamAll),
		slices.Contains(user.Permissions, authzmodels.PermConversationsReadTeamInbox),
		slices.Contains(user.Permissions, authzmodels.PermConversationsReadUnassigned),
	}
}
