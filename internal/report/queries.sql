-- name: get-overview-counts
WITH convs AS (
    SELECT
        COUNT(*) AS open,
        COUNT(*) FILTER (
            WHERE
                c.last_message_sender = 'contact'
        ) AS awaiting_response,
        COUNT(*) FILTER (
            WHERE
                c.assigned_user_id IS NULL
        ) AS unassigned,
        COUNT(*) FILTER (
            WHERE
                c.first_reply_at IS NULL
        ) AS pending
    FROM
        conversations c
        INNER JOIN conversation_statuses s ON c.status_id = s.id
    WHERE
        s.category != 'resolved'
),
agents AS (
    SELECT
        COUNT(*) FILTER (
            WHERE
                availability_status IN ('online', 'away')
        ) AS agents_online,
        COUNT(*) FILTER (
            WHERE
                availability_status = 'away_manual'
        ) AS agents_away,
        COUNT(*) FILTER (
            WHERE
                availability_status = 'away_and_reassigning'
        ) AS agents_reassigning,
        COUNT(*) FILTER (
            WHERE
                availability_status = 'offline'
        ) AS agents_offline
    FROM
        users
    WHERE
        type = 'agent'
        AND deleted_at IS NULL
)
SELECT
    json_build_object(
        'open', open,
        'awaiting_response', awaiting_response,
        'unassigned', unassigned,
        'pending', pending,
        'agents_online', agents_online,
        'agents_away', agents_away,
        'agents_reassigning', agents_reassigning,
        'agents_offline', agents_offline
    )
FROM
    convs,
    agents;

-- name: get-overview-sla-counts
-- Count only each conversation's latest applied SLA; superseded rows are kept as history and would double-count.
WITH latest_applied AS (
    SELECT DISTINCT ON (conversation_id)
        created_at, first_response_met_at, first_response_breached_at,
        resolution_met_at, resolution_breached_at
    FROM applied_slas
    WHERE created_at >= CASE
        WHEN %d = 0 THEN DATE_TRUNC('day', NOW() AT TIME ZONE $1) AT TIME ZONE $1
        ELSE NOW() - INTERVAL '%d days'
    END
    ORDER BY conversation_id, created_at DESC, id DESC
),
first_and_resolution AS (
    SELECT
        COUNT(*) FILTER (
            WHERE
                first_response_met_at IS NOT NULL
        ) AS first_response_met_count,
        COUNT(*) FILTER (
            WHERE
                first_response_breached_at IS NOT NULL
        ) AS first_response_breached_count,
        COUNT(*) FILTER (
            WHERE
                resolution_met_at IS NOT NULL
        ) AS resolution_met_count,
        COUNT(*) FILTER (
            WHERE
                resolution_breached_at IS NOT NULL
        ) AS resolution_breached_count,
        COALESCE(
            AVG(
                EXTRACT(
                    EPOCH
                    FROM
                        (first_response_met_at - created_at)
                )
            ) FILTER (
                WHERE
                    first_response_met_at IS NOT NULL
            ),
            0
        ) AS avg_first_response_time_sec,
        COALESCE(
            AVG(
                EXTRACT(
                    EPOCH
                    FROM
                        (resolution_met_at - created_at)
                )
            ) FILTER (
                WHERE
                    resolution_met_at IS NOT NULL
            ),
            0
        ) AS avg_resolution_time_sec
    FROM
        latest_applied
),
next_response AS (
    -- A reply after the deadline carries both met_at and breached_at, so counting the
    -- timestamps puts one event in both buckets. status holds a single terminal verdict.
    SELECT
        COUNT(*) FILTER (
            WHERE
                status = 'met'
        ) AS next_response_met_count,
        COUNT(*) FILTER (
            WHERE
                status = 'breached'
        ) AS next_response_breached_count,
        COALESCE(
            AVG(
                EXTRACT(
                    EPOCH
                    FROM
                        (met_at - created_at)
                )
            ) FILTER (
                WHERE
                    status = 'met'
            ),
            0
        ) AS avg_next_response_time_sec
    FROM
        sla_events
    WHERE
        created_at >= CASE
            WHEN %d = 0 THEN DATE_TRUNC('day', NOW() AT TIME ZONE $1) AT TIME ZONE $1
            ELSE NOW() - INTERVAL '%d days'
        END
        AND type = 'next_response'
)
SELECT
    fas.first_response_met_count,
    fas.first_response_breached_count,
    fas.avg_first_response_time_sec,
    nr.next_response_met_count,
    nr.next_response_breached_count,
    nr.avg_next_response_time_sec,
    fas.resolution_met_count,
    fas.resolution_breached_count,
    fas.avg_resolution_time_sec,
    CASE
        WHEN (fas.first_response_met_count + fas.first_response_breached_count) > 0
        THEN ROUND((fas.first_response_met_count::numeric / (fas.first_response_met_count + fas.first_response_breached_count)::numeric) * 100, 1)
        ELSE 0
    END AS first_response_compliance_percent,
    CASE
        WHEN (nr.next_response_met_count + nr.next_response_breached_count) > 0
        THEN ROUND((nr.next_response_met_count::numeric / (nr.next_response_met_count + nr.next_response_breached_count)::numeric) * 100, 1)
        ELSE 0
    END AS next_response_compliance_percent,
    CASE
        WHEN (fas.resolution_met_count + fas.resolution_breached_count) > 0
        THEN ROUND((fas.resolution_met_count::numeric / (fas.resolution_met_count + fas.resolution_breached_count)::numeric) * 100, 1)
        ELSE 0
    END AS resolution_compliance_percent
