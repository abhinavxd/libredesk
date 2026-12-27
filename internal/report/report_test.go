package report

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	amodels "github.com/abhinavxd/libredesk/internal/authz/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/report/models"
	smodels "github.com/abhinavxd/libredesk/internal/setting/models"
	tmodels "github.com/abhinavxd/libredesk/internal/team/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/stretchr/testify/require"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

type stubUsers map[int]umodels.User

type stubSettings struct{}

func (s stubUsers) GetAgent(id int, _ string) (umodels.User, error) {
	user, ok := s[id]
	if !ok {
		return user, envelope.NewError(envelope.NotFoundError, "agent not found", nil)
	}
	return user, nil
}

func (stubSettings) GetAppTimezone() string { return "Asia/Kolkata" }

func (stubSettings) GetEmailNotification() (smodels.EmailNotification, error) {
	return smodels.EmailNotification{Enabled: true}, nil
}

func TestOverviewDatesUseWorkspaceTimezone(t *testing.T) {
	db := testutil.NewDB(t, "report_timezone")
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	var contactID, inboxID int
	if err := db.Get(&contactID, `INSERT INTO users (type, first_name, last_name) VALUES ('contact', 'Report', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Report', 'livechat') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	instants := []time.Time{base.Add(30 * time.Minute), base.Add(23*time.Hour + 30*time.Minute)}
	for _, instant := range instants {
		if _, err := db.Exec(`INSERT INTO conversations (contact_id, inbox_id, status_id, created_at, resolved_at)
			VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1), $3, $3)`, contactID, inboxID, instant); err != nil {
			t.Fatal(err)
		}
	}
	for _, timezone := range []string{"UTC", "Asia/Kathmandu", "America/Los_Angeles", "", "invalid/zone", "Local"} {
		t.Run(timezone, func(t *testing.T) {
			loc := time.UTC
			if timezone == "Asia/Kathmandu" || timezone == "America/Los_Angeles" {
				loc, err = time.LoadLocation(timezone)
				if err != nil {
					t.Fatal(err)
				}
			}
			want := map[string]int{}
			for _, instant := range instants {
				want[instant.In(loc).Format(time.DateOnly)]++
			}
			raw, err := m.GetOverviewChart(7 /** days **/, timezone)
			if err != nil {
				t.Fatal(err)
			}
			var charts map[string][]struct {
				Date  string `json:"date"`
				Count int    `json:"count"`
			}
			if err := json.Unmarshal(raw, &charts); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"new_conversations", "resolved_conversations"} {
				if len(charts[name]) != len(want) {
					t.Fatalf("%s dates = %v, want %v", name, charts[name], want)
				}
				for _, row := range charts[name] {
					if row.Count != want[row.Date] {
						t.Fatalf("%s row = %+v, want %v", name, row, want)
					}
				}
			}
		})
	}

	if _, err := db.Exec(`DELETE FROM conversations`); err != nil {
		t.Fatal(err)
	}
	timezone := "Asia/Kathmandu"
	var midnight time.Time
	if err := db.Get(&midnight, `SELECT DATE_TRUNC('day', NOW() AT TIME ZONE $1) AT TIME ZONE $1`, timezone); err != nil {
		t.Fatal(err)
	}
	for _, instant := range []time.Time{midnight.Add(-time.Minute), midnight.Add(time.Minute)} {
		var conversationID int
		if err := db.Get(&conversationID, `INSERT INTO conversations (contact_id, inbox_id, status_id, created_at)
			VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1), $3) RETURNING id`, contactID, inboxID, instant); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO csat_responses (conversation_id, rating, created_at) VALUES ($1, 5, $2)`, conversationID, instant); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type, created_at)
			VALUES ($1, 'incoming', 'sent', $2, 'contact', $3)`, conversationID, contactID, instant); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		get  func(int, string) (json.RawMessage, error)
		key  string
		want float64
	}{
		{"csat", m.GetOverviewCSAT, "total_responses", 1},
		{"messages", m.GetOverviewMessageVolume, "total_messages", 1},
		{"tags", m.GetOverviewTagDistribution, "untagged_conversations", 1},
		{"sla", m.GetOverviewSLA, "first_response_met_count", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := tc.get(0 /** days **/, timezone)
			if err != nil {
				t.Fatal(err)
			}
			var result map[string]any
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			if result[tc.key] != tc.want {
				t.Fatalf("%s = %v, want %v", tc.key, result[tc.key], tc.want)
			}
		})
	}
}

func TestMetrics(t *testing.T) {
	db := testutil.NewDB(t, "report_metrics")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	require.NoError(t, err)

	id := func(query string, args ...any) int {
		t.Helper()
		var out int
		require.NoError(t, db.Get(&out, query, args...))
		return out
	}
	agent := func(name string) int {
		return id(`INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', $1 || '@example.com', $1, '') RETURNING id`, name)
	}
	asha, rohan := agent("Asha"), agent("Rohan")
	contact := id(`INSERT INTO users (type, first_name, last_name) VALUES ('contact', 'Customer', '') RETURNING id`)
	inbox := id(`INSERT INTO inboxes (name, channel) VALUES ('Chat', 'livechat') RETURNING id`)
	tag, otherTag := id(`INSERT INTO tags (name) VALUES ('refund') RETURNING id`), id(`INSERT INTO tags (name) VALUES ('login') RETURNING id`)
	conversation := func(at, status string, assignee int) int {
		return id(`INSERT INTO conversations (contact_id, inbox_id, status_id, created_at, assigned_user_id)
			VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE name = $3), $4, $5) RETURNING id`, contact, inbox, status, at, assignee)
	}
	event := func(conversationID int, kind, at string, user int, first bool, seconds any) {
		db.MustExec(`INSERT INTO conversation_events (conversation_id, type, created_at, user_id, is_first, seconds, business_seconds)
			VALUES ($1, $2, $3, $4, $5, $6::INT, $6::INT / 2)`, conversationID, kind, at, user, first, seconds)
	}

	// The workspace is five and a half hours ahead, so the evening of 1 March in UTC is already 2 March there.
	first := conversation("2026-03-01T19:00:00Z", "Resolved", asha)
	second := conversation("2026-03-03T06:00:00Z", "Open", rohan)
	before := conversation("2026-02-27T06:00:00Z", "Resolved", asha)
	db.MustExec(`INSERT INTO conversation_tags (conversation_id, tag_id) VALUES ($1, $2), ($1, $3)`, first, tag, otherTag)
	event(before, "resolved", "2026-02-27T08:00:00Z", asha, true, 7200)
	event(first, "replied", "2026-03-01T19:10:00Z", asha, true, 600)
	event(first, "resolved", "2026-03-02T19:00:00Z", asha, true, 86400)
	event(second, "replied", "2026-03-03T06:30:00Z", rohan, true, 1800)
	event(second, "replied", "2026-03-03T07:00:00Z", rohan, false, nil)
	event(second, "resolved", "2026-03-03T08:00:00Z", rohan, true, 7200)
	event(second, "reopened", "2026-03-04T08:00:00Z", rohan, false, nil)
	event(first, "assigned", "2026-03-01T19:05:00Z", asha, true, 300)
	event(second, "assigned", "2026-03-03T06:10:00Z", asha, true, 600)
	event(second, "assigned", "2026-03-03T06:20:00Z", rohan, false, nil)
	// Online before the period starts, off for an hour on 3 March and online again until after it ends.
	db.MustExec(`INSERT INTO agent_availability_events (user_id, created_at, status)
		VALUES ($1, '2026-03-01T17:30:00Z', 'online'), ($1, '2026-03-03T06:00:00Z', 'offline'), ($1, '2026-03-03T07:00:00Z', 'online'), ($1, '2026-03-05T07:00:00Z', 'offline')`, asha)
	db.MustExec(`INSERT INTO csat_responses (conversation_id, rating, created_at, response_timestamp, assigned_user_id)
		VALUES ($1, 5, '2026-03-02T20:00:00Z', '2026-03-03T06:00:00Z', $3), ($2, 2, '2026-03-03T08:00:00Z', '2026-03-03T09:00:00Z', $4), ($2, 0, '2026-03-03T09:00:00Z', NULL, $4)`,
		first, second, asha, rohan)

	query := models.Query{From: "2026-03-02", To: "2026-03-04", Timezone: "Asia/Kolkata", Compare: true, Page: 1, PageSize: 10}
	with := func(change func(*models.Query)) models.Query {
		q := query
		change(&q)
		return q
	}
	value := func(stat models.Stat) any {
		if stat.Value == nil {
			return nil
		}
		return *stat.Value
	}
	admin := umodels.User{ID: asha, Permissions: []string{amodels.PermConversationsRead, amodels.PermConversationsReadAll}}

	t.Run("totals", func(t *testing.T) {
		want := map[string]any{
			"created": 2.0, "replies": 3.0, "resolved": 2.0, "first_response_time": 1200.0, "resolution_time": 46800.0,
			"reopen_rate": 50.0, "one_reply_rate": 50.0, "csat_score": 50.0, "csat_ratings": 2.0, "backlog": 1.0,
			"assigned": 3.0, "transfers": 1.0, "assignment_time": 450.0, "full_resolution_time": 46800.0, "online_time": 71 * 3600.0,
		}
		var names []string
		for name := range want {
			names = append(names, name)
		}
		got, err := m.Metrics(t.Context(), with(func(q *models.Query) { q.Metrics = names }))
		require.NoError(t, err)
		for name, expected := range want {
			require.Equal(t, expected, value(got.Metrics[name].Stat), name)
		}
		require.Equal(t, []string{"2026-03-02T00:00", "2026-03-03T00:00", "2026-03-04T00:00"}, got.Buckets)
		require.Equal(t, 1.0, value(got.Metrics["created"].Series[0]))
		require.Equal(t, 1.0, value(*got.Metrics["created"].Previous))
		require.Nil(t, value(*got.Metrics["first_response_time"].Previous))
	})

	t.Run("business hours", func(t *testing.T) {
		got, err := m.Metrics(t.Context(), with(func(q *models.Query) { q.Metrics, q.BusinessHours = []string{"first_response_time"}, true }))
		require.NoError(t, err)
		require.Equal(t, 600.0, value(got.Metrics["first_response_time"].Stat))
	})

	t.Run("time an agent held the conversation and time without snoozes", func(t *testing.T) {
		db.MustExec(`UPDATE conversation_events SET held_seconds = seconds / 3 WHERE type IN ('replied', 'resolved')`)
		db.MustExec(`UPDATE conversation_events SET paused_seconds = 3600, paused_business_seconds = 0 WHERE type = 'resolved' AND conversation_id = $1`, second)
		got, err := m.Metrics(t.Context(), with(func(q *models.Query) {
			q.Metrics, q.Group = []string{"agent_response_time", "agent_resolution_time", "active_resolution_time", "replies_per_hour"}, "agent"
		}))
		require.NoError(t, err)
		require.Equal(t, 400.0, value(got.Metrics["agent_response_time"].Stat))
		require.Equal(t, 15600.0, value(got.Metrics["agent_resolution_time"].Stat))
		// Only the conversation with a recorded snooze total counts, and its hour asleep is left out.
		require.Equal(t, 3600.0, value(got.Metrics["active_resolution_time"].Stat))
		// Three replies were sent, and only the one by Asha has online hours to divide by.
		require.InDelta(t, 1.0/71, value(got.Metrics["replies_per_hour"].Stat), 0.0001)
		for _, row := range got.Groups {
			if row.ID == strconv.Itoa(asha) {
				require.InDelta(t, 1.0/71, value(row.Values["replies_per_hour"]), 0.0001)
			} else {
				require.Nil(t, value(row.Values["replies_per_hour"]))
			}
		}
	})

	t.Run("lists match the groups they come from", func(t *testing.T) {
		for _, tc := range []struct{ metric, group string }{
			{"created", "tag"}, {"resolved", "agent"}, {"created", "hour_of_week"}, {"first_response_time", "hour_asked"},
			{"first_response_time", "duration"}, {"csat_ratings", "rating"}, {"created", "channel"},
		} {
			q := with(func(q *models.Query) { q.Metrics, q.Group = []string{tc.metric}, tc.group })
			got, err := m.Metrics(t.Context(), q)
			require.NoError(t, err)
			require.NotEmpty(t, got.Groups, tc)
			for _, group := range got.Groups {
				q.GroupID = group.ID
				list, err := m.Conversations(t.Context(), q, admin)
				require.NoError(t, err)
				want := value(group.Values[tc.metric])
				if count := group.Values[tc.metric].Count; count != nil {
					want = float64(*count)
				}
				if want == nil {
					want = 0.0
				}
				require.Equal(t, want, float64(list.Total), "%s by %s = %s", tc.metric, tc.group, group.ID)
			}
		}
	})

	t.Run("lists match each point of the trend", func(t *testing.T) {
		for _, metric := range []string{"created", "replies", "resolved", "assigned", "backlog"} {
			q := with(func(q *models.Query) { q.Metrics = []string{metric} })
			got, err := m.Metrics(t.Context(), q)
			require.NoError(t, err)
			for i, at := range got.Buckets {
				q.At = at
				list, err := m.Conversations(t.Context(), q, admin)
				require.NoError(t, err)
				require.Equal(t, value(got.Metrics[metric].Series[i]), float64(list.Events), "%s at %s", metric, at)
			}
		}
		_, err := m.Conversations(t.Context(), with(func(q *models.Query) { q.Metrics, q.At = []string{"created"}, "2026-03-09T00:00" }), admin)
		require.Error(t, err)
	})

	t.Run("filters", func(t *testing.T) {
		for _, tc := range []struct {
			change func(*models.Query)
			want   float64
		}{
			{func(q *models.Query) { q.AgentIDs = []int{asha} }, 1},
			{func(q *models.Query) { q.AgentIDs = []int{asha, asha, rohan} }, 2},
			// Matching two tags of one conversation still counts it once.
			{func(q *models.Query) { q.TagIDs = []int{tag, otherTag} }, 1},
			{func(q *models.Query) { q.TeamIDs = []int{0} }, 2},
			{func(q *models.Query) { q.Channels = []string{"email"} }, 0},
		} {
			got, err := m.Metrics(t.Context(), with(func(q *models.Query) { q.Metrics = []string{"created"}; tc.change(q) }))
			require.NoError(t, err)
			require.Equal(t, tc.want, value(got.Metrics["created"].Stat))
		}
	})

	t.Run("lists hide conversations the user cannot open", func(t *testing.T) {
		q := with(func(q *models.Query) { q.Metrics = []string{"created"} })
		list, err := m.Conversations(t.Context(), q, umodels.User{ID: asha, Permissions: []string{amodels.PermConversationsRead, amodels.PermConversationsReadAssigned}})
		require.NoError(t, err)
		require.Equal(t, 1, list.Total)
		require.Equal(t, 1, list.Hidden)
		require.Equal(t, "Asha", list.Results[0].Agent)
	})

	t.Run("a missed target counts on its deadline", func(t *testing.T) {
		policy := id(`INSERT INTO sla_policies (name, first_response_time, resolution_time) VALUES ('Standard', '1h', '1d') RETURNING id`)
		// Both deadlines pass late on 3 March in Kolkata, and the sweep finds them after midnight.
		applied := id(`INSERT INTO applied_slas (conversation_id, sla_policy_id, created_at, status, first_response_deadline_at, first_response_breached_at)
			VALUES ($1, $2, '2026-03-03T17:00:00Z', 'breached', '2026-03-03T18:00:00Z', '2026-03-03T19:00:00Z') RETURNING id`, first, policy)
		db.MustExec(`INSERT INTO sla_events (applied_sla_id, sla_policy_id, type, status, created_at, deadline_at, breached_at)
			VALUES ($1, $2, 'next_response', 'breached', '2026-03-03T17:30:00Z', '2026-03-03T18:15:00Z', '2026-03-03T19:00:00Z')`, applied, policy)
		got, err := m.Metrics(t.Context(), with(func(q *models.Query) { q.Metrics = []string{"sla_missed"} }))
		require.NoError(t, err)
		require.Equal(t, 2.0, value(got.Metrics["sla_missed"].Stat))
		require.Equal(t, 2.0, value(got.Metrics["sla_missed"].Series[1]))
	})

	t.Run("invalid queries", func(t *testing.T) {
		for name, change := range map[string]func(*models.Query){
			"unknown metric":      func(q *models.Query) { q.Metrics = []string{"nope"} },
			"no metric":           func(q *models.Query) { q.Metrics = nil },
			"group of other fact": func(q *models.Query) { q.Group = "rating" },
			"unknown group":       func(q *models.Query) { q.Group = "c.id" },
			"end before start":    func(q *models.Query) { q.To = "2026-03-01" },
			"range too long":      func(q *models.Query) { q.From = "2020-01-01" },
			"unknown bucket":      func(q *models.Query) { q.Bucket = "minute" },
			"two sets of time brackets": func(q *models.Query) {
				q.Metrics, q.Group = []string{"first_response_time", "resolution_time"}, "duration"
			},
			"online time by tag": func(q *models.Query) { q.Metrics, q.Group = []string{"online_time"}, "tag" },
		} {
			_, err := m.Metrics(t.Context(), with(func(q *models.Query) { q.Metrics = []string{"created"}; change(q) }))
			require.Error(t, err, name)
		}
	})

	t.Run("own report", func(t *testing.T) {
		team := id(`INSERT INTO teams (name, conversation_assignment_type) VALUES ('Support', 'Manual') RETURNING id`)
		join := func(user int) { db.MustExec(`INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)`, team, user) }
		join(asha)
		join(rohan)
		own, err := m.Personal(t.Context(), query, asha)
		require.NoError(t, err)
		require.Equal(t, 1.0, value(own.Metrics["replies"].Stat))
		// An average of two would reveal the other person's numbers.
		require.Empty(t, own.Team)
		for i := range minTeamMembers {
			teammate := agent("Teammate" + strconv.Itoa(i))
			join(teammate)
			event(first, "replied", "2026-03-03T10:00:00Z", teammate, false, 60)
		}
		own, err = m.Personal(t.Context(), query, asha)
		require.NoError(t, err)
		// Asha sent one reply, Rohan two and each teammate one.
		require.Equal(t, minTeamMembers+2, own.TeamMembers)
		require.InDelta(t, float64(minTeamMembers+3)/float64(minTeamMembers+2), value(own.Team["replies"]), 0.001)
		// Only two people have a rating, so its average stays hidden even though the team is large enough.
		require.NotContains(t, own.Team, "csat_score")
	})

	t.Run("only the largest groups are listed", func(t *testing.T) {
		db.MustExec(`WITH people AS (INSERT INTO users (type, first_name, last_name) SELECT 'contact', 'Customer', n::TEXT FROM generate_series(1, $1::INT) n RETURNING id)
			INSERT INTO conversations (contact_id, inbox_id, status_id, created_at)
			SELECT id, $2, (SELECT id FROM conversation_statuses WHERE name = 'Open'), '2026-03-03T06:00:00Z' FROM people`, maxOpenGroups, inbox)
		for group, hasMore := range map[string]bool{"contact": true, "agent": false} {
			got, err := m.Metrics(t.Context(), with(func(q *models.Query) { q.Metrics, q.Group = []string{"created", "resolved"}, group }))
			require.NoError(t, err)
			require.Equal(t, hasMore, got.HasMoreGroups, group)
			// The person with the most conversations comes first with every other number filled in.
			if group == "contact" {
				require.Equal(t, strconv.Itoa(contact), got.Groups[0].ID)
				require.Equal(t, 2.0, value(got.Groups[0].Values["resolved"]))
				// A metric that few people have still puts them first.
				got, err = m.Metrics(t.Context(), with(func(q *models.Query) { q.Metrics, q.Group = []string{"csat_ratings", "created"}, group }))
				require.NoError(t, err)
				require.Equal(t, strconv.Itoa(contact), got.Groups[0].ID)
				require.True(t, got.HasMoreGroups)
			}
			require.LessOrEqual(t, len(got.Groups), maxOpenGroups)
		}
	})
}

