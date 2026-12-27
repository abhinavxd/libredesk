// Package report handles the management of reports.
package report

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/report/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/zerodha/logf"
)

const (
	minDays = 0
	maxDays = 365
)

var (
	//go:embed queries.sql
	efs embed.FS
)

type Manager struct {
	q    queries
	lo   *logf.Logger
	i18n *i18n.I18n
	db   *sqlx.DB
	// slots caps the report queries running at once across all requests, so reports leave the database free for agents' work.
	slots chan struct{}

	users        userStore
	settings     settingsStore
	template     templateRenderer
	mailer       mailer
	summarizer   summarizer
	emailEnabled bool

	// answers holds the AI answers being written, by chat.
	answers   map[int]*answer
	answersMu sync.Mutex
}

// Opts contains options for initializing the report Manager.
type Opts struct {
	DB   *sqlx.DB
	Lo   *logf.Logger
	I18n *i18n.I18n

	// These send scheduled reports.
	Users        userStore
	Settings     settingsStore
	Template     templateRenderer
	Mailer       mailer
	Summarizer   summarizer
	EmailEnabled bool
}

// queries contains prepared SQL queries.
type queries struct {
	GetOverviewCharts          string `query:"get-overview-charts"`
	GetOverviewCounts          string `query:"get-overview-counts"`
	GetOverviewSLA             string `query:"get-overview-sla-counts"`
	GetOverviewCSAT            string `query:"get-overview-csat"`
	GetOverviewMessageVolume   string `query:"get-overview-message-volume"`
	GetOverviewTagDistribution string `query:"get-overview-tag-distribution"`

	Created            string `query:"report-created"`
	MessagesReceived   string `query:"report-messages-received"`
	Replied            string `query:"report-replied"`
	Assigned           string `query:"report-assigned"`
	Resolved           string `query:"report-resolved"`
	SurveysSent        string `query:"report-surveys-sent"`
	SurveyRatings      string `query:"report-survey-ratings"`
	SLATargets         string `query:"report-sla-targets"`
	AIConversations    string `query:"report-ai-conversations"`
	Unresolved         string `query:"report-unresolved"`
	Backlog            string `query:"report-backlog"`
	BacklogSpans       string `query:"report-backlog-spans"`
	OnlineTime         string `query:"report-online-time"`
	OnlineSince        string `query:"report-online-since"`
	UserNames          string `query:"report-user-names"`
	TeamNames          string `query:"report-team-names"`
	InboxNames         string `query:"report-inbox-names"`
	TagNames           string `query:"report-tag-names"`
	PriorityNames      string `query:"report-priority-names"`
	SLAPolicyNames     string `query:"report-sla-policy-names"`
	LiveAgents         string `query:"report-live-agents"`
	Teammates          string `query:"report-teammates"`
	HelpCenters        string `query:"report-help-centers"`
	HelpCenterTotals   string `query:"report-help-center-totals"`
	HelpCenterArticles string `query:"report-help-center-articles"`
	HelpCenterSearches string `query:"report-help-center-searches"`

	GetSavedReports           string `query:"get-saved-reports"`
	GetScheduledReport        string `query:"get-scheduled-report"`
	InsertSavedReport         string `query:"insert-saved-report"`
	UpdateSavedReport         string `query:"update-saved-report"`
	DeleteSavedReport         string `query:"delete-saved-report"`
	GetReportSchedule         string `query:"get-report-schedule"`
	GetDueReportSchedules     string `query:"get-due-report-schedules"`
	GetWaitingReportSchedules string `query:"get-waiting-report-schedules"`
	UpsertReportSchedule      string `query:"upsert-report-schedule"`
	StartReportSchedule       string `query:"start-report-schedule"`
	MoveReportSchedule        string `query:"move-report-schedule"`
	FailReportSchedule        string `query:"fail-report-schedule"`
	DeleteReportSchedule      string `query:"delete-report-schedule"`
	GetReportChats            string `query:"get-report-chats"`
	InsertReportChat          string `query:"insert-report-chat"`
	DeleteReportChat          string `query:"delete-report-chat"`
	GetReportChatMessages     string `query:"get-report-chat-messages"`
	InsertReportChatMessage   string `query:"insert-report-chat-message"`
}

// New creates and returns a new instance of the Manager.
func New(opts Opts) (*Manager, error) {
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, opts.DB, efs); err != nil {
		return nil, err
	}
	return &Manager{
		q:            q,
		lo:           opts.Lo,
		i18n:         opts.I18n,
		db:           opts.DB,
		slots:        make(chan struct{}, parallelQueries),
		users:        opts.Users,
		settings:     opts.Settings,
		template:     opts.Template,
		mailer:       opts.Mailer,
		summarizer:   opts.Summarizer,
		emailEnabled: opts.EmailEnabled,
		answers:      map[int]*answer{},
	}, nil
}

