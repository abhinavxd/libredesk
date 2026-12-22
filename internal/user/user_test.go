package user

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/zerodha/logf"
	"golang.org/x/crypto/bcrypt"
)

func TestWidgetPingAfterLogin(t *testing.T) {
	m, db := newTestManager(t)
	id := insertVisitor(t, db, "visitor@example.com")
	if wasOffline, err := m.UpdateWidgetLastActive(id, "" /** externalUserID **/); err != nil || !wasOffline {
		t.Fatalf("expected visitor to come online, got %v, %v", wasOffline, err)
	}

	db.MustExec(`UPDATE users SET type = 'contact', external_user_id = 'alice', availability_status = 'offline' WHERE id = $1`, id)
	if _, err := m.UpdateWidgetLastActive(id, "" /** externalUserID **/); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected the old visitor ping to be rejected, got %v", err)
	}
	if wasOffline, err := m.UpdateWidgetLastActive(id, "alice"); err != nil || !wasOffline {
		t.Fatalf("expected only the signed in tab to bring the contact online, got %v, %v", wasOffline, err)
	}
	if wasOffline, err := m.UpdateWidgetLastActive(id, "alice"); err != nil || wasOffline {
		t.Fatalf("expected the contact to stay online, got %v, %v", wasOffline, err)
	}
}

