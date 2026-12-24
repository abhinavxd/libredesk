package media

import (
	"errors"
	"testing"

	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/media/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

func TestDeletedMessageMediaUnavailable(t *testing.T) {
	db := testutil.NewDB(t, "deleted_message_media")
	lo := logf.New(logf.Opts{})
	m := &Manager{lo: &lo, i18n: testutil.NewI18n(t), rootURL: func() string { return "https://support.example.com" }}
	if err := dbutil.ScanSQLFile("queries.sql", &m.queries, db, efs); err != nil {
		t.Fatal(err)
	}
	var contactID, inboxID, conversationID, messageID int
	if err := db.Get(&contactID, `INSERT INTO users (type, first_name, last_name) VALUES ('contact', 'Customer', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Chat', 'livechat') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&conversationID, `INSERT INTO conversations (contact_id, inbox_id, status_id)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1)) RETURNING id`, contactID, inboxID); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&messageID, `INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type)
		VALUES ($1, 'incoming', 'sent', $2, 'contact') RETURNING id`, conversationID, contactID); err != nil {
		t.Fatal(err)
	}
	var attachments []models.Media
	for _, modelID := range []null.Int{{}, null.IntFrom(0), null.IntFrom(messageID)} {
		var med models.Media
		if err := db.Get(&med, `INSERT INTO media (store, filename, content_type, content_id, size, model_type, model_id, private)
			VALUES ('fs', 'receipt.png', 'image/png', '', 1, 'messages', $1, false) RETURNING id, uuid`, modelID); err != nil {
			t.Fatal(err)
		}
		attachments = append(attachments, med)
		if _, err := m.Get(med.ID, "" /** uuid **/); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Get(0 /** id **/, med.UUID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`DELETE FROM users WHERE id = $1`, contactID); err != nil {
		t.Fatal(err)
	}
	for i, med := range attachments {
		for _, lookup := range []func() (models.Media, error){
			func() (models.Media, error) { return m.Get(med.ID, "" /** uuid **/) },
			func() (models.Media, error) { return m.Get(0 /** id **/, med.UUID) },
		} {
			_, err := lookup()
			if i < 2 {
				if err != nil {
					t.Fatalf("unattached draft became unavailable: %v", err)
				}
				continue
			}
			var missing envelope.Error
			if !errors.As(err, &missing) || missing.ErrorType != envelope.NotFoundError {
				t.Fatalf("deleted contact attachment remained available: %v", err)
			}
		}
	}
}

func TestPendingMediaOwnership(t *testing.T) {
	db := testutil.NewDB(t, "media_ownership")
	lo := logf.New(logf.Opts{})
	m := &Manager{lo: &lo, i18n: testutil.NewI18n(t)}
	if err := dbutil.ScanSQLFile("queries.sql", &m.queries, db, efs); err != nil {
		t.Fatal(err)
	}
	var owner, other int
	for _, id := range []*int{&owner, &other} {
		if err := db.Get(id, `INSERT INTO users (type, first_name, last_name) VALUES ('agent', 'Agent', '') RETURNING id`); err != nil {
			t.Fatal(err)
		}
	}
	for _, uploader := range []int{owner, other, 0} {
		var med models.Media
		if err := db.Get(&med, `INSERT INTO media (store, filename, content_type, content_id, size, model_type, uploaded_by) VALUES ('fs', 'draft.png', 'image/png', '', 1, 'messages', NULLIF($1, 0)) RETURNING id, uuid`, uploader); err != nil {
			t.Fatal(err)
		}
		_, err := m.GetDraftInlineMedia(med.UUID, 0 /** conversationID **/, owner)
		if (err == nil) != (uploader == owner) {
			t.Fatalf("draft access for uploader %d: %v", uploader, err)
		}
		tx, err := db.Beginx()
		if err != nil {
			t.Fatal(err)
		}
		if err := m.LinkMessageMediaTx(tx, 10 /** messageID **/, []models.Media{med, med}, []string{med.UUID, med.UUID}, owner); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		var linked null.Int
		if err := tx.Get(&linked, `SELECT model_id FROM media WHERE id = $1`, med.ID); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		tx.Rollback()
		if linked.Valid != (uploader == owner) {
			t.Fatalf("media linked for uploader %d: %v", uploader, linked)
		}
	}
}

func TestUnlinkedPublicMedia(t *testing.T) {
	db := testutil.NewDB(t, "public_media")
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		t.Fatal(err)
	}
	upload := func(model string) string {
		t.Helper()
		var uuid string
		if err := db.Get(&uuid, `INSERT INTO media (store, filename, content_type, content_id, size, model_type, private, updated_at)
			VALUES ('fs', 'image.png', 'image/png', '', 1, $1, false, NOW() - INTERVAL '8 days') RETURNING uuid`, model); err != nil {
			t.Fatal(err)
		}
		return uuid
	}
	// Paths can be pasted into another form, so the original model alone cannot determine usage.
	logo := upload(models.ModelSettings)
	db.MustExec(`INSERT INTO oidc (provider_url, client_id, client_secret, logo_url) VALUES ('https://example.com', 'id', '', $1)`, PublicURI+"/"+logo)
	db.MustExec(`UPDATE settings SET value = to_jsonb($1::text) WHERE key = 'app.favicon_url'`, PublicURI+"/"+upload(models.ModelSettings))
	db.MustExec(`INSERT INTO inboxes (name, channel, config) VALUES ('Chat', 'livechat', jsonb_build_object('logo_url', $1::text))`, PublicURI+"/"+upload(models.ModelInboxes))
	db.MustExec(`INSERT INTO help_centers (name, slug, theme) VALUES ('Help', 'help', jsonb_build_object('logo_url_dark', $1::text))`, PublicURI+"/"+upload(models.ModelHelpCenters))
	db.MustExec(`INSERT INTO article_collections (help_center_id, name, slug) SELECT id, 'Docs', 'docs' FROM help_centers`)
	db.MustExec(`INSERT INTO help_articles (collection_id, title, slug, meta_image_url) SELECT id, 'Article', 'article', $1 FROM article_collections`, PublicURI+"/"+upload(models.ModelHelpArticles))
	db.MustExec(`UPDATE media SET private = TRUE WHERE uuid = $1`, upload(models.ModelSettings))
	fresh := upload(models.ModelOIDC)
	db.MustExec(`UPDATE media SET updated_at = NOW() WHERE uuid = $1`, fresh)
	check := func(after int, want string) int {
		t.Helper()
		var rows []models.Media
		if err := q.GetNextUnlinkedPublicMedia.Select(&rows, after); err != nil {
			t.Fatal(err)
		}
		if want == "" && len(rows) == 0 {
			return after
		}
		if len(rows) != 1 || rows[0].UUID != want {
			t.Fatalf("cleanup selected %v, want %q", rows, want)
		}
		return rows[0].ID
	}
	check(0, "")
	db.MustExec(`UPDATE oidc SET logo_url = ''`)
	second := upload(models.ModelSettings)
	lastID := check(0, logo)
	check(lastID, second)
	db.MustExec(`UPDATE oidc SET logo_url = $1`, PublicURI+"/"+second)
	check(lastID, "")
}
