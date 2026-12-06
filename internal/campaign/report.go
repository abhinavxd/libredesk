package campaign

import (
	"context"
	"slices"
	"strconv"

	"github.com/abhinavxd/libredesk/internal/campaign/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
)

// recipientsSQL lists a campaign's recipients ($1) with their delivery state, worked out from
// the recipient row and the message it produced. The message keeps the WhatsApp lifecycle in
// its meta; the timestamps are used rather than the last status, because Meta's webhooks can
// arrive out of order. A reply is any incoming message in the conversation after the send.
const recipientsSQL = `SELECT r.id, r.contact_id, u.first_name, COALESCE(u.last_name, '') AS last_name, r.wa_id,
	CASE
		WHEN r.status IN ('pending', 'sending') THEN 'pending'
		WHEN r.status = 'skipped' THEN 'skipped'
		WHEN r.status = 'failed' OR msg.status = 'failed' THEN 'failed'
		WHEN msg.meta->>'provider_read_at' IS NOT NULL THEN 'read'
		WHEN msg.meta->>'provider_delivered_at' IS NOT NULL THEN 'delivered'
		WHEN msg.status = 'sent' THEN 'sent'
		ELSE 'queued'
	END AS state,
	CASE WHEN r.status = 'queued' AND msg.status = 'failed'
		THEN COALESCE(msg.meta->>'provider_failure_reason', '') ELSE r.reason END AS reason,
	conv.uuid::text AS conversation_uuid, r.sent_at,
	msg.meta->>'provider_delivered_at' AS delivered_at, msg.meta->>'provider_read_at' AS read_at,
	(r.sent_at IS NOT NULL AND EXISTS (SELECT 1 FROM conversation_messages im
		WHERE im.conversation_id = r.conversation_id AND im.type = 'incoming' AND im.created_at > r.sent_at)) AS replied
FROM campaign_recipients r
JOIN users u ON u.id = r.contact_id
LEFT JOIN conversation_messages msg ON msg.id = r.message_id
LEFT JOIN conversations conv ON conv.id = r.conversation_id
WHERE r.campaign_id = $1`

// States lists the delivery states a report filters by.
var States = []string{models.StatePending, models.StateQueued, models.StateSent, models.StateDelivered,
	models.StateRead, models.StateFailed, models.StateSkipped}

// Stats counts a campaign's recipients by delivery state.
func (m *Manager) Stats(ctx context.Context, id int) (models.Stats, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	var rows []struct {
		State   string `db:"state"`
		Replied bool   `db:"replied"`
		Count   int    `db:"count"`
	}
	if err := m.db.SelectContext(ctx, &rows, `SELECT state, replied, count(*) AS count FROM (`+recipientsSQL+`) x
		GROUP BY state, replied`, id); err != nil {
		return models.Stats{}, m.internalError("error counting campaign recipients", err, "id", id)
	}
	var s models.Stats
	for _, r := range rows {
		s.Total += r.Count
		if r.Replied {
			s.Replied += r.Count
		}
		switch r.State {
		case models.StatePending:
			s.Pending += r.Count
		case models.StateQueued:
			s.Queued += r.Count
		case models.StateFailed:
			s.Failed += r.Count
		case models.StateSkipped:
			s.Skipped += r.Count
		case models.StateRead:
			s.Read += r.Count
			s.Delivered += r.Count
			s.Sent += r.Count
		case models.StateDelivered:
			s.Delivered += r.Count
			s.Sent += r.Count
		case models.StateSent:
			s.Sent += r.Count
		}
	}
	return s, nil
}

// ListRecipients returns one page of a campaign's recipients, optionally in one delivery state
// or, with "replied", those who answered.
func (m *Manager) ListRecipients(ctx context.Context, id int, state string, page, pageSize int) ([]models.Recipient, int, error) {
	if state != "" && state != "replied" && !slices.Contains(States, state) {
		return nil, 0, envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.badRequest"), nil)
	}
	page, pageSize = max(page, 1), min(max(pageSize, 1), 100)
	filter := ""
	args := []any{id}
	switch state {
	case "":
	case "replied":
		filter = " WHERE x.replied"
	default:
		filter = " WHERE x.state = $2"
		args = append(args, state)
	}
	args = append(args, pageSize, (page-1)*pageSize)
	n := len(args)
	query := `SELECT x.*, COUNT(*) OVER() AS total FROM (` + recipientsSQL + `) x` + filter +
		` ORDER BY x.id LIMIT $` + strconv.Itoa(n-1) + ` OFFSET $` + strconv.Itoa(n)
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	out := []models.Recipient{}
	if err := m.db.SelectContext(ctx, &out, query, args...); err != nil {
		return nil, 0, m.internalError("error listing campaign recipients", err, "id", id)
	}
	total := 0
	if len(out) > 0 {
		total = out[0].Total
	}
	return out, total, nil
}

// EachRecipient calls fn with every recipient of a campaign, in batches, for exports.
func (m *Manager) EachRecipient(ctx context.Context, id int, fn func([]models.Recipient) error) error {
	var lastID int64
	for {
		qctx, cancel := context.WithTimeout(ctx, queryTimeout)
		out := []models.Recipient{}
		err := m.db.SelectContext(qctx, &out, `SELECT x.*, 0 AS total FROM (`+recipientsSQL+` AND r.id > $2) x
			ORDER BY x.id LIMIT 2000`, id, lastID)
		cancel()
		if err != nil {
			return m.internalError("error exporting campaign recipients", err, "id", id)
		}
		if len(out) == 0 {
			return nil
		}
		if err := fn(out); err != nil {
			return err
		}
		lastID = out[len(out)-1].ID
		if len(out) < 2000 {
			return nil
		}
	}
}
