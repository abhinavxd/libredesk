package user

import (
	"fmt"
	"testing"
)

func TestGetAgentsCompactPagination(t *testing.T) {
	mgr, db := newTestManager(t)
	for i := 1; i <= 5; i++ {
		db.MustExec(`INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', $1, $2, '')`,
			fmt.Sprintf("agent%d@example.com", i), fmt.Sprintf("Agent%d", i))
	}

	all, err := mgr.GetAgentsCompact("", "", false, 0, 0)
	if err != nil {
		t.Fatalf("GetAgentsCompact without paging: %v", err)
	}
	if len(all) != 5 {
		t.Fatalf("got %d agents, want all 5", len(all))
	}

	var seen []string
	for page := 1; ; page++ {
		batch, err := mgr.GetAgentsCompact("", "", false, page, 2)
		if err != nil {
			t.Fatalf("GetAgentsCompact page %d: %v", page, err)
		}
		for _, a := range batch {
			seen = append(seen, a.Email.String)
		}
		if len(batch) < 2 {
			break
		}
	}
	if len(seen) != 5 {
		t.Fatalf("paging collected %d agents, want 5: %v", len(seen), seen)
	}
	for i, email := range seen {
		if want := fmt.Sprintf("agent%d@example.com", i+1); email != want {
			t.Fatalf("paging order broken at %d: got %q, want %q", i, email, want)
		}
	}
}

func TestGetAgentsCompactSearch(t *testing.T) {
	mgr, db := newTestManager(t)
	db.MustExec(`INSERT INTO users (type, email, first_name, last_name) VALUES
		('agent', 'ada@example.com', 'Ada', 'Lovelace'),
		('agent', 'grace@example.com', 'Grace', 'Hopper'),
		('agent', 'alan@example.com', 'Alan', 'Turing')`)

	byLastName, err := mgr.GetAgentsCompact("hopper", "", false, 1, 30)
	if err != nil {
		t.Fatalf("GetAgentsCompact with query: %v", err)
	}
	if len(byLastName) != 1 || byLastName[0].Email.String != "grace@example.com" {
		t.Fatalf("query \"hopper\" = %+v, want grace", byLastName)
	}

	byEmail, err := mgr.GetAgentsCompact("alan@", "", false, 1, 30)
	if err != nil {
		t.Fatalf("GetAgentsCompact by email: %v", err)
	}
	if len(byEmail) != 1 || byEmail[0].Email.String != "alan@example.com" {
		t.Fatalf("query \"alan@\" = %+v, want alan", byEmail)
	}

	byFullName, err := mgr.GetAgentsCompact("ada lov", "", false, 1, 30)
	if err != nil {
		t.Fatalf("GetAgentsCompact by full name: %v", err)
	}
	if len(byFullName) != 1 || byFullName[0].Email.String != "ada@example.com" {
		t.Fatalf("query \"ada lov\" = %+v, want ada", byFullName)
	}
}

func TestGetAgentsCompactByIDs(t *testing.T) {
	mgr, db := newTestManager(t)
	db.MustExec(`INSERT INTO users (type, email, first_name, last_name) VALUES
		('agent', 'ada@example.com', 'Ada', 'Lovelace'),
		('agent', 'grace@example.com', 'Grace', 'Hopper'),
		('contact', 'customer@example.com', 'Customer', 'A')`)

	var adaID, contactID int
	if err := db.Get(&adaID, `SELECT id FROM users WHERE email = 'ada@example.com'`); err != nil {
		t.Fatalf("loading Ada ID: %v", err)
	}
	if err := db.Get(&contactID, `SELECT id FROM users WHERE email = 'customer@example.com'`); err != nil {
		t.Fatalf("loading contact ID: %v", err)
	}

	got, err := mgr.GetAgentsCompactByIDs([]int{adaID, contactID})
	if err != nil {
		t.Fatalf("GetAgentsCompactByIDs: %v", err)
	}
	if len(got) != 1 || got[0].Email.String != "ada@example.com" {
		t.Fatalf("GetAgentsCompactByIDs = %+v, want only ada", got)
	}
}

func TestGetAgentsCompactFilters(t *testing.T) {
	mgr, db := newTestManager(t)
	db.MustExec(`INSERT INTO users (type, email, first_name, last_name, enabled) VALUES
		('agent', 'active@example.com', 'Active', 'Agent', true),
		('agent', 'gone@example.com', 'Aaron', 'Agent', false),
		('ai_assistant', 'bot@example.com', 'Bot', '', true)`)

	enabledAgents, err := mgr.GetAgentsCompact("", "agent", true, 1, 30)
	if err != nil {
		t.Fatalf("GetAgentsCompact with filters: %v", err)
	}
	if len(enabledAgents) != 1 || enabledAgents[0].Email.String != "active@example.com" {
		t.Fatalf("enabled agent filter = %+v, want only active@example.com", enabledAgents)
	}

	unfiltered, err := mgr.GetAgentsCompact("", "", false, 1, 30)
	if err != nil {
		t.Fatalf("GetAgentsCompact without filters: %v", err)
	}
	if len(unfiltered) != 3 {
		t.Fatalf("got %d users without filters, want 3", len(unfiltered))
	}
	if unfiltered[2].Email.String != "gone@example.com" {
		t.Fatalf("order = %+v, want the disabled agent after the enabled ones", unfiltered)
	}
}

