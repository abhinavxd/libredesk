package user

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user/models"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/jmoiron/sqlx"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

type userRow struct {
	FirstName string
	LastName  string
	Email     string
	ExtID     string
	Type      string
}

type contactWebhooks struct{ events []string }

func (*contactWebhooks) HasSubscribers(wmodels.WebhookEvent) bool { return true }

func (w *contactWebhooks) TriggerEvent(event wmodels.WebhookEvent, data any) {
	payload := data.(map[string]any)
	line := string(event)
	if blocked, ok := payload["blocked"]; ok {
		line += fmt.Sprintf(" blocked=%v", blocked)
	}
	if attributes, ok := payload["custom_attributes"]; ok {
		line += fmt.Sprintf(" %s", attributes)
	}
	if merged, ok := payload["merged_into_id"].(null.Int); ok && merged.Valid {
		line += " merged"
	}
	if payload["contact"].(models.User).ID != payload["contact_id"] {
		line += " wrong contact"
	}
	w.events = append(w.events, line)
}

func newTestManager(t *testing.T) (*Manager, *sqlx.DB) {
	t.Helper()
	db := testutil.NewDB(t, "user_contact")
	lo := logf.New(logf.Opts{})
	mgr, err := New(testutil.NewI18n(t), Opts{DB: db, Lo: &lo})
	if err != nil {
		t.Fatalf("creating user manager: %v", err)
	}
	return mgr, db
}

func newContact(email, extID, firstName, lastName string) *models.User {
	return &models.User{
		Email:          null.NewString(email, email != ""),
		ExternalUserID: null.NewString(extID, extID != ""),
		FirstName:      firstName,
		LastName:       lastName,
	}
}

func resolve(t *testing.T, u *Manager, c *models.User, policy models.ContactPolicy) {
	t.Helper()
	if err := u.ResolveContact(c, policy); err != nil {
		t.Fatalf("ResolveContact: %v", err)
	}
	if c.ID <= 0 {
		t.Fatalf("ResolveContact returned no ID")
	}
}

func fetchRow(t *testing.T, db *sqlx.DB, id int) userRow {
	t.Helper()
	var r userRow
	err := db.QueryRow(`SELECT first_name, COALESCE(last_name, ''), COALESCE(email, ''), COALESCE(external_user_id, ''), type FROM users WHERE id = $1`,
		id).Scan(&r.FirstName, &r.LastName, &r.Email, &r.ExtID, &r.Type)
	if err != nil {
		t.Fatalf("fetching user %d: %v", id, err)
	}
	return r
}

