package user

import (
	"testing"
)

func TestMergeContactsMovesEverythingAndFillsGaps(t *testing.T) {
	m, db := newTestManager(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	id := func(q string, args ...any) int {
		t.Helper()
		var v int
		if err := db.Get(&v, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return v
	}

	keep := id(`INSERT INTO users (type, email, first_name, custom_attributes) VALUES ('contact', 'ana@example.com', 'Ana', '{"plan":"pro"}') RETURNING id`)
	dup := id(`INSERT INTO users (type, first_name, last_name, phone_number, country, custom_attributes) VALUES ('contact', 'Ana', 'García', '+34600000000', 'ES', '{"plan":"free","city":"Madrid"}') RETURNING id`)
	agent := id(`INSERT INTO users (type, email, first_name) VALUES ('agent', 'agent@example.com', 'Agent') RETURNING id`)
	inbox := id(`INSERT INTO inboxes (channel, name) VALUES ('telegram', 'tg') RETURNING id`)
	status := id(`SELECT id FROM conversation_statuses LIMIT 1`)
	conv := id(`INSERT INTO conversations (contact_id, inbox_id, status_id, subject, last_message_sender_id) VALUES ($1, $2, $3, 'hi', $1) RETURNING id`, dup, inbox, status)
	exec(`INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type, content, text_content, content_type) VALUES ($1, 'incoming', 'received', $2, 'contact', 'hola', 'hola', 'text')`, conv, dup)
	exec(`INSERT INTO conversation_participants (conversation_id, user_id) VALUES ($1, $2)`, conv, dup)
	exec(`INSERT INTO contact_notes (contact_id, note, user_id) VALUES ($1, 'vip', $2)`, dup, agent)
	exec(`INSERT INTO contact_channel_identities (contact_id, channel, identifier) VALUES ($1, 'telegram', '4242')`, dup)

	res, err := m.MergeContacts(keep, dup)
	if err != nil {
		t.Fatal(err)
	}
	if res.Conversations != 1 || res.Messages != 1 || res.Notes != 1 || res.Identities != 1 || res.Removed != 1 {
		t.Fatalf("result %+v", res)
	}

	var gone int
	_ = db.Get(&gone, `SELECT COUNT(*) FROM users WHERE id = $1`, dup)
	if gone != 0 {
		t.Fatal("the merged contact still exists")
	}
	var c struct {
		Email   string `db:"email"`
		Last    string `db:"last_name"`
		Phone   string `db:"phone_number"`
		Country string `db:"country"`
		Plan    string `db:"plan"`
		City    string `db:"city"`
	}
	if err := db.Get(&c, `SELECT email, last_name, phone_number, country, custom_attributes->>'plan' AS plan, custom_attributes->>'city' AS city FROM users WHERE id = $1`, keep); err != nil {
		t.Fatal(err)
	}
	if c.Email != "ana@example.com" || c.Last != "García" || c.Phone != "+34600000000" || c.Country != "ES" || c.Plan != "pro" || c.City != "Madrid" {
		t.Fatalf("kept contact %+v", c)
	}
	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM conversations WHERE contact_id = $1 AND last_message_sender_id = $1`:      1,
		`SELECT COUNT(*) FROM conversation_messages WHERE sender_id = $1`:                               1,
		`SELECT COUNT(*) FROM conversation_participants WHERE user_id = $1`:                             1,
		`SELECT COUNT(*) FROM contact_notes WHERE contact_id = $1`:                                      1,
		`SELECT COUNT(*) FROM contact_channel_identities WHERE contact_id = $1 AND identifier = '4242'`: 1,
	} {
		if got := id(q, keep); got != want {
			t.Errorf("%s = %d, want %d", q, got, want)
		}
	}

	// The e-mail of a merged contact moves when the kept one has none.
	visitor := id(`INSERT INTO users (type, first_name) VALUES ('visitor', 'Visitor') RETURNING id`)
	withEmail := id(`INSERT INTO users (type, email, first_name) VALUES ('contact', 'bob@example.com', 'Bob') RETURNING id`)
	if _, err := m.MergeContacts(visitor, withEmail); err != nil {
		t.Fatal(err)
	}
	var row struct {
		Email string `db:"email"`
		Type  string `db:"type"`
	}
	_ = db.Get(&row, `SELECT email, type FROM users WHERE id = $1`, visitor)
	if row.Email != "bob@example.com" || row.Type != "contact" {
		t.Fatalf("visitor after merge %+v", row)
	}

	for _, pair := range [][2]int{{keep, keep}, {keep, agent}, {keep, 999999}} {
		if _, err := m.MergeContacts(pair[0], pair[1]); err == nil {
			t.Errorf("merging %v was accepted", pair)
		}
	}
}
