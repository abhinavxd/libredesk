-- name: get-webhooks-compact
SELECT id, name FROM webhooks ORDER BY name;

-- name: get-all-webhooks
SELECT
    id,
    created_at,
    updated_at,
    name,
    url,
    events,
    secret,
    is_active
FROM
    webhooks
ORDER BY created_at DESC;

-- name: get-webhook
SELECT
    id,
    created_at,
    updated_at,
    name,
    url,
    events,
    secret,
    is_active
FROM
    webhooks
WHERE
    id = $1;

-- name: get-webhook-secret
SELECT
    secret
FROM
    webhooks
WHERE
    id = $1;

-- name: get-active-webhooks
SELECT
    id,
    created_at,
    updated_at,
    name,
    url,
    events,
    secret,
    is_active
FROM
    webhooks
WHERE
    is_active = true
ORDER BY created_at DESC;

-- name: get-webhooks-by-event
SELECT
    id,
    created_at,
    updated_at,
    name,
    url,
    events,
    secret,
    is_active
FROM
    webhooks
WHERE
    is_active = true AND
    $1 = ANY(events);

-- name: insert-webhook
INSERT INTO
    webhooks (name, url, events, secret, is_active)
VALUES
    ($1, $2, $3, $4, $5)
RETURNING *;

-- name: update-webhook
UPDATE
    webhooks
SET
    name = $2,
    url = $3,
    events = $4,
    secret = $5,
    is_active = $6,
    updated_at = NOW()
WHERE
    id = $1
RETURNING *;

-- name: delete-webhook
DELETE FROM
    webhooks
WHERE
    id = $1;

-- name: toggle-webhook
UPDATE
    webhooks
SET
    is_active = NOT is_active,
    updated_at = NOW()
WHERE
    id = $1
RETURNING *;

-- name: enqueue-event-deliveries
-- Fans an event out to every active webhook subscribed to it.
INSERT INTO webhook_deliveries (webhook_id, event, body)
SELECT id, $1, $2 FROM webhooks
WHERE is_active = true AND $1 = ANY(events::TEXT[])
RETURNING id;

-- name: enqueue-webhook-delivery
-- Queues an event for one webhook, whatever events it subscribes to.
INSERT INTO webhook_deliveries (webhook_id, event, body)
SELECT id, $2, $3 FROM webhooks
WHERE id = $1 AND is_active = true
RETURNING id;

-- name: claim-due-deliveries
-- Locks up to $1 due deliveries for $2 seconds and counts the attempt. SKIP LOCKED lets several instances claim in parallel.
WITH due AS (
    SELECT id FROM webhook_deliveries
    WHERE status = 'pending'
      AND next_attempt_at <= NOW()
      AND (locked_until IS NULL OR locked_until < NOW())
    ORDER BY next_attempt_at, id
    LIMIT $1
    FOR UPDATE SKIP LOCKED
)
UPDATE webhook_deliveries d
SET locked_until = NOW() + make_interval(secs => $2),
    attempts = d.attempts + 1,
    updated_at = NOW()
FROM due
WHERE d.id = due.id
RETURNING d.id, d.uuid, d.webhook_id, d.event, d.body, d.attempts, d.webhook_updated_at;

-- name: mark-delivery-delivered
UPDATE webhook_deliveries
SET status = 'delivered',
    delivered_at = NOW(),
    locked_until = NULL,
    last_status_code = $2,
    last_error = '',
    last_response = $3,
    webhook_updated_at = $4,
    updated_at = NOW()
WHERE id = $1;

-- name: mark-delivery-retry
UPDATE webhook_deliveries
SET next_attempt_at = NOW() + make_interval(secs => $2),
    locked_until = NULL,
    last_status_code = $3,
    last_error = $4,
    last_response = $5,
    webhook_updated_at = $6,
    updated_at = NOW()
WHERE id = $1;

-- name: mark-delivery-failed
UPDATE webhook_deliveries
SET status = 'failed',
    locked_until = NULL,
    last_status_code = $2,
    last_error = $3,
    last_response = $4,
    updated_at = NOW()
WHERE id = $1;

-- name: mark-delivery-cancelled
UPDATE webhook_deliveries
SET status = 'cancelled',
    locked_until = NULL,
    last_error = $2,
    updated_at = NOW()
WHERE id = $1;

-- name: get-webhook-deliveries
SELECT
    COUNT(*) OVER() AS total,
    id,
    uuid,
    created_at,
    updated_at,
    webhook_id,
    event,
    body,
    status,
    attempts,
    next_attempt_at,
    last_status_code,
    last_error,
    last_response,
    delivered_at
FROM webhook_deliveries
WHERE webhook_id = $1
  AND ($2 = '' OR status::TEXT = $2)
ORDER BY created_at DESC, id DESC
LIMIT $3 OFFSET $4;

-- name: retry-webhook-delivery
-- Re-queues a finished delivery for a fresh round of attempts.
UPDATE webhook_deliveries
SET status = 'pending',
    attempts = 0,
    next_attempt_at = NOW(),
    locked_until = NULL,
    webhook_updated_at = NULL,
    updated_at = NOW()
WHERE id = $1 AND webhook_id = $2 AND status <> 'pending'
RETURNING id;

-- name: delete-old-deliveries
DELETE FROM webhook_deliveries
WHERE id IN (
    SELECT id FROM webhook_deliveries
    WHERE status <> 'pending' AND updated_at < NOW() - make_interval(secs => $1)
    LIMIT $2
);

-- name: count-deliveries-by-status
-- Pending deliveries, plus those that failed in the last day.
SELECT 'pending' AS status, COUNT(*) AS count FROM webhook_deliveries WHERE status = 'pending'
UNION ALL
SELECT 'failed', COUNT(*) FROM webhook_deliveries WHERE status = 'failed' AND updated_at > NOW() - INTERVAL '1 day';
