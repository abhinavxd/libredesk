package migrations

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestV2_10_0_RC3_3MatchesSchema(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_3")
	column := func() string {
		var out string
		if err := db.Get(&out, `SELECT COALESCE(MAX(data_type || ':' || is_nullable), '')
			FROM information_schema.columns
			WHERE table_name = 'conversation_messages' AND column_name = 'send_locked_until'`); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := column()
	if want == "" {
		t.Fatal("schema.sql has no conversation_messages.send_locked_until")
	}
	db.MustExec(`ALTER TABLE conversation_messages DROP COLUMN send_locked_until`)
	for range 2 {
		if err := V2_10_0_RC3_3(db, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := column(); got != want {
		t.Fatalf("migration made %q, schema has %q", got, want)
	}
}
