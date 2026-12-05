// Package retention deletes old data on a schedule, so personal data is not kept longer than
// the workspace needs it.
package retention

import (
	"context"
	"time"

	"github.com/abhinavxd/libredesk/internal/metrics"
	"github.com/jmoiron/sqlx"
	"github.com/zerodha/logf"
)

const (
	// batchSize keeps each delete short, so it never holds locks the rest of the app waits for.
	batchSize = 500
	// firstRunDelay leaves time for the app to start before the first sweep.
	firstRunDelay = 5 * time.Minute
	// interval is how often the sweep runs.
	interval = 24 * time.Hour
)

var deleted = metrics.Default.NewCounter("libredesk_retention_deleted_total",
	"Rows deleted by the data retention job, by kind.", "kind")

// Opts configures the retention periods. A period of 0 days keeps that data forever.
type Opts struct {
	DB *sqlx.DB
	Lo *logf.Logger
	// ConversationDays deletes resolved or closed conversations, with their messages and
	// attachments, this many days after their last message.
	ConversationDays int
	// ContactDays deletes contacts and visitors that have no conversation left, this many days
	// after they were last updated.
	ContactDays int
	// ActivityLogDays deletes agent activity log entries (sign-ins, status changes) older than this.
	ActivityLogDays int
}

// Manager runs the retention sweep.
type Manager struct {
	opts Opts
}

// New returns a Manager.
func New(opts Opts) *Manager {
	return &Manager{opts: opts}
}

// Enabled reports whether any retention period is set.
func (m *Manager) Enabled() bool {
	return m.opts.ConversationDays > 0 || m.opts.ContactDays > 0 || m.opts.ActivityLogDays > 0
}

// Result counts the rows deleted by one sweep.
type Result struct {
	Conversations int64
	Contacts      int64
	ActivityLogs  int64
}

// Run sweeps once a day until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) {
	if !m.Enabled() {
		return
	}
	m.opts.Lo.Info("data retention enabled", "conversation_days", m.opts.ConversationDays, "contact_days", m.opts.ContactDays, "activity_log_days", m.opts.ActivityLogDays)
	wait := firstRunDelay
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = interval
		res, err := m.Sweep(ctx)
		if err != nil {
			if ctx.Err() == nil {
				m.opts.Lo.Error("error applying data retention", "error", err)
				metrics.ScheduledJobRuns.Inc("retention", "failed")
			}
			continue
		}
		metrics.ScheduledJobRuns.Inc("retention", "ran")
		m.opts.Lo.Info("data retention applied", "conversations", res.Conversations, "contacts", res.Contacts, "activity_logs", res.ActivityLogs)
	}
}

// Sweep deletes everything past its retention period. Conversations go first, so contacts left
// without conversations can go in the same sweep. Attachment files of deleted messages are
// removed by the unlinked media job.
func (m *Manager) Sweep(ctx context.Context) (Result, error) {
	var (
		res Result
		err error
	)
	if d := m.opts.ConversationDays; d > 0 {
		if res.Conversations, err = m.deleteInBatches(ctx, "conversations", `
			DELETE FROM conversations WHERE id IN (
				SELECT c.id FROM conversations c
				JOIN conversation_statuses s ON s.id = c.status_id
				WHERE s.category = 'resolved'
				AND COALESCE(c.last_message_at, c.updated_at, c.created_at) < NOW() - make_interval(days => $1)
				LIMIT $2)`, d); err != nil {
			return res, err
		}
	}
	if d := m.opts.ContactDays; d > 0 {
		if res.Contacts, err = m.deleteInBatches(ctx, "contacts", `
			DELETE FROM users WHERE id IN (
				SELECT u.id FROM users u
				WHERE u.type IN ('contact', 'visitor')
				AND COALESCE(u.updated_at, u.created_at) < NOW() - make_interval(days => $1)
				AND NOT EXISTS (SELECT 1 FROM conversations c WHERE c.contact_id = u.id)
				LIMIT $2)`, d); err != nil {
			return res, err
		}
	}
	if d := m.opts.ActivityLogDays; d > 0 {
		if res.ActivityLogs, err = m.deleteInBatches(ctx, "activity_logs", `
			DELETE FROM activity_logs WHERE id IN (
				SELECT id FROM activity_logs WHERE created_at < NOW() - make_interval(days => $1) LIMIT $2)`, d); err != nil {
			return res, err
		}
	}
	return res, nil
}

// deleteInBatches runs query (which takes the period in days and the batch size) until it
// deletes nothing more.
func (m *Manager) deleteInBatches(ctx context.Context, kind, query string, days int) (int64, error) {
	var total int64
	for {
		r, err := m.opts.DB.ExecContext(ctx, query, days, batchSize)
		if err != nil {
			return total, err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return total, err
		}
		total += n
		deleted.Add(float64(n), kind)
		if n < batchSize {
			return total, nil
		}
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		default:
		}
	}
}
