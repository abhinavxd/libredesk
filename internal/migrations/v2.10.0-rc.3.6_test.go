package migrations

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestV2_10_0_RC3_6AddsTheAPIChannel(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_6")
	for range 2 {
		if err := V2_10_0_RC3_6(db, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := db.Get(&n, `SELECT COUNT(*) FROM pg_enum e JOIN pg_type t ON t.oid = e.enumtypid WHERE t.typname = 'channels' AND e.enumlabel = 'api'`); err != nil || n != 1 {
		t.Fatalf("api channel: %d %v", n, err)
	}
}
