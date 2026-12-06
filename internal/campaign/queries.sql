-- name: get-campaigns
SELECT c.id, c.created_at, c.updated_at, c.name, c.inbox_id, i.name AS inbox_name, c.segment_id,
	s.name AS segment_name, c.template_id, t.name AS template_name, t.language AS template_language,
	c.template_params, c.status, c.consent_mode, c.rate_per_minute, c.scheduled_at, c.started_at,
	c.finished_at, c.audience_ready, c.created_by,
	NULLIF(TRIM(CONCAT(u.first_name, ' ', u.last_name)), '') AS created_by_name, c.last_error,
	COALESCE(r.recipients, 0) AS recipients, COALESCE(r.processed, 0) AS processed
FROM campaigns c
JOIN inboxes i ON i.id = c.inbox_id
LEFT JOIN contact_segments s ON s.id = c.segment_id
LEFT JOIN whatsapp_templates t ON t.id = c.template_id
LEFT JOIN users u ON u.id = c.created_by
LEFT JOIN LATERAL (
	-- Recipients skipped by a cancel still count, so a cancelled campaign shows how far it got.
	SELECT count(*) FILTER (WHERE status <> 'skipped' OR reason = 'cancelled') AS recipients,
		count(*) FILTER (WHERE status IN ('queued', 'failed')) AS processed
	FROM campaign_recipients WHERE campaign_id = c.id
) r ON TRUE
WHERE ($1 = 0 OR c.id = $1)
ORDER BY c.created_at DESC;

-- name: insert-campaign
INSERT INTO campaigns ("name", inbox_id, segment_id, template_id, template_params, consent_mode, rate_per_minute, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING id;

-- name: update-campaign
UPDATE campaigns SET "name" = $2, inbox_id = $3, segment_id = $4, template_id = $5, template_params = $6,
	consent_mode = $7, rate_per_minute = $8, last_error = '', updated_at = now()
WHERE id = $1 AND status = 'draft';

-- name: delete-campaign
DELETE FROM campaigns WHERE id = $1 AND status IN ('draft', 'completed', 'cancelled');

-- name: schedule-campaign
UPDATE campaigns SET status = 'scheduled', scheduled_at = $2, last_error = '', updated_at = now()
WHERE id = $1 AND status = 'draft';

-- name: unschedule-campaign
UPDATE campaigns SET status = 'draft', scheduled_at = NULL, updated_at = now()
WHERE id = $1 AND status = 'scheduled';

-- name: pause-campaign
-- $2 is the reason, empty when an agent pauses it.
UPDATE campaigns SET status = 'paused', last_error = $2, updated_at = now()
WHERE id = $1 AND status = 'running';

-- name: resume-campaign
UPDATE campaigns SET status = 'running', next_send_at = now(), last_error = '', updated_at = now()
WHERE id = $1 AND status = 'paused';

-- name: cancel-campaign
UPDATE campaigns SET status = 'cancelled', finished_at = now(), updated_at = now()
WHERE id = $1 AND status IN ('scheduled', 'running', 'paused');

-- name: skip-pending-recipients
UPDATE campaign_recipients SET status = 'skipped', reason = $2, updated_at = now()
WHERE campaign_id = $1 AND status = 'pending';

-- name: start-due-campaigns
UPDATE campaigns SET status = 'running', started_at = COALESCE(started_at, now()), next_send_at = now(), updated_at = now()
WHERE status = 'scheduled' AND scheduled_at <= now()
RETURNING id;

-- name: get-campaigns-without-audience
SELECT c.id, s.rules, c.consent_mode
FROM campaigns c LEFT JOIN contact_segments s ON s.id = c.segment_id
WHERE c.status = 'running' AND NOT c.audience_ready;

-- name: set-audience-ready
UPDATE campaigns SET audience_ready = TRUE, updated_at = now() WHERE id = $1;

-- name: get-due-campaigns
SELECT id FROM campaigns WHERE status = 'running' AND audience_ready AND next_send_at <= now() ORDER BY id;

-- name: claim-send-slot
-- Moves next_send_at one batch ahead and returns the batch size: a second's worth of the rate.
-- The UPDATE makes the claim atomic, so several instances share the pace.
UPDATE campaigns SET
	next_send_at = GREATEST(next_send_at, now() - interval '2 seconds')
		+ make_interval(secs => 60.0 * GREATEST(1, CEIL(rate_per_minute / 60.0)) / rate_per_minute)
WHERE id = $1 AND status = 'running' AND audience_ready AND next_send_at <= now()
RETURNING GREATEST(1, CEIL(rate_per_minute / 60.0))::int;

-- name: claim-recipients
UPDATE campaign_recipients SET status = 'sending', updated_at = now()
WHERE id IN (
	SELECT id FROM campaign_recipients
	WHERE campaign_id = $1 AND status = 'pending'
	ORDER BY id LIMIT $2
	FOR UPDATE SKIP LOCKED
)
RETURNING id, contact_id, wa_id;

-- name: mark-recipient-queued
UPDATE campaign_recipients SET status = 'queued', conversation_id = $2, message_id = $3, sent_at = now(), reason = '', updated_at = now()
WHERE id = $1;

-- name: mark-recipient
UPDATE campaign_recipients SET status = $2, reason = LEFT($3, 1000), updated_at = now()
WHERE id = $1;

-- name: release-recipient
UPDATE campaign_recipients SET status = 'pending', updated_at = now() WHERE id = $1 AND status = 'sending';

-- name: finish-campaign-if-done
UPDATE campaigns SET status = 'completed', finished_at = now(), updated_at = now()
WHERE id = $1 AND status = 'running' AND audience_ready
	AND NOT EXISTS (SELECT 1 FROM campaign_recipients WHERE campaign_id = $1 AND status IN ('pending', 'sending'));

-- name: fail-stale-sends
-- A recipient left in sending by a stopped instance may or may not have got the message, so it
-- is marked failed rather than sent twice.
UPDATE campaign_recipients SET status = 'failed', reason = 'interrupted', updated_at = now()
WHERE status = 'sending' AND updated_at < now() - interval '10 minutes';

-- name: get-contact
SELECT u.id, u.first_name, COALESCE(u.last_name, '') AS last_name, COALESCE(u.email, '') AS email,
	COALESCE(u.country, '') AS country, u.marketing_consent,
	(u.deleted_at IS NULL AND u.enabled) AS available, COALESCE(u.custom_attributes, '{}'::jsonb) AS custom_attributes
FROM users u WHERE u.id = $1;

-- name: get-recent-conversation
-- The conversation a campaign message went to in the last 7 days, so the contact's reply lands
-- next to it even when the inbox does not reopen resolved conversations.
SELECT conv.id, conv.uuid
FROM campaign_recipients r
JOIN conversations conv ON conv.id = r.conversation_id
WHERE r.contact_id = $1 AND conv.inbox_id = $2 AND r.status = 'queued'
	AND r.sent_at >= now() - interval '7 days'
ORDER BY r.sent_at DESC
LIMIT 1;