FROM
    first_and_resolution fas,
    next_response nr;

-- name: get-overview-charts
WITH new_conversations AS (
    SELECT
        json_agg(row_to_json(agg)) AS data
    FROM
        (
            SELECT
                TO_CHAR(created_at AT TIME ZONE $1, 'YYYY-MM-DD') AS date,
                COUNT(*) AS count
            FROM
                conversations c
            WHERE
                c.created_at >= CASE
                    WHEN %d = 0 THEN DATE_TRUNC('day', NOW() AT TIME ZONE $1) AT TIME ZONE $1
                    ELSE NOW() - INTERVAL '%d days'
                END
            GROUP BY
                date
            ORDER BY
                date
        ) agg
),
resolved_conversations AS (
    SELECT
        json_agg(row_to_json(agg)) AS data
    FROM
        (
            SELECT
                TO_CHAR(resolved_at AT TIME ZONE $1, 'YYYY-MM-DD') AS date,
                COUNT(*) AS count
            FROM
                conversations c
            WHERE
                c.resolved_at >= CASE
                    WHEN %d = 0 THEN DATE_TRUNC('day', NOW() AT TIME ZONE $1) AT TIME ZONE $1
                    ELSE NOW() - INTERVAL '%d days'
                END
            GROUP BY
                date
            ORDER BY
                date
        ) agg
)
SELECT
    json_build_object(
        'new_conversations',
        (
            SELECT
                data
            FROM
                new_conversations
        ),
        'resolved_conversations',
        (
            SELECT
                data
            FROM
                resolved_conversations
        )
    ) AS result;

-- name: get-overview-csat
SELECT
    json_build_object(
        'average_rating',
        COALESCE(AVG(rating) FILTER (WHERE rating > 0), 0),
        'total_responses',
        COUNT(*) FILTER (WHERE rating > 0),
        'total_sent',
        COUNT(*),
        'response_rate',
        CASE
            WHEN COUNT(*) > 0
            THEN ROUND((COUNT(*) FILTER (WHERE rating > 0)::numeric / COUNT(*)::numeric) * 100, 1)
            ELSE 0
        END
    ) AS result
FROM
    csat_responses
WHERE
    created_at >= CASE
        WHEN %d = 0 THEN DATE_TRUNC('day', NOW() AT TIME ZONE $1) AT TIME ZONE $1
        ELSE NOW() - INTERVAL '%d days'
    END;

-- name: get-overview-message-volume
WITH per_conversation AS (
    SELECT
        conversation_id,
        COUNT(*) AS total,
        COUNT(*) FILTER (WHERE type = 'incoming') AS incoming,
        COUNT(*) FILTER (WHERE type = 'outgoing') AS outgoing
    FROM
        conversation_messages
    WHERE
        type IN ('incoming', 'outgoing')
        AND private = false
        AND (type = 'incoming' OR status = 'sent')
        AND created_at >= CASE
            WHEN %d = 0 THEN DATE_TRUNC('day', NOW() AT TIME ZONE $1) AT TIME ZONE $1
            ELSE NOW() - INTERVAL '%d days'
        END
    GROUP BY
        conversation_id
),
stats AS (
    SELECT
        COALESCE(SUM(total), 0) AS total,
        COALESCE(SUM(incoming), 0) AS incoming,
        COALESCE(SUM(outgoing), 0) AS outgoing,
        COUNT(*) AS convos
    FROM
        per_conversation
)
SELECT
    json_build_object(
        'total_messages', total,
        'incoming_messages', incoming,
        'outgoing_messages', outgoing,
        'messages_per_conversation',
        CASE
            WHEN convos > 0 THEN ROUND(total::numeric / convos::numeric, 1)
            ELSE 0
        END
    ) AS result
FROM
    stats;

