package retention

import (
	"context"
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/jmoiron/sqlx"
	"github.com/zerodha/logf"
)

func TestSweepDeletesOnlyExpiredData(t *testing.T) {
	db := testutil.NewDB(t, "retention")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})

	var inboxID, agentID int
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Soporte', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&agentID, `INSERT INTO users (type, email, first_name) VALUES ('agent', 'agent@example.com', 'Agent') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	contact := func(email, age string) int {
		var id int
		if err := db.Get(&id, `INSERT INTO users (type, email, first_name, created_at, updated_at) VALUES ('contact', $1, 'C', NOW() - $2::interval, NOW() - $2::interval) RETURNING id`, email, age); err != nil {
			t.Fatal(err)
		}
		return id
	}
	conversation := func(contactID int, status, lastMessage string) int {
		var id int
		if err := db.Get(&id, `INSERT INTO conversations (contact_id, inbox_id, status_id, last_message_at)
			VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE name = $3), NOW() - $4::interval) RETURNING id`, contactID, inboxID, status, lastMessage); err != nil {
			t.Fatal(err)
		}
		db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, content, text_content, content_type)
			VALUES ($1, $2, 'contact', 'incoming', 'received', 'hola', 'hola', 'text')`, id, contactID)
		return id
	}

	oldContact := contact("old@example.com", "400 days")
	oldResolved := conversation(oldContact, "Resolved", "400 days")
	oldClosed := conversation(oldContact, "Closed", "400 days")
	oldOpen := conversation(contact("open@example.com", "400 days"), "Open", "400 days")
	recentResolved := conversation(contact("recent@example.com", "400 days"), "Resolved", "10 days")
	lonelyNew := contact("new@example.com", "5 days")
	db.MustExec(`INSERT INTO activity_logs (activity_type, activity_description, actor_id, target_model_type, target_model_id, created_at)
		VALUES ('agent_login', 'old', $1, 'user', $2, NOW() - INTERVAL '400 days'), ('agent_login', 'new', $1, 'user', $2, NOW())`, agentID, int64(agentID))

	m := New(Opts{DB: db, Lo: &lo, ConversationDays: 365, ContactDays: 30, ActivityLogDays: 90})
	res, err := m.Sweep(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Conversations != 2 || res.Contacts != 1 || res.ActivityLogs != 1 {
		t.Fatalf("result %+v", res)
	}
	exists := func(table string, id int) bool {
		var ok bool
		if err := db.Get(&ok, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE id = $1)`, id); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for _, id := range []int{oldResolved, oldClosed} {
		if exists("conversations", id) {
			t.Fatalf("expired conversation %d kept", id)
		}
	}
	for _, id := range []int{oldOpen, recentResolved} {
		if !exists("conversations", id) {
			t.Fatalf("conversation %d deleted too early", id)
		}
	}
	if exists("users", oldContact) {
		t.Fatal("contact left without conversations was kept")
	}
	if !exists("users", lonelyNew) || !exists("users", agentID) {
		t.Fatal("a recent contact or an agent was deleted")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE conversation_id IN ($1, $2)`, oldResolved, oldClosed); n != 0 {
		t.Fatalf("%d messages of deleted conversations kept", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM activity_logs`); n != 1 {
		t.Fatalf("%d activity logs", n)
	}

	// Nothing configured: nothing deleted.
	if New(Opts{DB: db, Lo: &lo}).Enabled() {
		t.Fatal("enabled without periods")
	}
}

func count(t *testing.T, db *sqlx.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.Get(&n, q, args...); err != nil {
		t.Fatal(err)
	}
	return n
}
