-- name: insert
INSERT INTO csat_responses (conversation_id, assigned_user_id, assigned_team_id)
SELECT id, assigned_user_id, assigned_team_id FROM conversations
WHERE id = $1 AND NOT EXISTS (SELECT 1 FROM csat_responses WHERE conversation_id = $1)
RETURNING uuid;

-- name: get
SELECT id,
    uuid,
    created_at,
    updated_at,
    conversation_id,
    rating,
    feedback,
    meta,
    response_timestamp
FROM csat_responses
WHERE uuid = $1;

-- name: update
UPDATE csat_responses
SET rating = $2,
    feedback = $3,
    meta = COALESCE($4::jsonb, '{}'),
    response_timestamp = NOW()
WHERE uuid = $1 AND response_timestamp IS NULL;
