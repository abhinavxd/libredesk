-- name: get-teams
SELECT id, created_at, updated_at, name, emoji, conversation_assignment_type, max_auto_assigned_conversations, skip_offline_agents, business_hours_id, sla_policy_id, timezone from teams order by updated_at desc;

-- name: get-teams-compact
SELECT id, name, emoji from teams where ($1 = '' or name ilike $4 ESCAPE '\') order by name limit NULLIF($2, 0) offset $3;

-- name: get-teams-compact-by-ids
SELECT id, name, emoji from teams where id = ANY($1) order by name;

-- name: get-user-teams
SELECT id, created_at, updated_at, name, emoji, conversation_assignment_type, max_auto_assigned_conversations, skip_offline_agents, business_hours_id, sla_policy_id, timezone from teams WHERE id IN (SELECT team_id FROM team_members WHERE user_id = $1) order by updated_at desc;

-- name: get-team
SELECT id, created_at, updated_at, name, emoji, conversation_assignment_type, max_auto_assigned_conversations, skip_offline_agents, business_hours_id, sla_policy_id, timezone from teams where id = $1;

-- name: get-team-members
SELECT u.id, t.id as team_id, u.availability_status,
    ARRAY(
        SELECT DISTINCT p
        FROM user_roles ur
        JOIN roles r ON r.id = ur.role_id
        CROSS JOIN LATERAL unnest(r.permissions) AS p
        WHERE ur.user_id = u.id
    ) AS permissions
FROM users u
JOIN team_members tm ON tm.user_id = u.id
JOIN teams t ON t.id = tm.team_id
WHERE t.id = $1 AND u.deleted_at IS NULL AND u.type = 'agent' AND u.enabled = true;

-- name: insert-team
INSERT INTO teams (name, timezone, conversation_assignment_type, business_hours_id, sla_policy_id, emoji, max_auto_assigned_conversations, skip_offline_agents) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING *;

-- name: update-team
UPDATE teams set name = $2, timezone = $3, conversation_assignment_type = $4, business_hours_id = $5, sla_policy_id = $6, emoji = $7, max_auto_assigned_conversations = $8, skip_offline_agents = $9, updated_at = now() where id = $1 RETURNING *;

-- name: upsert-user-teams
WITH selected_teams AS (
    SELECT id, name, emoji FROM teams WHERE name = ANY($2)
),
delete_old_teams AS (
    DELETE FROM team_members
    WHERE user_id = $1 AND team_id NOT IN (SELECT id FROM selected_teams)
),
insert_new_teams AS (
    INSERT INTO team_members (user_id, team_id)
    SELECT $1, id FROM selected_teams
    ON CONFLICT DO NOTHING
)
SELECT id, name, emoji FROM selected_teams;

-- name: delete-team
-- Past events keep the deleted team, so every conversation it held needs one that says it has no team now.
WITH unassigned AS (
    INSERT INTO conversation_events (conversation_id, type, user_id)
    SELECT id, 'assigned', assigned_user_id FROM conversations WHERE assigned_team_id = $1
)
DELETE FROM teams where id = $1;

-- name: user-belongs-to-team
SELECT EXISTS(SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2);