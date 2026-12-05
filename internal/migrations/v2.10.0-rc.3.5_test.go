package migrations

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestV2_10_0_RC3_5MatchesSchema(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_5")
	columns := func() []string {
		var out []string
		if err := db.Select(&out, `SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable || ':' || COALESCE(column_default, '')
			FROM information_schema.columns
			WHERE table_name = 'ai_assistant_webhooks'
			ORDER BY table_name, column_name`); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := columns()
	if len(want) != 7 {
		t.Fatalf("schema.sql has %d bot webhook columns", len(want))
	}
	db.MustExec(`DROP TABLE ai_assistant_webhooks`)
	for range 2 {
		if err := V2_10_0_RC3_5(db, nil, nil); err != nil {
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
