package migrations

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestV2_10_0_RC3_2MatchesSchema(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_2")
	columns := func() []string {
		var out []string
		if err := db.Select(&out, `SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable || ':' || COALESCE(column_default, '')
			FROM information_schema.columns
			WHERE table_name = 'webhook_deliveries' OR (table_name = 'conversation_messages' AND column_name IN ('send_attempts', 'next_send_at'))
			ORDER BY table_name, column_name`); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := columns()
	if len(want) == 0 {
		t.Fatal("schema.sql has no webhook_deliveries table")
	}

	db.MustExec(`DROP TABLE webhook_deliveries; DROP TYPE webhook_delivery_status;
		ALTER TABLE conversation_messages DROP COLUMN send_attempts, DROP COLUMN next_send_at`)
	for range 2 {
		if err := V2_10_0_RC3_2(db, nil, nil); err != nil {
			t.Fatal(err)
		}
	}

	got := columns()
	if len(got) != len(want) {
		t.Fatalf("migration made %d columns, schema has %d:\n%v\n%v", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("column %d: migration %q, schema %q", i, got[i], want[i])
		}
	}
}