func TestSplitPeriodKeepsCalendarDays(t *testing.T) {
	// Clocks in Santiago skip midnight on 6 September 2026, so that day starts at 01:00.
	loc, err := time.LoadLocation("America/Santiago")
	require.NoError(t, err)
	from := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	p := splitPeriod(from, time.Date(2026, 9, 8, 0, 0, 0, 0, loc), bucketDay)
	require.Equal(t, []string{"2026-09-05T00:00", "2026-09-06T00:00", "2026-09-07T00:00"}, p.keys())
	require.Equal(t, "2026-09-06T01:00", p.buckets[1].start.Format(bucketKeyLayout))
	// 25 October 2026 has 25 hours in Berlin, and the repeated hour is one bucket.
	loc, err = time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)
	p = splitPeriod(time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 26, 0, 0, 0, 0, loc), bucketHour)
	require.Len(t, p.keys(), 24)
}

func TestFilterQuery(t *testing.T) {
	// Thursday 31 December 2026 in UTC is already Friday 1 January 2027 in Kolkata.
	now := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)
	for name, want := range map[string][2]string{
		"":          {"2026-12-03", "2027-01-01"},
		"unknown":   {"2026-12-03", "2027-01-01"},
		"today":     {"2027-01-01", "2027-01-01"},
		"yesterday": {"2026-12-31", "2026-12-31"},
		"last7":     {"2026-12-26", "2027-01-01"},
		"last365":   {"2026-01-02", "2027-01-01"},
		"thisWeek":  {"2026-12-28", "2027-01-01"},
		"lastWeek":  {"2026-12-21", "2026-12-27"},
		"thisMonth": {"2027-01-01", "2027-01-01"},
		"lastMonth": {"2026-12-01", "2026-12-31"},
	} {
		q := FilterQuery(models.Filters{"range": name}, "Asia/Kolkata", now)
		require.Equal(t, want, [2]string{q.From, q.To}, name)
		require.True(t, q.Compare)
	}

	q := FilterQuery(models.Filters{
		"range": "last7", "from": "2026-03-01", "to": "2026-03-05", "teams": "0, 3,x,-1,,3", "words": "refund, late delivery",
		"compare": "0", "business_hours": "1",
	}, "UTC", now)
	require.Equal(t, [2]string{"2026-03-01", "2026-03-05"}, [2]string{q.From, q.To})
	require.Equal(t, []int{0, 3, 3}, q.TeamIDs)
	require.Equal(t, []string{"refund", "late delivery"}, q.Words)
	require.False(t, q.Compare)
	require.True(t, q.BusinessHours)
}

