package migrations

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestV2_10_0_RC3_4MatchesSchema(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_4")
	columns := func() []string {
		var out []string
		if err := db.Select(&out, `SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable || ':' || COALESCE(column_default, '')
			FROM information_schema.columns
			WHERE table_name IN ('user_two_factor', 'user_recovery_codes')
			ORDER BY table_name, column_name`); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := columns()
	if len(want) != 10 {
		t.Fatalf("schema.sql has %d two-factor columns", len(want))
	}
	db.MustExec(`DROP TABLE user_two_factor, user_recovery_codes`)
	for range 2 {
		if err := V2_10_0_RC3_4(db, nil, nil); err != nil {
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
}
