-- name: get-all
SELECT id, created_at, updated_at, "name", ask_subject, fields
FROM portal_forms
ORDER BY "name";

-- name: get
SELECT id, created_at, updated_at, "name", ask_subject, fields
FROM portal_forms
WHERE id = $1;

-- name: get-for-customer
SELECT form.id, form.created_at, form.updated_at, form.name, form.ask_subject,
    COALESCE((
        SELECT jsonb_agg(entry.field ORDER BY entry.field_order)
        FROM jsonb_array_elements(form.fields) WITH ORDINALITY AS entry(field, field_order)
        WHERE entry.field->>'target' = 'message'
            OR (entry.field->>'target' = 'attribute' AND EXISTS (
                SELECT 1 FROM custom_attribute_definitions AS attribute
                WHERE attribute.key = entry.field->>'attribute_key'
                    AND attribute.applies_to = 'conversation'
                    AND attribute.customer_writable
            ))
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
