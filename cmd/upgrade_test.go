package main

import (
	"encoding/json"
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestPortalMigrationRunsAfterReleasedVersions(t *testing.T) {
	db := testutil.NewDB(t, "portal_upgrade")
	db.MustExec(`
		ALTER TABLE help_articles DROP COLUMN portal_form_id;
		ALTER TABLE oidc DROP COLUMN enabled_for_portal;
		DROP TABLE portal_forms;
		DELETE FROM settings WHERE key LIKE 'portal.%';
	`)

	for _, version := range []string{"v2.9.0", "v2.10.0-rc.3", "v2.10.0"} {
		history, err := json.Marshal([]string{version})
		if err != nil {
			t.Fatal(err)
		}
		db.MustExec(`INSERT INTO settings (key, value) VALUES ('migrations', $1) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, string(history))
		_, pending, err := getPendingMigrations(db)
		if err != nil {
			t.Fatal(err)
		}
		if len(pending) != 1 || pending[0].version != "v2.11.0" {
			t.Fatalf("portal migration must run after %s, got %+v", version, pending)
		}
		if err := pending[0].fn(db, nil /** fs **/, nil /** ko **/); err != nil {
			t.Fatalf("running portal migration after %s: %v", version, err)
		}
	}

	var settings int
	if err := db.Get(&settings, `SELECT COUNT(*) FROM settings WHERE key LIKE 'portal.%'`); err != nil || settings != 6 {
		t.Fatalf("expected six portal settings after repeated upgrades, got %d: %v", settings, err)
	}
	if _, err := db.Exec(`UPDATE oidc SET enabled_for_portal = false`); err != nil {
		t.Fatal(err)
	}
	var id int
	if err := db.Get(&id, `INSERT INTO portal_forms (name) VALUES ('Support') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE help_articles SET portal_form_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := recordMigrationVersion("v2.11.0", db); err != nil {
		t.Fatal(err)
	}
	_, pending, err := getPendingMigrations(db)
	if err != nil || len(pending) != 0 {
		t.Fatalf("completed portal upgrade remains pending: %+v, %v", pending, err)
	}
}