-- name: get-overview-tag-distribution
WITH tag_counts AS (
    SELECT
        t.id AS tag_id,
        t.name AS tag_name,
        COUNT(c.id) AS count
    FROM
        tags t
        LEFT JOIN conversation_tags ct ON t.id = ct.tag_id
        LEFT JOIN conversations c ON ct.conversation_id = c.id
            AND c.created_at >= CASE
                WHEN %d = 0 THEN DATE_TRUNC('day', NOW() AT TIME ZONE $1) AT TIME ZONE $1
                ELSE NOW() - INTERVAL '%d days'
            END
    GROUP BY
        t.id, t.name
    ORDER BY
        count DESC, t.id
    LIMIT 10
),
tagging AS (
    SELECT
        COUNT(*) AS total,
        COUNT(*) FILTER (
            WHERE EXISTS (
                SELECT 1 FROM conversation_tags ct
                WHERE ct.conversation_id = c.id
            )
        ) AS tagged
    FROM
        conversations c
    WHERE
        c.created_at >= CASE
            WHEN %d = 0 THEN DATE_TRUNC('day', NOW() AT TIME ZONE $1) AT TIME ZONE $1
            ELSE NOW() - INTERVAL '%d days'
        END
)
SELECT
    json_build_object(
        'top_tags',
        COALESCE((SELECT json_agg(row_to_json(tc)) FROM tag_counts tc), '[]'::json),
        'tagged_conversations', tagged,
        'untagged_conversations', total - tagged,
        'tagged_percentage',
        CASE
            WHEN total > 0
            THEN ROUND((tagged::numeric / total::numeric) * 100, 1)
            ELSE 0
        END
    ) AS result
FROM
    tagging;

-- The report-* queries below each return one row per thing that happened, and the metrics in metrics.go aggregate them.
-- $1 = start and $2 = end, exclusive. Every row has at, conversation_id, agent_id and team_id.
-- Things an agent did carry the agent and team recorded at that moment. Facts about a conversation carry its current assignee.

-- name: report-created
SELECT c.created_at AS at, c.id AS conversation_id, c.assigned_user_id AS agent_id, c.assigned_team_id AS team_id
FROM conversations c
WHERE c.created_at >= $1 AND c.created_at < $2

-- name: report-messages-received
-- PostgreSQL skips an unused LEFT JOIN, which makes plain message counts faster.
SELECT m.created_at AS at, m.conversation_id, c.assigned_user_id AS agent_id, c.assigned_team_id AS team_id
FROM conversation_messages m
LEFT JOIN conversations c ON c.id = m.conversation_id
WHERE m.created_at >= $1 AND m.created_at < $2 AND m.type = 'incoming' AND NOT m.private

-- name: report-replied
SELECT e.created_at AS at, e.conversation_id, e.user_id AS agent_id, e.team_id, e.is_first, e.seconds, e.business_seconds, e.held_seconds, e.held_business_seconds
FROM conversation_events e
WHERE e.type = 'replied' AND e.created_at >= $1 AND e.created_at < $2

-- name: report-assigned
-- Every change of agent, including to nobody. A change of team alone is not listed, and a change to an AI assistant is not a transfer.
SELECT e.created_at AS at, e.conversation_id, e.user_id AS agent_id, e.team_id, e.is_first, e.seconds, e.business_seconds,
    -- An agent who gets the conversation back after it was left without one did not take it from anybody.
    EXISTS (SELECT 1 FROM users r WHERE r.id = e.user_id AND r.type = 'agent') AND COALESCE(e.user_id != (
        SELECT b.user_id FROM conversation_events b JOIN users u ON u.id = b.user_id
        WHERE b.conversation_id = e.conversation_id AND b.type = 'assigned' AND u.type = 'agent' AND (b.created_at, b.id) < (e.created_at, e.id)
        ORDER BY b.created_at DESC, b.id DESC LIMIT 1
    ), FALSE) AS is_transfer
FROM conversation_events e
WHERE e.type = 'assigned' AND e.created_at >= $1 AND e.created_at < $2
  AND e.user_id IS DISTINCT FROM (
    SELECT b.user_id FROM conversation_events b
    WHERE b.conversation_id = e.conversation_id AND b.type = 'assigned' AND (b.created_at, b.id) < (e.created_at, e.id)
    ORDER BY b.created_at DESC, b.id DESC LIMIT 1
  )

