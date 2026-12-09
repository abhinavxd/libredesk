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
		DELETE FROM settings WHERE key LIKE 'portal.%';
	`)

	db.MustExec(`INSERT INTO settings (key, value) VALUES ('migrations', '["v2.10.0"]'::jsonb) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`)
	_, pending, err := getPendingMigrations(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].version != "v2.11.0" {
		t.Fatalf("portal migration must run after the released version, got %+v", pending)
	}
	for range 2 {
		if err := pending[0].fn(db, nil /** fs **/, nil /** ko **/); err != nil {
			t.Fatalf("running portal migration: %v", err)
		}
	}
	var id int
	if err := db.Get(&id, `INSERT INTO portal_forms (name) VALUES ('Support') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := recordMigrationVersion("v2.11.0", db); err != nil {
		t.Fatal(err)
	}
	_, pending, err = getPendingMigrations(db)
	if err != nil || len(pending) != 0 {
		t.Fatalf("completed portal upgrade remains pending: %+v, %v", pending, err)
	}
}
