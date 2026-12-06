package campaign

import (
	"context"
	"testing"
	"time"

	amodels "github.com/abhinavxd/libredesk/internal/audience/models"
	"github.com/abhinavxd/libredesk/internal/campaign/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/testutil"
	wtmodels "github.com/abhinavxd/libredesk/internal/whatsapp/template/models"
	"github.com/jmoiron/sqlx"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

type fakeTemplates map[int]wtmodels.Template

func (f fakeTemplates) GetByID(id int) (wtmodels.Template, error) {
	t, ok := f[id]
	if !ok {
		return t, envelope.NewError(envelope.NotFoundError, "template not found", nil)
	}
	return t, nil
}

type fixture struct {
	m         *Manager
	db        *sqlx.DB
	templates fakeTemplates
	inbox     int
	template  int
	segment   int
	get       func(string, ...any) int
}

func newFixture(t *testing.T, name string) *fixture {
	t.Helper()
	db := testutil.NewDB(t, name)
	lo := logf.New(logf.Opts{})
	f := &fixture{db: db, templates: fakeTemplates{}}
	f.get = func(query string, args ...any) int {
		t.Helper()
		var id int
		if err := db.Get(&id, query, args...); err != nil {
			t.Fatal(err)
		}
		return id
	}
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t), Templates: f.templates})
	if err != nil {
		t.Fatal(err)
	}
	f.m = m
	f.inbox = f.get(`INSERT INTO inboxes (name, channel) VALUES ('WA', 'whatsapp') RETURNING id`)
	f.template = f.get(`INSERT INTO whatsapp_templates (inbox_id, name, language, category, status, body_content)
		VALUES ($1, 'promo', 'es', 'MARKETING', 'APPROVED', 'Hola {{1}}') RETURNING id`, f.inbox)
	f.templates[f.template] = wtmodels.Template{ID: f.template, InboxID: f.inbox, Name: "promo", Language: "es",
		Status: wtmodels.StatusApproved, BodyContent: "Hola {{1}}"}
	f.segment = f.get(`INSERT INTO contact_segments (name, rules) VALUES ('Todos', '{"match":"all","conditions":[]}') RETURNING id`)
	return f
}

// contact adds a contact with a consent and, unless waID is empty, a WhatsApp identity.
func (f *fixture) contact(name, consent, waID string) int {
	id := f.get(`INSERT INTO users (type, first_name, marketing_consent) VALUES ('contact', $1, $2) RETURNING id`, name, consent)
	if waID != "" {
		f.get(`INSERT INTO contact_channel_identities (contact_id, channel, identifier) VALUES ($1, 'whatsapp', $2) RETURNING contact_id`, id, waID)
	}
	return id
}