-- name: report-resolved
SELECT e.created_at AS at, e.conversation_id, e.user_id AS agent_id, e.team_id, e.is_first, e.seconds, e.business_seconds,
    e.held_seconds, e.held_business_seconds, e.seconds - e.paused_seconds AS active_seconds, e.business_seconds - e.paused_business_seconds AS active_business_seconds,
    -- A conversation resolved twice in the period counts once, for whoever resolved it last.
    NOT EXISTS (
        SELECT 1 FROM conversation_events l
        WHERE l.conversation_id = e.conversation_id AND l.type = 'resolved' AND l.created_at < $2 AND (l.created_at, l.id) > (e.created_at, e.id)
    ) AS is_last,
    -- A fixed window keeps older resolutions, which had longer to reopen, comparable with recent ones.
    EXISTS (
        SELECT 1 FROM conversation_events r
        WHERE r.conversation_id = e.conversation_id AND r.type = 'reopened' AND r.created_at > e.created_at AND r.created_at < e.created_at + INTERVAL '7 days'
    ) AS is_reopened,
    -- Several messages in a row answer the customer once.
    (
        SELECT COUNT(*) FROM conversation_events r
        WHERE r.conversation_id = e.conversation_id AND r.type = 'replied' AND r.seconds IS NOT NULL AND r.created_at <= e.created_at
    ) AS replies
FROM conversation_events e
WHERE e.type = 'resolved' AND e.created_at >= $1 AND e.created_at < $2

-- name: report-surveys-sent
SELECT r.created_at AS at, r.conversation_id, r.assigned_user_id AS agent_id, r.assigned_team_id AS team_id, r.rating
FROM csat_responses r
WHERE r.created_at >= $1 AND r.created_at < $2
  -- A survey whose message failed, or that WhatsApp did not accept, never reached the customer.
  AND NOT EXISTS (
    SELECT 1 FROM conversation_messages m
    WHERE m.conversation_id = r.conversation_id AND m.created_at >= r.created_at AND (
        (m.type = 'activity' AND m.meta->>'activity_type' = 'csat_not_sent') OR (m.status = 'failed' AND m.meta->>'csat_uuid' = r.uuid::TEXT)
    )
  )

-- name: report-survey-ratings
SELECT r.response_timestamp AS at, r.conversation_id, r.assigned_user_id AS agent_id, r.assigned_team_id AS team_id, r.rating, r.feedback,
    COALESCE(u.type = 'ai_assistant', FALSE) AS is_ai
FROM csat_responses r
LEFT JOIN users u ON u.id = r.assigned_user_id
WHERE r.response_timestamp >= $1 AND r.response_timestamp < $2 AND r.rating > 0

-- name: report-sla-targets
-- A result belongs to whoever held the conversation at that moment, and to nobody when it was still unassigned.
-- The sweep stamps breached_at minutes or hours late, so a miss counts from its deadline, or from when a policy with a passed deadline was applied.
SELECT t.at, t.conversation_id, t.sla_policy_id, t.target, t.is_met, owner.user_id AS agent_id, owner.team_id
FROM (
    SELECT v.at, a.conversation_id, a.sla_policy_id, v.target, v.is_met
    FROM applied_slas a
    CROSS JOIN LATERAL (VALUES
        ('first_response', a.first_response_breached_at IS NULL,
            CASE WHEN a.first_response_breached_at IS NULL THEN a.first_response_met_at ELSE LEAST(a.first_response_breached_at, GREATEST(a.first_response_deadline_at, a.created_at)) END),
        ('resolution', a.resolution_breached_at IS NULL,
            CASE WHEN a.resolution_breached_at IS NULL THEN a.resolution_met_at ELSE LEAST(a.resolution_breached_at, GREATEST(a.resolution_deadline_at, a.created_at)) END)
    ) AS v(target, is_met, at)
    WHERE v.at >= $1 AND v.at < $2
      -- Replacing a policy keeps the old row. Its misses count if they came before the change, and everything else is judged by the new policy.
      AND NOT EXISTS (
        SELECT 1 FROM applied_slas newer
        WHERE newer.conversation_id = a.conversation_id AND newer.id > a.id AND (v.is_met OR newer.created_at <= v.at)
      )
    UNION ALL
    SELECT v.at, a.conversation_id, e.sla_policy_id, 'next_response', e.status = 'met'
    FROM sla_events e
    JOIN applied_slas a ON a.id = e.applied_sla_id
    CROSS JOIN LATERAL (SELECT CASE WHEN e.status = 'met' THEN e.met_at ELSE LEAST(e.breached_at, GREATEST(e.deadline_at, e.created_at)) END AS at) v
    WHERE e.type = 'next_response' AND e.status != 'pending' AND v.at >= $1 AND v.at < $2
) t
LEFT JOIN LATERAL (
    SELECT o.user_id, o.team_id FROM conversation_events o
    WHERE o.conversation_id = t.conversation_id AND o.type = 'assigned' AND o.created_at <= t.at
    ORDER BY o.created_at DESC, o.id DESC LIMIT 1
) owner ON TRUE

-- name: report-ai-conversations
SELECT handled.at, handled.conversation_id, handled.agent_id, c.assigned_team_id AS team_id, h.is_handed_off,
    s.category = 'resolved' AND NOT h.is_handed_off AND NOT EXISTS (
        SELECT 1 FROM conversation_events e WHERE e.conversation_id = c.id AND e.type = 'replied'
    ) AS is_ai_resolved