func TestGetAgentsCompactNullableNames(t *testing.T) {
	mgr, db := newTestManager(t)
	db.MustExec(`INSERT INTO users (type, email, first_name) VALUES
		('agent', 'solo@example.com', 'Solo'),
		('ai_assistant', NULL, 'Helper')`)

	for _, term := range []string{"", "solo", "solo@", "helper"} {
		t.Run(term, func(t *testing.T) {
			results, err := mgr.GetAgentsCompact(term, "" /** userType **/, false /** enabledOnly **/, 1, 30)
			if err != nil {
				t.Fatal(err)
			}
			want := 1
			if term == "" {
				want = 2
			}
			if len(results) != want {
				t.Fatalf("search %q returned %+v, want %d results", term, results, want)
			}
			for _, result := range results {
				if result.LastName != "" {
					t.Fatalf("last name = %q, want empty string", result.LastName)
				}
				resolved, err := mgr.GetAgentsCompactByIDs([]int{result.ID})
				if err != nil {
					t.Fatal(err)
				}
				if len(resolved) != 1 || resolved[0].ID != result.ID || resolved[0].LastName != "" {
					t.Fatalf("resolved agent = %+v, want %d with empty last name", resolved, result.ID)
				}
			}
		})
	}
}

func TestPasswordChangesAndResetToken(t *testing.T) {
	m, db := newTestManager(t)
	var id int
	if err := db.Get(&id, `INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'session@example.com', 'Agent', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	check := func(password string) {
		t.Helper()
		user, err := m.VerifyPassword("session@example.com", []byte(password))
		if err != nil || user.ID != id {
			t.Fatalf("password rejected: user=%d err=%v", user.ID, err)
		}
	}
	if _, err := m.UpdateAgent(id, "Agent", "", "session@example.com", nil /** roles **/, true /** enabled **/, "" /** availabilityStatus **/, "Test-Password-123!"); err != nil {
		t.Fatal(err)
	}
	check("Test-Password-123!")
	if _, err := m.UpdateAgent(id, "Agent", "", "session@example.com", nil /** roles **/, true /** enabled **/, "" /** availabilityStatus **/, "" /** newPassword **/); err != nil {
		t.Fatal(err)
	}
	check("Test-Password-123!")
	token, err := m.SetResetPasswordToken(id)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := m.ResetPassword(token, "Test-Password-456!")
	if err != nil || agent.ID != id || agent.Email.String != "session@example.com" {
		t.Fatalf("reset id = %d, email = %q, err = %v", agent.ID, agent.Email.String, err)
	}
	check("Test-Password-456!")
	if _, err := m.ResetPassword(token, "Test-Password-789!"); err == nil {
		t.Fatal("used reset token accepted")
	}
	check("Test-Password-456!")

	// A link sent before an admin sets the password or changes the email stops working. Other edits keep it.
	for _, tt := range []struct {
		name, email, password string
		valid                 bool
	}{
		{"other edit", "session@example.com", "" /** password **/, true},
		{"password set", "session@example.com", "Test-Password-321!", false},
		{"email changed", "moved@example.com", "" /** password **/, false},
	} {
		token, err := m.SetResetPasswordToken(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.UpdateAgent(id, "Agent", "", tt.email, nil /** roles **/, true /** enabled **/, "" /** availabilityStatus **/, tt.password); err != nil {
			t.Fatal(err)
		}
		if _, err := m.ResetPassword(token, "Test-Password-654!"); (err == nil) != tt.valid {
			t.Fatalf("%s: reset link accepted = %v, want %v", tt.name, err == nil, tt.valid)
		}
	}
}

func TestMarkAgentOffline(t *testing.T) {
	m, db := newTestManager(t)
	cases := []struct {
		userType    string
		status      string
		wantChanged bool
		wantStatus  string
	}{
		{"agent", "online", true, "offline"},
		{"agent", "away", true, "offline"},
		{"agent", "away_manual", false, "away_manual"},
		{"agent", "away_and_reassigning", false, "away_and_reassigning"},
		{"agent", "offline", false, "offline"},
		{"contact", "online", false, "online"},
	}
	for i, tc := range cases {
		t.Run(tc.userType+"/"+tc.status, func(t *testing.T) {
			var id int
			if err := db.Get(&id, `INSERT INTO users (type, email, first_name, last_name, availability_status) VALUES ($1, $2, 'User', '', $3) RETURNING id`,
				tc.userType, fmt.Sprintf("offline%d@example.com", i), tc.status); err != nil {
				t.Fatal(err)
			}
			if got := m.MarkAgentOffline(id); got != tc.wantChanged {
				t.Fatalf("MarkAgentOffline = %v, want %v", got, tc.wantChanged)
			}
			var status string
			if err := db.Get(&status, `SELECT availability_status FROM users WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}
			if status != tc.wantStatus {
				t.Fatalf("status = %q, want %q", status, tc.wantStatus)
			}
		})
	}
}

func TestSoftDeleteAgent(t *testing.T) {
	m, db := newTestManager(t)
	system := insertAgent(t, db, "System", "" /** extID **/)
	id := insertAgent(t, db, "alex@example.com", "" /** extID **/)
	for _, wantDeleted := range []bool{true, false} {
		email, deleted, err := m.SoftDeleteAgent(id)
		if err != nil || deleted != wantDeleted || email != "alex@example.com" {
			t.Fatalf("expected deleted=%v, got deleted=%v email=%q err=%v", wantDeleted, deleted, email, err)
		}
	}
	for _, invalid := range []int{system, -1} {
		if _, _, err := m.SoftDeleteAgent(invalid); err == nil {
			t.Fatalf("unexpected success deleting agent %d", invalid)
		}
	}
}
