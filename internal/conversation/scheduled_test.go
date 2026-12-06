package conversation

import (
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestScheduledRepliesWaitForTheirTime(t *testing.T) {
	db := testutil.NewDB(t, "conversation")
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		t.Fatalf("preparing conversation queries: %v", err)
	}
	conversationA, conversationB, senderID := seedOutgoingOrderTest(t, db)

	scheduled := insertPendingMessage(t, db, conversationA, senderID, "later")
	db.MustExec(`UPDATE conversation_messages SET scheduled_at = NOW() + INTERVAL '1 hour', created_at = NOW() + INTERVAL '1 hour' WHERE id = $1`, scheduled)
	now := insertPendingMessage(t, db, conversationA, senderID, "now")
	other := insertPendingMessage(t, db, conversationB, senderID, "b")

	// The scheduled reply holds no later reply back.
	assertPendingMessageIDs(t, q.GetOutgoingPendingMessages, nil, []int{now, other})
	db.MustExec(`UPDATE conversation_messages SET status = 'sent' WHERE id IN ($1, $2)`, now, other)
	assertPendingMessageIDs(t, q.GetOutgoingPendingMessages, nil, nil)

	// Once due, it goes out.
	db.MustExec(`UPDATE conversation_messages SET scheduled_at = NOW() - INTERVAL '1 second' WHERE id = $1`, scheduled)
	assertPendingMessageIDs(t, q.GetOutgoingPendingMessages, nil, []int{scheduled})
}

func TestCancelAndSendNowScheduledReply(t *testing.T) {
	db := testutil.NewDB(t, "conversation")
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		t.Fatalf("preparing conversation queries: %v", err)
	}
	conversationA, _, senderID := seedOutgoingOrderTest(t, db)
	var convUUID string
	if err := db.Get(&convUUID, `SELECT uuid FROM conversations WHERE id = $1`, conversationA); err != nil {
		t.Fatal(err)
	}
	schedule := func(content string) string {
		t.Helper()
		id := insertPendingMessage(t, db, conversationA, senderID, content)
		db.MustExec(`UPDATE conversation_messages SET scheduled_at = NOW() + INTERVAL '1 hour' WHERE id = $1`, id)
		var uuid string
		if err := db.Get(&uuid, `SELECT uuid FROM conversation_messages WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		return uuid
	}

	first := schedule("first")
	var id int
	// Another agent cannot cancel it, an admin (sender 0) or its sender can.
	if err := q.CancelScheduledMessage.Get(&id, first, convUUID, senderID+1000); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cancel by another agent: %v", err)
	}
	if err := q.CancelScheduledMessage.Get(&id, first, convUUID, senderID); err != nil {
		t.Fatalf("cancel by sender: %v", err)
	}
	var left int
	if err := db.Get(&left, `SELECT COUNT(*) FROM conversation_messages WHERE uuid = $1`, first); err != nil || left != 0 {
		t.Fatalf("cancelled reply still stored: %d %v", left, err)
	}

	second := schedule("second")
	var createdAt sql.NullTime
	if err := q.SendScheduledMessageNow.Get(&createdAt, second, convUUID, 0); err != nil {
		t.Fatalf("send now: %v", err)
	}
	var due bool
	if err := db.Get(&due, `SELECT scheduled_at <= NOW() FROM conversation_messages WHERE uuid = $1`, second); err != nil || !due {
		t.Fatalf("reply not due after send now: %v %v", due, err)
	}
	// A reply that is due can no longer be cancelled or brought forward.
	if err := q.CancelScheduledMessage.Get(&id, second, convUUID, 0); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cancel of a due reply: %v", err)
	}
	if err := q.SendScheduledMessageNow.Get(&createdAt, second, convUUID, 0); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("send now of a due reply: %v", err)
	}
}

func TestMessageReactions(t *testing.T) {
	db := testutil.NewDB(t, "conversation")
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		t.Fatalf("preparing conversation queries: %v", err)
	}
	conversationA, _, agentID := seedOutgoingOrderTest(t, db)
	var contactID, otherAgentID, inboxID int
	if err := db.QueryRow(`SELECT contact_id, inbox_id FROM conversations WHERE id = $1`, conversationA).Scan(&contactID, &inboxID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`INSERT INTO users (type, email, first_name) VALUES ('agent', 'reaction-agent@example.test', 'Other') RETURNING id`).Scan(&otherAgentID); err != nil {
		t.Fatal(err)
	}
	messageID := insertPendingMessage(t, db, conversationA, agentID, "hola")
	db.MustExec(`UPDATE conversation_messages SET status = 'sent', source_id = 'wamid.X' WHERE id = $1`, messageID)

	var target ReactionTarget
	if err := q.GetReactionTargetBySourceID.Get(&target, "wamid.X", inboxID); err != nil {
		t.Fatalf("target by source id: %v", err)
	}
	if target.ID != messageID || target.ContactID != contactID {
		t.Fatalf("wrong target %+v", target)
	}
	if err := q.GetReactionTargetBySourceID.Get(&target, "wamid.X", inboxID+1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("target of another inbox: %v", err)
	}

	reactions := func() []map[string]any {
		t.Helper()
		var raw json.RawMessage
		if err := q.GetMessageReactions.Get(&raw, messageID); err != nil {
			t.Fatal(err)
		}
		var out []map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	q.SetUserReaction.MustExec(messageID, contactID, "👍")
	q.SetAgentReaction.MustExec(messageID, agentID, "❤️")
	// The business has one reaction, so the other agent's replaces it. The contact's stays.
	q.SetAgentReaction.MustExec(messageID, otherAgentID, "🙏")
	got := reactions()
	if len(got) != 2 || got[0]["emoji"] != "👍" || got[0]["sender_type"] != "contact" || got[1]["emoji"] != "🙏" || got[1]["sender_type"] != "agent" {
		t.Fatalf("reactions %v", got)
	}
	// The contact changes theirs, then the agent removes the business's.
	q.SetUserReaction.MustExec(messageID, contactID, "😂")
	q.ClearAgentReactions.MustExec(messageID)
	got = reactions()
	if len(got) != 1 || got[0]["emoji"] != "😂" {
		t.Fatalf("reactions %v", got)
	}
	q.DeleteUserReaction.MustExec(messageID, contactID)
	if got = reactions(); len(got) != 0 {
		t.Fatalf("reactions %v", got)
	}
}

func TestValidReaction(t *testing.T) {
	for in, want := range map[string]bool{
		"":      true,
		"👍":     true,
		"❤️":    true,
		"👍🏽":    true,
		"👨‍👩‍👧": true,
		"🇪🇸":    true,
		"1️⃣":   true,
		"#️⃣":   true,
		"a":     false,
		"ok":    false,
		"1":     false,
		"👍 ":    false,
		"<b>":   false,
		"👍👍👍👍👍👍👍👍👍👍👍": false,
	} {
		if got := ValidReaction(in); got != want {
			t.Errorf("ValidReaction(%q) = %v, want %v", in, got, want)
		}
	}
}
