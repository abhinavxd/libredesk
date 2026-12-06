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
-- name: get-overview-heatmap
-- Counts conversations created ($4 = 'conversations') or resolved ($4 = 'resolutions')
-- per day and hour in the workspace timezone $1, over the last $2 days including today,
-- optionally limited to inbox $3 (0 = all inboxes).
WITH bounds AS (
    SELECT (DATE_TRUNC('day', NOW() AT TIME ZONE $1) - ($2::int - 1) * INTERVAL '1 day') AT TIME ZONE $1 AS since
),
events AS (
    SELECT c.created_at AS ts
    FROM conversations c, bounds b
    WHERE $4 = 'conversations' AND c.created_at >= b.since AND ($3::int = 0 OR c.inbox_id = $3::int)
    UNION ALL
    SELECT c.resolved_at AS ts
    FROM conversations c, bounds b
    WHERE $4 = 'resolutions' AND c.resolved_at >= b.since AND ($3::int = 0 OR c.inbox_id = $3::int)
)
SELECT
    TO_CHAR(ts AT TIME ZONE $1, 'YYYY-MM-DD') AS date,
    EXTRACT(HOUR FROM ts AT TIME ZONE $1)::int AS hour,
    COUNT(*) AS count
FROM events
GROUP BY 1, 2
ORDER BY 1, 2;

-- name: get-breakdown
-- Conversation metrics per agent, team, inbox or tag ($3), over the last $2 days ($2 = 0 is today)
-- in the timezone $1. Agents and teams get a row with id 0 for unassigned conversations. A
-- conversation with several tags counts for each of them.
WITH bounds AS (
    SELECT CASE
        WHEN $2::int = 0 THEN DATE_TRUNC('day', NOW() AT TIME ZONE $1) AT TIME ZONE $1
        ELSE NOW() - make_interval(days => $2::int)
    END AS since
),
groups AS (
    SELECT u.id::bigint AS id, CONCAT_WS(' ', u.first_name, NULLIF(u.last_name, '')) AS name
    FROM users u WHERE $3 = 'agent' AND u.type = 'agent' AND u.deleted_at IS NULL
    UNION ALL
    SELECT t.id::bigint, t.name FROM teams t WHERE $3 = 'team'
    UNION ALL
    SELECT i.id::bigint, i.name FROM inboxes i WHERE $3 = 'inbox' AND i.deleted_at IS NULL
    UNION ALL
    SELECT g.id::bigint, g.name FROM tags g WHERE $3 = 'tag'
    UNION ALL
    SELECT 0, '' WHERE $3 IN ('agent', 'team')
),
-- Conversations that count for the range: created or resolved in it, or still open.
relevant AS (
    SELECT c.id, c.created_at, c.first_reply_at, c.resolved_at, c.assigned_user_id, c.assigned_team_id,
        c.inbox_id, s.category != 'resolved' AS is_open
    FROM conversations c
    JOIN conversation_statuses s ON s.id = c.status_id, bounds b
    WHERE c.created_at >= b.since OR c.resolved_at >= b.since OR s.category != 'resolved'
),
conv_groups AS (
    SELECT r.*, COALESCE(r.assigned_user_id, 0) AS group_id FROM relevant r WHERE $3 = 'agent'
    UNION ALL
    SELECT r.*, COALESCE(r.assigned_team_id, 0) FROM relevant r WHERE $3 = 'team'
    UNION ALL
    SELECT r.*, r.inbox_id FROM relevant r WHERE $3 = 'inbox'
    UNION ALL
    SELECT r.*, ct.tag_id FROM relevant r JOIN conversation_tags ct ON ct.conversation_id = r.id WHERE $3 = 'tag'
),
conv AS (
    SELECT
        cg.group_id,
        COUNT(*) FILTER (WHERE cg.created_at >= b.since) AS conversations,
        COUNT(*) FILTER (WHERE cg.resolved_at >= b.since) AS resolved,
        COUNT(*) FILTER (WHERE cg.is_open) AS open,
        AVG(EXTRACT(EPOCH FROM cg.first_reply_at - cg.created_at))
            FILTER (WHERE cg.created_at >= b.since AND cg.first_reply_at IS NOT NULL) AS avg_first_response,
        AVG(EXTRACT(EPOCH FROM cg.resolved_at - cg.created_at))
            FILTER (WHERE cg.resolved_at >= b.since) AS avg_resolution
    FROM conv_groups cg, bounds b
    GROUP BY cg.group_id
),
replies AS (
    SELECT
        CASE WHEN $3 = 'agent' THEN m.sender_id
            WHEN $3 = 'team' THEN COALESCE(c.assigned_team_id, 0)
            WHEN $3 = 'inbox' THEN c.inbox_id
            ELSE ct.tag_id
        END AS group_id,
        COUNT(*) AS replies
    FROM conversation_messages m
    JOIN conversations c ON c.id = m.conversation_id
    LEFT JOIN conversation_tags ct ON $3 = 'tag' AND ct.conversation_id = c.id, bounds b
    WHERE m.created_at >= b.since AND m.type = 'outgoing' AND m.sender_type = 'agent'
        AND m.private = false AND m.status = 'sent'
        AND ($3 != 'tag' OR ct.tag_id IS NOT NULL)
    GROUP BY 1
),
csat AS (
    SELECT
        CASE WHEN $3 = 'agent' THEN COALESCE(c.assigned_user_id, 0)
            WHEN $3 = 'team' THEN COALESCE(c.assigned_team_id, 0)
            WHEN $3 = 'inbox' THEN c.inbox_id
            ELSE ct.tag_id
        END AS group_id,
        AVG(r.rating) FILTER (WHERE r.rating > 0) AS csat_average,
        COUNT(*) FILTER (WHERE r.rating > 0) AS csat_responses
    FROM csat_responses r
    JOIN conversations c ON c.id = r.conversation_id
    LEFT JOIN conversation_tags ct ON $3 = 'tag' AND ct.conversation_id = c.id, bounds b
    WHERE r.created_at >= b.since AND ($3 != 'tag' OR ct.tag_id IS NOT NULL)
    GROUP BY 1
)
SELECT
    g.id,
    g.name,
    COALESCE(conv.conversations, 0) AS conversations,
    COALESCE(conv.resolved, 0) AS resolved,
    COALESCE(conv.open, 0) AS open,
    COALESCE(replies.replies, 0) AS replies,
    COALESCE(ROUND(conv.avg_first_response), 0)::bigint AS avg_first_response_seconds,
    COALESCE(ROUND(conv.avg_resolution), 0)::bigint AS avg_resolution_seconds,
    COALESCE(ROUND(csat.csat_average, 2), 0)::float8 AS csat_average,
    COALESCE(csat.csat_responses, 0) AS csat_responses