func TestNextRun(t *testing.T) {
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	require.NoError(t, err)
	newYork, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	daily := models.Schedule{Frequency: models.FrequencyDaily, Weekday: 1, MonthDay: 1, Hour: 9}
	monday, sunday := daily, daily
	monday.Frequency, sunday.Frequency, sunday.Weekday = models.FrequencyWeekly, models.FrequencyWeekly, 7
	last := daily
	last.Frequency, last.MonthDay = models.FrequencyMonthly, 31
	early := daily
	early.Hour = 2

	for name, tc := range map[string]struct {
		schedule  models.Schedule
		loc       *time.Location
		now, want string
	}{
		"later today":            {daily, kolkata, "2026-12-24T08:59:00+05:30", "2026-12-24T09:00:00+05:30"},
		"the exact time is past": {daily, kolkata, "2026-12-24T09:00:00+05:30", "2026-12-25T09:00:00+05:30"},
		"next monday":            {monday, kolkata, "2026-12-24T10:00:00+05:30", "2026-12-28T09:00:00+05:30"},
		"same monday":            {monday, kolkata, "2026-12-28T08:00:00+05:30", "2026-12-28T09:00:00+05:30"},
		"sunday":                 {sunday, kolkata, "2026-12-24T10:00:00+05:30", "2026-12-27T09:00:00+05:30"},
		"end of february":        {last, kolkata, "2027-02-01T00:00:00+05:30", "2027-02-28T09:00:00+05:30"},
		"after a short month":    {last, kolkata, "2027-02-28T09:00:00+05:30", "2027-03-31T09:00:00+05:30"},
		// Clocks jump from 02:00 to 03:00 on 14 March 2027 in New York.
		"hour that is skipped": {early, newYork, "2027-03-14T00:00:00-05:00", "2027-03-14T03:00:00-04:00"},
	} {
		now, err := time.Parse(time.RFC3339, tc.now)
		require.NoError(t, err)
		want, err := time.Parse(time.RFC3339, tc.want)
		require.NoError(t, err)
		require.Equal(t, want.UTC(), nextRun(tc.schedule, now, tc.loc).UTC(), name)
	}

	// The app was down from before the email of Monday 21 December.
	daily.NextRunAt = time.Date(2026, 12, 21, 9, 0, 0, 0, kolkata)
	for now, want := range map[time.Time]time.Time{
		daily.NextRunAt: daily.NextRunAt,
		time.Date(2026, 12, 22, 8, 0, 0, 0, kolkata):   daily.NextRunAt,
		time.Date(2026, 12, 24, 11, 30, 0, 0, kolkata): time.Date(2026, 12, 24, 9, 0, 0, 0, kolkata),
	} {
		require.True(t, lastRun(daily, now, kolkata).Equal(want), now)
	}
}

