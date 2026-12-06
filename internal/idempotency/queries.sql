-- name: claim-key
-- Takes the key for a new request. A key whose first request died mid-way, or one past its retention, is taken over.
INSERT INTO api_idempotency_keys (user_id, idempotency_key, request_hash)
VALUES ($1, $2, $3)
ON CONFLICT (user_id, idempotency_key) DO UPDATE
SET request_hash = EXCLUDED.request_hash,
    status_code = NULL,
    content_type = NULL,
    response = NULL,
    created_at = NOW(),
    updated_at = NOW()
WHERE (api_idempotency_keys.status_code IS NULL AND api_idempotency_keys.updated_at < NOW() - $4::interval)
   OR api_idempotency_keys.created_at < NOW() - $5::interval
RETURNING id;

-- name: get-key
SELECT request_hash, status_code, COALESCE(content_type, '') AS content_type, COALESCE(response, ''::bytea) AS response
FROM api_idempotency_keys
WHERE user_id = $1 AND idempotency_key = $2;

-- name: complete-key
UPDATE api_idempotency_keys
SET status_code = $3, content_type = $4, response = $5, updated_at = NOW()
WHERE user_id = $1 AND idempotency_key = $2 AND status_code IS NULL;

-- name: release-key
DELETE FROM api_idempotency_keys
WHERE user_id = $1 AND idempotency_key = $2 AND status_code IS NULL;

-- name: delete-expired
DELETE FROM api_idempotency_keys WHERE created_at < NOW() - $1::interval;
