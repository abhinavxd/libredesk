package audience

import (
	"context"
	"strconv"
	"testing"

	"github.com/abhinavxd/libredesk/internal/audience/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

func newTestManager(t *testing.T, name string) (*Manager, func(string, ...any) int) {
	t.Helper()
	db := testutil.NewDB(t, name)
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	get := func(query string, args ...any) int {
		t.Helper()
		var id int
		if err := db.Get(&id, query, args...); err != nil {
			t.Fatal(err)
		}
		return id
	}
	return m, get
}

func memberIDs(t *testing.T, m *Manager, rules models.Rules) []int {
	t.Helper()
	members, total, err := m.ListMembers(context.Background(), rules, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	n, err := m.CountMembers(context.Background(), rules)
	if err != nil {
		t.Fatal(err)
	}
	if n != total || n != len(members) {
		t.Fatalf("count %d, total %d, listed %d", n, total, len(members))
	}
	ids := make([]int, len(members))
	for i, mb := range members {
		ids[i] = mb.ID
	}
	return ids
}

func sameIDs(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSegmentMembers(t *testing.T) {
	m, get := newTestManager(t, "audience_segments")
	ana := get(`INSERT INTO users (type, first_name, email, country, custom_attributes) VALUES ('contact', 'Ana', 'ana@example.com', 'ES', '{"plan": "Pro"}') RETURNING id`)
	bob := get(`INSERT INTO users (type, first_name, phone_number, country, created_at) VALUES ('contact', 'Bob', '600112233', 'MX', now() - interval '100 days') RETURNING id`)
	cid := get(`INSERT INTO users (type, first_name, custom_attributes) VALUES ('contact', 'Cid', '{"plan": "basic plan"}') RETURNING id`)
	get(`INSERT INTO users (type, first_name, enabled) VALUES ('contact', 'Blocked', false) RETURNING id`)
	get(`INSERT INTO users (type, first_name, deleted_at) VALUES ('contact', 'Deleted', now()) RETURNING id`)
	get(`INSERT INTO users (type, first_name) VALUES ('visitor', 'Visitor') RETURNING id`)
	get(`INSERT INTO users (type, first_name, email) VALUES ('agent', 'Agent', 'agent.audience@example.com') RETURNING id`)
	get(`INSERT INTO contact_channel_identities (contact_id, channel, identifier) VALUES ($1, 'whatsapp', '34600112233') RETURNING id`, bob)
	vip := get(`INSERT INTO tags (name) VALUES ('vip') RETURNING id`)
	if err := m.SetContactTags(ana, []int{vip}); err != nil {
		t.Fatal(err)
	}
	if err := m.AddContactTagsByName(bob, []string{"vip", "nuevo"}); err != nil {
		t.Fatal(err)
	}
	inbox := get(`INSERT INTO inboxes (name, channel) VALUES ('WA', 'whatsapp') RETURNING id`)
	status := get(`SELECT id FROM conversation_statuses WHERE category = 'open' LIMIT 1`)
	get(`INSERT INTO conversations (contact_id, inbox_id, status_id, last_message_at) VALUES ($1, $2, $3, now() - interval '2 days') RETURNING id`, cid, inbox, status)
	if _, err := m.SetConsent(ana, models.ConsentGranted, models.ConsentSourceAgent, 0, ""); err != nil {
		t.Fatal(err)
	}

	c := func(match string, cs ...models.Condition) models.Rules {
		return models.Rules{Match: match, Conditions: cs}
	}
	cases := []struct {
		name  string
		rules models.Rules
		want  []int
	}{
		{"all contacts", c("all"), []int{ana, bob, cid}},
		{"tag", c("all", cond("tag", "has", "", itoa(vip))), []int{ana, bob}},
		{"not tag", c("all", cond("tag", "not_has", "", itoa(vip))), []int{cid}},
		{"whatsapp", c("all", cond("channel", "has", "", "whatsapp")), []int{bob}},
		{"email", c("all", cond("channel", "has", "", "email")), []int{ana}},
		{"phone", c("all", cond("channel", "has", "", "phone")), []int{bob}},
		{"consent", c("all", cond("consent", "is", "", "granted")), []int{ana}},
		{"no consent", c("all", cond("consent", "is_not", "", "granted")), []int{bob, cid}},
		{"country", c("all", cond("country", "is", "", "es")), []int{ana}},
		{"not country", c("all", cond("country", "is_not", "", "ES")), []int{bob, cid}},
		{"attr equals", c("all", cond("attribute", "equals", "plan", "pro")), []int{ana}},
		{"attr not equals", c("all", cond("attribute", "not_equals", "plan", "pro")), []int{bob, cid}},
		{"attr contains", c("all", cond("attribute", "contains", "plan", "BASIC")), []int{cid}},
		{"attr exists", c("all", cond("attribute", "exists", "plan", "")), []int{ana, cid}},
		{"attr missing", c("all", cond("attribute", "not_exists", "plan", "")), []int{bob}},
		{"new", c("all", cond("created", "within_days", "", "30")), []int{ana, cid}},
		{"old", c("all", cond("created", "older_than_days", "", "30")), []int{bob}},
		{"talked recently", c("all", cond("last_conversation", "within_days", "", "7")), []int{cid}},
		{"silent", c("all", cond("last_conversation", "older_than_days", "", "7")), []int{ana, bob}},
		{"all of", c("all", cond("tag", "has", "", itoa(vip)), cond("country", "is", "", "MX")), []int{bob}},
		{"any of", c("any", cond("consent", "is", "", "granted"), cond("channel", "has", "", "whatsapp")), []int{ana, bob}},
	}
	for _, tc := range cases {
		if got := memberIDs(t, m, tc.rules); !sameIDs(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}

	// Member rows carry tags, consent and the WhatsApp number.
	members, _, err := m.ListMembers(context.Background(), c("all", cond("channel", "has", "", "whatsapp")), 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if b := members[0]; b.WhatsApp.String != "34600112233" || len(b.Tags) != 2 || b.Tags[0] != "nuevo" || b.MarketingConsent != "unknown" {
		t.Errorf("member = %+v", b)
	}

	// Pages and batches.
	page2, total, err := m.ListMembers(context.Background(), c("all"), 2, 2)
	if err != nil || total != 3 || len(page2) != 1 || page2[0].ID != cid {
		t.Errorf("page 2 = %v, total %d, err %v", page2, total, err)
	}
	var seen []int
	if err := m.EachMember(context.Background(), c("all"), 2, func(batch []models.Member) error {
		for _, b := range batch {
			seen = append(seen, b.ID)
		}
		return nil
	}); err != nil || !sameIDs(seen, []int{ana, bob, cid}) {
		t.Errorf("EachMember = %v, %v", seen, err)
	}
}

func TestSegmentCRUD(t *testing.T) {
	m, _ := newTestManager(t, "audience_segment_crud")
	s, err := m.CreateSegment(models.Segment{Name: " VIP ", Rules: models.Rules{Conditions: []models.Condition{cond("consent", "is", "", "granted")}}})
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "VIP" || s.Rules.Match != "all" || len(s.Rules.Conditions) != 1 {
		t.Errorf("created %+v", s)
	}
	if _, err := m.CreateSegment(models.Segment{Name: "VIP"}); !isType(err, envelope.ConflictError) {
		t.Errorf("duplicate name: %v", err)
	}
	if _, err := m.CreateSegment(models.Segment{Name: "Bad", Rules: models.Rules{Conditions: []models.Condition{cond("tag", "has", "", "x")}}}); !isType(err, envelope.InputError) {
		t.Errorf("bad rules: %v", err)
	}
	if _, err := m.CreateSegment(models.Segment{Name: "  "}); !isType(err, envelope.InputError) {
		t.Errorf("empty name: %v", err)
	}
	u, err := m.UpdateSegment(s.ID, models.Segment{Name: "VIP 2", Description: "d", Rules: models.Rules{Match: "any"}})
	if err != nil || u.Name != "VIP 2" || u.Rules.Match != "any" || len(u.Rules.Conditions) != 0 {
		t.Errorf("updated %+v, %v", u, err)
	}
	if _, err := m.UpdateSegment(s.ID+100, models.Segment{Name: "x"}); !isType(err, envelope.NotFoundError) {
		t.Errorf("update missing: %v", err)
	}
	all, err := m.GetSegments()
	if err != nil || len(all) != 1 {
		t.Errorf("segments %v, %v", all, err)
	}
	if err := m.DeleteSegment(s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.GetSegment(s.ID); !isType(err, envelope.NotFoundError) {
		t.Errorf("deleted segment: %v", err)
	}
}

func TestConsentHistory(t *testing.T) {
	m, get := newTestManager(t, "audience_consent")
	contact := get(`INSERT INTO users (type, first_name) VALUES ('contact', 'Ana') RETURNING id`)
	agent := get(`INSERT INTO users (type, first_name, last_name, email) VALUES ('agent', 'Eva', 'Gil', 'eva.consent@example.com') RETURNING id`)

	changed, err := m.SetConsent(contact, models.ConsentGranted, models.ConsentSourceImport, agent, "file.csv")
	if err != nil || !changed {
		t.Fatalf("grant: %v %v", changed, err)
	}
	if changed, _ := m.SetConsent(contact, models.ConsentGranted, models.ConsentSourceAgent, agent, ""); changed {
		t.Error("same consent recorded twice")
	}
	if _, err := m.SetConsent(contact, models.ConsentRevoked, models.ConsentSourceKeyword, 0, "STOP"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetConsent(contact, "maybe", models.ConsentSourceAgent, 0, ""); !isType(err, envelope.InputError) {
		t.Errorf("invalid consent: %v", err)
	}
	c, err := m.GetConsent(contact)
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != models.ConsentRevoked || !c.UpdatedAt.Valid || len(c.History) != 2 {
		t.Fatalf("consent = %+v", c)
	}
	if h := c.History[0]; h.Status != "revoked" || h.Source != "keyword" || h.Note != "STOP" || h.ActorID.Valid {
		t.Errorf("latest = %+v", h)
	}
	if h := c.History[1]; h.ActorName.String != "Eva Gil" || h.Source != "import" {
		t.Errorf("first = %+v", h)
	}
	if _, err := m.GetConsent(contact + 1000); !isType(err, envelope.NotFoundError) {
		t.Errorf("missing contact: %v", err)
	}
}

func TestContactTagsAndFields(t *testing.T) {
	m, get := newTestManager(t, "audience_tags")
	ana := get(`INSERT INTO users (type, first_name) VALUES ('contact', 'Ana') RETURNING id`)
	other := get(`INSERT INTO users (type, first_name, email) VALUES ('contact', 'Otra', 'taken@example.com') RETURNING id`)
	a := get(`INSERT INTO tags (name) VALUES ('a') RETURNING id`)
	b := get(`INSERT INTO tags (name) VALUES ('b') RETURNING id`)

	if err := m.SetContactTags(ana, []int{a, b, 9999}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetContactTags(ana, []int{b}); err != nil {
		t.Fatal(err)
	}
	if err := m.AddContactTagsByName(ana, []string{"c", "b", "c"}); err != nil {
		t.Fatal(err)
	}
	tags, err := m.GetContactTags(ana)
	if err != nil || len(tags) != 2 || tags[0].Name != "b" || tags[1].Name != "c" {
		t.Errorf("tags = %v, %v", tags, err)
	}

	if err := m.SetContactEmailIfMissing(ana, "taken@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetContactEmailIfMissing(ana, "ana@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetContactEmailIfMissing(ana, "second@example.com"); err != nil {
		t.Fatal(err)
	}
	var email string
	_ = m.db.Get(&email, `SELECT email FROM users WHERE id = $1`, ana)
	if email != "ana@example.com" {
		t.Errorf("email = %q", email)
	}
	_ = other
}

func isType(err error, typ string) bool {
	e, ok := err.(envelope.Error)
	return ok && e.ErrorType == typ
}

func itoa(n int) string { return strconv.Itoa(n) }
