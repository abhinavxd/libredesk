package migrations

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestV2_10_0_RC3_7AddsTheMetaChannels(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_7")
	for range 2 {
		if err := V2_10_0_RC3_7(db, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := db.Get(&n, `SELECT COUNT(*) FROM pg_enum e JOIN pg_type t ON t.oid = e.enumtypid WHERE t.typname = 'channels' AND e.enumlabel IN ('messenger', 'instagram')`); err != nil || n != 2 {
		t.Fatalf("meta channels: %d %v", n, err)
	}
}
