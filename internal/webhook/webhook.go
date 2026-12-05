// Package webhook handles the management of webhooks and webhook deliveries.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/metrics"
	"github.com/abhinavxd/libredesk/internal/ssrf"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/abhinavxd/libredesk/internal/version"
	"github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/lib/pq"
	"github.com/zerodha/logf"
)

const (
	defaultRetryBackoff = 5 * time.Second
	maxRetryBackoff     = 10 * time.Minute
	defaultPollInterval = time.Second
	defaultRetention    = 7 * 24 * time.Hour
	maxStoredResponse   = 1024
	cleanupBatch        = 1000
)

var (
	//go:embed queries.sql
	efs embed.FS
)

// Manager handles webhooks and their deliveries. Deliveries are stored in webhook_deliveries
// before they are sent, so they survive restarts and are retried with backoff.
type Manager struct {
	q             queries
	lo            *logf.Logger
	i18n          *i18n.I18n
	db            *sqlx.DB
	jobs          chan claimedDelivery
	wake          chan struct{}
	httpClient    *http.Client
	workers       int
	closed        bool
	closedMu      sync.RWMutex
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	encryptionKey string
	maxRetries    int
	retryBackoff  time.Duration
	pollInterval  time.Duration
	retention     time.Duration
}

// Opts contains options for initializing the Manager.
type Opts struct {
	DB      *sqlx.DB
	Lo      *logf.Logger
	I18n    *i18n.I18n
	Workers int
	// QueueSize is kept for config compatibility; deliveries now queue in the database.
	QueueSize     int
	Timeout       time.Duration
	EncryptionKey string
	DialControl   ssrf.Control
	MaxRetries    int
	RetryBackoff  time.Duration
	// PollInterval is how often the database is checked for due deliveries. New deliveries
	// made by this instance are picked up at once.
	PollInterval time.Duration
	// Retention is how long finished deliveries are kept for the delivery log.
	Retention time.Duration
}

// claimedDelivery is a delivery locked by this instance for one attempt.
type claimedDelivery struct {
	ID               int64      `db:"id"`
	UUID             string     `db:"uuid"`
	WebhookID        int        `db:"webhook_id"`
	Event            string     `db:"event"`
	Body             string     `db:"body"`
	Attempts         int        `db:"attempts"`
	WebhookUpdatedAt *time.Time `db:"webhook_updated_at"`
}

// queries contains prepared SQL queries.
type queries struct {
	GetWebhooksCompact *sqlx.Stmt `query:"get-webhooks-compact"`
	GetAllWebhooks     *sqlx.Stmt `query:"get-all-webhooks"`
	GetWebhook         *sqlx.Stmt `query:"get-webhook"`
	GetWebhookSecret   *sqlx.Stmt `query:"get-webhook-secret"`
	GetActiveWebhooks  *sqlx.Stmt `query:"get-active-webhooks"`
	GetWebhooksByEvent *sqlx.Stmt `query:"get-webhooks-by-event"`
	InsertWebhook      *sqlx.Stmt `query:"insert-webhook"`
	UpdateWebhook      *sqlx.Stmt `query:"update-webhook"`
	DeleteWebhook      *sqlx.Stmt `query:"delete-webhook"`
	ToggleWebhook      *sqlx.Stmt `query:"toggle-webhook"`

	EnqueueEventDeliveries  *sqlx.Stmt `query:"enqueue-event-deliveries"`
	EnqueueWebhookDelivery  *sqlx.Stmt `query:"enqueue-webhook-delivery"`
	ClaimDueDeliveries      *sqlx.Stmt `query:"claim-due-deliveries"`
	MarkDeliveryDelivered   *sqlx.Stmt `query:"mark-delivery-delivered"`
	MarkDeliveryRetry       *sqlx.Stmt `query:"mark-delivery-retry"`
	MarkDeliveryFailed      *sqlx.Stmt `query:"mark-delivery-failed"`
	MarkDeliveryCancelled   *sqlx.Stmt `query:"mark-delivery-cancelled"`
	GetWebhookDeliveries    *sqlx.Stmt `query:"get-webhook-deliveries"`
	RetryWebhookDelivery    *sqlx.Stmt `query:"retry-webhook-delivery"`
	DeleteOldDeliveries     *sqlx.Stmt `query:"delete-old-deliveries"`
	CountDeliveriesByStatus *sqlx.Stmt `query:"count-deliveries-by-status"`
}

