-- name: get-status
select id,
    created_at,
    name,
    category
from conversation_statuses
where id = $1;

-- name: get-all-statuses
select id,
    created_at,
    name,
    category
from conversation_statuses;

-- name: insert-status
INSERT into conversation_statuses(name, category) values ($1, $2) RETURNING *;

-- name: delete-status
DELETE from conversation_statuses where id = $1;

-- name: update-status
-- PostgreSQL runs events after the update, and a lock on the already updated row would find nothing.
WITH old AS (
    SELECT category FROM conversation_statuses WHERE id = $1
),
-- A new category resolves, reopens, pauses or resumes every conversation in the status, and reports count those events.
-- The change says nothing about how long the work took, so these resolutions carry no times.
events AS (
    INSERT INTO conversation_events (conversation_id, type, user_id, team_id, is_first)
    SELECT c.id,
        change.type,
        c.assigned_user_id, c.assigned_team_id,
        $3::conversation_status_category = 'resolved' AND NOT EXISTS (SELECT 1 FROM conversation_events e WHERE e.conversation_id = c.id AND e.type = 'resolved')
    FROM conversations c
    CROSS JOIN old
    -- Conversations that go from resolved to waiting reopen and then start a pause.
    CROSS JOIN LATERAL UNNEST(CASE
        WHEN $3::conversation_status_category = 'resolved' THEN ARRAY['resolved']
        WHEN old.category = 'resolved' AND $3::conversation_status_category = 'waiting' THEN ARRAY['reopened', 'paused']
        WHEN old.category = 'resolved' THEN ARRAY['reopened']
        WHEN $3::conversation_status_category = 'waiting' THEN ARRAY['paused']
        ELSE ARRAY['resumed']
    END) WITH ORDINALITY AS change(type, position)
    WHERE c.status_id = $1 AND old.category != $3::conversation_status_category
    ORDER BY c.id, change.position
)
UPDATE conversation_statuses SET name = $2, category = $3::conversation_status_category WHERE id = $1 RETURNING *;
