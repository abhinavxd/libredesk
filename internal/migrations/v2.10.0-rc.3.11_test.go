package migrations

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestV2_10_0_RC3_11MatchesSchema(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_11")
	rows := func() []string {
		var out []string
		if err := db.Select(&out, `SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable || ':' || COALESCE(column_default, '')
			FROM information_schema.columns
			WHERE table_name IN ('api_idempotency_keys', 'whatsapp_message_pricing')
			UNION ALL
			SELECT 'index:' || indexdef FROM pg_indexes
			WHERE tablename IN ('api_idempotency_keys', 'whatsapp_message_pricing')
			UNION ALL
			SELECT 'constraint:' || conname || ':' || pg_get_constraintdef(oid) FROM pg_constraint
			WHERE conrelid IN ('api_idempotency_keys'::regclass, 'whatsapp_message_pricing'::regclass)
			UNION ALL
			SELECT 'setting:' || key || ':' || value::text FROM settings WHERE key = 'whatsapp.rates'
			ORDER BY 1`); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := rows()
	if len(want) != 31 {
		t.Fatalf("schema.sql has %d rows: %v", len(want), want)
	}
	db.MustExec(`DROP TABLE api_idempotency_keys`)
	db.MustExec(`DROP TABLE whatsapp_message_pricing`)
	db.MustExec(`DELETE FROM settings WHERE key = 'whatsapp.rates'`)
	for range 2 {
		if err := V2_10_0_RC3_11(db, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	got := rows()
	if len(got) != len(want) {
		t.Fatalf("migration made %v, schema has %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d: migration %q, schema %q", i, got[i], want[i])
		}
	}
}