func TestCSVFileStopsFormulas(t *testing.T) {
	// A name that starts like a formula would run when the file is opened in a spreadsheet.
	file, err := csvFile("agents.csv", [][]string{{"Agent", "Change"}, {"=HYPERLINK(1)", "-12"}, {"Asha, Rao", "3"}})
	require.NoError(t, err)
	require.Equal(t, "Agent,Change\n'=HYPERLINK(1),-12\n\"Asha, Rao\",3\n", string(file.Content))
}

func TestSavedReports(t *testing.T) {
	db := testutil.NewDB(t, "report_saved")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	id := func(query string, args ...any) int {
		t.Helper()
		var out int
		require.NoError(t, db.Get(&out, query, args...))
		return out
	}
	team := id(`INSERT INTO teams (name, conversation_assignment_type) VALUES ('Support', 'Manual') RETURNING id`)
	otherTeam := id(`INSERT INTO teams (name, conversation_assignment_type) VALUES ('Billing', 'Manual') RETURNING id`)
	users := stubUsers{}
	agent := func(name string, teamID int, permissions ...string) umodels.User {
		user := umodels.User{
			ID:   id(`INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', $1 || '@example.com', $1, '') RETURNING id`, name),
			Type: umodels.UserTypeAgent, Enabled: true, FirstName: name, Email: null.StringFrom(name + "@example.com"),
			Permissions: permissions, Teams: tmodels.TeamsCompact{{ID: teamID}},
		}
		users[user.ID] = user
		return user
	}
	admin := agent("Admin", team, amodels.PermReportsManage)
	lead, otherLead := agent("Lead", team, amodels.PermReportsReadTeam), agent("Other", otherTeam, amodels.PermReportsReadTeam)
	plain := agent("Plain", team)
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t), Users: users, Settings: stubSettings{}})
	require.NoError(t, err)

	card := models.Card{Type: models.CardNumbers, Metrics: []string{"created"}}
	save := func(user umodels.User, visibility string, teamID int) (models.SavedReport, error) {
		return m.SaveReport(t.Context(), models.SavedReport{Name: " Weekly ", Visibility: visibility, TeamID: null.NewInt(teamID, teamID > 0), Cards: models.Cards{card}}, user)
	}
	names := func(user umodels.User) map[int]bool {
		reports, err := m.SavedReports(t.Context(), user)
		require.NoError(t, err)
		out := map[int]bool{}
		for _, report := range reports {
			out[report.ID] = report.CanEdit
		}
		return out
	}

	own, err := save(lead, models.VisibilityUser, 0)
	require.NoError(t, err)
	require.Equal(t, "Weekly", own.Name)
	shared, err := save(lead, models.VisibilityTeam, team)
	require.NoError(t, err)
	everyone, err := save(admin, models.VisibilityAll, 0)
	require.NoError(t, err)

	t.Run("sharing", func(t *testing.T) {
		require.Equal(t, map[int]bool{own.ID: true, shared.ID: true, everyone.ID: false}, names(lead))
		require.Equal(t, map[int]bool{everyone.ID: false}, names(otherLead))
		// An admin can change what is shared and never sees a private report.
		require.Equal(t, map[int]bool{shared.ID: true, everyone.ID: true}, names(admin))

		_, err := save(lead, models.VisibilityAll, 0)
		require.Error(t, err)
		_, err = save(lead, models.VisibilityTeam, otherTeam)
		require.Error(t, err)
		_, err = save(lead, models.VisibilityTeam, 0)
		require.Error(t, err)
		require.Error(t, m.DeleteReport(t.Context(), everyone.ID, lead))
		everyone.Name = "Changed"
		_, err = m.SaveReport(t.Context(), everyone, otherLead)
		require.Error(t, err)

		// The owner stays the same when an admin edits a shared report.
		shared.Name = "Support weekly"
		changed, err := m.SaveReport(t.Context(), shared, admin)
		require.NoError(t, err)
		require.Equal(t, lead.ID, changed.UserID)
		// Making it private would hide it from the admin.
		changed.Visibility = models.VisibilityUser
		_, err = m.SaveReport(t.Context(), changed, admin)
		require.Error(t, err)
	})

	t.Run("schedules", func(t *testing.T) {
		schedule := models.Schedule{Frequency: models.FrequencyWeekly, Weekday: 1, MonthDay: 1, Hour: 9, RecipientIDs: []int64{int64(otherLead.ID), int64(admin.ID), int64(admin.ID), 999999}}
		saved, err := m.SaveSchedule(t.Context(), everyone.ID, schedule, admin)
		require.NoError(t, err)
		// A repeated recipient counts once, and one whose account is gone is dropped.
		require.Len(t, saved.Schedule.RecipientIDs, 2)
		require.Equal(t, models.FrequencyWeekly, saved.Frequency)
		require.True(t, saved.Schedule.NextRunAt.After(time.Now()))

		// A schedule that changed after it was read is not started.
		for _, tc := range []struct {
			readAt time.Time
			want   int64
		}{{saved.Schedule.NextRunAt.Add(-time.Hour), 0}, {saved.Schedule.NextRunAt, 1}} {
			result, err := db.Exec(m.q.StartReportSchedule, everyone.ID, saved.Schedule.NextRunAt.AddDate(0, 0, 7), tc.readAt)
			require.NoError(t, err)
			started, err := result.RowsAffected()
			require.NoError(t, err)
			require.Equal(t, tc.want, started)
		}

		// People who can only open the report do not see who receives it.
		seen, err := m.SavedReport(t.Context(), everyone.ID, lead)
		require.NoError(t, err)
		require.Nil(t, seen.Schedule)

		// Every recipient has to be able to open the report.
		withoutAccess := schedule
		withoutAccess.RecipientIDs = []int64{int64(plain.ID)}
		_, err = m.SaveSchedule(t.Context(), everyone.ID, withoutAccess, admin)
		require.Error(t, err)
		_, err = m.SaveSchedule(t.Context(), everyone.ID, schedule, lead)
		require.Error(t, err)

		require.NoError(t, m.DeleteSchedule(t.Context(), everyone.ID, admin))
		saved, err = m.SavedReport(t.Context(), everyone.ID, admin)
		require.NoError(t, err)
		require.Nil(t, saved.Schedule)
	})

	t.Run("access", func(t *testing.T) {
		q, err := m.Limit(models.Query{}, lead)
		require.NoError(t, err)
		require.Equal(t, []int{team}, q.TeamIDs)
		q, err = m.Limit(models.Query{TeamIDs: []int{team, otherTeam, 0}}, lead)
		require.NoError(t, err)
		require.Equal(t, []int{team}, q.TeamIDs)
		for name, tc := range map[string]struct {
			query models.Query
			user  umodels.User
		}{
			"another team": {models.Query{TeamIDs: []int{otherTeam}}, lead},
			"no team":      {models.Query{}, umodels.User{Permissions: []string{amodels.PermReportsReadTeam}}},
			"plain agent":  {models.Query{}, plain},
			"contacts":     {models.Query{Group: "contact"}, admin},
			"words":        {models.Query{Words: []string{"refund"}}, admin},
		} {
			_, err := m.Limit(tc.query, tc.user)
			require.Error(t, err, name)
		}
	})
}

