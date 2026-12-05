-- name: get-segments
SELECT id, created_at, updated_at, name, description, rules FROM contact_segments ORDER BY name;

-- name: get-segment
SELECT id, created_at, updated_at, name, description, rules FROM contact_segments WHERE id = $1;

-- name: insert-segment
INSERT INTO contact_segments (name, description, rules) VALUES ($1, $2, $3)
RETURNING id, created_at, updated_at, name, description, rules;

-- name: update-segment
UPDATE contact_segments SET name = $2, description = $3, rules = $4, updated_at = now()
WHERE id = $1
RETURNING id, created_at, updated_at, name, description, rules;

-- name: delete-segment
DELETE FROM contact_segments WHERE id = $1;

-- name: get-contact-tags
SELECT t.id, t.name FROM contact_tags ct JOIN tags t ON t.id = ct.tag_id
WHERE ct.contact_id = $1 ORDER BY t.name;

-- name: set-contact-tags
-- Replaces the contact's tags with the tags $2 (ids); unknown ids are ignored.
WITH removed AS (
    DELETE FROM contact_tags WHERE contact_id = $1 AND NOT (tag_id = ANY($2::int[]))
)
INSERT INTO contact_tags (contact_id, tag_id)
SELECT $1, t.id FROM tags t WHERE t.id = ANY($2::int[])
ON CONFLICT DO NOTHING;

-- name: add-contact-tags-by-name
-- Adds the tags named $2 to the contact, creating the ones that do not exist yet.
WITH created AS (
    INSERT INTO tags (name) SELECT DISTINCT unnest($2::text[])
    ON CONFLICT (name) DO NOTHING
    RETURNING id
), wanted AS (
    SELECT id FROM tags WHERE name = ANY($2::text[])
    UNION SELECT id FROM created
)
INSERT INTO contact_tags (contact_id, tag_id)
SELECT $1, id FROM wanted
ON CONFLICT DO NOTHING;

-- name: get-consent
SELECT marketing_consent, marketing_consent_at FROM users
WHERE id = $1 AND type IN ('contact', 'visitor') AND deleted_at IS NULL;

-- name: get-consent-history
SELECT e.id, e.created_at, e.status, e.source, e.actor_id, e.note,
    NULLIF(TRIM(CONCAT(a.first_name, ' ', COALESCE(a.last_name, ''))), '') AS actor_name
FROM contact_consent_events e
LEFT JOIN users a ON a.id = e.actor_id
WHERE e.contact_id = $1
ORDER BY e.created_at DESC, e.id DESC
LIMIT 50;

-- name: set-consent
-- Changes the consent and records the change; returns no row when it was already $2.
WITH changed AS (
    UPDATE users SET marketing_consent = $2::marketing_consent, marketing_consent_at = now(), updated_at = now()
    WHERE id = $1 AND type IN ('contact', 'visitor') AND deleted_at IS NULL
        AND marketing_consent <> $2::marketing_consent
    RETURNING id
)
INSERT INTO contact_consent_events (contact_id, status, source, actor_id, note)
SELECT id, $2::marketing_consent, $3, NULLIF($4, 0), $5 FROM changed
RETURNING id;

-- name: set-contact-email-if-missing
-- Sets the email of a contact that has none, unless another contact already uses it.
UPDATE users SET email = $2, updated_at = now()
WHERE id = $1 AND type = 'contact' AND deleted_at IS NULL AND COALESCE(email, '') = ''
    AND NOT EXISTS (
        SELECT 1 FROM users o WHERE o.email = $2 AND o.type = 'contact' AND o.deleted_at IS NULL AND o.id <> $1
    );

-- name: set-contact-country
UPDATE users SET country = $2, updated_at = now()
WHERE id = $1 AND type IN ('contact', 'visitor') AND deleted_at IS NULL AND $2 <> '';
