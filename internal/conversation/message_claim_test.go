package conversation

import (
	"sync"
	"testing"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/lib/pq"
)

func TestInstancesNeverClaimTheSameOutgoingMessage(t *testing.T) {
	db := testutil.NewDB(t, "conversation_claim")
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		t.Fatal(err)
	}
	conversationA, conversationB, senderID := seedOutgoingOrderTest(t, db)
	firstA := insertPendingMessage(t, db, conversationA, senderID, "a1")
	secondA := insertPendingMessage(t, db, conversationA, senderID, "a2")
	firstB := insertPendingMessage(t, db, conversationB, senderID, "b1")

	claim := func(limit int) []int {
		t.Helper()
		var msgs []models.Message
		if err := q.GetOutgoingPendingMessages.Select(&msgs, pq.Array([]int{}), limit, 300); err != nil {
			t.Fatal(err)
		}
		ids := make([]int, len(msgs))
		for i, m := range msgs {
			ids[i] = m.ID
		}
		return ids
	}

	// Many instances scanning at once: each due message goes to exactly one of them.
	var mu sync.Mutex
	seen := map[int]int{}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			ids := claim(10)
			mu.Lock()
			for _, id := range ids {
				seen[id]++
			}
			mu.Unlock()
		})
	}
	wg.Wait()
	if len(seen) != 2 || seen[firstA] != 1 || seen[firstB] != 1 {
		t.Fatalf("claims = %v, want %d and %d once each", seen, firstA, firstB)
	}

	// While a1 is claimed, a2 waits behind it rather than going to another instance.
	if ids := claim(10); len(ids) != 0 {
		t.Fatalf("claimed %v while the first messages were held", ids)
	}

	// Once a1 is sent, a2 is next; a lapsed claim (an instance died) is picked up again.
	db.MustExec(`UPDATE conversation_messages SET status = 'sent' WHERE id = $1`, firstA)
	db.MustExec(`UPDATE conversation_messages SET send_locked_until = NOW() - INTERVAL '1 second' WHERE id = $1`, firstB)
	if ids := claim(10); len(ids) != 2 || ids[0] != secondA || ids[1] != firstB {
		t.Fatalf("claimed %v, want [%d %d]", ids, secondA, firstB)
	}

	// Scheduling a retry releases the claim, so it goes out when due from any instance.
	var uuid string
	if err := db.Get(&uuid, `SELECT uuid FROM conversation_messages WHERE id = $1`, firstB); err != nil {
		t.Fatal(err)
	}
	if _, err := q.ScheduleMessageSendRetry.Exec(uuid, 0); err != nil {
		t.Fatal(err)
	}
	if ids := claim(1); len(ids) != 1 || ids[0] != firstB {
		t.Fatalf("claimed %v after the retry was scheduled, want [%d]", ids, firstB)
	}
}