func TestReportChats(t *testing.T) {
	db := testutil.NewDB(t, "report_chats")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	require.NoError(t, err)
	var owner, other int
	require.NoError(t, db.Get(&owner, `INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'asha@example.com', 'Asha', '') RETURNING id`))
	require.NoError(t, db.Get(&other, `INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'rohan@example.com', 'Rohan', '') RETURNING id`))

	chat, err := m.StartAnswer(t.Context(), 0 /** chatID **/, owner, "Why did replies slow down?")
	require.NoError(t, err)
	require.True(t, chat.Running)
	require.Len(t, chat.Messages, 1)
	_, err = m.StartAnswer(t.Context(), chat.ID, owner, "And by team?")
	require.Error(t, err)

	// Only the owner can open, continue or delete a chat.
	_, err = m.Chat(t.Context(), chat.ID, other)
	require.Error(t, err)
	_, err = m.StartAnswer(t.Context(), chat.ID, other, "And by team?")
	require.Error(t, err)
	require.NoError(t, m.DeleteChat(t.Context(), chat.ID, other))

	m.FailAnswer(chat.ID, context.DeadlineExceeded)
	chat, err = m.Chat(t.Context(), chat.ID, owner)
	require.NoError(t, err)
	require.False(t, chat.Running)
	require.NotEmpty(t, chat.Error)

	// Trying again repeats the question that has no answer.
	chat, err = m.StartAnswer(t.Context(), chat.ID, owner, "Why did replies slow down?")
	require.NoError(t, err)
	require.Len(t, chat.Messages, 1)
	m.AddStep(chat.ID, models.Source{Tool: "get_report", Metrics: []string{"response_time"}})
	chat, err = m.Chat(t.Context(), chat.ID, owner)
	require.NoError(t, err)
	require.Len(t, chat.Steps, 1)
	m.FinishAnswer(t.Context(), chat.ID, models.ChatMessage{Content: "<p>Fewer agents were online.</p>", Sources: chat.Steps})
	chat, err = m.Chat(t.Context(), chat.ID, owner)
	require.NoError(t, err)
	require.False(t, chat.Running)
	require.Empty(t, chat.Error)
	require.Equal(t, models.RoleAssistant, chat.Messages[1].Role)
	require.Equal(t, "get_report", chat.Messages[1].Sources[0].Tool)

	require.NoError(t, m.DeleteChat(t.Context(), chat.ID, owner))
	chats, err := m.Chats(t.Context(), owner)
	require.NoError(t, err)
	require.Empty(t, chats)
}