FROM (
    SELECT MIN(m.created_at) AS at, m.conversation_id, m.sender_id AS agent_id
    FROM users u
    JOIN conversation_messages m ON m.sender_id = u.id
    WHERE u.type = 'ai_assistant' AND m.created_at >= $1 AND m.created_at < $2 AND m.type = 'outgoing' AND m.status = 'sent' AND NOT m.private
      AND NOT COALESCE((m.meta->>'is_csat')::BOOLEAN, FALSE)
    GROUP BY m.conversation_id, m.sender_id
) handled
JOIN conversations c ON c.id = handled.conversation_id
JOIN conversation_statuses s ON s.id = c.status_id
CROSS JOIN LATERAL (
    SELECT EXISTS (SELECT 1 FROM ai_agent_events e WHERE e.conversation_id = c.id AND e.type = 'handoff') AS is_handed_off
) h

-- name: report-unresolved
-- Describes this moment, so the range only has to be valid.
SELECT c.created_at AS at, c.id AS conversation_id, c.assigned_user_id AS agent_id, c.assigned_team_id AS team_id,
    s.category = 'open' AS is_open,
    EXTRACT(EPOCH FROM NOW() - c.created_at)::INT AS seconds,
    CASE WHEN s.category = 'open' THEN EXTRACT(EPOCH FROM NOW() - wait.started_at)::INT END AS waiting_seconds,
    EXTRACT(EPOCH FROM due.at - NOW())::INT AS due_seconds
FROM conversations c
JOIN conversation_statuses s ON s.id = c.status_id
-- The wait starts by the same rule as wait_started_at in update-conversation-reply-timestamps.
CROSS JOIN LATERAL (
    SELECT LEAST(c.waiting_since, (
        SELECT MAX(h.created_at) FROM ai_agent_events h
        WHERE h.conversation_id = c.id AND h.type = 'handoff'
          AND h.created_at > COALESCE((SELECT MAX(e.created_at) FROM conversation_events e WHERE e.conversation_id = c.id AND e.type = 'replied'), '-infinity')
          AND NOT EXISTS (
            SELECT 1 FROM conversation_events a JOIN users u ON u.id = a.user_id
            WHERE a.conversation_id = c.id AND a.type = 'assigned' AND u.type = 'ai_assistant' AND a.created_at > h.created_at
          )
    )) AS asked_at
) question
CROSS JOIN LATERAL (
    SELECT CASE WHEN question.asked_at IS NOT NULL THEN GREATEST(question.asked_at, (
        SELECT MAX(e.created_at) FROM conversation_events e WHERE e.conversation_id = c.id AND e.type = 'reopened'
    )) END AS started_at
) wait
-- next_sla_deadline_at moves on once a target is missed, so the targets still owed are read from the SLA itself.
LEFT JOIN LATERAL (
    SELECT LEAST(
        CASE WHEN c.first_reply_at IS NULL AND a.first_response_met_at IS NULL THEN a.first_response_deadline_at END,
        CASE WHEN c.resolved_at IS NULL AND a.resolution_met_at IS NULL THEN a.resolution_deadline_at END,
        (
            SELECT CASE WHEN e.met_at IS NULL THEN e.deadline_at END FROM sla_events e
            WHERE e.applied_sla_id = a.id AND e.type = 'next_response' ORDER BY e.created_at DESC, e.id DESC LIMIT 1
        )
    ) AS at
    FROM applied_slas a
    WHERE a.conversation_id = c.id
    ORDER BY a.created_at DESC, a.id DESC
    LIMIT 1
) due ON TRUE
WHERE s.category != 'resolved' AND $1::TIMESTAMPTZ < $2::TIMESTAMPTZ

-- name: report-backlog
-- The conversations that were unresolved at $2, with whoever held them then.
SELECT c.created_at AS at, c.id AS conversation_id, EXTRACT(EPOCH FROM $2::TIMESTAMPTZ - c.created_at)::INT AS seconds, owner.user_id AS agent_id, owner.team_id
FROM conversations c
JOIN conversation_statuses s ON s.id = c.status_id
LEFT JOIN (
    SELECT e.conversation_id, SUM(CASE WHEN e.type = 'resolved' THEN 1 ELSE -1 END) AS change
    FROM conversation_events e
    WHERE e.type IN ('resolved', 'reopened') AND e.created_at >= $2
    GROUP BY e.conversation_id
) later ON later.conversation_id = c.id
LEFT JOIN LATERAL (
    SELECT o.user_id, o.team_id FROM conversation_events o
    WHERE o.conversation_id = c.id AND o.type = 'assigned' AND o.created_at < $2
    ORDER BY o.created_at DESC, o.id DESC LIMIT 1
) owner ON TRUE
WHERE c.created_at < $2 AND $1::TIMESTAMPTZ < $2
  AND CASE WHEN s.category != 'resolved' THEN 1 ELSE 0 END + COALESCE(later.change, 0) = 1

