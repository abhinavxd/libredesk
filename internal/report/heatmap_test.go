package report

import (
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

func TestOverviewHeatmap(t *testing.T) {
	db := testutil.NewDB(t, "report_heatmap")
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	var contactID, inboxA, inboxB int
	if err := db.Get(&contactID, `INSERT INTO users (type, first_name, last_name) VALUES ('contact', 'Heat', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxA, `INSERT INTO inboxes (name, channel) VALUES ('A', 'livechat') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxB, `INSERT INTO inboxes (name, channel) VALUES ('B', 'livechat') RETURNING id`); err != nil {
		t.Fatal(err)
	}

	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(loc)
	yesterday := time.Date(now.Year(), now.Month(), now.Day()-1, 9, 15, 0, 0, loc)
	old := yesterday.AddDate(0, 0, -10)
	insert := func(inbox int, created time.Time, resolved *time.Time) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO conversations (contact_id, inbox_id, status_id, created_at, resolved_at)
			VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1), $3, $4)`, contactID, inbox, created, resolved); err != nil {
			t.Fatal(err)
		}
	}
	resolvedAt := yesterday.Add(2 * time.Hour)
	insert(inboxA, yesterday, &resolvedAt)
	insert(inboxA, yesterday.Add(10*time.Minute), nil)
	insert(inboxB, yesterday, nil)
	insert(inboxA, old, nil) // Outside the 7-day window.

	day := yesterday.Format("2006-01-02")
	heatmap, err := m.GetOverviewHeatmap(HeatmapConversations, 7, 0, loc.String())
	if err != nil {
		t.Fatal(err)
	}
	if len(heatmap.Dates) != 7 || heatmap.Dates[5] != day || heatmap.Dates[6] != now.Format("2006-01-02") {
		t.Fatalf("dates should be the last 7 days ending today: %v", heatmap.Dates)
	}
	cells := heatmap.Cells
	if len(cells) != 1 || cells[0].Date != day || cells[0].Hour != 9 || cells[0].Count != 3 {
		t.Fatalf("conversations, all inboxes: %+v", cells)
	}
	heatmap, err = m.GetOverviewHeatmap(HeatmapConversations, 7, inboxB, loc.String())
	cells = heatmap.Cells
	if err != nil || len(cells) != 1 || cells[0].Count != 1 {
		t.Fatalf("conversations, inbox B: %+v %v", cells, err)
	}
	heatmap, err = m.GetOverviewHeatmap(HeatmapResolutions, 7, 0, loc.String())
	cells = heatmap.Cells
	if err != nil || len(cells) != 1 || cells[0].Hour != 11 || cells[0].Count != 1 {
		t.Fatalf("resolutions: %+v %v", cells, err)
	}
	heatmap, err = m.GetOverviewHeatmap(HeatmapConversations, 31, 0, loc.String())
	cells = heatmap.Cells
	if err != nil || len(cells) != 2 {
		t.Fatalf("31 days should include the older conversation: %+v %v", cells, err)
	}
	if _, err := m.GetOverviewHeatmap("messages", 7, 0, "UTC"); err == nil {
		t.Fatal("unknown metric should be rejected")
	}
}