func (f *fixture) draft(t *testing.T, mode string) models.Campaign {
	t.Helper()
	c, err := f.m.Create(models.Campaign{Name: "Rebajas", InboxID: f.inbox, SegmentID: null.IntFrom(f.segment),
		TemplateID: null.IntFrom(f.template), TemplateParams: models.Params{"body:1": "{{first_name|cliente}}"},
		ConsentMode: mode, RatePerMinute: 120}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCampaignValidation(t *testing.T) {
	f := newFixture(t, "campaign_validation")
	base := models.Campaign{Name: "X", InboxID: f.inbox, SegmentID: null.IntFrom(f.segment),
		TemplateID: null.IntFrom(f.template), TemplateParams: models.Params{"body:1": "hola"}}
	other := f.get(`INSERT INTO inboxes (name, channel) VALUES ('WA2', 'whatsapp') RETURNING id`)
	cases := map[string]func(c *models.Campaign){
		"no name":          func(c *models.Campaign) { c.Name = " " },
		"no segment":       func(c *models.Campaign) { c.SegmentID = null.Int{} },
		"bad consent mode": func(c *models.Campaign) { c.ConsentMode = "everyone" },
		"rate too high":    func(c *models.Campaign) { c.RatePerMinute = 601 },
		"missing param":    func(c *models.Campaign) { c.TemplateParams = models.Params{} },
		"unknown variable": func(c *models.Campaign) { c.TemplateParams = models.Params{"body:1": "{{nombre}}"} },
		"other inbox":      func(c *models.Campaign) { c.InboxID = other },
		"missing segment":  func(c *models.Campaign) { c.SegmentID = null.IntFrom(999999) },
	}
	for name, change := range cases {
		c := base
		change(&c)
		if _, err := f.m.Create(c, 0); err == nil {
			t.Errorf("%s: accepted", name)
		} else if e, ok := err.(envelope.Error); !ok || e.ErrorType != envelope.InputError {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	c, err := f.m.Create(base, 0)
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != models.StatusDraft || c.RatePerMinute != DefaultRate || c.ConsentMode != models.ConsentModeGranted || c.InboxName != "WA" || c.SegmentName.String != "Todos" {
		t.Errorf("campaign = %+v", c)
	}
	// The segment cannot go while a campaign uses it.
	if _, err := f.db.Exec(`DELETE FROM contact_segments WHERE id = $1`, f.segment); err == nil {
		t.Error("segment in use deleted")
	}
}

func TestCampaignLifecycle(t *testing.T) {
	f := newFixture(t, "campaign_lifecycle")
	ctx := context.Background()
	ana := f.contact("Ana", "granted", "34600000001")
	f.contact("Bea", "unknown", "34600000002")
	f.contact("Cid", "revoked", "34600000003")
	f.contact("Dan", "granted", "")
	eva := f.contact("Eva", "unknown", "34600000005")

	c := f.draft(t, models.ConsentModeGranted)
	reach, err := f.m.Reach(ctx, mustRules(t, f), models.ConsentModeGranted)
	if err != nil || reach != (models.Reach{Total: 5, WithWhatsApp: 4, Eligible: 1}) {
		t.Fatalf("reach = %+v, err = %v", reach, err)
	}
	if reach, _ := f.m.Reach(ctx, mustRules(t, f), models.ConsentModeNotRevoked); reach.Eligible != 3 {
		t.Errorf("not_revoked reach = %+v", reach)
	}

	// Only drafts can be edited, and a scheduled campaign goes back to draft.
	if _, err := f.m.Schedule(c.ID, time.Now().Add(-time.Hour)); err == nil {
		t.Error("scheduled in the past")
	}
	if c, err = f.m.Schedule(c.ID, time.Now().Add(time.Hour)); err != nil || c.Status != models.StatusScheduled {
		t.Fatalf("schedule: %v %v", c.Status, err)
	}
	if _, err := f.m.Update(c.ID, c); err == nil {
		t.Error("scheduled campaign edited")
	}
	if ids, _ := f.m.StartDue(); len(ids) != 0 {
		t.Errorf("started early: %v", ids)
	}
	if c, err = f.m.Unschedule(c.ID); err != nil || c.Status != models.StatusDraft {
		t.Fatalf("unschedule: %v %v", c.Status, err)
	}

	// Send now: the worker starts it and takes the snapshot.
	if _, err := f.m.Schedule(c.ID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if ids, _ := f.m.StartDue(); len(ids) != 1 || ids[0] != c.ID {
		t.Fatalf("started %v", ids)
	}
	if err := f.m.BuildAudiences(ctx); err != nil {
		t.Fatal(err)
	}
	// A contact added after the start is not part of the campaign.
	f.contact("Late", "granted", "34600000009")
	if err := f.m.BuildAudiences(ctx); err != nil {
		t.Fatal(err)
	}
	stats, _ := f.m.Stats(ctx, c.ID)
	if stats.Total != 5 || stats.Pending != 1 || stats.Skipped != 4 {
		t.Fatalf("stats = %+v", stats)
	}
	skipped, _, _ := f.m.ListRecipients(ctx, c.ID, models.StateSkipped, 1, 10)
	reasons := map[string]string{}
	for _, r := range skipped {
		reasons[r.FirstName] = r.Reason
	}
	if reasons["Bea"] != models.ReasonNoConsent || reasons["Cid"] != models.ReasonRevoked || reasons["Dan"] != models.ReasonNoWhatsApp || reasons["Eva"] != models.ReasonNoConsent {
		t.Errorf("reasons = %v", reasons)
	}

	// Rate 120/min: two per one-second slot, and the next slot is not due yet.
	claims, err := f.m.ClaimBatch(c.ID)
	if err != nil || len(claims) != 1 || claims[0].ContactID != ana || claims[0].WAID != "34600000001" {
		t.Fatalf("claims = %+v, err = %v", claims, err)
	}
	if again, _ := f.m.ClaimBatch(c.ID); len(again) != 0 {
		t.Errorf("slot claimed twice: %v", again)
	}
	if done, _ := f.m.FinishIfDone(c.ID); done {
		t.Error("finished with a recipient in flight")
	}

	// The message is queued, then Meta reports it delivered and read, and the contact answers.
	status := f.get(`SELECT id FROM conversation_statuses WHERE name = 'Resolved'`)
	conv := f.get(`INSERT INTO conversations (contact_id, inbox_id, status_id) VALUES ($1, $2, $3) RETURNING id`, ana, f.inbox, status)
	msg := f.get(`INSERT INTO conversation_messages (type, status, conversation_id, sender_id, sender_type, content)
		VALUES ('outgoing', 'sent', $1, $2, 'agent', 'Hola Ana') RETURNING id`, conv, ana)
	if err := f.m.MarkQueued(claims[0].ID, conv, msg); err != nil {
		t.Fatal(err)
	}
	f.db.MustExec(`UPDATE conversation_messages SET meta = '{"provider_delivered_at":"x","provider_read_at":"y"}' WHERE id = $1`, msg)
	f.db.MustExec(`INSERT INTO conversation_messages (type, status, conversation_id, sender_id, sender_type, content, created_at)
		VALUES ('incoming', 'received', $1, $2, 'contact', 'Me interesa', now() + interval '1 second')`, conv, ana)
	if done, _ := f.m.FinishIfDone(c.ID); !done {
		t.Error("not finished")
	}
	stats, _ = f.m.Stats(ctx, c.ID)
	if stats.Sent != 1 || stats.Delivered != 1 || stats.Read != 1 || stats.Replied != 1 || stats.Pending != 0 {
		t.Errorf("stats = %+v", stats)
	}
	replied, total, _ := f.m.ListRecipients(ctx, c.ID, "replied", 1, 10)
	if total != 1 || replied[0].ContactID != ana || !replied[0].ConversationUUID.Valid {
		t.Errorf("replied = %+v", replied)
	}
	if id, _, err := f.m.RecentConversation(ana, f.inbox); err != nil || id != conv {
		t.Errorf("recent conversation = %d, %v", id, err)
	}
	var exported int
	f.m.EachRecipient(ctx, c.ID, func(rs []models.Recipient) error { exported += len(rs); return nil })
	if exported != 5 {
		t.Errorf("exported %d", exported)
	}
	if err := f.m.Delete(c.ID); err != nil {
		t.Errorf("delete finished campaign: %v", err)
	}
	_ = eva
}

func TestCampaignPauseCancelAndStale(t *testing.T) {
	f := newFixture(t, "campaign_pause")
	ctx := context.Background()
	for i, name := range []string{"A", "B", "C"} {
		f.contact(name, "unknown", "3460000010"+string(rune('0'+i)))
	}
	c := f.draft(t, models.ConsentModeNotRevoked)
	f.m.Schedule(c.ID, time.Time{})
	f.m.StartDue()
	f.m.BuildAudiences(ctx)

	if err := f.m.Delete(c.ID); err == nil {
		t.Error("running campaign deleted")
	}
	if c, err := f.m.Pause(c.ID); err != nil || c.Status != models.StatusPaused {
		t.Fatalf("pause: %v", err)
	}
	if claims, _ := f.m.ClaimBatch(c.ID); len(claims) != 0 {
		t.Error("paused campaign handed out recipients")
	}
	// Resuming checks the template again.
	tm := f.templates[f.template]
	tm.Status = "PAUSED"
	f.templates[f.template] = tm
	if _, err := f.m.Resume(c.ID); err == nil {
		t.Error("resumed with a paused template")
	}
	tm.Status = wtmodels.StatusApproved
	f.templates[f.template] = tm
	if _, err := f.m.Resume(c.ID); err != nil {
		t.Fatal(err)
	}

	// A claimed recipient left behind by a stopped instance fails instead of being sent twice.
	// Rate 120/min hands out two per slot.
	claims, _ := f.m.ClaimBatch(c.ID)
	if len(claims) != 2 {
		t.Fatalf("claims = %v", claims)
	}
	if err := f.m.Release(claims[1].ID); err != nil {
		t.Fatal(err)
	}
	f.db.MustExec(`UPDATE campaign_recipients SET updated_at = now() - interval '11 minutes' WHERE id = $1`, claims[0].ID)
	if n, _ := f.m.FailStaleSends(); n != 1 {
		t.Errorf("stale = %d", n)
	}

	if c, err := f.m.Cancel(c.ID); err != nil || c.Status != models.StatusCancelled || !c.FinishedAt.Valid {
		t.Fatalf("cancel: %+v %v", c, err)
	}
	stats, _ := f.m.Stats(ctx, c.ID)
	if stats.Failed != 1 || stats.Skipped != 2 || stats.Pending != 0 {
		t.Errorf("stats = %+v", stats)
	}
	if _, err := f.m.Cancel(c.ID); err == nil {
		t.Error("cancelled twice")
	}
	if _, err := f.m.Pause(424242); err == nil {
		t.Error("paused a missing campaign")
	} else if e, ok := err.(envelope.Error); !ok || e.ErrorType != envelope.NotFoundError {
		t.Errorf("missing campaign: %v", err)
	}
}

func mustRules(t *testing.T, f *fixture) (r amodels.Rules) {
	t.Helper()
	var s struct {
		Rules amodels.Rules `db:"rules"`
	}
	if err := f.db.Get(&s, `SELECT rules FROM contact_segments WHERE id = $1`, f.segment); err != nil {
		t.Fatal(err)
	}
	return s.Rules
}