func TestVisitorUpdatesAfterUpgrade(t *testing.T) {
	m, db := newTestManager(t)
	source := insertVisitor(t, db, "sam@example.com")
	target := insertVisitor(t, db, "other@example.com")
	if upgraded, err := m.UpgradeVisitorToContact(target, "other@example.com"); err != nil || !upgraded {
		t.Fatalf("expected target upgrade, got %v, %v", upgraded, err)
	}
	var id int
	if err := db.Get(&id, `WITH inbox AS (INSERT INTO inboxes (name, channel) VALUES ('Chat', 'livechat') RETURNING id)
		INSERT INTO conversations (inbox_id, contact_id, status_id)
		SELECT id, $1, (SELECT id FROM conversation_statuses LIMIT 1) FROM inbox RETURNING id`, source); err != nil {
		t.Fatal(err)
	}
	if err := m.UpdateVisitorEmail(source, "corrected@example.com"); err != nil {
		t.Fatal(err)
	}
	if upgraded, err := m.UpgradeVisitorToContact(source, "sam@example.com"); err != nil || upgraded {
		t.Fatalf("expected to skip the old reply address, got %v, %v", upgraded, err)
	}
	if upgraded, err := m.UpgradeVisitorToContact(source, "Corrected@example.com"); err != nil || !upgraded {
		t.Fatalf("expected upgrade with the current address, got %v, %v", upgraded, err)
	}
	if err := m.UpdateVisitorEmail(source, "changed@example.com"); err == nil {
		t.Fatal("visitor update changed a contact's email")
	}
	if merged, err := m.MergeVisitorToContact(source, target); err != nil || merged {
		t.Fatalf("expected to skip upgraded visitor, got %v, %v", merged, err)
	}
	var owner int
	if err := db.Get(&owner, `SELECT contact_id FROM conversations WHERE id = $1`, id); err != nil || owner != source {
		t.Fatalf("expected the original contact to keep the conversation, got %d, %v", owner, err)
	}

	visitor := insertVisitor(t, db, "visitor@example.com")
	db.MustExec(`INSERT INTO conversation_participants (conversation_id, user_id) VALUES ($1, $2)`, id, target)
	var chatID int
	if err := db.Get(&chatID, `INSERT INTO conversations (inbox_id, contact_id, status_id)
		SELECT inbox_id, $1, status_id FROM conversations WHERE id = $2 RETURNING id`, visitor, id); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO conversation_participants (conversation_id, user_id) VALUES ($1, $3), ($2, $3)`, id, chatID, visitor)
	if merged, err := m.MergeVisitorToContact(visitor, target); err != nil || !merged {
		t.Fatalf("expected to merge active visitor, got %v, %v", merged, err)
	}
	var chats []int
	if err := db.Select(&chats, `SELECT conversation_id FROM conversation_participants WHERE user_id = $1 ORDER BY conversation_id`, target); err != nil || !slices.Equal(chats, []int{id, chatID}) {
		t.Fatalf("expected the contact in both conversations, got %v, %v", chats, err)
	}
}

func TestPasswordMismatchDoesNotLogApplicationError(t *testing.T) {
	var logs bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &logs})
	manager := &Manager{lo: &lo}
	hash, err := bcrypt.GenerateFromPassword([]byte("correct"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.verifyPassword([]byte("wrong"), string(hash)); err == nil {
		t.Fatal("incorrect password accepted")
	}
	if logs.Len() != 0 {
		t.Fatalf("ordinary password mismatch logged: %s", logs.String())
	}
	if err := manager.verifyPassword([]byte("correct"), "invalid stored hash"); err == nil {
		t.Fatal("corrupt password hash accepted")
	}
	if !strings.Contains(logs.String(), "level=error") {
		t.Fatal("corrupt stored hash has no application error log")
	}
}

func TestVisitorStartsWithEmptyMetadata(t *testing.T) {
	u, _ := newTestManager(t)
	visitor := &models.User{FirstName: "Visitor", CustomAttributes: []byte("{}")}
	if err := u.CreateVisitor(visitor); err != nil {
		t.Fatal(err)
	}
	if string(visitor.Meta) != "{}" {
		t.Fatalf("unexpected visitor metadata %s", visitor.Meta)
	}
}

func TestUserListCountMatchesFilteredPages(t *testing.T) {
	u, db := newTestManager(t)
	for n := 1; n <= 5; n++ {
		if _, err := db.Exec(`INSERT INTO users (type, first_name, last_name, email, created_at, deleted_at)
			VALUES ('contact', 'Contact', '', $1, '2026-01-01'::timestamptz + $2 * interval '1 minute',
			CASE WHEN $2 = 5 THEN NOW() END)`, fmt.Sprintf("contact%d@example.com", n), n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO users (type, first_name, last_name, email, created_at) VALUES
		('contact', 'No email', NULL, NULL, '2025-12-31'),
		('contact', 'Excluded', '', 'System', '2025-12-31')`); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, order, orderBy, filters string
		page, total                   int
		want                          []string
	}{
		{"second page", "desc", "users.created_at", "[]", 2, 5, []string{"contact2@example.com", "contact1@example.com"}},
		{"ascending", "asc", "users.created_at", "[]", 1, 5, []string{"", "contact1@example.com"}},
		{"email sort", "desc", "users.email", "[]", 1, 5, []string{"contact4@example.com", "contact3@example.com"}},
		{"default direction", "", "users.created_at", "[]", 1, 5, []string{"", "contact1@example.com"}},
		{"full name second page", "desc", "users.created_at", `[{"model":"users","field":"full_name","operator":"contains","value":"Contact"}]`, 2, 4, []string{"contact2@example.com", "contact1@example.com"}},
		{"contact without email", "desc", "users.created_at", "[]", 3, 5, []string{""}},
		{"exact email", "desc", "users.created_at", `[{"model":"users","field":"email","operator":"equals","value":"contact3@example.com"}]`, 1, 1, []string{"contact3@example.com"}},
		{"date filter", "desc", "users.created_at", `[{"model":"users","field":"created_at","operator":"equals","value":"2026-01-01"}]`, 1, 4, []string{"contact4@example.com", "contact3@example.com"}},
		{"no matches", "desc", "users.created_at", `[{"model":"users","field":"email","operator":"equals","value":"missing@example.com"}]`, 1, 0, nil},
		{"empty page", "desc", "users.created_at", "[]", 4, 0, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rows, err := u.GetAllUsers(tt.page, 2 /** pageSize **/, []string{"contact"}, tt.order, tt.orderBy, tt.filters, "UTC")
			if err != nil {
				t.Fatal(err)
			}
			var emails []string
			for _, row := range rows {
				emails = append(emails, row.Email.String)
				if row.Total != tt.total {
					t.Fatalf("total = %d, want %d", row.Total, tt.total)
				}
			}
			if !slices.Equal(emails, tt.want) {
				t.Fatalf("emails = %v, want %v", emails, tt.want)
			}
		})
	}
	for _, order := range []string{"", "desc", "ASC; SELECT 1"} {
		t.Run("no sort/"+order, func(t *testing.T) {
			rows, err := u.GetAllUsers(1 /** page **/, 2 /** pageSize **/, []string{"contact"}, order, "" /** orderBy **/, "[]", "UTC")
			if err != nil || len(rows) != 2 {
				t.Fatalf("unsorted page: rows=%d, err=%v", len(rows), err)
			}
			for _, row := range rows {
				if row.Total != 5 || !slices.Contains([]string{"", "contact1@example.com", "contact2@example.com", "contact3@example.com", "contact4@example.com"}, row.Email.String) {
					t.Fatalf("unexpected unsorted result: %+v", row)
				}
			}
		})
	}
}