-- name: report-backlog-spans
-- $1 = moments in ascending order. Each row is a stretch in which one owner held an unresolved conversation, from first_moment to last_moment.
-- Only conversations unresolved now or changed since the first moment can have been unresolved at any of them.
SELECT span.conversation_id, span.agent_id, span.team_id, span.first_moment, span.last_moment
FROM (
    SELECT step.conversation_id, step.agent_id, step.team_id,
        SUM(step.resolved) OVER steps = 0 AS is_unresolved,
        width_bucket(step.at, $1::TIMESTAMPTZ[]) AS first_moment,
        COALESCE(width_bucket(LEAD(step.at) OVER steps, $1::TIMESTAMPTZ[]), CARDINALITY($1::TIMESTAMPTZ[])) - 1 AS last_moment
    FROM (
        SELECT c.id FROM conversations c JOIN conversation_statuses s ON s.id = c.status_id WHERE s.category != 'resolved'
        UNION
        SELECT e.conversation_id FROM conversation_events e WHERE e.type IN ('assigned', 'resolved', 'reopened') AND e.created_at >= ($1::TIMESTAMPTZ[])[1]
    ) touched
    CROSS JOIN LATERAL (
        SELECT c.id AS conversation_id, c.created_at AS at, 0::BIGINT AS position, NULL::BIGINT AS agent_id, NULL::INT AS team_id, 0 AS resolved
        FROM conversations c WHERE c.id = touched.id
        UNION ALL
        SELECT e.conversation_id, e.created_at, e.id, e.user_id, e.team_id, CASE e.type WHEN 'resolved' THEN 1 WHEN 'reopened' THEN -1 ELSE 0 END
        FROM conversation_events e WHERE e.conversation_id = touched.id AND e.type IN ('assigned', 'resolved', 'reopened')
    ) step
    WINDOW steps AS (PARTITION BY step.conversation_id ORDER BY step.at, step.position)
) span
WHERE span.is_unresolved AND span.first_moment <= span.last_moment

-- name: report-online-time
-- Seconds each agent spent online in the period. $3 = agents and $4 = teams, empty for all.
SELECT span.user_id::TEXT AS key, SUM(EXTRACT(EPOCH FROM LEAST(COALESCE(span.ended_at, NOW()), $2) - GREATEST(span.created_at, $1)))::BIGINT AS seconds
FROM (
    SELECT u.id AS user_id, e.status, e.created_at, LEAD(e.created_at) OVER (PARTITION BY u.id ORDER BY e.created_at, e.id) AS ended_at
    FROM users u
    CROSS JOIN LATERAL (
        -- The status each agent started the period with.
        (SELECT id, status, created_at FROM agent_availability_events WHERE user_id = u.id AND created_at < $1 ORDER BY created_at DESC, id DESC LIMIT 1)
        UNION ALL
        SELECT id, status, created_at FROM agent_availability_events WHERE user_id = u.id AND created_at >= $1 AND created_at < $2
    ) e
    WHERE u.type = 'agent'
      AND (CARDINALITY($3::BIGINT[]) = 0 OR u.id = ANY($3::BIGINT[]))
      AND (CARDINALITY($4::BIGINT[]) = 0 OR EXISTS (SELECT 1 FROM team_members t WHERE t.user_id = u.id AND t.team_id = ANY($4::BIGINT[])))
) span
WHERE span.status = 'online'
GROUP BY span.user_id

-- name: report-online-since
SELECT COALESCE(MIN(created_at), NOW()) FROM agent_availability_events

-- name: report-user-names
SELECT id::TEXT AS id, TRIM(CONCAT(first_name, ' ', last_name)) AS name, COALESCE(avatar_url, '') AS avatar_url, type::TEXT AS type
FROM users WHERE id = ANY($1::BIGINT[])

-- name: report-team-names
SELECT id::TEXT AS id, TRIM(CONCAT(emoji, ' ', name)) AS name, '' AS avatar_url, '' AS type FROM teams WHERE id = ANY($1::BIGINT[])

-- name: report-inbox-names
SELECT id::TEXT AS id, name, '' AS avatar_url, channel::TEXT AS type FROM inboxes WHERE id = ANY($1::BIGINT[])

-- name: report-tag-names
SELECT id::TEXT AS id, name, '' AS avatar_url, '' AS type FROM tags WHERE id = ANY($1::BIGINT[])