// New creates and returns a new instance of the Manager.
func New(opts Opts) (*Manager, error) {
	var q queries

	if err := dbutil.ScanSQLFile("queries.sql", &q, opts.DB, efs); err != nil {
		return nil, err
	}

	retryBackoff := opts.RetryBackoff
	if retryBackoff <= 0 {
		retryBackoff = defaultRetryBackoff
	}
	pollInterval := opts.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultPollInterval
	}
	retention := opts.Retention
	if retention <= 0 {
		retention = defaultRetention
	}
	workers := max(opts.Workers, 1)

	transport := ssrf.NewTransport(opts.DialControl, 3*time.Second)
	transport.TLSHandshakeTimeout = 3 * time.Second
	transport.ResponseHeaderTimeout = 3 * time.Second

	return &Manager{
		q:    q,
		lo:   opts.Lo,
		i18n: opts.I18n,
		db:   opts.DB,
		jobs: make(chan claimedDelivery),
		wake: make(chan struct{}, 1),
		httpClient: &http.Client{
			Timeout:   opts.Timeout,
			Transport: transport,
		},
		workers:       workers,
		encryptionKey: opts.EncryptionKey,
		maxRetries:    max(opts.MaxRetries, 0),
		retryBackoff:  retryBackoff,
		pollInterval:  pollInterval,
		retention:     retention,
	}, nil
}

