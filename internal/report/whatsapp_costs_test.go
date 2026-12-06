package report

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/report/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

func TestWhatsAppCosts(t *testing.T) {
	db := testutil.NewDB(t, "report_whatsapp_costs")
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	get := func(query string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := db.Get(&id, query, args...); err != nil {
			t.Fatal(err)
		}
		return id
	}
	contact := get(`INSERT INTO users (type, first_name) VALUES ('contact', 'Cliente') RETURNING id`)
	ventas := get(`INSERT INTO inboxes (name, channel) VALUES ('Ventas', 'whatsapp') RETURNING id`)
	soporte := get(`INSERT INTO inboxes (name, channel) VALUES ('Soporte', 'whatsapp') RETURNING id`)
	status := get(`SELECT id FROM conversation_statuses WHERE category = 'open' LIMIT 1`)
	priced := func(inbox int64, category string, billable bool, age string) {
		t.Helper()
		conv := get(`INSERT INTO conversations (contact_id, inbox_id, status_id) VALUES ($1, $2, $3) RETURNING id`, contact, inbox, status)
		msg := get(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, content, text_content, content_type)
			VALUES ($1, $2, 'agent', 'outgoing', 'sent', 'x', 'x', 'text') RETURNING id`, conv, contact)
		db.MustExec(`INSERT INTO whatsapp_message_pricing (message_id, inbox_id, category, pricing_model, billable, created_at)
			VALUES ($1, $2, $3, 'PMP', $4, NOW() - $5::interval)`, msg, inbox, category, billable, age)
	}
	priced(ventas, "marketing", true, "1 hour")
	priced(ventas, "marketing", true, "1 day")
	priced(ventas, "marketing_lite", true, "2 days")
	priced(soporte, "utility", true, "1 hour")
	priced(soporte, "service", false, "1 hour")
	priced(soporte, "authentication_international", true, "3 days")
	priced(ventas, "marketing", true, "60 days") // outside the range

	rates := models.WhatsAppRates{Currency: "EUR", Marketing: 0.0509, Utility: 0.0166, Authentication: 0.0315, Service: 0}
	rep, err := m.GetWhatsAppCosts(30, 0, "UTC", rates)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Total.Messages != 6 || rep.Total.Billable != 5 {
		t.Fatalf("totals: %+v", rep.Total)
	}
	// 3 marketing (one lite) + 1 utility + 1 authentication.
	want := roundCost(3*0.0509 + 0.0166 + 0.0315)
	if rep.Total.Cost != want {
		t.Fatalf("cost %v, want %v", rep.Total.Cost, want)
	}
	if rep.Categories[0].Category != "marketing" || rep.Categories[0].Billable != 2 || rep.Categories[0].Rate != 0.0509 {
		t.Fatalf("top category: %+v", rep.Categories[0])
	}
	if len(rep.Inboxes) != 5 || rep.Inboxes[0].InboxName != "Soporte" {
		t.Fatalf("inboxes: %+v", rep.Inboxes)
	}
	if len(rep.Days) < 3 {
		t.Fatalf("days: %+v", rep.Days)
	}

	only, err := m.GetWhatsAppCosts(30, int(soporte), "UTC", rates)
	if err != nil {
		t.Fatal(err)
	}
	if only.Total.Messages != 3 || only.Total.Billable != 2 {
		t.Fatalf("one inbox: %+v", only.Total)
	}

	today, err := m.GetWhatsAppCosts(90, 0, "UTC", rates)
	if err != nil || today.Total.Messages != 7 {
		t.Fatalf("90 days: %+v %v", today.Total, err)
	}
}

func TestValidateWhatsAppRates(t *testing.T) {
	ok := models.WhatsAppRates{Currency: " eur ", Marketing: 0.05}
	if !ValidateWhatsAppRates(&ok) || ok.Currency != "EUR" {
		t.Fatalf("valid rates refused: %+v", ok)
	}
	for _, r := range []models.WhatsAppRates{
		{Currency: "EURO"},
		{Currency: "E1R"},
		{Currency: "USD", Utility: -1},
		{Currency: "USD", Service: 1000},
	} {
		if ValidateWhatsAppRates(&r) {
			t.Errorf("accepted %+v", r)
		}
	}
	if (models.WhatsAppRates{Authentication: 2}).For("authentication_international") != 2 {
		t.Error("variant does not take its base rate")
	}
	if (models.WhatsAppRates{Marketing: 2}).For("referral_conversion") != 0 {
		t.Error("unknown category is not free")
	}
}