func TestMergeVisitorPreservesReplyCommittedWhileMergeWaits(t *testing.T) {
	u, db := newTestManager(t)
	var visitor, contact, inbox, conversation int
	db.MustExec(`INSERT INTO users (type, first_name, last_name) VALUES ('visitor', 'Visitor', ''), ('contact', 'Contact', '')`)
	if err := db.Get(&visitor, `SELECT id FROM users WHERE type = 'visitor'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&contact, `SELECT id FROM users WHERE type = 'contact'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inbox, `INSERT INTO inboxes (name, channel) VALUES ('Chat', 'livechat') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&conversation, `INSERT INTO conversations (contact_id, inbox_id, status_id) VALUES ($1,$2,(SELECT id FROM conversation_statuses WHERE name='Open')) RETURNING id`, visitor, inbox); err != nil {
		t.Fatal(err)
	}
	writer, err := db.Beginx()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	var writerPID, messageID int
	if err := writer.Get(&writerPID, `SELECT pg_backend_pid()`); err != nil {
		t.Fatal(err)
	}
	if err := writer.Get(&messageID, `INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, content_type, content) VALUES ($1,$2,'contact','incoming','received','text','In flight') RETURNING id`, conversation, visitor); err != nil {
		t.Fatal(err)
	}
	merged := make(chan error, 1)
	go func() {
		ok, err := u.MergeVisitorToContact(visitor, contact)
		if err == nil && !ok {
			err = errors.New("visitor was not merged")
		}
		merged <- err
	}()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	waiting := false
	for !waiting {
		if err := db.Get(&waiting, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid)))`, writerPID); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-merged:
			t.Fatalf("merge did not wait for the in-flight reply: %v", err)
		case <-deadline.C:
			t.Fatal("merge never reached the visitor lock")
		case <-tick.C:
		}
	}
	if err := writer.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-merged:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline.C:
		t.Fatal("merge did not finish")
	}
	var sender, owner int
	if err := db.Get(&sender, `SELECT sender_id FROM conversation_messages WHERE id = $1`, messageID); err != nil {
		t.Fatalf("committed reply was lost: %v", err)
	}
	if err := db.Get(&owner, `SELECT contact_id FROM conversations WHERE id = $1`, conversation); err != nil {
		t.Fatal(err)
	}
	if sender != contact || owner != contact {
		t.Fatalf("reply sender %d, conversation owner %d, want %d", sender, owner, contact)
	}
}

func TestMergeCustomAttributesRemovesNulls(t *testing.T) {
	m, db := newTestManager(t)
	id := insertVisitor(t, db, "visitor@example.com")
	if err := m.SaveCustomAttributes(id, map[string]any{"plan": "basic", "website": "https://example.com"}, false /** replace **/); err != nil {
		t.Fatal(err)
	}
	if err := m.MergeCustomAttributes(id, map[string]any{"website": nil, "paid": false}); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.Get(&got, `SELECT custom_attributes::text FROM users WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if got != `{"paid": false, "plan": "basic"}` {
		t.Fatalf("expected only website to be removed, got %s", got)
	}
}

func TestSystemPasswordResetRemovesTwoFactor(t *testing.T) {
	m, db := newTestManager(t)
	if err := CreateSystemUser(context.Background(), "Old-System-Pass-1!", db); err != nil {
		t.Fatal(err)
	}
	var systemID, agentID int
	if err := db.Get(&systemID, `SELECT id FROM users WHERE email = $1`, models.SystemUserEmail); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&agentID, `INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'twofactor@example.com', 'Agent', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	// Both accounts have an authenticator the operator no longer has.
	for _, id := range []int{systemID, agentID} {
		db.MustExec(`INSERT INTO user_two_factor (user_id, secret, enabled) VALUES ($1, 'lost', true)`, id)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte("New-System-Pass-2!"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	id, err := updateSystemUserPassword(db, hash)
	if err != nil || id != systemID {
		t.Fatalf("reset id = %d, err = %v", id, err)
	}

	if _, err := m.VerifyPassword(models.SystemUserEmail, []byte("New-System-Pass-2!")); err != nil {
		t.Fatalf("new System password rejected: %v", err)
	}
	var systemRows, agentRows int
	db.Get(&systemRows, `SELECT COUNT(*) FROM user_two_factor WHERE user_id = $1`, systemID)
	db.Get(&agentRows, `SELECT COUNT(*) FROM user_two_factor WHERE user_id = $1`, agentID)
	if systemRows != 0 {
		t.Fatalf("System user still has an authenticator after the reset")
	}
	if agentRows != 1 {
		t.Fatalf("reset removed another agent's authenticator")
	}
}
