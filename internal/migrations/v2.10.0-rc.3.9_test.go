package migrations

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestV2_10_0_RC3_9MatchesSchema(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_9")
	columns := func() []string {
		var out []string
		if err := db.Select(&out, `SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable || ':' || COALESCE(column_default, '')
			FROM information_schema.columns WHERE table_name IN ('campaigns', 'campaign_recipients')
			UNION ALL
			SELECT 'index:' || indexdef FROM pg_indexes WHERE tablename IN ('campaigns', 'campaign_recipients')
			ORDER BY 1`); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := columns()
	if len(want) != 35 {
		t.Fatalf("schema.sql has %d columns and indexes: %v", len(want), want)
	}
	db.MustExec(`DROP TABLE campaign_recipients, campaigns`)
	db.MustExec(`DROP TYPE campaign_status, campaign_recipient_status`)
	for range 2 {
		if err := V2_10_0_RC3_9(db, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	got := columns()
	if len(got) != len(want) {
		t.Fatalf("migration made %v, schema has %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d: migration %q, schema %q", i, got[i], want[i])
		}
	}
}
