package conversation

import (
	"errors"
	"fmt"
	"net/textproto"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/zerodha/logf"
)

type sendRetryFixture struct {
	db     *sqlx.DB
	m      *Manager
	convID int
	first  string
	second string
}

func newSendRetryFixture(t *testing.T, maxRetries int) sendRetryFixture {
	t.Helper()
	db := testutil.NewDB(t, "send_retry")
	lo := logf.New(logf.Opts{})
	m := &Manager{db: db, lo: &lo, i18n: testutil.NewI18n(t), sendMaxRetries: maxRetries, sendRetryBackoff: time.Minute}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	var contactID, inboxID, convID int
	if err := db.Get(&contactID, `INSERT INTO users (type, first_name, last_name, email) VALUES ('contact', 'Customer', '', 'c@example.com') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Support', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&convID, `INSERT INTO conversations (contact_id, inbox_id, status_id, subject)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1), 'Help') RETURNING id`, contactID, inboxID); err != nil {
		t.Fatal(err)
	}
	var uuids []string
	if err := db.Select(&uuids, `INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type, content, text_content, content_type)
		SELECT $1, 'outgoing', 'pending', $2, 'agent', 'reply ' || n, 'reply ' || n, 'text' FROM generate_series(1, 2) AS n
		RETURNING uuid`, convID, contactID); err != nil {
		t.Fatal(err)
	}
	return sendRetryFixture{db: db, m: m, convID: convID, first: uuids[0], second: uuids[1]}
}

func (f sendRetryFixture) pending(t *testing.T) []models.Message {
	t.Helper()
	var out []models.Message
	if err := f.m.q.GetOutgoingPendingMessages.Select(&out, pq.Array([]int{}), 100, 0); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f sendRetryFixture) message(t *testing.T, uuid string) models.Message {
	t.Helper()
	var msg models.Message
	if err := f.db.Get(&msg, `SELECT uuid, status, send_attempts, next_send_at FROM conversation_messages WHERE uuid = $1`, uuid); err != nil {
		t.Fatal(err)
	}
	return msg
}

var errSMTPBusy = &textproto.Error{Code: 451, Msg: "mailbox busy, try later"}

func TestATransientFailureKeepsTheMessagePendingAndHoldsTheConversation(t *testing.T) {
	f := newSendRetryFixture(t, 3)
	first := f.pending(t)
	if len(first) != 1 || first[0].UUID != f.first {
		t.Fatalf("scanner returned %+v, want only the oldest message", first)
	}

	if !f.m.scheduleSendRetry(first[0], "email", fmt.Errorf("sending: %w", errSMTPBusy)) {
		t.Fatal("a transient error was not scheduled for retry")
	}
	msg := f.message(t, f.first)
	if msg.Status != models.MessageStatusPending || msg.SendAttempts != 1 || msg.NextSendAt == nil || !msg.NextSendAt.After(time.Now()) {
		t.Fatalf("after a transient failure: status %s, attempts %d, next %v", msg.Status, msg.SendAttempts, msg.NextSendAt)
	}
	if got := f.pending(t); len(got) != 0 {
		t.Fatalf("scanner returned %d messages while the oldest waits; the later reply would overtake it", len(got))
	}

	f.db.MustExec(`UPDATE conversation_messages SET next_send_at = NOW() - INTERVAL '1 second' WHERE uuid = $1`, f.first)
	due := f.pending(t)
	if len(due) != 1 || due[0].UUID != f.first || due[0].SendAttempts != 1 {
		t.Fatalf("due retry not returned with its attempt count: %+v", due)
	}
}

func TestPermanentFailuresAndExhaustedRetriesAreNotRetried(t *testing.T) {
	f := newSendRetryFixture(t, 2)
	msg := f.pending(t)[0]

	if f.m.scheduleSendRetry(msg, "email", errors.New("recipient address rejected")) {
		t.Fatal("a permanent error was scheduled for retry")
	}
	msg.SendAttempts = 2
	if f.m.scheduleSendRetry(msg, "email", errSMTPBusy) {
		t.Fatal("a message past its retry budget was scheduled again")
	}
	f.m.sendMaxRetries = 0
	msg.SendAttempts = 0
	if f.m.scheduleSendRetry(msg, "email", errSMTPBusy) {
		t.Fatal("retries happened with automatic retries disabled")
	}
}

func TestARetryByHandStartsAFreshRetryBudget(t *testing.T) {
	f := newSendRetryFixture(t, 3)
	f.db.MustExec(`UPDATE conversation_messages SET status = 'failed', send_attempts = 3, next_send_at = NOW() WHERE uuid = $1`, f.first)

	if _, err := f.m.q.MarkMessagePendingForRetry.Exec(f.first); err != nil {
		t.Fatal(err)
	}
	if msg := f.message(t, f.first); msg.Status != models.MessageStatusPending || msg.SendAttempts != 0 || msg.NextSendAt != nil {
		t.Fatalf("manual retry kept the old budget: %+v", msg)
	}
}

func TestSendRetryDelayDoublesUpToTheCap(t *testing.T) {
	for retry, want := range map[int]time.Duration{1: 30 * time.Second, 2: time.Minute, 3: 2 * time.Minute, 20: maxSendRetryBackoff} {
		if got := sendRetryDelay(30*time.Second, retry); got != want {
			t.Errorf("sendRetryDelay(30s, %d) = %s, want %s", retry, got, want)
		}
	}
}