// GetAllCompact retrieves all webhooks with only id and name.
func (m *Manager) GetAllCompact() ([]models.WebhookCompact, error) {
	var webhooks = make([]models.WebhookCompact, 0)
	if err := m.q.GetWebhooksCompact.Select(&webhooks); err != nil {
		m.lo.Error("error fetching webhooks", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return webhooks, nil
}

// GetAll retrieves all webhooks.
func (m *Manager) GetAll() ([]models.Webhook, error) {
	var webhooks = make([]models.Webhook, 0)
	if err := m.q.GetAllWebhooks.Select(&webhooks); err != nil {
		m.lo.Error("error fetching webhooks", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Decrypt secrets
	m.decryptWebhooks(webhooks)

	return webhooks, nil
}

// Get retrieves a webhook by ID.
func (m *Manager) Get(id int) (models.Webhook, error) {
	var webhook models.Webhook
	if err := m.q.GetWebhook.Get(&webhook, id); err != nil {
		if err == sql.ErrNoRows {
			return webhook, envelope.NewError(envelope.NotFoundError, m.i18n.T("globals.messages.notFound"), nil)
		}
		m.lo.Error("error fetching webhook", "error", err)
		return webhook, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Decrypt secret
	if err := m.decryptWebhook(&webhook); err != nil {
		return webhook, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	return webhook, nil
}

// Create creates a new webhook.
func (m *Manager) Create(webhook models.Webhook) (models.Webhook, error) {
	var result models.Webhook

	// Encrypt secret before storing
	encryptedSecret, err := m.encryptSecret(webhook.Secret)
	if err != nil {
		return models.Webhook{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	if err := m.q.InsertWebhook.Get(&result, webhook.Name, webhook.URL, pq.Array(webhook.Events), encryptedSecret, webhook.IsActive); err != nil {
		if dbutil.IsUniqueViolationError(err) {
			return models.Webhook{}, envelope.NewError(envelope.ConflictError, m.i18n.T("globals.messages.errorAlreadyExists"), nil)
		}
		m.lo.Error("error inserting webhook", "error", err)
		return models.Webhook{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Decrypt secret before returning (ignore errors as non-critical)
	_ = m.decryptWebhook(&result)

	return result, nil
}

// Update updates a webhook by ID.
func (m *Manager) Update(id int, webhook models.Webhook) (models.Webhook, error) {
	var result models.Webhook

	// Preserve the existing encrypted secret.
	encryptedSecret := webhook.Secret
	if strings.Contains(webhook.Secret, stringutil.PasswordDummy) {
		var existingSecret string
		if err := m.q.GetWebhookSecret.Get(&existingSecret, id); err != nil {
			m.lo.Error("error fetching existing webhook secret", "id", id, "error", err)
			return models.Webhook{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		encryptedSecret = existingSecret
	} else if !crypto.IsEncrypted(webhook.Secret) {
		// Encrypt new secret before storing
		var err error
		encryptedSecret, err = m.encryptSecret(webhook.Secret)
		if err != nil {
			return models.Webhook{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	}

	if err := m.q.UpdateWebhook.Get(&result, id, webhook.Name, webhook.URL, pq.Array(webhook.Events), encryptedSecret, webhook.IsActive); err != nil {
		m.lo.Error("error updating webhook", "error", err)
		return models.Webhook{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Decrypt secret before returning (ignore errors as non-critical)
	_ = m.decryptWebhook(&result)

	return result, nil
}

// Delete deletes a webhook by ID.
func (m *Manager) Delete(id int) error {
	if _, err := m.q.DeleteWebhook.Exec(id); err != nil {
		m.lo.Error("error deleting webhook", "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// Toggle toggles the active status of a webhook by ID.
func (m *Manager) Toggle(id int) (models.Webhook, error) {
	var result models.Webhook
	if err := m.q.ToggleWebhook.Get(&result, id); err != nil {
		m.lo.Error("error toggling webhook", "error", err)
		return models.Webhook{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return result, nil
}

// SendTestWebhook sends a test payload to the webhook right away. Test deliveries are not stored or retried.
func (m *Manager) SendTestWebhook(id int) error {
	webhook, err := m.Get(id)
	if err != nil {
		return envelope.NewError(envelope.NotFoundError, m.i18n.T("globals.messages.notFound"), nil)
	}

	body, err := buildBody(models.EventWebhookTest, map[string]any{
		"id":   webhook.ID,
		"name": webhook.Name,
	})
	if err != nil {
		m.lo.Error("error marshaling test webhook payload", "webhook_id", webhook.ID, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	m.send(webhook, uuid.NewString(), 1, string(models.EventWebhookTest), body)
	return nil
}

// TriggerEvent stores one delivery of the event for every active webhook subscribed to it.
// Events raised after Close are still stored, and sent by the next instance that runs.
func (m *Manager) TriggerEvent(event models.WebhookEvent, data any) {
	body, err := buildBody(event, data)
	if err != nil {
		m.lo.Error("error marshaling webhook payload", "event", event, "error", err)
		return
	}
	var ids []int64
	if err := m.q.EnqueueEventDeliveries.Select(&ids, string(event), string(body)); err != nil {
		m.lo.Error("error queuing webhook deliveries", "event", event, "error", err)
		return
	}
	if len(ids) > 0 {
		m.Wake()
	}
}

// TriggerWebhook stores a delivery of the given event to one specific webhook.
func (m *Manager) TriggerWebhook(webhookID int, event models.WebhookEvent, data any) {
	// A non-positive ID would never match a webhook.
	if webhookID <= 0 {
		m.lo.Warn("dropping targeted webhook delivery, webhook ID is not positive", "webhook_id", webhookID, "event", event)
		return
	}
	body, err := buildBody(event, data)
	if err != nil {
		m.lo.Error("error marshaling webhook payload", "event", event, "webhook_id", webhookID, "error", err)
		return
	}
	var ids []int64
	if err := m.q.EnqueueWebhookDelivery.Select(&ids, webhookID, string(event), string(body)); err != nil {
		m.lo.Error("error queuing webhook delivery", "event", event, "webhook_id", webhookID, "error", err)
		return
	}
	if len(ids) == 0 {
		m.lo.Debug("skipping delivery, webhook is missing or inactive", "webhook_id", webhookID, "event", event)
		return
	}
	m.Wake()
}

// Wake makes the dispatcher look for due deliveries now instead of at its next poll.
func (m *Manager) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Run starts the dispatcher, the delivery workers and the cleanup of old deliveries. It returns at once.
func (m *Manager) Run(ctx context.Context) {
	m.closedMu.Lock()
	defer m.closedMu.Unlock()
	if m.closed || m.cancel != nil {
		return
	}
	ctx, m.cancel = context.WithCancel(ctx)

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.dispatch(ctx)
	}()
	for i := 0; i < m.workers; i++ {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			for job := range m.jobs {
				m.process(job)
			}
		}()
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.cleanup(ctx)
	}()
}

// Close stops claiming deliveries and waits for the ones in flight. Unsent deliveries stay in the database.
func (m *Manager) Close() {
	m.closedMu.Lock()
	if m.closed {
		m.closedMu.Unlock()
		return
	}
	m.closed = true
	cancel := m.cancel
	m.closedMu.Unlock()

	if cancel != nil {
		cancel()
	}
	m.wg.Wait()
}

// dispatch claims due deliveries and hands them to the workers until ctx is done.
func (m *Manager) dispatch(ctx context.Context) {
	defer close(m.jobs)
	ticker := time.NewTicker(m.pollInterval)
	defer ticker.Stop()
	for {
		// Keep claiming while full batches come back.
		for ctx.Err() == nil && m.claimAndDispatch(ctx) == m.workers {
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-m.wake:
		}
	}
}

// claimAndDispatch claims one batch and returns how many deliveries it handed out.
func (m *Manager) claimAndDispatch(ctx context.Context) int {
	var batch []claimedDelivery
	if err := m.q.ClaimDueDeliveries.SelectContext(ctx, &batch, m.workers, m.lockSeconds()); err != nil {
		if ctx.Err() == nil {
			m.lo.Error("error claiming webhook deliveries", "error", err)
		}
		return 0
	}
	for i, job := range batch {
		select {
		case m.jobs <- job:
		case <-ctx.Done():
			m.release(batch[i:])
			return i
		}
	}
	return len(batch)
}

// release returns claimed but unsent deliveries to the queue without counting an attempt.
func (m *Manager) release(jobs []claimedDelivery) {
	ids := make([]int64, 0, len(jobs))
	for _, j := range jobs {
		ids = append(ids, j.ID)
	}
	if _, err := m.db.Exec(`UPDATE webhook_deliveries SET locked_until = NULL, attempts = GREATEST(attempts - 1, 0) WHERE id = ANY($1)`, pq.Array(ids)); err != nil {
		m.lo.Error("error releasing webhook deliveries", "count", len(ids), "error", err)
	}
}

// lockSeconds is how long a claimed delivery stays hidden from other claimers: long enough for a
// worker to finish the request ahead of it and then its own, after which a crashed claim is retried.
func (m *Manager) lockSeconds() float64 {
	return 2*m.httpClient.Timeout.Seconds() + 30
}

// process sends one claimed delivery and records the outcome.
func (m *Manager) process(job claimedDelivery) {
	webhook, err := m.Get(job.WebhookID)
	if err != nil {
		var envErr envelope.Error
		if errors.As(err, &envErr) && envErr.ErrorType == envelope.NotFoundError {
			m.cancelDelivery(job, "webhook no longer exists")
			return
		}
		m.recordRetryOrFailure(job, models.Webhook{}, attemptResult{err: "loading webhook: " + err.Error(), retryable: true})
		return
	}
	if !webhook.IsActive {
		m.cancelDelivery(job, "webhook is disabled")
		return
	}
	if job.WebhookUpdatedAt != nil && !job.WebhookUpdatedAt.Equal(webhook.UpdatedAt) {
		m.lo.Info("dropping webhook retry, the webhook was edited after an earlier attempt",
			"webhook_id", webhook.ID, "event", job.Event, "delivery_id", job.UUID)
		m.cancelDelivery(job, "webhook was edited after an earlier attempt")
		return
	}

	res := m.send(webhook, job.UUID, job.Attempts, job.Event, []byte(job.Body))
	if res.ok {
		if _, err := m.q.MarkDeliveryDelivered.Exec(job.ID, res.statusCode, res.response, webhook.UpdatedAt); err != nil {
			m.lo.Error("error recording webhook delivery", "delivery_id", job.UUID, "error", err)
		}
		metrics.WebhookDeliveries.Inc("delivered")
		return
	}
	m.recordRetryOrFailure(job, webhook, res)
}

func (m *Manager) recordRetryOrFailure(job claimedDelivery, webhook models.Webhook, res attemptResult) {
	status := sql.NullInt64{Int64: int64(res.statusCode), Valid: res.statusCode > 0}
	if res.retryable && job.Attempts <= m.maxRetries {
		delay := m.retryDelay(job.Attempts)
		var updatedAt any
		if !webhook.UpdatedAt.IsZero() {
			updatedAt = webhook.UpdatedAt
		}
		m.lo.Warn("scheduling webhook delivery retry",
			"webhook_id", job.WebhookID, "event", job.Event, "delivery_id", job.UUID,
			"next_attempt", job.Attempts+1, "delay", delay)
		if _, err := m.q.MarkDeliveryRetry.Exec(job.ID, delay.Seconds(), status, res.err, res.response, updatedAt); err != nil {
			m.lo.Error("error scheduling webhook retry", "delivery_id", job.UUID, "error", err)
		}
		metrics.WebhookDeliveries.Inc("retry")
		return
	}
	if res.retryable && m.maxRetries > 0 {
		m.lo.Error("webhook delivery failed after all attempts, giving up",
			"webhook_id", job.WebhookID, "event", job.Event, "delivery_id", job.UUID, "attempts", job.Attempts)
	}
	if _, err := m.q.MarkDeliveryFailed.Exec(job.ID, status, res.err, res.response); err != nil {
		m.lo.Error("error recording failed webhook delivery", "delivery_id", job.UUID, "error", err)
	}
	metrics.WebhookDeliveries.Inc("failed")
}

func (m *Manager) cancelDelivery(job claimedDelivery, reason string) {
	if _, err := m.q.MarkDeliveryCancelled.Exec(job.ID, reason); err != nil {
		m.lo.Error("error cancelling webhook delivery", "delivery_id", job.UUID, "error", err)
	}
	metrics.WebhookDeliveries.Inc("cancelled")
}

// attemptResult is the outcome of one HTTP attempt.
type attemptResult struct {
	ok         bool
	retryable  bool
	statusCode int
	err        string
	response   string
}

// send makes one HTTP attempt of a delivery.
func (m *Manager) send(webhook models.Webhook, deliveryID string, attempt int, event string, body []byte) attemptResult {
	req, err := http.NewRequest(http.MethodPost, webhook.URL, bytes.NewReader(body))
	if err != nil {
		m.lo.Error("error creating webhook request", "webhook_id", webhook.ID, "url", webhook.URL, "event", event, "error", err)
		return attemptResult{err: "invalid request: " + err.Error()}
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Libredesk-Webhook/"+version.Version)
	req.Header.Set("X-Libredesk-Event", event)
	req.Header.Set("X-Libredesk-Delivery-Id", deliveryID)
	req.Header.Set("X-Libredesk-Delivery-Attempt", strconv.Itoa(attempt))
	if webhook.Secret != "" {
		req.Header.Set("X-Libredesk-Signature", m.generateSignature(body, webhook.Secret))
	}

	resp, err := m.httpClient.Do(req)
	if err != nil {
		m.lo.Error("webhook delivery failed - HTTP request error",
			"webhook_id", webhook.ID, "url", webhook.URL, "event", event,
			"delivery_id", deliveryID, "attempt", attempt, "error", err)
		return attemptResult{retryable: true, err: err.Error()}
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxStoredResponse))
	if err != nil {
		respBody = []byte(fmt.Sprintf("error reading response: %v", err))
	}
	res := attemptResult{statusCode: resp.StatusCode, response: strings.ToValidUTF8(string(respBody), "")}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		m.lo.Info("webhook delivered successfully",
			"webhook_id", webhook.ID, "event", event, "url", webhook.URL, "status_code", resp.StatusCode)
		res.ok = true
		return res
	}
	m.lo.Error("webhook delivery failed",
		"webhook_id", webhook.ID, "event", event, "url", webhook.URL,
		"delivery_id", deliveryID, "attempt", attempt, "status_code", resp.StatusCode)
	res.err = fmt.Sprintf("HTTP %d", resp.StatusCode)
	res.retryable = retryableStatus(resp.StatusCode)
	return res
}

// cleanup deletes finished deliveries older than the retention period, hourly.
func (m *Manager) cleanup(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		m.DeleteOldDeliveries(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// DeleteOldDeliveries removes finished deliveries older than the retention period, in batches.
func (m *Manager) DeleteOldDeliveries(ctx context.Context) {
	for ctx.Err() == nil {
		res, err := m.q.DeleteOldDeliveries.ExecContext(ctx, m.retention.Seconds(), cleanupBatch)
		if err != nil {
			if ctx.Err() == nil {
				m.lo.Error("error deleting old webhook deliveries", "error", err)
			}
			return
		}
		if n, _ := res.RowsAffected(); n < cleanupBatch {
			return
		}
	}
}

// GetDeliveries returns a page of a webhook's deliveries, newest first. An empty status returns all.
func (m *Manager) GetDeliveries(webhookID int, status string, page, pageSize int) ([]models.Delivery, int, error) {
	deliveries := make([]models.Delivery, 0)
	if err := m.q.GetWebhookDeliveries.Select(&deliveries, webhookID, status, pageSize, (page-1)*pageSize); err != nil {
		m.lo.Error("error fetching webhook deliveries", "webhook_id", webhookID, "error", err)
		return nil, 0, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	total := 0
	if len(deliveries) > 0 {
		total = deliveries[0].Total
	}
	return deliveries, total, nil
}

// RetryDelivery queues a finished delivery again for a fresh round of attempts.
func (m *Manager) RetryDelivery(webhookID int, deliveryID int64) error {
	var ids []int64
	if err := m.q.RetryWebhookDelivery.Select(&ids, deliveryID, webhookID); err != nil {
		m.lo.Error("error retrying webhook delivery", "delivery_id", deliveryID, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if len(ids) == 0 {
		return envelope.NewError(envelope.NotFoundError, m.i18n.T("globals.messages.notFound"), nil)
	}
	m.Wake()
	return nil
}

// DeliveryCounts returns the number of pending deliveries and of those that failed in the last day.
func (m *Manager) DeliveryCounts() (map[string]int, error) {
	var rows []struct {
		Status string `db:"status"`
		Count  int    `db:"count"`
	}
	if err := m.q.CountDeliveriesByStatus.Select(&rows); err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.Status] = r.Count
	}
	return out, nil
}

func (m *Manager) retryDelay(attempt int) time.Duration {
	delay := m.retryBackoff
	for i := 1; i < attempt && delay < maxRetryBackoff; i++ {
		delay *= 2
	}
	return min(delay, maxRetryBackoff)
}

// buildBody wraps the payload in the envelope every delivery carries.
func buildBody(event models.WebhookEvent, data any) ([]byte, error) {
	return json.Marshal(map[string]any{
		"event":     event,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"payload":   data,
	})
}

// generateSignature generates HMAC-SHA256 signature for webhook payload.
func (m *Manager) generateSignature(payload []byte, secret string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write(payload)
	return "sha256=" + hex.EncodeToString(h.Sum(nil))
}

func retryableStatus(code int) bool {
	return code == http.StatusRequestTimeout || code == http.StatusTooEarly || code == http.StatusTooManyRequests ||
		code >= http.StatusInternalServerError
}
