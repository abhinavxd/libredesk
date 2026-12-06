package migrations

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestV2_10_0_RC3_10MatchesSchema(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_10")
	columns := func() []string {
		var out []string
		if err := db.Select(&out, `SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable || ':' || COALESCE(column_default, '')
			FROM information_schema.columns
			WHERE table_name = 'message_reactions' OR (table_name = 'conversation_messages' AND column_name = 'scheduled_at')
			UNION ALL
			SELECT 'index:' || indexdef FROM pg_indexes
			WHERE tablename = 'message_reactions' OR indexname = 'index_conversation_messages_on_scheduled_at'
			UNION ALL
			SELECT 'constraint:' || conname || ':' || pg_get_constraintdef(oid) FROM pg_constraint
			WHERE conrelid = 'message_reactions'::regclass
			ORDER BY 1`); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := columns()
	if len(want) != 14 {
		t.Fatalf("schema.sql has %d columns, indexes and constraints: %v", len(want), want)
	}
	db.MustExec(`DROP TABLE message_reactions`)
	db.MustExec(`DROP INDEX index_conversation_messages_on_scheduled_at`)
	db.MustExec(`ALTER TABLE conversation_messages DROP COLUMN scheduled_at`)
	for range 2 {
		if err := V2_10_0_RC3_10(db, nil, nil); err != nil {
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
