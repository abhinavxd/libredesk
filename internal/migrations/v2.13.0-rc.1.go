package migrations

import (
	"fmt"
	"strconv"
	"time"

	businesshours "github.com/abhinavxd/libredesk/internal/business_hours"
	bmodels "github.com/abhinavxd/libredesk/internal/business_hours/models"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
)

const businessSecondsBatchSize = 10000

// V2_13_0_RC1 adds the conversation event log that reports read and fills it from existing messages and conversations.
func V2_13_0_RC1(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS conversation_events (
			id BIGSERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			conversation_id BIGINT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE ON UPDATE CASCADE,
			type TEXT NOT NULL,
			user_id BIGINT REFERENCES users(id) ON DELETE SET NULL ON UPDATE CASCADE,
			-- Reports keep the work of a deleted team, so this has no foreign key.
			team_id INT NULL,
			actor_id BIGINT REFERENCES users(id) ON DELETE SET NULL ON UPDATE CASCADE,
			is_first BOOLEAN NOT NULL DEFAULT FALSE,
			seconds INT NULL,
			business_seconds INT NULL,
			held_seconds INT NULL,
			held_business_seconds INT NULL,
			paused_seconds INT NULL,
			paused_business_seconds INT NULL,
			CONSTRAINT constraint_conversation_events_on_type CHECK (type IN ('replied', 'assigned', 'resolved', 'reopened', 'paused', 'resumed'))
		);
		ALTER TABLE csat_responses ADD COLUMN IF NOT EXISTS assigned_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL ON UPDATE CASCADE;
		ALTER TABLE csat_responses ADD COLUMN IF NOT EXISTS assigned_team_id INT NULL;
		CREATE TABLE IF NOT EXISTS agent_availability_events (
			id BIGSERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE CASCADE,
			status user_availability_status NOT NULL
		);
		CREATE INDEX IF NOT EXISTS index_agent_availability_events_on_user_id_and_created_at ON agent_availability_events (user_id, created_at);

		-- Online time counts from the upgrade, so agents online right now need a starting point.
		INSERT INTO agent_availability_events (user_id, status)
		SELECT u.id, u.availability_status FROM users u
		WHERE u.type = 'agent' AND u.availability_status != 'offline' AND NOT EXISTS (SELECT 1 FROM agent_availability_events e WHERE e.user_id = u.id);

		CREATE INDEX IF NOT EXISTS index_csat_responses_on_response_timestamp ON csat_responses(response_timestamp) WHERE response_timestamp IS NOT NULL;

		CREATE TABLE IF NOT EXISTS saved_reports (
			id SERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			name TEXT NOT NULL,
			-- Written like the filters in a report page's link, such as {"range": "last7", "teams": "3"}.
			filters JSONB NOT NULL DEFAULT '{}',
			cards JSONB NOT NULL DEFAULT '[]',
			visibility view_visibility NOT NULL DEFAULT 'user',
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE CASCADE,
			team_id INT REFERENCES teams(id) ON DELETE CASCADE ON UPDATE CASCADE,
			CONSTRAINT constraint_saved_reports_on_name CHECK (length(name) <= 140),
			CONSTRAINT constraint_saved_reports_on_team_id CHECK (visibility != 'team' OR team_id IS NOT NULL)
		);
		CREATE INDEX IF NOT EXISTS index_saved_reports_on_user_id ON saved_reports (user_id);
		CREATE INDEX IF NOT EXISTS index_saved_reports_on_team_id ON saved_reports (team_id);

		CREATE TABLE IF NOT EXISTS report_schedules (
			id SERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			report_id INT NOT NULL REFERENCES saved_reports(id) ON DELETE CASCADE ON UPDATE CASCADE,
			frequency TEXT NOT NULL,
			-- 1 is Monday. Weekly emails use weekday, and monthly ones month_day or the month's last day when it is shorter.
			weekday INT NOT NULL DEFAULT 1,
			month_day INT NOT NULL DEFAULT 1,
			hour INT NOT NULL DEFAULT 9,
			recipient_ids BIGINT[] NOT NULL DEFAULT '{}',
			with_summary BOOLEAN NOT NULL DEFAULT FALSE,
			next_run_at TIMESTAMPTZ NOT NULL,
			last_run_at TIMESTAMPTZ NULL,
			last_error TEXT NOT NULL DEFAULT '',
			CONSTRAINT constraint_report_schedules_on_report_id UNIQUE (report_id),
			CONSTRAINT constraint_report_schedules_on_frequency CHECK (frequency IN ('daily', 'weekly', 'monthly'))
		);
		CREATE INDEX IF NOT EXISTS index_report_schedules_on_next_run_at ON report_schedules (next_run_at);

		CREATE TABLE IF NOT EXISTS report_chats (
			id BIGSERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE CASCADE,
			title TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS index_report_chats_on_user_id_and_updated_at ON report_chats (user_id, updated_at);

		CREATE TABLE IF NOT EXISTS report_chat_messages (
			id BIGSERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			chat_id BIGINT NOT NULL REFERENCES report_chats(id) ON DELETE CASCADE ON UPDATE CASCADE,
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			-- Charts shown with an answer, and the reports it read its numbers from.
			cards JSONB NOT NULL DEFAULT '[]',
			sources JSONB NOT NULL DEFAULT '[]',
			CONSTRAINT constraint_report_chat_messages_on_role CHECK (role IN ('user', 'assistant'))
		);
		CREATE INDEX IF NOT EXISTS index_report_chat_messages_on_chat_id ON report_chat_messages (chat_id, id);

		-- Reports keep the events of a deleted assistant.
		ALTER TABLE ai_agent_events ALTER COLUMN assistant_id DROP NOT NULL;
		ALTER TABLE ai_agent_events DROP CONSTRAINT IF EXISTS ai_agent_events_assistant_id_fkey;
		ALTER TABLE ai_agent_events ADD CONSTRAINT ai_agent_events_assistant_id_fkey FOREIGN KEY (assistant_id) REFERENCES ai_assistants(id) ON DELETE SET NULL;
	`); err != nil {
		return err
	}

	var filled bool
	if err := tx.Get(&filled, `SELECT EXISTS (SELECT 1 FROM conversation_events)`); err != nil {
		return err
	}
	if !filled {
		if err := backfillConversationEvents(tx); err != nil {
			return err
		}
	}

	// The backfill adds the conversation index itself. The others come last so it does not maintain them row by row.
	if _, err := tx.Exec(`
		CREATE INDEX IF NOT EXISTS index_conversation_events_on_type_and_created_at ON conversation_events (type, created_at);
		CREATE INDEX IF NOT EXISTS index_conversation_events_on_conversation_id_and_type ON conversation_events (conversation_id, type, created_at);
		CREATE INDEX IF NOT EXISTS index_conversation_events_on_user_id_and_created_at ON conversation_events (user_id, created_at);
		-- Deleting a user looks for the rows that name them, which would otherwise read both tables in full.
		CREATE INDEX IF NOT EXISTS index_conversation_events_on_actor_id ON conversation_events (actor_id) WHERE actor_id IS NOT NULL;
		CREATE INDEX IF NOT EXISTS index_csat_responses_on_assigned_user_id ON csat_responses(assigned_user_id) WHERE assigned_user_id IS NOT NULL;
		-- Reports would run on outdated row counts until autovacuum gets to the new rows.
		ANALYZE conversation_events;
	`); err != nil {
		return err
	}
	return tx.Commit()
}

// backfillConversationEvents rebuilds past events from the activity messages every status and assignee change has always written.
func backfillConversationEvents(tx *sqlx.Tx) error {
	for _, query := range []string{
		// An activity names the new agent or team in text, so an agent is matched by name when only one has it. The last change always led to the current assignee.
		// A new team removes the agent and an AI handoff removes the assistant, and neither writes an activity for it.
		`WITH agents AS (
			SELECT REGEXP_REPLACE(TRIM(CONCAT(first_name, ' ', last_name)), '\s+', ' ', 'g') AS name, MIN(id) AS id
			FROM users WHERE type IN ('agent', 'ai_assistant') GROUP BY 1 HAVING COUNT(*) = 1
		),
		log AS (
			SELECT m.conversation_id, m.created_at AS at, m.id AS position, m.sender_id AS actor_id,
				CASE WHEN m.content LIKE 'Assigned to % team by %' THEN 'team' WHEN m.content LIKE '% self-assigned this conversation' THEN 'self'
					WHEN m.content LIKE 'Assigned to %' THEN 'agent' ELSE 'removed' END AS kind,
				REGEXP_REPLACE(TRIM(COALESCE(SUBSTRING(m.content FROM '^Assigned to (.*) team by '), SUBSTRING(m.content FROM '^Assigned to (.*) by '))), '\s+', ' ', 'g') AS name
			FROM conversation_messages m
			WHERE m.type = 'activity' AND (
				m.content LIKE 'Assigned to %' OR m.content LIKE '% self-assigned this conversation'
				OR m.content LIKE '% unassigned themselves' OR m.content LIKE '% removed %as assignee'
			)
			UNION ALL
			SELECT conversation_id, created_at, 9223372036854775807, NULL, 'handoff', NULL FROM ai_agent_events WHERE type = 'handoff'
		),
		named AS (
			SELECT l.*, t.id AS team_id, a.id AS agent_id,
				COUNT(*) FILTER (WHERE l.kind = 'team') OVER steps AS team_changes,
				COUNT(*) FILTER (WHERE l.kind = 'team') OVER (PARTITION BY l.conversation_id) AS all_team_changes,
				LEAD(l.position) OVER steps IS NULL AS is_last
			FROM log l
			LEFT JOIN teams t ON l.kind = 'team' AND REGEXP_REPLACE(TRIM(t.name), '\s+', ' ', 'g') = l.name
			LEFT JOIN agents a ON l.kind = 'agent' AND a.name = l.name
			WINDOW steps AS (PARTITION BY l.conversation_id ORDER BY l.at, l.position)
		),
		-- Each row takes the team of the last team change before it.
		teamed AS (
			SELECT n.conversation_id, n.at, n.position, n.actor_id, n.kind, n.agent_id, n.is_last, c.assigned_user_id,
				CASE WHEN n.team_changes = 0 AND n.all_team_changes > 0 THEN NULL
					ELSE COALESCE(MAX(n.team_id) OVER (PARTITION BY n.conversation_id, n.team_changes), CASE WHEN n.team_changes = n.all_team_changes THEN c.assigned_team_id END) END AS team_id
			FROM named n
			JOIN conversations c ON c.id = n.conversation_id
		),
		-- A change to an agent whose name nobody or several people have is left out, unless it led to the current assignee.
		steps AS (
			SELECT t.*,
				CASE t.kind WHEN 'team' THEN t.team_id IS DISTINCT FROM LAG(t.team_id) OVER steps WHEN 'agent' THEN t.agent_id IS NOT NULL OR t.is_last WHEN 'handoff' THEN FALSE ELSE TRUE END AS sets_user,
				CASE t.kind WHEN 'self' THEN t.actor_id WHEN 'agent' THEN COALESCE(t.agent_id, t.assigned_user_id) END AS new_user_id
			FROM teamed t
			WINDOW steps AS (PARTITION BY t.conversation_id ORDER BY t.at, t.position)
		),
		numbered AS (
			SELECT s.*, COUNT(*) FILTER (WHERE s.sets_user) OVER (PARTITION BY s.conversation_id ORDER BY s.at, s.position) AS user_changes FROM steps s
		),
		held AS (
			SELECT n.conversation_id, n.at, n.position, n.actor_id, n.team_id,
				MAX(n.new_user_id) FILTER (WHERE n.sets_user) OVER (PARTITION BY n.conversation_id, n.user_changes) AS holder_id,
				COUNT(*) FILTER (WHERE n.kind = 'handoff') OVER (PARTITION BY n.conversation_id, n.user_changes ORDER BY n.at, n.position) > 0 AS is_handed_off
			FROM numbered n
		),
		-- A person who took over before the handoff was recorded keeps the conversation.
		owners AS (
			SELECT h.*, CASE WHEN h.is_handed_off AND a.id IS NOT NULL THEN NULL ELSE h.holder_id END AS user_id
			FROM held h
			LEFT JOIN users a ON a.id = h.holder_id AND a.type = 'ai_assistant'
		),
		changes AS (
			SELECT h.*, LAG(h.position) OVER steps IS NULL AS is_start, LAG(h.user_id) OVER steps AS last_user_id, LAG(h.team_id) OVER steps AS last_team_id
			FROM owners h
			WINDOW steps AS (PARTITION BY h.conversation_id ORDER BY h.at, h.position)
		)
		INSERT INTO conversation_events (created_at, conversation_id, type, user_id, team_id, actor_id)
		SELECT h.at, h.conversation_id, 'assigned', h.user_id, h.team_id, h.actor_id
		FROM changes h
		WHERE h.is_start OR (h.user_id, h.team_id) IS DISTINCT FROM (h.last_user_id, h.last_team_id)
		ORDER BY h.at, h.position`,
		`CREATE INDEX IF NOT EXISTS index_conversation_events_on_conversation_id_and_type ON conversation_events (conversation_id, type, created_at)`,
		`ANALYZE conversation_events`,
		// Every conversation ends on its current assignee, also when no activity recorded the last change.
		`INSERT INTO conversation_events (created_at, conversation_id, type, user_id, team_id)
		SELECT CASE WHEN last.id IS NULL THEN c.created_at ELSE NOW() END, c.id, 'assigned', c.assigned_user_id, c.assigned_team_id
		FROM conversations c
		LEFT JOIN LATERAL (
			SELECT e.id, e.user_id, e.team_id FROM conversation_events e
			WHERE e.conversation_id = c.id AND e.type = 'assigned' ORDER BY e.created_at DESC, e.id DESC LIMIT 1
		) last ON TRUE
		WHERE (c.assigned_user_id, c.assigned_team_id) IS DISTINCT FROM (last.user_id, last.team_id)`,
		// The first agent's wait starts at the AI handoff if there was one.
		`UPDATE conversation_events e SET is_first = TRUE, seconds = GREATEST(EXTRACT(EPOCH FROM e.created_at - GREATEST(c.created_at, h.at)), 0)::INT
		FROM (
			SELECT DISTINCT ON (e.conversation_id) e.id, e.conversation_id, e.created_at
			FROM conversation_events e JOIN users u ON u.id = e.user_id
			WHERE e.type = 'assigned' AND u.type = 'agent' ORDER BY e.conversation_id, e.created_at, e.id
		) first
		JOIN conversations c ON c.id = first.conversation_id
		LEFT JOIN LATERAL (
			SELECT MAX(a.created_at) AS at FROM ai_agent_events a
			WHERE a.conversation_id = first.conversation_id AND a.type = 'handoff' AND a.created_at <= first.created_at
		) h ON TRUE
		-- A row without an actor stands in for a missing activity, so its time says nothing about the wait.
		WHERE e.id = first.id AND e.actor_id IS NOT NULL`,
		// A status counts as resolved by the category it has now. A conversation whose activities end elsewhere gets one more change to its current status.
		`WITH log AS (
			SELECT m.conversation_id, m.created_at AS at, m.id AS position, m.sender_id AS actor_id, s.category = 'resolved' AS is_resolved
			FROM conversation_messages m
			JOIN conversation_statuses s ON s.name = SUBSTRING(m.content FROM ' marked the conversation as (.*)$')
			WHERE m.type = 'activity' AND m.content LIKE '% marked the conversation as %'
		),
		last AS (
			SELECT DISTINCT ON (conversation_id) conversation_id, at, is_resolved FROM log ORDER BY conversation_id, at DESC, position DESC
		),
		states AS (
			SELECT * FROM log
			UNION ALL
			SELECT c.id, CASE WHEN s.category = 'resolved' THEN GREATEST(COALESCE(c.last_resolved_at, c.resolved_at, c.updated_at), last.at) ELSE NOW() END,
				9223372036854775807, NULL, s.category = 'resolved'
			FROM conversations c
			JOIN conversation_statuses s ON s.id = c.status_id
			LEFT JOIN last ON last.conversation_id = c.id
			WHERE (s.category = 'resolved') != COALESCE(last.is_resolved, FALSE)
		),
		changes AS (
			SELECT *, LAG(is_resolved, 1, FALSE) OVER (PARTITION BY conversation_id ORDER BY at, position) AS was_resolved FROM states
		)
		INSERT INTO conversation_events (created_at, conversation_id, type, user_id, team_id, actor_id, is_first, seconds, held_seconds)
		SELECT h.at, h.conversation_id, CASE WHEN h.is_resolved THEN 'resolved' ELSE 'reopened' END,
			COALESCE(owner.user_id, CASE WHEN h.is_resolved THEN actor.id END), owner.team_id, h.actor_id,
			h.is_resolved AND ROW_NUMBER() OVER (PARTITION BY h.conversation_id, h.is_resolved ORDER BY h.at, h.position) = 1,
			CASE WHEN h.is_resolved THEN GREATEST(EXTRACT(EPOCH FROM h.at - c.created_at), 0)::INT END,
			CASE WHEN h.is_resolved AND owner.user_id IS NOT NULL THEN EXTRACT(EPOCH FROM h.at - owner.created_at)::INT END
		FROM changes h
		JOIN conversations c ON c.id = h.conversation_id
		LEFT JOIN users actor ON actor.id = h.actor_id AND actor.type IN ('agent', 'ai_assistant') AND actor.email IS DISTINCT FROM 'System'
		LEFT JOIN LATERAL (
			SELECT o.created_at, o.user_id, o.team_id FROM conversation_events o
			WHERE o.conversation_id = h.conversation_id AND o.type = 'assigned' AND o.created_at <= h.at ORDER BY o.created_at DESC, o.id DESC LIMIT 1
		) owner ON TRUE
		WHERE h.is_resolved != h.was_resolved
		ORDER BY h.at, h.position`,
		// Each reply ends a wait, so the replies before a row tell which wait it belongs to. A wait left open by a resolution moves up to the last reopen.
		`WITH marks AS (
			SELECT m.conversation_id, m.created_at AS at, m.id AS position, m.sender_id,
				CASE WHEN m.type = 'incoming' THEN 'customer' WHEN u.type = 'agent' THEN 'agent' ELSE 'assistant' END AS kind
			FROM conversation_messages m
			JOIN users u ON u.id = m.sender_id
			WHERE NOT m.private
			  AND (m.type = 'incoming' OR (
				m.type = 'outgoing' AND m.status = 'sent'
				AND (u.type = 'ai_assistant' OR (u.type = 'agent' AND u.email IS DISTINCT FROM 'System'))
				AND NOT COALESCE((m.meta->>'is_automated')::BOOLEAN, FALSE)
				AND NOT COALESCE((m.meta->>'is_csat')::BOOLEAN, FALSE)
				AND NOT COALESCE((m.meta->>'continuity_email')::BOOLEAN, FALSE)
				-- A campaign's opening message is stored as sent by an agent.
				AND m.meta->>'campaign_id' IS NULL
			  ))
			UNION ALL
			SELECT conversation_id, created_at, 0, NULL, 'handoff' FROM ai_agent_events WHERE type = 'handoff'
			UNION ALL
			SELECT conversation_id, created_at, 0, NULL, 'reopened' FROM conversation_events WHERE type = 'reopened'
		),
		numbered AS (
			SELECT *, COUNT(*) FILTER (WHERE kind IN ('agent', 'assistant')) OVER (
				PARTITION BY conversation_id ORDER BY at, position ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING
			) AS wait
			FROM marks
		),
		waits AS (
			SELECT *,
				CASE WHEN COUNT(*) FILTER (WHERE kind IN ('customer', 'handoff')) OVER w > 0 THEN GREATEST(
					MIN(at) FILTER (WHERE kind IN ('customer', 'handoff')) OVER w, MAX(at) FILTER (WHERE kind = 'reopened') OVER w
				) END AS started_at
			FROM numbered
			WINDOW w AS (PARTITION BY conversation_id, wait)
		)
		INSERT INTO conversation_events (created_at, conversation_id, type, user_id, team_id, is_first, seconds, held_seconds)
		SELECT w.at, w.conversation_id, 'replied', w.sender_id, owner.team_id,
			-- The first reply is the first one a customer waited for.
			w.started_at IS NOT NULL AND ROW_NUMBER() OVER (PARTITION BY w.conversation_id, w.started_at IS NOT NULL ORDER BY w.at, w.position) = 1,
			EXTRACT(EPOCH FROM w.at - w.started_at)::INT,
			CASE WHEN w.started_at IS NOT NULL AND owner.user_id = w.sender_id THEN EXTRACT(EPOCH FROM w.at - GREATEST(w.started_at, owner.created_at))::INT END
		FROM waits w
		LEFT JOIN LATERAL (
			SELECT o.created_at, o.user_id, o.team_id FROM conversation_events o
			WHERE o.conversation_id = w.conversation_id AND o.type = 'assigned' AND o.created_at <= w.at ORDER BY o.created_at DESC, o.id DESC LIMIT 1
		) owner ON TRUE
		WHERE w.kind = 'agent'
		ORDER BY w.at`,
		// A timer that ends a snooze writes no activity, so only the snoozes still running are known.
		`INSERT INTO conversation_events (created_at, conversation_id, type, user_id, team_id)
		SELECT COALESCE((
			SELECT MAX(m.created_at) FROM conversation_messages m
			WHERE m.conversation_id = c.id AND m.type = 'activity' AND m.content LIKE '% marked the conversation as ' || s.name
		), NOW()), c.id, 'paused', c.assigned_user_id, c.assigned_team_id
		FROM conversations c
		JOIN conversation_statuses s ON s.id = c.status_id
		WHERE s.category = 'waiting'`,
		`UPDATE csat_responses r SET assigned_user_id = held.user_id, assigned_team_id = held.team_id
		FROM (
			SELECT s.id, owner.user_id, owner.team_id
			FROM csat_responses s
			LEFT JOIN LATERAL (
				SELECT o.user_id, o.team_id FROM conversation_events o
				WHERE o.conversation_id = s.conversation_id AND o.type = 'assigned' AND o.created_at <= s.created_at ORDER BY o.created_at DESC, o.id DESC LIMIT 1
			) owner ON TRUE
		) held
		WHERE held.id = r.id`,
	} {
		if _, err := tx.Exec(query); err != nil {
			return fmt.Errorf("filling conversation events: %w", err)
		}
	}
	return backfillBusinessSeconds(tx)
}

// backfillBusinessSeconds fills working time using each team's current schedule. Rows stay NULL when no schedule is set up.
func backfillBusinessSeconds(tx *sqlx.Tx) error {
	schedules, err := loadSchedules(tx)
	if err != nil {
		return err
	}
	for lastID := int64(0); ; {
		var rows []struct {
			ID          int64     `db:"id"`
			CreatedAt   time.Time `db:"created_at"`
			Seconds     int       `db:"seconds"`
			HeldSeconds null.Int  `db:"held_seconds"`
			TeamID      int       `db:"team_id"`
		}
		if err := tx.Select(&rows, `
			SELECT id, created_at, seconds, held_seconds, COALESCE(team_id, 0) AS team_id FROM conversation_events
			WHERE id > $1 AND seconds IS NOT NULL ORDER BY id LIMIT $2`, lastID, businessSecondsBatchSize); err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		lastID = rows[len(rows)-1].ID

		ids, seconds, held := make([]int64, 0, len(rows)), make([]int64, 0, len(rows)), make([]null.Int, 0, len(rows))
		for _, row := range rows {
			schedule, ok := schedules[row.TeamID]
			if !ok {
				schedule, ok = schedules[0]
			}
			if !ok {
				continue
			}
			elapsed := func(clock int) int {
				return int(schedule.Elapsed(row.CreatedAt.Add(-time.Duration(clock)*time.Second), row.CreatedAt).Seconds())
			}
			ids = append(ids, row.ID)
			seconds = append(seconds, int64(elapsed(row.Seconds)))
			held = append(held, null.NewInt(elapsed(row.HeldSeconds.Int), row.HeldSeconds.Valid))
		}
		if _, err := tx.Exec(`
			UPDATE conversation_events e SET business_seconds = v.seconds, held_business_seconds = v.held
			FROM unnest($1::BIGINT[], $2::INT[], $3::INT[]) AS v(id, seconds, held) WHERE e.id = v.id`, pq.Array(ids), pq.Array(seconds), pq.Array(held)); err != nil {
			return err
		}
	}
}

// loadSchedules returns working schedules by team ID, with the workspace default under 0. Unreadable schedules are left out.
func loadSchedules(tx *sqlx.Tx) (map[int]businesshours.Schedule, error) {
	settings := map[string]string{}
	var rows []struct {
		Key   string `db:"key"`
		Value string `db:"value"`
	}
	if err := tx.Select(&rows, `SELECT key, COALESCE(value #>> '{}', '') AS value FROM settings WHERE key IN ('app.business_hours_id', 'app.timezone')`); err != nil {
		return nil, fmt.Errorf("reading default business hours: %w", err)
	}
	for _, row := range rows {
		settings[row.Key] = row.Value
	}
	defaultID, _ := strconv.Atoi(settings["app.business_hours_id"])

	owners := []struct {
		TeamID   int    `db:"id"`
		HoursID  int    `db:"business_hours_id"`
		Timezone string `db:"timezone"`
	}{}
	if err := tx.Select(&owners, `SELECT id, business_hours_id, timezone FROM teams WHERE business_hours_id IS NOT NULL AND COALESCE(timezone, '') != ''
		UNION ALL SELECT 0, $1, $2`, defaultID, settings["app.timezone"]); err != nil {
		return nil, fmt.Errorf("reading team business hours: %w", err)
	}

	var hours []bmodels.BusinessHours
	if err := tx.Select(&hours, `SELECT id, is_always_open, hours, holidays FROM business_hours`); err != nil {
		return nil, fmt.Errorf("reading business hours: %w", err)
	}
	schedules := map[int]businesshours.Schedule{}
	for _, owner := range owners {
		for _, h := range hours {
			if h.ID != owner.HoursID {
				continue
			}
			if schedule, err := businesshours.NewSchedule(h, owner.Timezone); err == nil {
				schedules[owner.TeamID] = schedule
			}
		}
	}
	return schedules, nil
}