// GetOverViewCounts returns overview counts
func (m *Manager) GetOverViewCounts() (json.RawMessage, error) {
	var counts = json.RawMessage{}
	tx, err := m.db.BeginTxx(context.Background(), &sql.TxOptions{
		ReadOnly: true,
	})
	if err != nil {
		m.lo.Error("error starting db txn", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()

	if err := tx.Get(&counts, m.q.GetOverviewCounts); err != nil {
		m.lo.Error("error fetching overview counts", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	if err := tx.Commit(); err != nil {
		m.lo.Error("error committing db txn", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	return counts, nil
}

// GetOverviewSLA returns overview SLA data
func (m *Manager) GetOverviewSLA(days int, timezone string) (json.RawMessage, error) {
	days = clampDays(days)
	tx, err := m.db.BeginTxx(context.Background(), &sql.TxOptions{
		ReadOnly: true,
	})
	if err != nil {
		m.lo.Error("error starting db txn", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()

	var result models.OverviewSLA
	// Format query with days parameter for both CTEs
	query := fmt.Sprintf(m.q.GetOverviewSLA, days, days, days, days)
	if err := tx.Get(&result, query, stringutil.NormalizeTimezone(timezone)); err != nil {
		m.lo.Error("error fetching overview SLA data", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	if err := tx.Commit(); err != nil {
		m.lo.Error("error committing db txn", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	slaData, err := json.Marshal(result)
	if err != nil {
		m.lo.Error("error marshaling SLA data", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	return slaData, nil
}

// GetOverviewChart returns overview chart data
func (m *Manager) GetOverviewChart(days int, timezone string) (json.RawMessage, error) {
	days = clampDays(days)
	var stats = json.RawMessage{}
	tx, err := m.db.BeginTxx(context.Background(), &sql.TxOptions{
		ReadOnly: true,
	})
	if err != nil {
		m.lo.Error("error starting db txn", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()

	query := fmt.Sprintf(m.q.GetOverviewCharts, days, days, days, days)
	if err := tx.Get(&stats, query, stringutil.NormalizeTimezone(timezone)); err != nil {
		m.lo.Error("error fetching overview charts", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return stats, nil
}

// GetOverviewCSAT returns CSAT metrics for the overview dashboard
func (m *Manager) GetOverviewCSAT(days int, timezone string) (json.RawMessage, error) {
	days = clampDays(days)
	var stats = json.RawMessage{}
	tx, err := m.db.BeginTxx(context.Background(), &sql.TxOptions{
		ReadOnly: true,
	})
	if err != nil {
		m.lo.Error("error starting db txn", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()

	query := fmt.Sprintf(m.q.GetOverviewCSAT, days, days)
	if err := tx.Get(&stats, query, stringutil.NormalizeTimezone(timezone)); err != nil {
		m.lo.Error("error fetching overview CSAT", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return stats, nil
}

// GetOverviewMessageVolume returns message volume metrics for the overview dashboard
func (m *Manager) GetOverviewMessageVolume(days int, timezone string) (json.RawMessage, error) {
	days = clampDays(days)
	var stats = json.RawMessage{}
	tx, err := m.db.BeginTxx(context.Background(), &sql.TxOptions{
		ReadOnly: true,
	})
	if err != nil {
		m.lo.Error("error starting db txn", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()

	query := fmt.Sprintf(m.q.GetOverviewMessageVolume, days, days)
	if err := tx.Get(&stats, query, stringutil.NormalizeTimezone(timezone)); err != nil {
		m.lo.Error("error fetching overview message volume", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return stats, nil
}

// GetOverviewTagDistribution returns tag distribution metrics for the overview dashboard
func (m *Manager) GetOverviewTagDistribution(days int, timezone string) (json.RawMessage, error) {
	days = clampDays(days)
	var stats = json.RawMessage{}
	tx, err := m.db.BeginTxx(context.Background(), &sql.TxOptions{
		ReadOnly: true,
	})
	if err != nil {
		m.lo.Error("error starting db txn", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()

	query := fmt.Sprintf(m.q.GetOverviewTagDistribution, days, days, days, days)
	if err := tx.Get(&stats, query, stringutil.NormalizeTimezone(timezone)); err != nil {
		m.lo.Error("error fetching overview tag distribution", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return stats, nil
}

func clampDays(days int) int {
	if days < minDays {
		return minDays
	}
	if days > maxDays {
		return maxDays
	}
	return days
}