func countByEmail(t *testing.T, db *sqlx.DB, email string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users WHERE email = $1 AND deleted_at IS NULL`, email).Scan(&n); err != nil {
		t.Fatalf("counting users with email %s: %v", email, err)
	}
	return n
}

func insertAgent(t *testing.T, db *sqlx.DB, email, extID string) int {
	t.Helper()
	var id int
	err := db.QueryRow(`INSERT INTO users (type, email, first_name, "password", external_user_id) VALUES ('agent', $1, 'Agent', 'x', $2) RETURNING id`,
		email, null.NewString(extID, extID != "")).Scan(&id)
	if err != nil {
		t.Fatalf("inserting agent: %v", err)
	}
	return id
}

func insertVisitor(t *testing.T, db *sqlx.DB, email string) int {
	t.Helper()
	var id int
	err := db.QueryRow(`INSERT INTO users (type, email, first_name) VALUES ('visitor', $1, 'Visitor') RETURNING id`, email).Scan(&id)
	if err != nil {
		t.Fatalf("inserting visitor: %v", err)
	}
	return id
}

func TestChannelIdentityIsolation(t *testing.T) {
	u, db := newTestManager(t)
	first := newContact("first@example.com", "", "First", "")
	second := newContact("second@example.com", "", "Second", "")
	resolve(t, u, first, models.ContactReuse)
	resolve(t, u, second, models.ContactReuse)
	before := time.Unix(100, 0)
	if err := u.LinkChannelReceipt(first.ID, "email", "shared", "account", before); err != nil {
		t.Fatal(err)
	}
	if err := u.LinkChannelReceipt(second.ID, "livechat", "shared", "account", before); err != nil {
		t.Fatal(err)
	}
	change := ChannelIdentityChange{OldUserID: "shared", NewUserID: "new", AccountID: "account", ChangedAt: time.Unix(200, 0)}
	if err := u.UpdateChannelIdentities("livechat", change); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		channel, recipient       string
		contactID, previousOwner int
	}{
		{"email", "shared", first.ID, 0},
		{"livechat", "new", second.ID, second.ID},
	} {
		if got, err := u.GetChannelRecipient(tc.contactID, tc.channel, "account"); err != nil || got != tc.recipient {
			t.Errorf("%s recipient = %q, want %q, %v", tc.channel, got, tc.recipient, err)
		}
		if got, err := u.ResolveHistoricalSender(tc.channel, []string{"shared"}, before, "" /** phone **/); err != nil || got != tc.previousOwner {
			t.Errorf("%s previous owner = %d, want %d, %v", tc.channel, got, tc.previousOwner, err)
		}
		if err := u.UpdateChannelUsername(first.ID, tc.channel, tc.recipient, before); err != nil {
			t.Fatal(err)
		}
	}
	var namesMatch bool
	if err := db.Get(&namesMatch, `SELECT meta->>'email_username' = 'shared' AND meta->>'livechat_username' = 'new' FROM users WHERE id = $1`, first.ID); err != nil || !namesMatch {
		t.Fatalf("channel usernames were not stored separately: %v", err)
	}
}

func TestResolveContactReuse(t *testing.T) {
	u, db := newTestManager(t)

	// Creates a contact when none exists.
	alice := newContact("alice@example.com", "", "Alice", "Original")
	resolve(t, u, alice, models.ContactReuse)
	if r := fetchRow(t, db, alice.ID); r.Type != "contact" || r.FirstName != "Alice" {
		t.Fatalf("unexpected created row: %+v", r)
	}

	// A later reuse with a different name resolves to the same contact untouched.
	again := newContact("alice@example.com", "", "Changed", "Name")
	resolve(t, u, again, models.ContactReuse)
	if again.ID != alice.ID {
		t.Fatalf("expected reuse of contact %d, got %d", alice.ID, again.ID)
	}
	if r := fetchRow(t, db, alice.ID); r.FirstName != "Alice" || r.LastName != "Original" {
		t.Fatalf("reuse policy modified the contact: %+v", r)
	}

	// Email matching is case-insensitive.
	upper := newContact("ALICE@Example.COM", "", "X", "Y")
	resolve(t, u, upper, models.ContactReuse)
	if upper.ID != alice.ID {
		t.Fatalf("expected case-insensitive match of contact %d, got %d", alice.ID, upper.ID)
	}

	// Creates a contact with external ID when none matches.
	bob := newContact("bob@example.com", "ext-bob", "Bob", "")
	resolve(t, u, bob, models.ContactReuse)
	if r := fetchRow(t, db, bob.ID); r.ExtID != "ext-bob" {
		t.Fatalf("expected ext_id ext-bob, got %+v", r)
	}

	// External ID match wins over the passed email, and the stored email is returned for use as recipient.
	byExt := newContact("different@example.com", "ext-bob", "B", "")
	resolve(t, u, byExt, models.ContactReuse)
	if byExt.ID != bob.ID {
		t.Fatalf("expected ext_id match of contact %d, got %d", bob.ID, byExt.ID)
	}
	if byExt.Email.String != "bob@example.com" {
		t.Fatalf("expected stored email bob@example.com back, got %q", byExt.Email.String)
	}
	if r := fetchRow(t, db, bob.ID); r.Email != "bob@example.com" {
		t.Fatalf("reuse policy modified stored email: %+v", r)
	}

	// An unknown ext_id with an existing contact's email falls back to the email match instead of inserting a duplicate.
	staleExt := newContact("alice@example.com", "ext-unknown", "A", "")
	resolve(t, u, staleExt, models.ContactReuse)
	if staleExt.ID != alice.ID {
		t.Fatalf("expected email fallback to contact %d, got %d", alice.ID, staleExt.ID)
	}
	if n := countByEmail(t, db, "alice@example.com"); n != 1 {
		t.Fatalf("unknown ext_id created a duplicate contact, got %d rows", n)
	}

	// Plain email reuse also matches a contact that has an ext_id.
	byEmail := newContact("bob@example.com", "", "B", "")
	resolve(t, u, byEmail, models.ContactReuse)
	if byEmail.ID != bob.ID {
		t.Fatalf("expected email match of contact %d, got %d", bob.ID, byEmail.ID)
	}

	// An agent carrying the same external ID must never be resolved as the contact.
	agentID := insertAgent(t, db, "agent@example.com", "ext-agent")
	carol := newContact("carol@example.com", "ext-agent", "Carol", "")
	resolve(t, u, carol, models.ContactReuse)
	if carol.ID == agentID {
		t.Fatalf("resolved an agent (%d) as a contact", agentID)
	}
	if r := fetchRow(t, db, carol.ID); r.Type != "contact" {
		t.Fatalf("expected new contact, got %+v", r)
	}

	// An agent's email must never be resolved as the contact either.
	agentEmail := newContact("agent@example.com", "", "NotAgent", "")
	resolve(t, u, agentEmail, models.ContactReuse)
	if agentEmail.ID == agentID {
		t.Fatalf("resolved an agent (%d) as a contact by email", agentID)
	}

	// Soft-deleted contacts are not matched; a fresh contact is created.
	dave := newContact("dave@example.com", "", "Dave", "")
	resolve(t, u, dave, models.ContactReuse)
	db.MustExec(`UPDATE users SET deleted_at = now() WHERE id = $1`, dave.ID)
	dave2 := newContact("dave@example.com", "", "Dave", "")
	resolve(t, u, dave2, models.ContactReuse)
	if dave2.ID == dave.ID {
		t.Fatalf("resolved a soft-deleted contact %d", dave.ID)
	}

	stale2 := newContact("bob@example.com", "ext-unknown-2", "B", "")
	resolve(t, u, stale2, models.ContactReuse)
	if stale2.ID != bob.ID {
		t.Fatalf("expected email fallback to contact %d, got %d", bob.ID, stale2.ID)
	}
	if r := fetchRow(t, db, bob.ID); r.ExtID != "ext-bob" {
		t.Fatalf("email fallback modified the contact's ext_id: %+v", r)
	}
	if r := fetchRow(t, db, alice.ID); r.ExtID != "" {
		t.Fatalf("earlier fallback wrote the unknown ext_id onto the contact: %+v", r)
	}

	shared := newContact("shared@example.com", "", "Plain", "")
	resolve(t, u, shared, models.ContactSync)
	sharedExt := newContact("shared2@example.com", "ext-shared", "Ext", "")
	resolve(t, u, sharedExt, models.ContactSync)
	moved := newContact("shared@example.com", "ext-shared", "Ext", "")
	resolve(t, u, moved, models.ContactSync)
	if moved.ID != sharedExt.ID || moved.ID == shared.ID {
		t.Fatalf("setup: expected the ext contact to take the shared email, got %d", moved.ID)
	}
	for range 3 {
		pick := newContact("shared@example.com", "", "P", "")
		resolve(t, u, pick, models.ContactReuse)
		if pick.ID != sharedExt.ID {
			t.Fatalf("email match on a shared email is not deterministic: expected %d, got %d", sharedExt.ID, pick.ID)
		}
	}

	gone := newContact("gone@example.com", "ext-gone", "Gone", "")
	resolve(t, u, gone, models.ContactReuse)
	db.MustExec(`UPDATE users SET deleted_at = now() WHERE id = $1`, gone.ID)
	afterGone := newContact("alice@example.com", "ext-gone", "A", "")
	resolve(t, u, afterGone, models.ContactReuse)
	if afterGone.ID != alice.ID {
		t.Fatalf("expected email fallback past the deleted ext_id owner to %d, got %d", alice.ID, afterGone.ID)
	}

	// A deleted contact's ext_id is reusable without a unique violation.
	reborn := newContact("reborn@example.com", "ext-gone", "Reborn", "")
	resolve(t, u, reborn, models.ContactReuse)
	if reborn.ID == gone.ID {
		t.Fatalf("resurrected the soft-deleted contact %d", gone.ID)
	}
	if r := fetchRow(t, db, reborn.ID); r.ExtID != "ext-gone" {
		t.Fatalf("expected the freed ext_id on the new contact, got %+v", r)
	}

	anon := newContact("", "ext-anon", "Anon", "")
	resolve(t, u, anon, models.ContactReuse)
	anon2 := newContact("", "ext-anon", "Anon", "")
	resolve(t, u, anon2, models.ContactReuse)
	if anon2.ID != anon.ID {
		t.Fatalf("email-less ext_id resolve duplicated the contact: %d vs %d", anon.ID, anon2.ID)
	}

	visitorID := insertVisitor(t, db, "visitor@example.com")
	viaEmail := newContact("visitor@example.com", "", "V", "")
	resolve(t, u, viaEmail, models.ContactReuse)
	if viaEmail.ID == visitorID {
		t.Fatalf("resolved a visitor (%d) as a contact", visitorID)
	}
	if r := fetchRow(t, db, viaEmail.ID); r.Type != "contact" {
		t.Fatalf("expected a contact row, got %+v", r)
	}
}

func TestResolveContactSync(t *testing.T) {
	u, db := newTestManager(t)

	// Creates a contact, normalizing the email to lowercase.
	eve := newContact("EVE@Example.com", "", "Eve", "One")
	resolve(t, u, eve, models.ContactSync)
	if r := fetchRow(t, db, eve.ID); r.Email != "eve@example.com" {
		t.Fatalf("expected normalized email, got %+v", r)
	}

	// Sync by email updates the name on the matched contact.
	renamed := newContact("eve@example.com", "", "Eva", "Two")
	resolve(t, u, renamed, models.ContactSync)
	if renamed.ID != eve.ID {
		t.Fatalf("expected match of contact %d, got %d", eve.ID, renamed.ID)
	}
	if r := fetchRow(t, db, eve.ID); r.FirstName != "Eva" || r.LastName != "Two" {
		t.Fatalf("expected updated name, got %+v", r)
	}

	// Blank names do not clobber stored ones.
	blank := newContact("eve@example.com", "", "", "")
	resolve(t, u, blank, models.ContactSync)
	if r := fetchRow(t, db, eve.ID); r.FirstName != "Eva" || r.LastName != "Two" {
		t.Fatalf("blank names clobbered stored ones: %+v", r)
	}

	// Sync with an ext_id enriches the matched no-ext contact.
	enrich := newContact("eve@example.com", "ext-eve", "Eva", "")
	resolve(t, u, enrich, models.ContactSync)
	if enrich.ID != eve.ID {
		t.Fatalf("expected enrichment of contact %d, got %d", eve.ID, enrich.ID)
	}
	if r := fetchRow(t, db, eve.ID); r.ExtID != "ext-eve" {
		t.Fatalf("expected enriched ext_id, got %+v", r)
	}

	// Sync by ext_id updates email and name.
	updated := newContact("eve2@example.com", "ext-eve", "Evelyn", "Three")
	resolve(t, u, updated, models.ContactSync)
	if updated.ID != eve.ID {
		t.Fatalf("expected ext_id match of contact %d, got %d", eve.ID, updated.ID)
	}
	if r := fetchRow(t, db, eve.ID); r.Email != "eve2@example.com" || r.FirstName != "Evelyn" {
		t.Fatalf("expected updated email/name, got %+v", r)
	}

	// An empty email on an ext_id sync keeps the stored email.
	noEmail := newContact("", "ext-eve", "Evelyn", "")
	resolve(t, u, noEmail, models.ContactSync)
	if r := fetchRow(t, db, eve.ID); r.Email != "eve2@example.com" {
		t.Fatalf("empty email clobbered stored one: %+v", r)
	}

	// Sync without ext_id on an email owned by an ext_id contact reuses it without updating the name.
	plain := newContact("eve2@example.com", "", "Someone", "Else")
	resolve(t, u, plain, models.ContactSync)
	if plain.ID != eve.ID {
		t.Fatalf("expected reuse of ext_id contact %d, got %d", eve.ID, plain.ID)
	}
	if r := fetchRow(t, db, eve.ID); r.FirstName != "Evelyn" {
		t.Fatalf("no-ext sync modified an ext_id contact: %+v", r)
	}

	// The same email with a different ext_id creates a second contact - one email can map to multiple external IDs.
	other := newContact("eve2@example.com", "ext-other", "Other", "")
	resolve(t, u, other, models.ContactSync)
	if other.ID == eve.ID {
		t.Fatalf("expected a second contact for a different ext_id, got the same one")
	}
	if n := countByEmail(t, db, "eve2@example.com"); n != 2 {
		t.Fatalf("expected 2 contacts with the shared email, got %d", n)
	}

	// An ext_id already owned by another contact wins over an email-matched contact.
	frank := newContact("frank@example.com", "", "Frank", "")
	resolve(t, u, frank, models.ContactSync)
	taken := newContact("frank@example.com", "ext-eve", "Franklin", "")
	resolve(t, u, taken, models.ContactSync)
	if taken.ID != eve.ID {
		t.Fatalf("expected ext_id owner %d to win, got %d", eve.ID, taken.ID)
	}
	if r := fetchRow(t, db, frank.ID); r.ExtID != "" || r.FirstName != "Frank" {
		t.Fatalf("email-matched contact was modified: %+v", r)
	}

	// An agent's email must never be matched.
	agentID := insertAgent(t, db, "agent2@example.com", "")
	notAgent := newContact("agent2@example.com", "", "NotAgent", "")
	resolve(t, u, notAgent, models.ContactSync)
	if notAgent.ID == agentID {
		t.Fatalf("resolved an agent (%d) as a contact", agentID)
	}
	if r := fetchRow(t, db, agentID); r.FirstName != "Agent" {
		t.Fatalf("sync modified an agent row: %+v", r)
	}

	dead := newContact("dead@example.com", "", "Dead", "")
	resolve(t, u, dead, models.ContactSync)
	db.MustExec(`UPDATE users SET deleted_at = now() WHERE id = $1`, dead.ID)
	fresh := newContact("dead@example.com", "", "Fresh", "")
	resolve(t, u, fresh, models.ContactSync)
	if fresh.ID == dead.ID {
		t.Fatalf("sync resurrected the soft-deleted contact %d", dead.ID)
	}

	deadExt := newContact("deadext@example.com", "ext-dead", "Dead", "")
	resolve(t, u, deadExt, models.ContactSync)
	db.MustExec(`UPDATE users SET deleted_at = now() WHERE id = $1`, deadExt.ID)
	freshExt := newContact("deadext2@example.com", "ext-dead", "Fresh", "")
	resolve(t, u, freshExt, models.ContactSync)
	if freshExt.ID == deadExt.ID {
		t.Fatalf("sync resurrected the soft-deleted contact %d", deadExt.ID)
	}
	if r := fetchRow(t, db, freshExt.ID); r.ExtID != "ext-dead" || r.Email != "deadext2@example.com" {
		t.Fatalf("expected the freed ext_id on a fresh contact, got %+v", r)
	}

	visitorID := insertVisitor(t, db, "visitor2@example.com")
	viaEmail := newContact("visitor2@example.com", "ext-visitor", "V", "")
	resolve(t, u, viaEmail, models.ContactSync)
	if viaEmail.ID == visitorID {
		t.Fatalf("resolved a visitor (%d) as a contact", visitorID)
	}
	if r := fetchRow(t, db, visitorID); r.ExtID != "" {
		t.Fatalf("sync enriched a visitor row: %+v", r)
	}
}

func TestResolveContactConcurrent(t *testing.T) {
	u, db := newTestManager(t)

	race := func(policy models.ContactPolicy, email, extID string) {
		t.Helper()
		var (
			wg  sync.WaitGroup
			mu  sync.Mutex
			ids = map[int]struct{}{}
		)
		for range 10 {
			wg.Go(func() {
				c := newContact(email, extID, "Race", "")
				if err := u.ResolveContact(c, policy); err != nil {
					t.Errorf("ResolveContact: %v", err)
					return
				}
				mu.Lock()
				ids[c.ID] = struct{}{}
				mu.Unlock()
			})
		}
		wg.Wait()
		if len(ids) != 1 {
			t.Fatalf("concurrent resolves produced %d distinct contacts: %v", len(ids), ids)
		}
		if n := countByEmail(t, db, email); n != 1 {
			t.Fatalf("expected 1 contact with email %s, got %d", email, n)
		}
	}

	race(models.ContactReuse, "race-reuse@example.com", "")
	race(models.ContactReuse, "race-reuse-ext@example.com", "ext-race-reuse")
	race(models.ContactSync, "race-sync@example.com", "")
	race(models.ContactSync, "race-sync-ext@example.com", "ext-race-sync")
}

func TestUpdateContactPreservesConcurrentAvatarChanges(t *testing.T) {
	u, _ := newTestManager(t)
	contact := newContact("alice@example.com", "", "Alice", "Original")
	resolve(t, u, contact, models.ContactReuse)
	if err := u.UpdateAvatar(contact.ID, "/uploads/first"); err != nil {
		t.Fatal(err)
	}
	edit, err := u.GetContactOrVisitor(contact.ID, "" /** email **/)
	if err != nil {
		t.Fatal(err)
	}
	edit.LastName = "Updated"

	for _, tc := range []struct {
		name         string
		current      string
		removeAvatar bool
		want         null.String
	}{
		{"keep replacement", "/uploads/second", false, null.StringFrom("/uploads/second")},
		{"explicit removal", "/uploads/first", true, null.String{}},
		{"keep removed", "", false, null.String{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := u.UpdateAvatar(contact.ID, tc.current); err != nil {
				t.Fatal(err)
			}
			if err := u.UpdateContact(contact.ID, edit, tc.removeAvatar); err != nil {
				t.Fatal(err)
			}
			got, err := u.GetContactOrVisitor(contact.ID, "" /** email **/)
			if err != nil {
				t.Fatal(err)
			}
			if got.LastName != edit.LastName || got.AvatarURL != tc.want {
				t.Fatalf("last name = %q, avatar = %v, want %q and %v", got.LastName, got.AvatarURL, edit.LastName, tc.want)
			}
		})
	}
}

func TestContactListSearch(t *testing.T) {
	u, db := newTestManager(t)
	if _, err := db.Exec(`
		INSERT INTO users (type, email, first_name, last_name, phone_number, deleted_at) VALUES
		('contact', 'person-one@example.test', 'Jane', 'Doe', NULL, NULL),
		('contact', 'person-two@example.test', 'Jane', 'Doe', NULL, NULL),
		('contact', 'null-last@example.test', 'Quintessa', NULL, NULL, NULL),
		('contact', 'emailneedle681@example.test', 'Different', 'Alias', NULL, NULL),
		('contact', 'phone-only@example.test', 'Different', 'Phone', '+449876543210', NULL),
		('contact', NULL, 'Noemail', 'Customer', '+12025550181', NULL),
		('contact', NULL, 'Single', NULL, NULL, NULL),
		('visitor', NULL, 'Noemail', 'Customer', '+12025550181', NULL),
		('agent', NULL, 'Noemail', 'Customer', '+12025550181', NULL),
		('ai_assistant', NULL, 'Noemail', 'Customer', NULL, NULL),
		('contact', NULL, 'Noemail', 'Customer', '+12025550181', now()),
		('contact', 'System', 'Noemail', 'Customer', '+12025550181', NULL),
		('contact', 'percent@example.test', 'Rate%value', '', NULL, NULL),
		('contact', 'underscore@example.test', 'Under_score', '', NULL, NULL),
		('contact', 'slash@example.test', 'Back\slash', '', NULL, NULL),
		('visitor', 'visitor@example.test', 'Visitorfixture', '', NULL, NULL),
		('agent', 'agent@example.test', 'Jane', 'Doe', NULL, NULL),
		('contact', 'deleted@example.test', 'Jane', 'Doe', NULL, now())
	`); err != nil {
		t.Fatal(err)
	}

	filtersFor := func(term string) string {
		t.Helper()
		filter := dbutil.FilterNode{Logic: "OR"}
		for _, field := range []string{"email", "phone_number", "full_name"} {
			filter.Rules = append(filter.Rules, dbutil.FilterNode{Model: "users", Field: field, Operator: "ilike", Value: term})
		}
		data, err := json.Marshal(filter)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	for _, tc := range []struct {
		term string
		want []string
	}{
		{"jAnE", []string{"person-one@example.test", "person-two@example.test"}},
		{"Doe", []string{"person-one@example.test", "person-two@example.test"}},
		{"Jane Doe", []string{"person-one@example.test", "person-two@example.test"}},
		{"ane Do", []string{"person-one@example.test", "person-two@example.test"}},
		{"Quintessa", []string{"null-last@example.test"}},
		{"emailneedle681", []string{"emailneedle681@example.test"}},
		{"9876543210", []string{"phone-only@example.test"}},
		{"Noemail Customer", []string{""}},
		{"Single", []string{""}},
		{"2025550181", []string{""}},
		{"Visitorfixture", []string{"visitor@example.test"}},
		{"Rate%value", []string{"percent@example.test"}},
		{"Under_score", []string{"underscore@example.test"}},
		{`Back\slash`, []string{"slash@example.test"}},
		{"no-matching-contact", nil},
	} {
		t.Run(tc.term, func(t *testing.T) {
			page, pageSize := 1, 15
			results, err := u.GetContacts(page, pageSize, "asc", "users.email", filtersFor(tc.term), "UTC")
			if err != nil {
				t.Fatal(err)
			}
			var emails []string
			for _, contact := range results {
				emails = append(emails, contact.Email.String)
				if contact.Total != len(tc.want) {
					t.Fatalf("total = %d, want %d", contact.Total, len(tc.want))
				}
			}
			if !slices.Equal(emails, tc.want) {
				t.Fatalf("emails = %v, want %v", emails, tc.want)
			}
		})
	}

	pageSize := 1
	for index, email := range []string{"person-one@example.test", "person-two@example.test"} {
		results, err := u.GetContacts(index+1, pageSize, "asc", "users.email", filtersFor("Jane Doe"), "UTC")
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 1 || results[0].Email.String != email || results[0].Total != 2 {
			t.Fatalf("page %d = %+v, want %s with total 2", index+1, results, email)
		}
	}

	page, assistantPageSize := 1, 15
	assistants, err := u.GetAllUsers(page, assistantPageSize, []string{models.UserTypeAIAssistant}, "asc", "users.email", filtersFor("Noemail Customer"), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	if len(assistants) != 1 || assistants[0].Email.Valid {
		t.Fatalf("assistants without email = %+v, want one assistant", assistants)
	}
	for _, name := range []string{"Quintessa", "Single"} {
		var id int
		if err := db.Get(&id, `SELECT id FROM users WHERE first_name = $1`, name); err != nil {
			t.Fatal(err)
		}
		contact, err := u.GetContactOrVisitor(id, "" /** email **/)
		if err != nil {
			t.Fatal(err)
		}
		if contact.ID != id || contact.LastName != "" {
			t.Fatalf("contact = %+v, want %d with empty last name", contact, id)
		}
	}
}

func TestContactWebhooks(t *testing.T) {
	u, db := newTestManager(t)
	webhooks := &contactWebhooks{}
	u.webhookStore = webhooks
	agent := insertAgent(t, db, "agent@example.com", "" /** extID **/)

	email := newContact("ann@example.com", "" /** extID **/, "Ann", "Lee")
	resolve(t, u, email, models.ContactSync)
	external := newContact("bob@example.com", "crm-1", "Bob", "Ray")
	resolve(t, u, external, models.ContactSync)
	reused := newContact("cat@example.com", "" /** extID **/, "Cat", "Orr")
	resolve(t, u, reused, models.ContactReuse)
	webhooks.events = nil

	setEnabled := func(enabled, wantChanged bool) error {
		t.Helper()
		changed, err := u.ToggleEnabled(email.ID, models.UserTypeContact, enabled)
		if err == nil && changed != wantChanged {
			t.Errorf("enabled=%v: changed=%v, want %v", enabled, changed, wantChanged)
		}
		return err
	}

	at := time.Now().Truncate(time.Second)
	var whatsApp, visitor, merging int
	for _, tt := range []struct {
		name string
		run  func() error
		want []string
	}{
		{"agent adds a contact", func() error {
			return u.CreateContact(newContact("dan@example.com", "" /** extID **/, "Dan", "Poe"))
		}, []string{"contact.created"}},
		{"new email sender", func() error {
			return u.ResolveContact(newContact("eve@example.com", "" /** extID **/, "Eve", "Fox"), models.ContactSync)
		}, []string{"contact.created"}},
		{"same email sender", func() error {
			return u.ResolveContact(newContact("ann@example.com", "" /** extID **/, "Ann", "Lee"), models.ContactSync)
		}, nil},
		{"email sender with a new name", func() error {
			return u.ResolveContact(newContact("ann@example.com", "" /** extID **/, "Anna", "Lee"), models.ContactSync)
		}, []string{"contact.updated"}},
		{"new external contact", func() error {
			return u.ResolveContact(newContact("gil@example.com", "crm-2", "Gil", "Hay"), models.ContactSync)
		}, []string{"contact.created"}},
		{"same external contact", func() error {
			return u.ResolveContact(newContact("bob@example.com", "crm-1", "Bob", "Ray"), models.ContactSync)
		}, nil},
		{"external contact with a new name", func() error {
			return u.ResolveContact(newContact("bob@example.com", "crm-1", "Rob", "Ray"), models.ContactSync)
		}, []string{"contact.updated"}},
		{"external ID added to an email contact", func() error {
			return u.ResolveContact(newContact("cat@example.com", "crm-3", "Cat", "Orr"), models.ContactSync)
		}, []string{"contact.updated"}},
		{"reused contact", func() error {
			return u.ResolveContact(newContact("cat@example.com", "" /** extID **/, "Other", "Name"), models.ContactReuse)
		}, nil},
		{"attribute added", func() error {
			return u.SaveCustomAttributes(email.ID, map[string]any{"plan": "pro"}, false /** replace **/)
		}, []string{`contact.attributes_changed {"plan": "pro"}`}},
		{"same attribute", func() error {
			return u.SaveCustomAttributes(email.ID, map[string]any{"plan": "pro"}, false /** replace **/)
		}, nil},
		{"same attributes replaced", func() error {
			return u.SaveCustomAttributes(email.ID, map[string]any{"plan": "pro"}, true /** replace **/)
		}, nil},
		{"second attribute added", func() error {
			return u.SaveCustomAttributes(email.ID, map[string]any{"city": "Pune"}, false /** replace **/)
		}, []string{`contact.attributes_changed {"city": "Pune", "plan": "pro"}`}},
		{"attribute removed by a merge", func() error {
			return u.MergeCustomAttributes(email.ID, map[string]any{"city": nil})
		}, []string{`contact.attributes_changed {"plan": "pro"}`}},
		{"missing attribute removed by a merge", func() error {
			return u.MergeCustomAttributes(email.ID, map[string]any{"city": nil})
		}, nil},
		{"attribute removed", func() error { return u.RemoveCustomAttribute(email.ID, "plan") }, []string{"contact.attributes_changed {}"}},
		{"missing attribute removed", func() error { return u.RemoveCustomAttribute(email.ID, "plan") }, nil},
		{"details edited", func() error {
			return u.UpdateContact(email.ID, *newContact("ann@example.com", "" /** extID **/, "Ann", "Ode"), false /** removeAvatar **/)
		}, []string{"contact.updated"}},
		{"details saved unchanged", func() error {
			return u.UpdateContact(email.ID, *newContact("ann@example.com", "" /** extID **/, "Ann", "Ode"), false /** removeAvatar **/)
		}, nil},
		{"agent avatar", func() error { return u.UpdateAvatar(agent, "/uploads/a") }, nil},
		{"contact avatar", func() error { return u.UpdateAvatar(email.ID, "/uploads/a") }, []string{"contact.updated"}},
		{"blocked", func() error { return setEnabled(false /** enabled **/, true /** wantChanged **/) }, []string{"contact.blocked blocked=true"}},
		{"blocked again", func() error { return setEnabled(false /** enabled **/, false /** wantChanged **/) }, nil},
		{"unblocked", func() error { return setEnabled(true /** enabled **/, true /** wantChanged **/) }, []string{"contact.blocked blocked=false"}},
		{"new WhatsApp sender", func() error {
			var err error
			whatsApp, err = u.UpsertContactByChannelIdentity("whatsapp", "15550001", "Wes", "" /** lastName **/, time.Now())
			return err
		}, []string{"contact.created"}},
		{"same WhatsApp sender", func() error {
			_, err := u.UpsertContactByChannelIdentity("whatsapp", "15550001", "Wes", "" /** lastName **/, time.Now())
			return err
		}, nil},
		{"WhatsApp name picked up later", func() error {
			return u.UpdateContactNameIfDefault(whatsApp, "Contact", "" /** lastName **/, "Wes")
		}, []string{"contact.updated"}},
		{"WhatsApp name same as the default", func() error {
			return u.UpdateContactNameIfDefault(whatsApp, "Contact", "" /** lastName **/, "Contact")
		}, nil},
		{"first WhatsApp username without a phone", func() error {
			return u.UpdateChannelUsername(whatsApp, "whatsapp", "wes", at)
		}, []string{"contact.updated"}},
		{"same username seen later", func() error {
			return u.UpdateChannelUsername(whatsApp, "whatsapp", "wes", at.Add(2*time.Minute))
		}, nil},
		{"older username arrives late", func() error {
			return u.UpdateChannelUsername(whatsApp, "whatsapp", "old", at.Add(time.Minute))
		}, nil},
		{"WhatsApp username changed", func() error {
			return u.UpdateChannelUsername(whatsApp, "whatsapp", "wes_new", at.Add(3*time.Minute))
		}, []string{"contact.updated"}},
		{"phone filled in", func() error { return u.SetContactPhoneIfMissing(whatsApp, "15550001", "" /** countryCode **/) }, []string{"contact.updated"}},
		{"phone already set", func() error { return u.SetContactPhoneIfMissing(whatsApp, "15550002", "" /** countryCode **/) }, nil},
		{"chat visitor", func() error {
			user := newContact("" /** email **/, "" /** extID **/, "Guest", "" /** lastName **/)
			user.CustomAttributes = []byte("{}")
			err := u.CreateVisitor(user)
			visitor = user.ID
			return err
		}, []string{"contact.created"}},
		{"visitor email", func() error { return u.UpdateVisitorEmail(visitor, "guest@example.com") }, []string{"contact.updated"}},
		{"visitor becomes a contact", func() error {
			_, err := u.UpgradeVisitorToContact(visitor, "guest@example.com")
			return err
		}, []string{"contact.updated"}},
		{"visitor merged into a contact", func() error {
			merging = insertVisitor(t, db, "merge@example.com")
			_, err := u.MergeVisitorToContact(merging, email.ID)
			return err
		}, []string{"contact.deleted merged"}},
		{"visitor already merged", func() error {
			_, err := u.MergeVisitorToContact(merging, email.ID)
			return err
		}, nil},
		{"deleted", func() error { return u.DeleteContact(email.ID) }, []string{"contact.deleted"}},
	} {
		webhooks.events = nil
		if err := tt.run(); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if !slices.Equal(webhooks.events, tt.want) {
			t.Errorf("%s sent %v, want %v", tt.name, webhooks.events, tt.want)
		}
	}
}
