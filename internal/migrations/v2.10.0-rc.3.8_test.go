package migrations

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestV2_10_0_RC3_8MatchesSchema(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_8")
	columns := func() []string {
		var out []string
		if err := db.Select(&out, `SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable || ':' || COALESCE(column_default, '')
			FROM information_schema.columns
			WHERE table_name IN ('contact_consent_events', 'contact_tags', 'contact_segments')
				OR (table_name = 'users' AND column_name LIKE 'marketing_consent%')
			ORDER BY table_name, column_name`); err != nil {
			t.Fatal(err)
		}
		return out
	}
	settings := func() []string {
		var out []string
		if err := db.Select(&out, `SELECT key || '=' || value::text FROM settings WHERE key LIKE 'marketing.%' ORDER BY key`); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want, wantSettings := columns(), settings()
	if len(want) != 18 || len(wantSettings) != 4 {
		t.Fatalf("schema.sql has %d columns and %d settings: %v", len(want), len(wantSettings), want)
	}
	db.MustExec(`DROP TABLE campaign_recipients, campaigns, contact_consent_events, contact_tags, contact_segments`)
	db.MustExec(`ALTER TABLE users DROP COLUMN marketing_consent, DROP COLUMN marketing_consent_at`)
	db.MustExec(`DROP TYPE marketing_consent`)
	db.MustExec(`DELETE FROM settings WHERE key LIKE 'marketing.%'`)
	db.MustExec(`UPDATE roles SET permissions = array_remove(array_remove(permissions, 'contacts:import'), 'campaigns:manage')`)
	for range 2 {
		if err := V2_10_0_RC3_8(db, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	got := columns()
	if len(got) != len(want) {
		t.Fatalf("migration made %v, schema has %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("column %d: migration %q, schema %q", i, got[i], want[i])
		}
	}
	if gs := settings(); len(gs) != len(wantSettings) || gs[0] != wantSettings[0] {
		t.Errorf("settings: migration %v, schema %v", gs, wantSettings)
	}
	var n int
	db.Get(&n, `SELECT count(*) FROM roles WHERE name = 'Admin' AND permissions @> ARRAY['contacts:import', 'campaigns:manage']`)
	if n != 1 {
		t.Error("Admin role lacks the new permissions")
	}
}
