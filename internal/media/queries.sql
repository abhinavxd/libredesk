-- name: insert-media
INSERT INTO media (store, filename, content_type, size, meta, model_id, model_type, disposition, content_id, uuid, private, uploaded_by)
VALUES(
  $1,
  $2,
  $3,
  $4,
  $5,
  NULLIF($6, 0),
  NULLIF($7, ''),
  $8,
  $9,
  $10,
  $11,
  $12
)
RETURNING id;

-- name: get-media
SELECT id, created_at, updated_at, "uuid", store, filename, content_type, content_id, model_id, model_type, disposition, "size", meta, private, uploaded_by
FROM media
WHERE
   (($1 > 0 AND id = $1) OR ($2 != '' AND uuid = NULLIF($2, '')::uuid))
   AND (
     model_type IS DISTINCT FROM 'messages'
     OR COALESCE(model_id, 0) = 0
     OR EXISTS (SELECT 1 FROM conversation_messages cm WHERE cm.id = media.model_id)
   );

-- name: get-media-by-uuid
SELECT id, created_at, updated_at, "uuid", store, filename, content_type, content_id, model_id, model_type, disposition, "size", meta, private, uploaded_by
FROM media
WHERE uuid = $1;

-- name: delete-media
DELETE FROM media
WHERE uuid = $1;

-- name: link-message-media
UPDATE media
SET model_type = 'messages',
    model_id = $1,
    content_id = CASE
        WHEN uuid = ANY($3::uuid[]) THEN COALESCE(NULLIF(content_id, ''), 'ldsk-' || uuid::TEXT)
        ELSE content_id
    END
WHERE (id = ANY($2::INT[]) OR uuid = ANY($3::uuid[]))
  AND COALESCE(model_type, 'messages') = 'messages'
  AND COALESCE(model_id, 0) = 0
  AND uploaded_by IS NOT DISTINCT FROM NULLIF($4::INT, 0);

-- name: get-model-media
SELECT id, created_at, updated_at, "uuid", store, filename, content_type, content_id, model_id, model_type, disposition, "size", meta, private, uploaded_by
FROM media
WHERE model_type = $1
    AND model_id = $2;

-- name: get-unlinked-message-media
SELECT id, created_at, updated_at, "uuid", store, filename, content_type, content_id, model_id, model_type, disposition, "size", meta, private, uploaded_by
FROM media
WHERE model_type = 'messages'
  AND (
    ((model_id IS NULL OR model_id = 0) AND created_at < NOW() - INTERVAL '7 days')
    OR (model_id > 0 AND created_at < NOW() - INTERVAL '24 hours' AND NOT EXISTS (SELECT 1 FROM conversation_messages cm WHERE cm.id = media.model_id))
  );

-- name: get-next-unlinked-public-media
SELECT id, created_at, updated_at, "uuid", store, filename, content_type, content_id, model_id, model_type, disposition, "size", meta, private, uploaded_by
FROM media
WHERE id > $1
  AND private = FALSE
  AND model_type IN ('help_articles', 'help_centers', 'inboxes', 'oidc', 'settings')
  AND (model_id IS NULL OR model_id = 0 OR (model_type = 'help_articles' AND NOT EXISTS (SELECT 1 FROM help_articles ha WHERE ha.id = media.model_id)))
  -- A pasted upload path can be reused outside the form that uploaded it.
  AND NOT EXISTS (SELECT 1 FROM settings WHERE key IN ('app.logo_url', 'app.favicon_url') AND POSITION(media.uuid::TEXT IN value::TEXT) > 0)
  AND NOT EXISTS (SELECT 1 FROM oidc WHERE POSITION(media.uuid::TEXT IN logo_url) > 0)
  AND NOT EXISTS (SELECT 1 FROM inboxes WHERE channel = 'livechat' AND POSITION(media.uuid::TEXT IN config::TEXT) > 0)
  AND NOT EXISTS (SELECT 1 FROM help_centers WHERE POSITION(media.uuid::TEXT IN theme::TEXT) > 0)
  AND NOT EXISTS (SELECT 1 FROM help_articles WHERE POSITION(media.uuid::TEXT IN content) > 0 OR POSITION(media.uuid::TEXT IN meta_image_url) > 0)
  AND updated_at < NOW() - INTERVAL '7 days'
ORDER BY id
LIMIT 1;

-- name: link-help-article-media
UPDATE media
SET model_id = $1, updated_at = NOW()
WHERE model_type = 'help_articles'
  AND uuid = ANY($2::uuid[])
  AND (model_id IS NULL OR model_id = 0 OR model_id = $1);

-- name: unlink-help-article-media
UPDATE media
SET model_id = NULL, updated_at = NOW()
WHERE model_type = 'help_articles'
  AND model_id = $1
  AND NOT (uuid = ANY($2::uuid[]));

-- name: content-id-exists
SELECT m.uuid
FROM media m
INNER JOIN conversation_messages cm ON cm.id = m.model_id
WHERE m.model_type = 'messages'
  AND m.content_id = $1
  AND cm.conversation_id = (SELECT id FROM conversations WHERE uuid = $2::uuid LIMIT 1);

-- name: get-media-by-content-ids
SELECT m.id, m.created_at, m.updated_at, m."uuid", m.store, m.filename, m.content_type, m.content_id, m.model_id, m.model_type, m.disposition, m."size", m.meta, m.private, m.uploaded_by
FROM media m
INNER JOIN conversation_messages cm ON cm.id = m.model_id
WHERE m.model_type = 'messages'
  AND m.content_id = ANY($1)
  AND cm.conversation_id = (SELECT id FROM conversations WHERE uuid = $2::uuid LIMIT 1);

-- name: get-draft-inline-media
SELECT m.id, m.created_at, m.updated_at, m."uuid", m.store, m.filename, m.content_type, m.content_id, m.model_id, m.model_type, m.disposition, m."size", m.meta, m.private, m.uploaded_by
FROM media m
LEFT JOIN conversation_messages cm ON cm.id = m.model_id AND m.model_type = 'messages'
WHERE m.uuid = $1
  AND (
    (COALESCE(m.model_id, 0) = 0 AND m.uploaded_by = $3 AND COALESCE(m.model_type, 'messages') = 'messages')
    OR cm.conversation_id = $2
  );
