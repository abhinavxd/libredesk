-- name: get-all
SELECT id, created_at, updated_at, "name", ask_subject, fields
FROM portal_forms
ORDER BY "name";

-- name: get
SELECT id, created_at, updated_at, "name", ask_subject, fields
FROM portal_forms
WHERE id = $1;

-- name: get-for-customer
-- List attributes supply their current choices, since the form only holds a copy from when the field was added.
SELECT form.id, form.created_at, form.updated_at, form.name, form.ask_subject,
    COALESCE((
        SELECT jsonb_agg(
            CASE WHEN attribute.data_type = 'list'
                THEN jsonb_set(entry.field, '{options}', COALESCE(to_jsonb(attribute.values), '[]'::jsonb))
                ELSE entry.field
            END ORDER BY entry.field_order
        )
        FROM jsonb_array_elements(form.fields) WITH ORDINALITY AS entry(field, field_order)
        LEFT JOIN custom_attribute_definitions AS attribute
            ON entry.field->>'target' = 'attribute'
            AND attribute.key = entry.field->>'attribute_key'
            AND attribute.applies_to = 'conversation'
            AND attribute.customer_writable
        WHERE entry.field->>'target' = 'message' OR attribute.id IS NOT NULL
    ), '[]'::jsonb) AS fields
FROM portal_forms AS form
WHERE form.id = $1;

-- name: insert
INSERT INTO portal_forms ("name", ask_subject, fields)
VALUES ($1, $2, $3)
RETURNING id, created_at, updated_at, "name", ask_subject, fields;

-- name: update
UPDATE portal_forms
SET "name" = $2,
    ask_subject = $3,
    fields = $4,
    updated_at = NOW()
WHERE id = $1
RETURNING id, created_at, updated_at, "name", ask_subject, fields;

-- name: delete
DELETE FROM portal_forms WHERE id = $1;