-- name: report-priority-names
SELECT id::TEXT AS id, name, '' AS avatar_url, '' AS type FROM conversation_priorities WHERE id = ANY($1::BIGINT[])

-- name: report-sla-policy-names
SELECT id::TEXT AS id, name, '' AS avatar_url, '' AS type FROM sla_policies WHERE id = ANY($1::BIGINT[])

-- name: report-live-agents
-- $1 = agents who hold unresolved conversations or worked today, $2 = teams, empty for all, $3 = agents, empty for all
SELECT u.id, TRIM(CONCAT(u.first_name, ' ', u.last_name)) AS name, COALESCE(u.avatar_url, '') AS avatar_url, u.availability_status::TEXT AS availability_status
FROM users u
WHERE u.type = 'agent' AND u.enabled AND u.deleted_at IS NULL AND u.email IS DISTINCT FROM 'System'
  AND (u.availability_status != 'offline' OR u.id = ANY($1::BIGINT[]))
  -- Someone who left the team can still hold its conversations.
  AND (CARDINALITY($2::INT[]) = 0 OR u.id = ANY($1::BIGINT[]) OR EXISTS (SELECT 1 FROM team_members t WHERE t.user_id = u.id AND t.team_id = ANY($2::INT[])))
  AND (CARDINALITY($3::INT[]) = 0 OR u.id = ANY($3::INT[]))
ORDER BY name, u.id

-- name: report-teammates
SELECT DISTINCT t.user_id
FROM team_members t
WHERE t.team_id IN (SELECT team_id FROM team_members WHERE user_id = $1)

-- name: report-help-centers
SELECT id, name FROM help_centers ORDER BY name, id;

-- name: report-help-center-totals
-- $1 = start, $2 = end, $3 = help center or 0 for all. Views have no dates, so they cover all time.
-- The totals must count the same published articles that report-help-center-articles lists.
WITH articles AS (
    SELECT a.id, a.view_count
    FROM help_articles a
    JOIN article_collections ac ON ac.id = a.collection_id
    WHERE a.status = 'published' AND ($3::INT = 0 OR ac.help_center_id = $3)
),
votes AS (
    SELECT COUNT(*) FILTER (WHERE f.is_helpful) AS helpful, COUNT(*) AS total
    FROM help_article_feedback f
    WHERE f.created_at >= $1 AND f.created_at < $2 AND f.article_id IN (SELECT id FROM articles)
),
searches AS (
    SELECT COUNT(*) AS total, COUNT(*) FILTER (WHERE s.results_count = 0) AS without_results
    FROM help_search_queries s
    WHERE s.created_at >= $1 AND s.created_at < $2 AND ($3::INT = 0 OR s.help_center_id = $3)
)
SELECT (SELECT COUNT(*) FROM articles) AS published_articles,
    (SELECT COALESCE(SUM(view_count), 0) FROM articles) AS views,
    votes.helpful, votes.total AS votes, searches.total AS searches, searches.without_results AS searches_without_results
FROM votes, searches

-- name: report-help-center-articles
SELECT a.id, a.title, a.locale, a.status, a.view_count, a.updated_at, ac.name AS collection, hc.id AS help_center_id, hc.name AS help_center,
    COALESCE(f.helpful, 0) AS helpful, COALESCE(f.not_helpful, 0) AS not_helpful
FROM help_articles a
JOIN article_collections ac ON ac.id = a.collection_id
JOIN help_centers hc ON hc.id = ac.help_center_id
LEFT JOIN (
    SELECT article_id, COUNT(*) FILTER (WHERE is_helpful) AS helpful, COUNT(*) FILTER (WHERE NOT is_helpful) AS not_helpful
    FROM help_article_feedback
    WHERE created_at >= $1 AND created_at < $2
    GROUP BY article_id
) f ON f.article_id = a.id
WHERE ($3::INT = 0 OR hc.id = $3) AND a.status = 'published'
ORDER BY a.view_count DESC, a.title, a.id
LIMIT 1000

-- name: report-help-center-searches
-- The 200 most frequent searches, and the 200 that most often found nothing.
SELECT term.query, term.searches, term.without_results
FROM (
    SELECT LOWER(TRIM(s.query)) AS query, COUNT(*) AS searches, COUNT(*) FILTER (WHERE s.results_count = 0) AS without_results,
        ROW_NUMBER() OVER (ORDER BY COUNT(*) DESC, LOWER(TRIM(s.query))) AS search_rank,
        ROW_NUMBER() OVER (ORDER BY COUNT(*) FILTER (WHERE s.results_count = 0) DESC, LOWER(TRIM(s.query))) AS failure_rank
    FROM help_search_queries s
    WHERE s.created_at >= $1 AND s.created_at < $2 AND ($3::INT = 0 OR s.help_center_id = $3)
    GROUP BY LOWER(TRIM(s.query))
) term
WHERE term.search_rank <= 200 OR (term.without_results > 0 AND term.failure_rank <= 200)
ORDER BY term.searches DESC, term.query