FROM groups g
LEFT JOIN conv ON conv.group_id = g.id
LEFT JOIN replies ON replies.group_id = g.id
LEFT JOIN csat ON csat.group_id = g.id
-- The unassigned row only shows when it has something to show.
WHERE g.id != 0 OR conv.group_id IS NOT NULL OR csat.group_id IS NOT NULL
ORDER BY COALESCE(conv.conversations, 0) DESC, COALESCE(conv.open, 0) DESC, g.name, g.id;

-- name: get-whatsapp-costs
-- Outgoing WhatsApp messages Meta priced over the last $2 days ($2 = 0 is today) in the timezone $1,
-- per inbox, day and category, for one inbox ($3) or all (0).
WITH bounds AS (
    SELECT CASE
        WHEN $2::int = 0 THEN DATE_TRUNC('day', NOW() AT TIME ZONE $1) AT TIME ZONE $1
        ELSE NOW() - make_interval(days => $2::int)
    END AS since
)
SELECT p.inbox_id, i.name AS inbox_name,
    TO_CHAR(p.created_at AT TIME ZONE $1, 'YYYY-MM-DD') AS day,
    p.category,
    COUNT(*) AS messages,
    COUNT(*) FILTER (WHERE p.billable) AS billable
FROM whatsapp_message_pricing p
JOIN inboxes i ON i.id = p.inbox_id
CROSS JOIN bounds b
WHERE p.created_at >= b.since
  AND ($3::int = 0 OR p.inbox_id = $3::int)
GROUP BY p.inbox_id, i.name, day, p.category
ORDER BY day, i.name, p.category;
