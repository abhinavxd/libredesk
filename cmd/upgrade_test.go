package main

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestPortalMigrationRunsAfterReleasedVersion(t *testing.T) {
	db := testutil.NewDB(t, "portal_upgrade")
	db.MustExec(`
		ALTER TABLE help_articles DROP COLUMN portal_form_id;
		ALTER TABLE oidc DROP COLUMN enabled_for_portal;
		DROP TABLE portal_forms;
		ALTER TABLE custom_attribute_definitions DROP COLUMN customer_writable;
		DELETE FROM settings WHERE key LIKE 'portal.%';
	`)
	var referencedID int
	if err := db.Get(&referencedID, `INSERT INTO custom_attribute_definitions (name, description, applies_to, key, data_type) VALUES ('Reference', 'Existing customer field', 'contact', 'reference', 'text') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO inboxes (name, channel, config) VALUES ('Chat', 'livechat', jsonb_build_object('prechat_form', jsonb_build_object('users', jsonb_build_object('fields', jsonb_build_array(jsonb_build_object('custom_attribute_id', $1::int))))))`, referencedID)

	db.MustExec(`INSERT INTO settings (key, value) VALUES ('migrations', '["v2.11.0"]'::jsonb) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`)
	_, pending, err := getPendingMigrations(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].version != "v2.12.0-rc.1" {
		t.Fatalf("portal migration must run after the released version, got %+v", pending)
	}
	if err := pending[0].fn(db, nil /** fs **/, nil /** ko **/); err != nil {
		t.Fatalf("running portal migration: %v", err)
	}
	var writable bool
	if err := db.Get(&writable, `SELECT customer_writable FROM custom_attribute_definitions WHERE id = $1`, referencedID); err != nil || !writable {
		t.Fatalf("upgrade disabled an existing customer field: %v", err)
	}
	var maxFiles, maxSize int
	if err := db.Get(&maxFiles, `SELECT value::integer FROM settings WHERE key='portal.max_attachments'`); err != nil || maxFiles != 5 {
		t.Fatalf("incorrect default file count: %d, %v", maxFiles, err)
	}
	if err := db.Get(&maxSize, `SELECT value::integer FROM settings WHERE key='portal.max_attachment_size_mb'`); err != nil || maxSize != 0 {
		t.Fatalf("incorrect inherited file size: %d, %v", maxSize, err)
	}
	db.MustExec(`UPDATE settings SET value='2'::jsonb WHERE key IN ('portal.max_attachments','portal.max_attachment_size_mb')`)
	db.MustExec(`UPDATE custom_attribute_definitions SET customer_writable = false WHERE id = $1`, referencedID)
	if err := pending[0].fn(db, nil /** fs **/, nil /** ko **/); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&writable, `SELECT customer_writable FROM custom_attribute_definitions WHERE id = $1`, referencedID); err != nil || writable {
		t.Fatalf("repeated upgrade undid an admin's permission change: %v", err)
	}
	if err := db.Get(&maxFiles, `SELECT value::integer FROM settings WHERE key='portal.max_attachments'`); err != nil || maxFiles != 2 {
		t.Fatalf("repeated upgrade reset file count: %d, %v", maxFiles, err)
	}
	if err := db.Get(&maxSize, `SELECT value::integer FROM settings WHERE key='portal.max_attachment_size_mb'`); err != nil || maxSize != 2 {
		t.Fatalf("repeated upgrade reset file size: %d, %v", maxSize, err)
	}
	var id int
	if err := db.Get(&id, `INSERT INTO portal_forms (name) VALUES ('Support') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := recordMigrationVersion("v2.12.0-rc.1", db); err != nil {
		t.Fatal(err)
	}
	_, pending, err = getPendingMigrations(db)
	if err != nil || len(pending) != 0 {
		t.Fatalf("completed portal upgrade remains pending: %+v, %v", pending, err)
	}
}