-- name: get-saved-reports
-- A person's own reports, those shared with everyone or their teams, and those emailed to them.
-- $1 = user, $2 = their teams, $3 = whether they see every team's reports, $4 = report or 0 for all
SELECT s.id, s.created_at, s.updated_at, s.name, s.filters, s.cards, s.visibility, s.user_id, s.team_id,
    TRIM(CONCAT(u.first_name, ' ', u.last_name)) AS owner, COALESCE(e.frequency, '') AS frequency
FROM saved_reports s
JOIN users u ON u.id = s.user_id
LEFT JOIN report_schedules e ON e.report_id = s.id
WHERE ($4 = 0 OR s.id = $4)
  AND (s.user_id = $1 OR s.visibility = 'all' OR (s.visibility = 'team' AND ($3 OR s.team_id = ANY($2::INT[]))) OR $1 = ANY(e.recipient_ids))
ORDER BY LOWER(s.name), s.id

-- name: get-scheduled-report
SELECT s.id, s.created_at, s.updated_at, s.name, s.filters, s.cards, s.visibility, s.user_id, s.team_id,
    TRIM(CONCAT(u.first_name, ' ', u.last_name)) AS owner, '' AS frequency
FROM saved_reports s
JOIN users u ON u.id = s.user_id
WHERE s.id = $1 AND (s.visibility != 'user' OR (u.enabled AND u.deleted_at IS NULL))

-- name: insert-saved-report
INSERT INTO saved_reports (name, filters, cards, visibility, user_id, team_id) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id

-- name: update-saved-report
UPDATE saved_reports SET name = $2, filters = $3, cards = $4, visibility = $5, team_id = $6, updated_at = NOW() WHERE id = $1

-- name: delete-saved-report
DELETE FROM saved_reports WHERE id = $1

-- name: get-report-schedule
SELECT report_id, frequency, weekday, month_day, hour, recipient_ids, with_summary, next_run_at, last_run_at, last_error
FROM report_schedules WHERE report_id = $1

-- name: get-due-report-schedules
SELECT report_id, frequency, weekday, month_day, hour, recipient_ids, with_summary, next_run_at, last_run_at, last_error
FROM report_schedules WHERE next_run_at <= NOW() ORDER BY next_run_at

-- name: get-waiting-report-schedules
SELECT report_id, frequency, weekday, month_day, hour, recipient_ids, with_summary, next_run_at, last_run_at, last_error
FROM report_schedules WHERE next_run_at > NOW()

-- name: move-report-schedule
-- One that became due meanwhile is left for the scheduler to send.
UPDATE report_schedules SET next_run_at = $2 WHERE report_id = $1 AND next_run_at = $3 AND next_run_at > NOW()

-- name: upsert-report-schedule
INSERT INTO report_schedules (report_id, frequency, weekday, month_day, hour, recipient_ids, with_summary, next_run_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (report_id) DO UPDATE SET frequency = EXCLUDED.frequency, weekday = EXCLUDED.weekday, month_day = EXCLUDED.month_day, hour = EXCLUDED.hour,
    recipient_ids = EXCLUDED.recipient_ids, with_summary = EXCLUDED.with_summary, next_run_at = EXCLUDED.next_run_at, last_error = '', updated_at = NOW()

-- name: start-report-schedule
-- Every edit moves next_run_at, so a schedule changed since it was read is not started.
UPDATE report_schedules SET next_run_at = $2, last_run_at = NOW(), last_error = '' WHERE report_id = $1 AND next_run_at = $3

-- name: fail-report-schedule
UPDATE report_schedules SET last_error = $2 WHERE report_id = $1

-- name: delete-report-schedule
DELETE FROM report_schedules WHERE report_id = $1

-- name: get-report-chats
SELECT id, created_at, updated_at, title FROM report_chats WHERE user_id = $1 AND ($2 = 0 OR id = $2) ORDER BY updated_at DESC, id DESC LIMIT 100

-- name: insert-report-chat
INSERT INTO report_chats (user_id, title) VALUES ($1, $2) RETURNING id

-- name: delete-report-chat
DELETE FROM report_chats WHERE id = $1 AND user_id = $2

-- name: get-report-chat-messages
SELECT id, created_at, role, content, cards, sources FROM report_chat_messages WHERE chat_id = $1 ORDER BY id

-- name: insert-report-chat-message
WITH chat AS (
    UPDATE report_chats SET updated_at = NOW() WHERE id = $1
)
INSERT INTO report_chat_messages (chat_id, role, content, cards, sources) VALUES ($1, $2, $3, $4, $5)
