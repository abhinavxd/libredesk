package sla

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	businesshours "github.com/abhinavxd/libredesk/internal/business_hours"
	bmodels "github.com/abhinavxd/libredesk/internal/business_hours/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	cstatusmodels "github.com/abhinavxd/libredesk/internal/conversation/status/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	nmodels "github.com/abhinavxd/libredesk/internal/notification/models"
	"github.com/abhinavxd/libredesk/internal/sla/models"
	tmodels "github.com/abhinavxd/libredesk/internal/team/models"
	"github.com/abhinavxd/libredesk/internal/template"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/jmoiron/sqlx"
	"github.com/jmoiron/sqlx/types"
	"github.com/knadh/go-i18n"
	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

var (
	//go:embed queries.sql
	efs                           embed.FS
	ErrUnmetSLAEventAlreadyExists = errors.New("unmet SLA event already exists, cannot create a new one for the same applied SLA and metric")
	ErrLatestSLAEventNotFound     = errors.New("latest SLA event not found for the applied SLA and metric")
)

const (
	MetricFirstResponse = "first_response"
	MetricResolution    = "resolution"
	MetricNextResponse  = "next_response"
	MetricAll           = "all"

	NotificationTypeWarning = "warning"
	NotificationTypeBreach  = "breach"

	// Recipients of an SLA alert besides agent IDs.
	RecipientAssignedUser = "assigned_user"
	RecipientAssignedTeam = "assigned_team"

	// Caps how many conversation rows one recompute tx locks at once.
	deadlineRecomputeBatchSize = 500
)

// metricLabels holds the i18n key of each metric's name.
var metricLabels = map[string]string{
	MetricFirstResponse: "sla.metric.firstResponse",
	MetricResolution:    "sla.metric.resolution",
	MetricNextResponse:  "sla.metric.nextResponse",
}

var metricNotificationTypes = map[string]struct{ warning, breach nmodels.NotificationType }{
	MetricFirstResponse: {nmodels.NotificationTypeSLAFirstResponseWarn, nmodels.NotificationTypeSLAFirstResponseBreach},
	MetricNextResponse:  {nmodels.NotificationTypeSLANextResponseWarn, nmodels.NotificationTypeSLANextResponseBreach},
	MetricResolution:    {nmodels.NotificationTypeSLAResolutionWarn, nmodels.NotificationTypeSLAResolutionBreach},
}

type notificationDispatcher interface {
	Send(nmodels.Notification) ([]nmodels.DeliveryResult, error)
}

type Manager struct {
	q                queries
	lo               *logf.Logger
	i18n             *i18n.I18n
	teamStore        teamStore
	userStore        userStore
	appSettingsStore appSettingsStore
	businessHrsStore businessHrsStore
	template         *template.Manager
	dispatcher       notificationDispatcher
	wg               sync.WaitGroup
	opts             Opts

	// onBreach is told of each SLA breach of a conversation still waiting, for automations.
	onBreach func(conversationID int, metric string)
}

// Opts defines the options for creating SLA manager.
type Opts struct {
	DB   *sqlx.DB
	Lo   *logf.Logger
	I18n *i18n.I18n
}

// Deadlines holds the deadlines for an SLA policy.
type Deadlines struct {
	FirstResponse null.Time
	Resolution    null.Time
	NextResponse  null.Time
}

// Breaches holds the breach timestamps for an SLA policy.
type Breaches struct {
	FirstResponse null.Time
	Resolution    null.Time
	NextResponse  null.Time
}

type teamStore interface {
	Get(id int) (tmodels.Team, error)
	GetMembers(id int) ([]tmodels.TeamMember, error)
}

type userStore interface {
	GetAgent(int, string) (umodels.User, error)
}

type appSettingsStore interface {
	GetByPrefix(prefix string) (types.JSONText, error)
}

type businessHrsStore interface {
	Get(id int) (bmodels.BusinessHours, error)
}

// queries hold prepared SQL queries.
type queries struct {
	GetSLAPolicy                      *sqlx.Stmt `query:"get-sla-policy"`
	GetAllSLAPolicies                 *sqlx.Stmt `query:"get-all-sla-policies"`
	GetAppliedSLA                     *sqlx.Stmt `query:"get-applied-sla"`
	GetSLAEvent                       *sqlx.Stmt `query:"get-sla-event"`
	GetScheduledSLANotifications      *sqlx.Stmt `query:"get-scheduled-sla-notifications"`
	GetPendingAppliedSLA              *sqlx.Stmt `query:"get-pending-applied-sla"`
	GetPendingAppliedSLAByConv        *sqlx.Stmt `query:"get-pending-applied-sla-by-conversation"`
	GetPendingSLAEvents               *sqlx.Stmt `query:"get-pending-sla-events"`
	InsertScheduledSLANotification    *sqlx.Stmt `query:"insert-scheduled-sla-notification"`
	InsertSLAPolicy                   *sqlx.Stmt `query:"insert-sla-policy"`
	InsertNextResponseSLAEvent        *sqlx.Stmt `query:"insert-next-response-sla-event"`
	UpdateSLAPolicy                   *sqlx.Stmt `query:"update-sla-policy"`
	UpdateAppliedSLABreachedAt        *sqlx.Stmt `query:"update-applied-sla-breached-at"`
	UpdateAppliedSLAMetAt             *sqlx.Stmt `query:"update-applied-sla-met-at"`
	UpdateConversationNextSLADeadline *sqlx.Stmt `query:"update-conversation-sla-deadline"`
	LockConversations                 *sqlx.Stmt `query:"lock-conversations"`
	CloseSettledAppliedSLAs           *sqlx.Stmt `query:"close-settled-applied-slas"`
	UpdateSLANotificationProcessed    *sqlx.Stmt `query:"update-notification-processed"`
	UpdateSLANotificationRecipients   *sqlx.Stmt `query:"update-notification-recipients"`
	UpdateSLAEventAsBreached          *sqlx.Stmt `query:"update-sla-event-as-breached"`
	UpdateSLAEventAsMet               *sqlx.Stmt `query:"update-sla-event-as-met"`
	SetLatestSLAEventMetAt            *sqlx.Stmt `query:"set-latest-sla-event-met-at"`
	ApplySLA                          *sqlx.Stmt `query:"apply-sla"`
	DeleteSLAPolicy                   *sqlx.Stmt `query:"delete-sla-policy"`
}

// New creates a new SLA manager.
func New(
	opts Opts,
	teamStore teamStore,
	appSettingsStore appSettingsStore,
	businessHrsStore businessHrsStore,
	template *template.Manager,
	userStore userStore,
	dispatcher notificationDispatcher,
) (*Manager, error) {
	var q queries
	if err := dbutil.ScanSQLFile(
		"queries.sql",
		&q,
		opts.DB,
		efs,
	); err != nil {
		return nil, err
	}
	return &Manager{
		q:                q,
		lo:               opts.Lo,
		i18n:             opts.I18n,
		teamStore:        teamStore,
		appSettingsStore: appSettingsStore,
		businessHrsStore: businessHrsStore,
		template:         template,
		userStore:        userStore,
		dispatcher:       dispatcher,
		opts:             opts,
	}, nil
}

// Get retrieves an SLA by ID.
func (m *Manager) Get(id int) (models.SLAPolicy, error) {
	var sla models.SLAPolicy
	if err := m.q.GetSLAPolicy.Get(&sla, id); err != nil {
		if err == sql.ErrNoRows {
			return sla, envelope.NewError(envelope.NotFoundError, m.i18n.T("validation.notFoundSla"), nil)
		}
		m.lo.Error("error fetching SLA", "error", err)
		return sla, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return sla, nil
}

// GetAll fetches all SLA policies.
func (m *Manager) GetAll() ([]models.SLAPolicy, error) {
	var slas = make([]models.SLAPolicy, 0)
	if err := m.q.GetAllSLAPolicies.Select(&slas); err != nil {
		m.lo.Error("error fetching SLAs", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return slas, nil
}

// Create creates a new SLA policy.
func (m *Manager) Create(name, description string, firstResponseTime, resolutionTime, nextResponseTime null.String, notifications models.SlaNotifications) (models.SLAPolicy, error) {
	var result models.SLAPolicy
	if err := m.q.InsertSLAPolicy.Get(&result, name, description, firstResponseTime, resolutionTime, nextResponseTime, notifications); err != nil {
		m.lo.Error("error inserting SLA", "error", err)
		return models.SLAPolicy{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return result, nil
}

// Update updates a SLA policy.
func (m *Manager) Update(id int, name, description string, firstResponseTime, resolutionTime, nextResponseTime null.String, notifications models.SlaNotifications) (models.SLAPolicy, error) {
	var result models.SLAPolicy
	if err := m.q.UpdateSLAPolicy.Get(&result, id, name, description, firstResponseTime, resolutionTime, nextResponseTime, notifications); err != nil {
		m.lo.Error("error updating SLA", "error", err)
		return models.SLAPolicy{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return result, nil
}

// Delete deletes an SLA policy.
func (m *Manager) Delete(id int) error {
	if _, err := m.q.DeleteSLAPolicy.Exec(id); err != nil {
		m.lo.Error("error deleting SLA", "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// GetDeadlines returns the deadline for a given start time, sla policy and assigned team.
func (m *Manager) GetDeadlines(startTime time.Time, slaPolicyID, assignedTeamID int) (Deadlines, error) {
	var deadlines Deadlines

	businessHrs, timezone, err := m.getBusinessHoursAndTimezone(assignedTeamID)
	if err != nil {
		return deadlines, err
	}

	m.lo.Debug("calculating deadlines", "timezone", timezone, "business_hours_always_open", businessHrs.IsAlwaysOpen, "business_hours", businessHrs.Hours)

	sla, err := m.Get(slaPolicyID)
	if err != nil {
		return deadlines, err
	}

	// Helper function to calculate deadlines by parsing the duration string.
	calculateDeadline := func(durationStr string) (null.Time, error) {
		if durationStr == "" {
			return null.Time{}, nil
		}
		dur, err := time.ParseDuration(durationStr)
		if err != nil {
			return null.Time{}, fmt.Errorf("parsing SLA duration (%s): %v", durationStr, err)
		}
		deadline, err := m.CalculateDeadline(startTime, int(dur.Minutes()), businessHrs, timezone)
		if err != nil {
			return null.Time{}, err
		}
		return null.TimeFrom(deadline), nil
	}

	if deadlines.FirstResponse, err = calculateDeadline(sla.FirstResponseTime.String); err != nil {
		return deadlines, err
	}
	if deadlines.Resolution, err = calculateDeadline(sla.ResolutionTime.String); err != nil {
		return deadlines, err
	}
	if deadlines.NextResponse, err = calculateDeadline(sla.NextResponseTime.String); err != nil {
		return deadlines, err
	}
	return deadlines, nil
}

// ApplySLA applies an SLA policy to a conversation by calculating and setting the deadlines.
func (m *Manager) ApplySLA(startTime time.Time, conversationID, assignedTeamID, slaPolicyID int) (models.SLAPolicy, error) {
	var sla models.SLAPolicy

	// Get deadlines for the SLA policy and assigned team.
	deadlines, err := m.GetDeadlines(startTime, slaPolicyID, assignedTeamID)
	if err != nil {
		return sla, err
	}
	// Next response is not set at this point, next response are stored in SLA events as there can be multiple entries for next response.
	deadlines.NextResponse = null.Time{}

	// Outcomes that already occurred can be a whole tick ahead of their stamps; judge the outgoing SLA now or apply-sla discards them.
	if err := m.EvaluateConversationSLA(conversationID); err != nil {
		m.lo.Error("error evaluating pending SLA before re-apply", "conversation_id", conversationID, "error", err)
		return sla, fmt.Errorf("evaluating pending SLA before re-apply: %w", err)
	}

	// Insert applied SLA entry delete any previous pending applied SLA.
	var appliedSLAID int
	if err := m.q.ApplySLA.QueryRowx(
		conversationID,
		slaPolicyID,
		deadlines.FirstResponse,
		deadlines.Resolution,
	).Scan(&appliedSLAID); err != nil {
		m.lo.Error("error applying SLA", "error", err)
		return sla, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Schedule SLA notifications if any exist. SLA breaches have not occurred yet, as this is the first time the SLA is being applied.
	// Therefore, only schedule notifications for the deadlines.
	sla, err = m.Get(slaPolicyID)
	if err != nil {
		return sla, err
	}
	m.createNotificationSchedule(sla.Notifications, appliedSLAID, null.Int{}, deadlines, Breaches{})

	return sla, nil
}

// CreateNextResponseSLAEvent creates a next response SLA event for a conversation.
func (m *Manager) CreateNextResponseSLAEvent(conversationID, appliedSLAID, slaPolicyID, assignedTeamID int) (time.Time, error) {
	var slaPolicy models.SLAPolicy
	if err := m.q.GetSLAPolicy.Get(&slaPolicy, slaPolicyID); err != nil {
		if err == sql.ErrNoRows {
			return time.Time{}, fmt.Errorf("SLA policy not found: %d", slaPolicyID)
		}
		m.lo.Error("error fetching SLA policy", "error", err)
		return time.Time{}, fmt.Errorf("fetching SLA policy: %w", err)
	}

	if slaPolicy.NextResponseTime.String == "" {
		m.lo.Debug("no next response time set for SLA policy, skipping event creation",
			"conversation_id", conversationID,
			"policy_id", slaPolicyID,
			"applied_sla_id", appliedSLAID,
		)
		return time.Time{}, fmt.Errorf("no next response time set for SLA policy: %d, applied_sla: %d", slaPolicyID, appliedSLAID)
	}

	// Calculate the deadline for the next response SLA event.
	deadlines, err := m.GetDeadlines(time.Now(), slaPolicy.ID, assignedTeamID)
	if err != nil {
		m.lo.Error("error calculating deadlines for next response SLA event", "error", err)
		return time.Time{}, fmt.Errorf("calculating deadlines for next response SLA event: %w", err)
	}

	if deadlines.NextResponse.IsZero() {
		m.lo.Info("next response deadline is zero, skipping event creation",
			"conversation_id", conversationID,
			"policy_id", slaPolicyID,
			"applied_sla_id", appliedSLAID,
		)
		return time.Time{}, fmt.Errorf("next response deadline is zero for conversation: %d, policy: %d, applied_sla: %d", conversationID, slaPolicyID, appliedSLAID)
	}

	var slaEventID int
	if err := m.q.InsertNextResponseSLAEvent.QueryRow(appliedSLAID, slaPolicyID, deadlines.NextResponse).Scan(&slaEventID); err != nil {
		if err == sql.ErrNoRows {
			m.lo.Info("skipping next response SLA event creation; unmet event already exists",
				"conversation_id", conversationID,
				"policy_id", slaPolicy.ID,
				"applied_sla_id", appliedSLAID,
			)
			return time.Time{}, ErrUnmetSLAEventAlreadyExists
		}
		m.lo.Error("error inserting SLA event",
			"error", err,
			"conversation_id", conversationID,
			"applied_sla_id", appliedSLAID,
		)
		return time.Time{}, fmt.Errorf("inserting SLA event (applied_sla: %d): %w", appliedSLAID, err)
	}

	if err := m.RecomputeConversationNextSLADeadline(conversationID); err != nil {
		m.lo.Error("error updating conversation next SLA deadline",
			"error", err,
			"conversation_id", conversationID,
			"applied_sla_id", appliedSLAID,
		)
		return time.Time{}, fmt.Errorf("updating conversation next SLA deadline (applied_sla: %d): %w", appliedSLAID, err)
	}

	// Create notification schedule for the next response SLA event.
	deadlines.FirstResponse = null.Time{}
	deadlines.Resolution = null.Time{}
	m.createNotificationSchedule(slaPolicy.Notifications, appliedSLAID, null.IntFrom(slaEventID), deadlines, Breaches{})

	return deadlines.NextResponse.Time, nil
}

// RecomputeConversationNextSLADeadline locks the conversation rows before recomputing next_sla_deadline_at, else a lock-blocked concurrent recompute writes from a stale snapshot.
func (m *Manager) RecomputeConversationNextSLADeadline(conversationIDs ...int) error {
	if len(conversationIDs) == 0 {
		return nil
	}
	tx, err := m.opts.DB.Beginx()
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Stmtx(m.q.LockConversations).Exec(pq.Array(conversationIDs)); err != nil {
		return fmt.Errorf("locking conversations %v: %w", conversationIDs, err)
	}
	if _, err := tx.Stmtx(m.q.UpdateConversationNextSLADeadline).Exec(pq.Array(conversationIDs)); err != nil {
		return fmt.Errorf("updating conversation next SLA deadline: %w", err)
	}
	return tx.Commit()
}

// EvaluateConversationSLA judges the conversation's pending applied SLA now instead of waiting for the
// next sweep tick, and always leaves next_sla_deadline_at recomputed so callers need no separate call.
func (m *Manager) EvaluateConversationSLA(conversationID int) error {
	recomputed := false
	var current models.AppliedSLA
	if err := m.q.GetPendingAppliedSLAByConv.Get(&current, conversationID); err != nil {
		if err != sql.ErrNoRows {
			m.lo.Error("error fetching pending SLA for evaluation", "conversation_id", conversationID, "error", err)
			return fmt.Errorf("fetching pending SLA for evaluation: %w", err)
		}
	} else if current.FirstResponseDeadlineAt.Valid || current.ResolutionDeadlineAt.Valid {
		var err error
		if recomputed, err = m.evaluateSLA(current); err != nil {
			return err
		}
	}
	if recomputed {
		return nil
	}
	return m.RecomputeConversationNextSLADeadline(conversationID)
}

// SetLatestSLAEventMetAt marks the latest SLA event as met for a given applied SLA.
func (m *Manager) SetLatestSLAEventMetAt(appliedSLAID int, metric string) (time.Time, error) {
	var (
		metAt          time.Time
		conversationID int
	)
	if err := m.q.SetLatestSLAEventMetAt.QueryRow(appliedSLAID, metric).Scan(&metAt, &conversationID); err != nil {
		if err == sql.ErrNoRows {
			m.lo.Debug("no SLA event found for applied SLA and metric to update `met_at` timestamp", "applied_sla_id", appliedSLAID, "metric", metric)
			return metAt, ErrLatestSLAEventNotFound
		}
		m.lo.Error("error marking SLA event as met", "error", err)
		return metAt, fmt.Errorf("marking SLA event as met: %w", err)
	}
	if err := m.RecomputeConversationNextSLADeadline(conversationID); err != nil {
		m.lo.Error("error updating conversation next SLA deadline", "conversation_id", conversationID, "applied_sla_id", appliedSLAID, "error", err)
	}
	return metAt, nil
}

// evaluatePendingSLAEvents fetches pending SLA events, updates their status based on deadlines, and schedules notifications for breached SLAs.
func (m *Manager) evaluatePendingSLAEvents(ctx context.Context) error {
	var slaEvents []models.SLAEvent
	m.lo.Debug("fetching pending SLA events")
	if err := m.q.GetPendingSLAEvents.SelectContext(ctx, &slaEvents); err != nil {
		return fmt.Errorf("fetching pending SLA events: %w", err)
	}
	if len(slaEvents) > 0 {
		m.lo.Info("fetched pending SLA events", "count", len(slaEvents))
	}

	if len(slaEvents) == 0 {
		return nil
	}

	var (
		slaPolicyCache = make(map[int]models.SLAPolicy)
		settledConvIDs []int
	)
	for _, event := range slaEvents {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if event.DeadlineAt.IsZero() {
			// Cannot happen.
			m.lo.Warn("SLA event deadline is zero, skipping evaluation", "sla_event_id", event.ID)
			continue
		}

		// Met at after the deadline or current time is after the deadline - mark event breached.
		var hasBreached bool
		if (event.MetAt.Valid && event.MetAt.Time.After(event.DeadlineAt)) || (time.Now().After(event.DeadlineAt) && !event.MetAt.Valid) {
			res, err := m.q.UpdateSLAEventAsBreached.Exec(event.ID)
			if err != nil {
				m.lo.Error("error marking SLA event as breached", "error", err)
				continue
			}
			// Only the evaluation that stamps the breach handles it.
			if n, _ := res.RowsAffected(); n > 0 {
				hasBreached = true
				if !event.MetAt.Valid {
					m.notifyBreach(event.ConversationID, MetricNextResponse)
				}
			}
			settledConvIDs = append(settledConvIDs, event.ConversationID)
		}

		// Met at before the deadline - mark event met.
		if event.MetAt.Valid && event.MetAt.Time.Before(event.DeadlineAt) {
			if _, err := m.q.UpdateSLAEventAsMet.Exec(event.ID); err != nil {
				m.lo.Error("error marking SLA event as met", "error", err)
				continue
			}
			settledConvIDs = append(settledConvIDs, event.ConversationID)
		}

		// Schedule a breach notification if the event is not met at all and SLA breached.
		if !event.MetAt.Valid && hasBreached {
			// Get policy from cache.
			slaPolicy, ok := slaPolicyCache[event.SlaPolicyID]
			if !ok {
				var err error
				slaPolicy, err = m.Get(event.SlaPolicyID)
				if err != nil {
					m.lo.Error("error fetching SLA policy", "error", err)
					continue
				}
				slaPolicyCache[event.SlaPolicyID] = slaPolicy
			}
			m.createNotificationSchedule(slaPolicy.Notifications, event.AppliedSLAID, null.IntFrom(event.ID), Deadlines{}, Breaches{
				NextResponse: null.TimeFrom(time.Now()),
			})
		}
	}

	m.recomputeDeadlinesInBatches(settledConvIDs)
	return nil
}

// Run starts Applied SLA and SLA event evaluation loops in separate goroutines.
func (m *Manager) Run(ctx context.Context, interval time.Duration) {
	m.wg.Add(2)
	go m.runSLAEvaluation(ctx, interval)
	go m.runSLAEventEvaluation(ctx, interval)
}

// runSLAEvaluation periodically evaluates pending SLAs.
func (m *Manager) runSLAEvaluation(ctx context.Context, interval time.Duration) {
	defer m.wg.Done()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := m.evaluatePendingSLAs(ctx); err != nil {
				if !errors.Is(err, context.Canceled) {
					m.lo.Error("error processing pending SLAs", "error", err)
				}
			}
		}
	}
}

// runSLAEventEvaluation periodically evaluates pending SLA events.
func (m *Manager) runSLAEventEvaluation(ctx context.Context, interval time.Duration) {
	defer m.wg.Done()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := m.evaluatePendingSLAEvents(ctx); err != nil {
				if !errors.Is(err, context.Canceled) {
					m.lo.Error("error marking SLA events as breached", "error", err)
				}
			}
		}
	}
}

// SendNotifications picks scheduled SLA notifications from the database and sends them to agents as emails.
func (m *Manager) SendNotifications(ctx context.Context) error {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			var notifications []models.ScheduledSLANotification
			if err := m.q.GetScheduledSLANotifications.SelectContext(ctx, &notifications); err != nil {
				if err == ctx.Err() {
					return err
				}
				m.lo.Error("error fetching scheduled SLA notifications", "error", err)
			} else if len(notifications) > 0 {
				m.lo.Info("found scheduled SLA notifications", "count", len(notifications))
				for _, notification := range notifications {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					if err := m.SendNotification(notification); err != nil {
						m.lo.Error("error sending notification", "error", err)
					}
				}
			}
			<-ticker.C
		}
	}
}

// SendNotification sends a SLA notification to agents, a schedule notification is always linked to an applied SLA and optionally to a SLA event.
func (m *Manager) SendNotification(scheduledNotification models.ScheduledSLANotification) error {
	var (
		appliedSLA models.AppliedSLA
		slaEvent   models.SLAEvent
	)
	if scheduledNotification.SlaEventID.Int != 0 {
		if err := m.q.GetSLAEvent.Get(&slaEvent, scheduledNotification.SlaEventID.Int); err != nil {
			m.lo.Error("error fetching SLA event", "error", err)
			return fmt.Errorf("fetching SLA event for notification: %w", err)
		}
	}
	if err := m.q.GetAppliedSLA.Get(&appliedSLA, scheduledNotification.AppliedSLAID); err != nil {
		m.lo.Error("error fetching applied SLA", "error", err)
		return fmt.Errorf("fetching applied SLA for notification: %w", err)
	}

	// Any status in the resolved category is terminal for SLA tracking.
	if appliedSLA.ConversationStatusCategory == cstatusmodels.CategoryResolved {
		m.lo.Debug("marking sla notification as processed as the conversation is in a resolved-category status", "status", appliedSLA.ConversationStatus, "scheduled_notification_id", scheduledNotification.ID)
		if _, err := m.q.UpdateSLANotificationProcessed.Exec(scheduledNotification.ID); err != nil {
			m.lo.Error("error marking notification as processed", "error", err)
		}
		return nil
	}

	// Send to all recipients (agents), each agent once even when several entries name them.
	notified := map[int]bool{}
	for i, recipientS := range scheduledNotification.Recipients {
		// Check if SLA is already met, if met mark notification as processed and return.
		switch scheduledNotification.Metric {
		case MetricFirstResponse:
			if appliedSLA.FirstResponseMetAt.Valid {
				m.lo.Debug("skipping notification as first response is already met", "applied_sla_id", appliedSLA.ID)
				if _, err := m.q.UpdateSLANotificationProcessed.Exec(scheduledNotification.ID); err != nil {
					m.lo.Error("error marking notification as processed", "error", err)
				}
				continue
			}
		case MetricResolution:
			if appliedSLA.ResolutionMetAt.Valid {
				m.lo.Info("skipping notification as resolution is already met", "applied_sla_id", appliedSLA.ID)
				if _, err := m.q.UpdateSLANotificationProcessed.Exec(scheduledNotification.ID); err != nil {
					m.lo.Error("error marking notification as processed", "error", err)
				}
				continue
			}
		case MetricNextResponse:
			if slaEvent.ID == 0 {
				m.lo.Warn("next response SLA event not found", "scheduled_notification_id", scheduledNotification.ID)
				return fmt.Errorf("next response SLA event not found for notification: %d", scheduledNotification.ID)
			}
			if slaEvent.MetAt.Valid {
				m.lo.Info("skipping notification as next response is already met", "applied_sla_id", appliedSLA.ID)
				if _, err := m.q.UpdateSLANotificationProcessed.Exec(scheduledNotification.ID); err != nil {
					m.lo.Error("error marking notification as processed", "error", err)
				}
				continue
			}
		default:
			m.lo.Error("unknown metric type", "metric", scheduledNotification.Metric)
			continue
		}

		// One recipient entry can stand for several agents (the assigned team); each agent gets one alert.
		var agentIDs []int
		for _, id := range m.resolveRecipient(recipientS, appliedSLA) {
			if !notified[id] {
				notified[id] = true
				agentIDs = append(agentIDs, id)
			}
		}
		if len(agentIDs) == 0 {
			continue
		}

		var (
			dueIn, overdueBy string
			tmpl             string
		)
		// Set the template based on the notification type.
		switch scheduledNotification.NotificationType {
		case NotificationTypeBreach:
			tmpl = template.TmplSLABreached
		case NotificationTypeWarning:
			tmpl = template.TmplSLABreachWarning
		default:
			m.lo.Error("unknown notification type", "notification_type", scheduledNotification.NotificationType)
			return fmt.Errorf("unknown notification type: %s", scheduledNotification.NotificationType)
		}

		// Set the dueIn and overdueBy values based on the metric.
		// These are relative to the current time as setting exact time would require agent's timezone.
		getFriendlyDuration := func(target time.Time) string {
			return formatDuration(m.i18n, time.Until(target).Abs())
		}

		switch scheduledNotification.Metric {
		case MetricFirstResponse:
			dueIn = getFriendlyDuration(appliedSLA.FirstResponseDeadlineAt.Time)
			overdueBy = getFriendlyDuration(appliedSLA.FirstResponseBreachedAt.Time)
		case MetricResolution:
			dueIn = getFriendlyDuration(appliedSLA.ResolutionDeadlineAt.Time)
			overdueBy = getFriendlyDuration(appliedSLA.ResolutionBreachedAt.Time)
		case MetricNextResponse:
			dueIn = getFriendlyDuration(slaEvent.DeadlineAt)
			overdueBy = getFriendlyDuration(slaEvent.BreachedAt.Time)
		default:
			m.lo.Error("unknown metric type", "metric", scheduledNotification.Metric)
			return fmt.Errorf("unknown metric type: %s", scheduledNotification.Metric)
		}

		// Set the metric label.
		var metricLabel string
		if key, ok := metricLabels[scheduledNotification.Metric]; ok {
			metricLabel = m.i18n.T(key)
		}

		var recipients []nmodels.Recipient
		for _, agentID := range agentIDs {
			agent, err := m.userStore.GetAgent(agentID, "")
			if err != nil {
				m.lo.Error("error fetching agent for SLA notification", "recipient_id", agentID, "error", err)
				continue
			}
			if !agent.Enabled {
				continue
			}
			recipient := nmodels.Recipient{UserID: agentID}
			data := slaNotificationTemplateData(appliedSLA, agent, metricLabel, dueIn, overdueBy)
			content, subject, err := m.template.RenderStoredEmailTemplate(tmpl, data)
			if err != nil {
				m.lo.Error("error rendering email template", "template", tmpl, "scheduled_notification_id", scheduledNotification.ID, "error", err)
			} else {
				recipient.Email = &nmodels.EmailNotification{
					Recipient: agent.Email.String,
					Subject:   subject,
					Content:   content,
				}
			}
			recipients = append(recipients, recipient)
		}
		if len(recipients) == 0 {
			continue
		}

		notifType := metricNotificationTypes[scheduledNotification.Metric].warning
		if scheduledNotification.NotificationType == NotificationTypeBreach {
			notifType = metricNotificationTypes[scheduledNotification.Metric].breach
		}

		titleKey := "notification.slaWarningAlert"
		if scheduledNotification.NotificationType == NotificationTypeBreach {
			titleKey = "notification.slaBreachAlert"
		}
		notificationTitle := m.i18n.Ts(titleKey,
			"metric", metricLabel,
			"referenceNumber", appliedSLA.ConversationReferenceNumber)

		var notificationBody string
		if scheduledNotification.NotificationType == NotificationTypeBreach {
			notificationBody = m.i18n.Ts("notification.slaOverdue", "duration", overdueBy)
		} else {
			notificationBody = m.i18n.Ts("notification.slaDueIn", "duration", dueIn)
		}

		if _, err := m.dispatcher.Send(nmodels.Notification{
			Type:             notifType,
			Recipients:       recipients,
			Title:            notificationTitle,
			Body:             null.StringFrom(notificationBody),
			ConversationID:   null.IntFrom(appliedSLA.ConversationID),
			ConversationUUID: appliedSLA.ConversationUUID,
		}); err != nil {
			// The retry must not re-notify recipients that already got this alert.
			if _, uerr := m.q.UpdateSLANotificationRecipients.Exec(scheduledNotification.ID, scheduledNotification.Recipients[i:]); uerr != nil {
				m.lo.Error("error updating pending notification recipients", "scheduled_notification_id", scheduledNotification.ID, "error", uerr)
			}
			return fmt.Errorf("sending SLA notification: %w", err)
		}
	}
	if _, err := m.q.UpdateSLANotificationProcessed.Exec(scheduledNotification.ID); err != nil {
		m.lo.Error("error marking notification as processed", "error", err)
	}
	return nil
}

// SetBreachHandler sets the function told of each SLA breach of a conversation still waiting:
// a first response or next response nobody gave in time, or a resolution that did not come.
func (m *Manager) SetBreachHandler(fn func(conversationID int, metric string)) {
	m.onBreach = fn
}

func (m *Manager) notifyBreach(conversationID int, metric string) {
	if m.onBreach != nil {
		m.onBreach(conversationID, metric)
	}
}

// resolveRecipient returns the agents a recipient entry of an SLA alert stands for: an agent ID,
// the assigned agent, or the members of the assigned team. An alert for the assigned agent of a
// conversation nobody is assigned to goes to the assigned team instead, so it is not lost.
func (m *Manager) resolveRecipient(recipient string, appliedSLA models.AppliedSLA) []int {
	switch recipient {
	case RecipientAssignedUser:
		if appliedSLA.ConversationAssignedUserID.Int != 0 {
			return []int{appliedSLA.ConversationAssignedUserID.Int}
		}
		ids := m.teamMemberIDs(appliedSLA.ConversationAssignedTeamID.Int)
		if len(ids) == 0 {
			m.lo.Warn("SLA alert for the assigned agent has nobody to go to: the conversation has no agent and no team with members",
				"applied_sla_id", appliedSLA.ID, "conversation_id", appliedSLA.ConversationID)
		}
		return ids
	case RecipientAssignedTeam:
		return m.teamMemberIDs(appliedSLA.ConversationAssignedTeamID.Int)
	}
	id, err := strconv.Atoi(recipient)
	if err != nil {
		m.lo.Error("error parsing recipient ID", "error", err, "recipient_id", recipient)
		return nil
	}
	return []int{id}
}

// teamMemberIDs returns the enabled agents of a team, none for team 0.
func (m *Manager) teamMemberIDs(teamID int) []int {
	if teamID == 0 {
		return nil
	}
	members, err := m.teamStore.GetMembers(teamID)
	if err != nil {
		m.lo.Error("error fetching team members for SLA notification", "team_id", teamID, "error", err)
		return nil
	}
	ids := make([]int, 0, len(members))
	for _, member := range members {
		ids = append(ids, member.ID)
	}
	return ids
}

// Close closes the SLA evaluation loop by stopping the worker pool.
func (m *Manager) Close() error {
	m.wg.Wait()
	return nil
}

// getBusinessHoursAndTimezone returns the business hours ID and timezone for a team, falling back to app settings i.e. default helpdesk settings.
func (m *Manager) getBusinessHoursAndTimezone(assignedTeamID int) (bmodels.BusinessHours, string, error) {
	var (
		businessHrsID int
		timezone      string
		bh            bmodels.BusinessHours
	)

	// Fetch from team if assignedTeamID is provided.
	if assignedTeamID != 0 {
		team, err := m.teamStore.Get(assignedTeamID)
		if err == nil {
			businessHrsID = team.BusinessHoursID.Int
			timezone = team.Timezone
		}
	}

	// Else fetch from app settings, this is System default.
	if businessHrsID == 0 || timezone == "" {
		settingsJ, err := m.appSettingsStore.GetByPrefix("app")
		if err != nil {
			return bh, "", err
		}

		var out map[string]interface{}
		if err := json.Unmarshal([]byte(settingsJ), &out); err != nil {
			return bh, "", fmt.Errorf("parsing settings: %v", err)
		}

		businessHrsIDStr, _ := out["app.business_hours_id"].(string)
		businessHrsID, _ = strconv.Atoi(businessHrsIDStr)
		timezone, _ = out["app.timezone"].(string)
	}

	// If still not found, return error.
	if businessHrsID == 0 || timezone == "" {
		return bh, "", fmt.Errorf("business hours or timezone not configured")
	}

	bh, err := m.businessHrsStore.Get(businessHrsID)
	if err != nil {
		if err == businesshours.ErrBusinessHoursNotFound {
			m.lo.Warn("business hours not found", "team_id", assignedTeamID)
			return bh, "", fmt.Errorf("business hours not found")
		}
		m.lo.Error("error fetching business hours for SLA", "error", err)
		return bh, "", err
	}
	return bh, timezone, nil
}

// createNotificationSchedule creates a notification schedule in database for the applied SLA to be sent later.
func (m *Manager) createNotificationSchedule(notifications models.SlaNotifications, appliedSLAID int, slaEventID null.Int, deadlines Deadlines, breaches Breaches) {
	scheduleNotification := func(sendAt time.Time, metric, notifType string, recipients []string) {
		// Make sure the sendAt time is in not too far in the past.
		if sendAt.Before(time.Now().Add(-5 * time.Minute)) {
			m.lo.Warn("skipping scheduling notification as it is in the past", "send_at", sendAt, "applied_sla_id", appliedSLAID, "metric", metric, "type", notifType)
			return
		}
		m.lo.Debug("scheduling SLA notification", "send_at", sendAt, "applied_sla_id", appliedSLAID, "metric", metric, "type", notifType, "recipients", recipients)
		if _, err := m.q.InsertScheduledSLANotification.Exec(appliedSLAID, slaEventID, metric, notifType, pq.Array(recipients), sendAt); err != nil {
			m.lo.Error("error inserting scheduled SLA notification", "error", err)
		}
	}

	// Insert scheduled entries for each notification.
	for _, notif := range notifications {
		delayDur := time.Duration(0)
		if notif.TimeDelayType != "immediately" && notif.TimeDelay != "" {
			if d, err := time.ParseDuration(notif.TimeDelay); err == nil {
				delayDur = d
			} else {
				m.lo.Error("error parsing sla notification delay", "error", err)
				continue
			}
		}

		if notif.Metric == "" {
			notif.Metric = MetricAll
		}

		schedule := func(target null.Time, metricType string) {
			if target.Valid && (notif.Metric == metricType || notif.Metric == MetricAll) {
				var sendAt time.Time
				if notif.Type == NotificationTypeWarning {
					sendAt = target.Time.Add(-delayDur)
				} else {
					sendAt = target.Time.Add(delayDur)
				}
				scheduleNotification(sendAt, metricType, notif.Type, notif.Recipients)
			}
		}

		switch notif.Type {
		case NotificationTypeWarning:
			schedule(deadlines.FirstResponse, MetricFirstResponse)
			schedule(deadlines.Resolution, MetricResolution)
			schedule(deadlines.NextResponse, MetricNextResponse)
		case NotificationTypeBreach:
			schedule(breaches.FirstResponse, MetricFirstResponse)
			schedule(breaches.Resolution, MetricResolution)
			schedule(breaches.NextResponse, MetricNextResponse)
		}
	}
}

// evaluatePendingSLAs fetches pending SLAs and evaluates them, pending SLAs are applied SLAs that have not breached or met yet.
func (m *Manager) evaluatePendingSLAs(ctx context.Context) error {
	var pendingSLAs []models.AppliedSLA
	m.lo.Debug("fetching pending applied SLAs")
	if err := m.q.GetPendingAppliedSLA.SelectContext(ctx, &pendingSLAs); err != nil {
		return fmt.Errorf("fetching pending SLAs: %w", err)
	}
	m.lo.Debug("fetched pending applied SLAs", "count", len(pendingSLAs))
	for _, sla := range pendingSLAs {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			if _, err := m.evaluateSLA(sla); err != nil {
				m.lo.Error("error evaluating SLA", "error", err)
			}
		}
	}

	// Now put Applied SLAs to terminal status.
	var settledConvIDs []int
	if err := m.q.CloseSettledAppliedSLAs.SelectContext(ctx, &settledConvIDs); err != nil {
		return fmt.Errorf("closing settled SLAs: %w", err)
	}
	m.recomputeDeadlinesInBatches(settledConvIDs)
	if len(pendingSLAs) > 0 {
		m.lo.Info("evaluated pending SLAs", "count", len(pendingSLAs))
	}
	return nil
}

// evaluateSLA stamps met/breached timestamps on an applied SLA and reports whether it recomputed the cached deadline, the terminal status column is left to close-settled-applied-slas.
func (m *Manager) evaluateSLA(appliedSLA models.AppliedSLA) (bool, error) {
	m.lo.Debug("evaluating SLA", "conversation_id", appliedSLA.ConversationID, "applied_sla_id", appliedSLA.ID)
	var changed bool
	checkDeadline := func(deadline time.Time, metAt null.Time, metric string) error {
		if deadline.IsZero() {
			return nil
		}

		now := time.Now()
		if !metAt.Valid && now.After(deadline) {
			m.lo.Debug("SLA breached as current time is after deadline", "deadline", deadline, "now", now, "metric", metric)
			if err := m.handleSLABreach(appliedSLA, metric, false); err != nil {
				return fmt.Errorf("updating SLA breach timestamp: %w", err)
			}
			changed = true
			return nil
		}

		if metAt.Valid {
			if metAt.Time.After(deadline) {
				m.lo.Debug("SLA breached as met_at is after deadline", "deadline", deadline, "met_at", metAt.Time, "metric", metric)
				if err := m.handleSLABreach(appliedSLA, metric, true); err != nil {
					return fmt.Errorf("updating SLA breach: %w", err)
				}
				changed = true
			} else {
				m.lo.Debug("SLA type met", "deadline", deadline, "met_at", metAt.Time, "metric", metric)
				if _, err := m.q.UpdateAppliedSLAMetAt.Exec(appliedSLA.ID, metric); err != nil {
					return fmt.Errorf("updating SLA met: %w", err)
				}
				changed = true
			}
		}
		return nil
	}

	// If first response is not breached and not met, check the deadline and set them.
	if !appliedSLA.FirstResponseBreachedAt.Valid && !appliedSLA.FirstResponseMetAt.Valid {
		m.lo.Debug("checking deadline", "deadline", appliedSLA.FirstResponseDeadlineAt.Time, "met_at", appliedSLA.ConversationFirstResponseAt.Time, "metric", MetricFirstResponse)
		if err := checkDeadline(appliedSLA.FirstResponseDeadlineAt.Time, appliedSLA.ConversationFirstResponseAt, MetricFirstResponse); err != nil {
			return changed, err
		}
	}

	// If resolution is not breached and not met, check the deadine and set them.
	if !appliedSLA.ResolutionBreachedAt.Valid && !appliedSLA.ResolutionMetAt.Valid {
		m.lo.Debug("checking deadline", "deadline", appliedSLA.ResolutionDeadlineAt.Time, "met_at", appliedSLA.ConversationResolvedAt.Time, "metric", MetricResolution)
		if err := checkDeadline(appliedSLA.ResolutionDeadlineAt.Time, appliedSLA.ConversationResolvedAt, MetricResolution); err != nil {
			return changed, err
		}
	}

	// Nothing transitioned, skip the recompute writes that would otherwise run every tick.
	if !changed {
		return false, nil
	}

	if err := m.RecomputeConversationNextSLADeadline(appliedSLA.ConversationID); err != nil {
		return true, fmt.Errorf("setting conversation next SLA deadline: %w", err)
	}

	return true, nil
}

// handleSLABreach processes a breach for the given SLA metric on an applied SLA.
// It updates the breach timestamp and schedules breach notifications if applicable.
func (m *Manager) handleSLABreach(appliedSLA models.AppliedSLA, metric string, answered bool) error {
	appliedSLAID, slaPolicyID := appliedSLA.ID, appliedSLA.SLAPolicyID
	res, err := m.q.UpdateAppliedSLABreachedAt.Exec(appliedSLAID, metric)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		// Already handled.
		return nil
	}
	// A late answer still breaches the SLA, but there is nothing left to act on.
	if !answered {
		m.notifyBreach(appliedSLA.ConversationID, metric)
	}

	// Schedule notification for the breach if there are any.
	sla, err := m.Get(slaPolicyID)
	if err != nil {
		m.lo.Error("error fetching SLA for scheduling breach notification", "error", err)
		return err
	}

	var firstResponse, resolution null.Time
	if metric == MetricFirstResponse {
		firstResponse = null.TimeFrom(time.Now())
	} else if metric == MetricResolution {
		resolution = null.TimeFrom(time.Now())
	}

	// Create notification schedule.
	m.createNotificationSchedule(sla.Notifications, appliedSLAID, null.Int{}, Deadlines{}, Breaches{
		FirstResponse: firstResponse,
		Resolution:    resolution,
	})

	return nil
}

// recomputeDeadlinesInBatches recomputes in fixed-size batches to bound the row lock each transaction holds.
func (m *Manager) recomputeDeadlinesInBatches(conversationIDs []int) {
	for start := 0; start < len(conversationIDs); start += deadlineRecomputeBatchSize {
		batch := conversationIDs[start:min(start+deadlineRecomputeBatchSize, len(conversationIDs))]
		if err := m.RecomputeConversationNextSLADeadline(batch...); err != nil {
			m.lo.Error("error updating conversation next SLA deadlines", "conversation_ids", batch, "error", err)
		}
	}
}

func slaNotificationTemplateData(appliedSLA models.AppliedSLA, recipient umodels.User, metric, dueIn, overdueBy string) map[string]any {
	conversation := cmodels.Conversation{
		ReferenceNumber: appliedSLA.ConversationReferenceNumber,
		Subject:         null.StringFrom(appliedSLA.ConversationSubject),
		Priority:        appliedSLA.ConversationPriority,
		UUID:            appliedSLA.ConversationUUID,
		InboxName:       appliedSLA.ConversationInboxName,
		InboxChannel:    appliedSLA.ConversationInboxChannel,
		Contact:         appliedSLA.ConversationContact,
	}
	data := template.BuildConversationData(conversation, recipient, umodels.User{} /** author **/)
	data["Recipient"].(map[string]any)["Email"] = recipient.Email
	data["Author"].(map[string]any)["FullName"] = ""
	data["SLA"] = map[string]any{
		"DueIn":     dueIn,
		"OverdueBy": overdueBy,
		"Metric":    metric,
	}
	return data
}

// formatDuration writes d in hours and minutes in the app language, e.g. "2 hours 5 minutes".
func formatDuration(i *i18n.I18n, d time.Duration) string {
	d = d.Round(time.Minute)
	hours, minutes := int(d/time.Hour), int(d%time.Hour/time.Minute)
	unit := func(key string, n int) string {
		form := i.P(key) // Zero takes the plural too: "0 minutes".
		if n == 1 {
			form = i.S(key)
		}
		return strings.ReplaceAll(form, "{n}", strconv.Itoa(n))
	}
	var parts []string
	if hours > 0 {
		parts = append(parts, unit("sla.duration.hours", hours))
	}
	if minutes > 0 || hours == 0 {
		parts = append(parts, unit("sla.duration.minutes", minutes))
	}
	return strings.Join(parts, " ")
}
