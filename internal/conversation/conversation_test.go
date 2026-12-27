package conversation

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	am "github.com/abhinavxd/libredesk/internal/authz/models"
	"github.com/abhinavxd/libredesk/internal/automation"
	amodels "github.com/abhinavxd/libredesk/internal/automation/models"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/csat"
	customAttribute "github.com/abhinavxd/libredesk/internal/custom_attribute"
	custommodels "github.com/abhinavxd/libredesk/internal/custom_attribute/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat/proactive"
	slaModels "github.com/abhinavxd/libredesk/internal/sla/models"
	tmodels "github.com/abhinavxd/libredesk/internal/team/models"
	"github.com/abhinavxd/libredesk/internal/template"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	vmodels "github.com/abhinavxd/libredesk/internal/view/models"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/abhinavxd/libredesk/internal/whatsapp"
	"github.com/abhinavxd/libredesk/internal/ws"
	wsmodels "github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/jmoiron/sqlx/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

type unassignWebhook struct {
	webhookStore
	events []wmodels.WebhookEvent
}

// assigneeSettingsStore returns blockAwayReassigning as the stored JSON value of every setting.
type assigneeSettingsStore struct {
	settingsStore
	blockAwayReassigning string
}

type webhookTeamStore struct{ teamStore }

type webhookSLAStore struct{ slaStore }

type sentWebhook struct {
	event   wmodels.WebhookEvent
	data    map[string]any
	message models.Message
}

type webhookRecorder struct {
	webhookStore
	sent []sentWebhook
}

func (*webhookRecorder) HasSubscribers(wmodels.WebhookEvent) bool { return true }

func (w *webhookRecorder) TriggerEvent(event wmodels.WebhookEvent, data any) {
	payload, _ := data.(map[string]any)
	message, _ := data.(models.Message)
	w.sent = append(w.sent, sentWebhook{event, payload, message})
}

func (webhookSLAStore) EvaluateConversationSLA(int) error { return nil }

func (webhookSLAStore) BusinessDuration(_ int, start, end time.Time) (time.Duration, error) {
	return end.Sub(start) / 2, nil
}

func (webhookSLAStore) ApplySLA(time.Time, int, int, int) (slaModels.SLAPolicy, error) {
	return slaModels.SLAPolicy{Name: "Premium"}, nil
}

func (webhookTeamStore) Get(int) (tmodels.Team, error) { return tmodels.Team{}, nil }

// take returns the webhooks sent since the last call.
func (w *webhookRecorder) take() []sentWebhook {
	sent := w.sent
	w.sent = nil
	return sent
}

func (*unassignWebhook) HasSubscribers(wmodels.WebhookEvent) bool { return true }

func (w *unassignWebhook) TriggerEvent(event wmodels.WebhookEvent, _ any) {
	w.events = append(w.events, event)
}

func (s assigneeSettingsStore) Get(string) (types.JSONText, error) {
	return types.JSONText(s.blockAwayReassigning), nil
}

type countingWebhook struct {
	webhookStore
	unassigned int
}

func (*countingWebhook) HasSubscribers(wmodels.WebhookEvent) bool { return true }

func (w *countingWebhook) TriggerEvent(event wmodels.WebhookEvent, _ any) {
	if event == wmodels.EventConversationUnassigned {
		w.unassigned++
	}
}

func TestCSATSubmissionBroadcastsSavedFeedback(t *testing.T) {
	db := testutil.NewDB(t, "csat_live_update")
	lo := logf.New(logf.Opts{})
	lang := testutil.NewI18n(t)
	csats, err := csat.New(csat.Opts{DB: db, Lo: &lo, I18n: lang})
	if err != nil {
		t.Fatal(err)
	}
	hub := ws.NewHub(&lo, nil /** userStore **/)
	webhooks := &webhookRecorder{}
	m := &Manager{lo: &lo, i18n: lang, csatStore: csats, wsHub: hub, webhookStore: webhooks}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	var contactID, inboxID int
	if err := db.Get(&contactID, `INSERT INTO users (type, first_name, last_name) VALUES ('contact', 'Customer', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Chat', 'livechat') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	for _, rating := range []int{0, 5} {
		t.Run(fmt.Sprint(rating), func(t *testing.T) {
			var conv models.Conversation
			if err := db.Get(&conv, `INSERT INTO conversations (contact_id, inbox_id, status_id)
				VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1)) RETURNING id, uuid`, contactID, inboxID); err != nil {
				t.Fatal(err)
			}
			response, err := csats.Create(conv.ID)
			if err != nil {
				t.Fatal(err)
			}
			var messageUUID string
			if err := db.Get(&messageUUID, `INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type, meta)
				VALUES ($1, 'outgoing', 'sent', $2, 'agent', jsonb_build_object('is_csat', true, 'csat_uuid', $3::text)) RETURNING uuid`, conv.ID, contactID, response.UUID); err != nil {
				t.Fatal(err)
			}
			client := &ws.Client{Send: make(chan wsmodels.WSMessage, 2)}
			hub.SubscribeOpenConv(client, conv.UUID)
			feedback := "Helpful support. Café 日本語."
			if err := m.UpdateCSATResponse(response.UUID, rating, feedback, nil /** meta **/); err != nil {
				t.Fatal(err)
			}
			select {
			case update := <-client.Send:
				var payload struct {
					Type string `json:"type"`
					Data struct {
						UUID             string         `json:"uuid"`
						ConversationUUID string         `json:"conversation_uuid"`
						Meta             map[string]any `json:"meta"`
					} `json:"data"`
				}
				if err := json.Unmarshal(update.Data, &payload); err != nil {
					t.Fatal(err)
				}
				if payload.Type != wsmodels.MessageTypeMessageUpdate || payload.Data.UUID != messageUUID || payload.Data.ConversationUUID != conv.UUID {
					t.Fatalf("wrong message update: %+v", payload)
				}
				meta := payload.Data.Meta
				if meta["csat_submitted"] != true || meta["submitted_feedback"] != feedback || meta["csat_uuid"] != nil {
					t.Fatalf("incorrect or exposed CSAT metadata: %+v", meta)
				}
				if rating > 0 && meta["submitted_rating"] != float64(rating) {
					t.Fatalf("wrong rating: %+v", meta)
				}
			default:
				t.Fatal("no live CSAT update")
			}
			if err := m.UpdateCSATResponse(response.UUID, 1 /** rating **/, "duplicate", nil /** meta **/); err == nil {
				t.Fatal("duplicate response accepted")
			}
			if len(client.Send) != 0 {
				t.Fatal("rejected response broadcast an update")
			}
			sent := webhooks.take()
			if len(sent) != 1 || sent[0].event != wmodels.EventCSATSubmitted || sent[0].data["rating"] != rating || sent[0].data["conversation_uuid"] != conv.UUID {
				t.Fatalf("webhooks = %+v, want one csat.submitted", sent)
			}
		})
	}
}

func TestPreviousConversationsRespectAccessBeforeLimit(t *testing.T) {
	db := testutil.NewDB(t, "previous_access")
	lo := logf.New(logf.Opts{})
	m := &Manager{lo: &lo, i18n: testutil.NewI18n(t)}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	var contact, actor, other, team, inbox int
	for i, id := range []*int{&contact, &actor, &other} {
		if err := db.Get(id, `INSERT INTO users (type, first_name, last_name) VALUES ('agent', $1, '') RETURNING id`, fmt.Sprintf("User %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Get(&team, `INSERT INTO teams (name, conversation_assignment_type) VALUES ('Team', 'Manual') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inbox, `INSERT INTO inboxes (name, channel) VALUES ('Inbox', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	for i, assignment := range [][2]int{{actor, 0}, {other, team}, {0, team}, {0, 0}, {other, 0}} {
		_, err := db.Exec(`INSERT INTO conversations (contact_id, inbox_id, status_id, subject, assigned_user_id, assigned_team_id, created_at)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1), $3, NULLIF($4, 0), NULLIF($5, 0), NOW() + $6 * interval '1 second')`, contact, inbox, fmt.Sprint(i), assignment[0], assignment[1], i)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		permission string
		want       string
	}{
		{am.PermConversationsReadAssigned, "0"},
		{am.PermConversationsReadTeamAll, "2"},
		{am.PermConversationsReadTeamInbox, "2"},
		{am.PermConversationsReadUnassigned, "3"},
		{am.PermConversationsReadAll, "4"},
		{"", ""},
	} {
		t.Run(tt.permission, func(t *testing.T) {
			u := umodels.User{ID: actor, Enabled: true, Permissions: []string{am.PermConversationsRead, tt.permission}, Teams: tmodels.TeamsCompact{{ID: team}}}
			got, err := m.GetContactPreviousConversations(contact, 1, u)
			if err != nil {
				t.Fatal(err)
			}
			if tt.want == "" {
				if len(got) != 0 {
					t.Fatal("rows returned without access")
				}
			} else if len(got) != 1 || got[0].Subject != tt.want {
				t.Fatalf("unexpected visible rows: %+v", got)
			}
			u.Permissions = []string{tt.permission}
			got, err = m.GetContactPreviousConversations(contact, 1, u)
			if err != nil || len(got) != 0 {
				t.Fatalf("missing base permission: rows=%d err=%v", len(got), err)
			}
		})
	}
}

func TestAutomationCustomAttributeActions(t *testing.T) {
	m, conv, actor := automationActionFixture(t, "automation_attributes")
	for _, tc := range []struct {
		name, scope, dataType, value string
		want                         any
	}{
		{"text", "conversation", "text", "Café 日本語", "Café 日本語"},
		{"number", "conversation", "number", "1.5", float64(1.5)},
		{"zero", "contact", "number", "0", float64(0)},
		{"false", "conversation", "checkbox", "false", false},
		{"date", "contact", "date", "2026-10-25", "2026-10-25"},
		{"list", "contact", "list", "vip", "vip"},
		{"link", "conversation", "link", "https://example.com", "https://example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attribute, err := m.customAttributeStore.(*customAttribute.Manager).Create(custommodels.CustomAttribute{
				Name: tc.name, Key: "field_" + tc.name, AppliesTo: tc.scope, DataType: tc.dataType, Values: []string{"vip", "standard"}, Description: "Test",
			})
			require.NoError(t, err)
			id := attribute.ID
			actionType, removeType := amodels.ActionSetConversationAttribute, amodels.ActionRemoveConversationAttribute
			if tc.scope == "contact" {
				actionType, removeType = amodels.ActionSetContactAttribute, amodels.ActionRemoveContactAttribute
			}
			for range 2 {
				err = m.ApplyAction(amodels.RuleAction{Type: actionType, Value: []string{strconv.Itoa(id), tc.value}}, conv, actor)
				require.NoError(t, err)
			}
			fresh, err := m.GetConversation(0 /** id **/, conv.UUID, "" /** refNum **/)
			require.NoError(t, err)
			raw := fresh.CustomAttributes
			if tc.scope == "contact" {
				raw = fresh.Contact.CustomAttributes
			}
			var values map[string]any
			require.NoError(t, json.Unmarshal(raw, &values))
			require.Equal(t, tc.want, values["field_"+tc.name])
			require.Equal(t, "untouched", values["keep"])
			for range 2 {
				require.NoError(t, m.ApplyAction(amodels.RuleAction{Type: removeType, Value: []string{strconv.Itoa(id)}}, conv, actor))
			}
			fresh, err = m.GetConversation(0 /** id **/, conv.UUID, "" /** refNum **/)
			require.NoError(t, err)
			raw = fresh.CustomAttributes
			if tc.scope == "contact" {
				raw = fresh.Contact.CustomAttributes
			}
			values = nil
			require.NoError(t, json.Unmarshal(raw, &values))
			_, exists := values["field_"+tc.name]
			require.False(t, exists)
			require.Equal(t, "untouched", values["keep"])
		})
	}
	attribute, err := m.customAttributeStore.(*customAttribute.Manager).Create(custommodels.CustomAttribute{
		Name: "Scoped", Key: "scoped", AppliesTo: "contact", DataType: "text", Description: "Test", Values: []string{},
	})
	require.NoError(t, err)
	id := attribute.ID
	require.Error(t, m.ApplyAction(amodels.RuleAction{Type: amodels.ActionSetConversationAttribute, Value: []string{strconv.Itoa(id), "wrong scope"}}, conv, actor))
	for _, id := range []string{"", "0", "-1", "invalid", "999999999"} {
		require.Error(t, m.ApplyAction(amodels.RuleAction{Type: amodels.ActionSetContactAttribute, Value: []string{id, "value"}}, conv, actor))
	}
	require.Error(t, m.ApplyAction(amodels.RuleAction{Type: amodels.ActionSetContactAttribute, Value: []string{strconv.Itoa(id)}}, conv, actor))
}

func TestAutomationAssignmentSubjectAndTagActions(t *testing.T) {
	m, conv, actor := automationActionFixture(t, "automation_actions")
	var teamID int
	require.NoError(t, m.db.Get(&teamID, `INSERT INTO teams (name, conversation_assignment_type) VALUES ('Support', 'Manual') RETURNING id`))
	for _, action := range []string{amodels.ActionUnassignUser, amodels.ActionUnassignTeam} {
		t.Run(action, func(t *testing.T) {
			_, err := m.db.Exec(`UPDATE conversations SET assigned_user_id = $1, assigned_team_id = $2 WHERE id = $3`, actor.ID, teamID, conv.ID)
			require.NoError(t, err)
			for range 2 {
				require.NoError(t, m.ApplyAction(amodels.RuleAction{Type: action}, conv, actor))
			}
			fresh, err := m.GetConversation(0 /** id **/, conv.UUID, "" /** refNum **/)
			require.NoError(t, err)
			if action == amodels.ActionUnassignUser {
				require.False(t, fresh.AssignedUserID.Valid)
				require.Equal(t, teamID, fresh.AssignedTeamID.Int)
			} else {
				require.False(t, fresh.AssignedTeamID.Valid)
				require.Equal(t, actor.ID, fresh.AssignedUserID.Int)
			}
		})
	}
	require.NoError(t, m.ApplyAction(amodels.RuleAction{Type: amodels.ActionSetSubject, Value: []string{"Updated subject"}}, conv, actor))
	fresh, err := m.GetConversation(0 /** id **/, conv.UUID, "" /** refNum **/)
	require.NoError(t, err)
	require.Equal(t, "Updated subject", fresh.Subject.String)
	require.Error(t, m.ApplyAction(amodels.RuleAction{Type: amodels.ActionSetSubject, Value: []string{"  "}}, conv, actor))
	_, err = m.db.Exec(`INSERT INTO tags (name) VALUES ('vip'), ('billing')`)
	require.NoError(t, err)
	require.NoError(t, m.SetConversationTags(conv.UUID, amodels.ActionAddTags, []string{"vip", "billing"}, actor))
	for range 2 {
		require.NoError(t, m.ApplyAction(amodels.RuleAction{Type: amodels.ActionClearTags}, conv, actor))
	}
	var remaining int
	require.NoError(t, m.db.Get(&remaining, `SELECT COUNT(*) FROM conversation_tags WHERE conversation_id = $1`, conv.ID))
	require.Zero(t, remaining)
}

func TestAutomationAttributeValueValidation(t *testing.T) {
	for _, tc := range []struct{ dataType, value string }{
		{"number", "NaN"}, {"number", "Inf"}, {"number", "text"},
		{"checkbox", "0"}, {"date", "2026-02-30"}, {"list", "missing"}, {"unknown", "value"},
	} {
		t.Run(tc.dataType+"/"+tc.value, func(t *testing.T) {
			_, err := parseAutomationAttributeValue(custommodels.CustomAttribute{DataType: tc.dataType, Values: []string{"vip"}}, tc.value)
			require.Error(t, err)
		})
	}
	_, err := parseAutomationAttributeValue(custommodels.CustomAttribute{DataType: "text", Regex: "^valid$"}, "invalid")
	require.Error(t, err)
	_, err = parseAutomationAttributeValue(custommodels.CustomAttribute{DataType: "text", Regex: "["}, "value")
	require.Error(t, err)
}

func TestAutomationSLABreachConditionData(t *testing.T) {
	m, conv, _ := automationActionFixture(t, "automation_sla_data")
	var policyID, appliedID int
	require.NoError(t, m.db.Get(&policyID, `INSERT INTO sla_policies (name, first_response_time, resolution_time) VALUES ('Test policy', '1h', '4h') RETURNING id`))
	require.NoError(t, m.db.Get(&appliedID, `INSERT INTO applied_slas (conversation_id, sla_policy_id, first_response_deadline_at)
		VALUES ($1, $2, NOW() - INTERVAL '1 hour') RETURNING id`, conv.ID, policyID))
	fresh, err := m.GetConversation(0 /** id **/, conv.UUID, "" /** refNum **/)
	require.NoError(t, err)
	require.True(t, fresh.SLABreached)
	_, err = m.db.Exec(`UPDATE applied_slas SET first_response_met_at = first_response_deadline_at - INTERVAL '1 minute' WHERE id = $1`, appliedID)
	require.NoError(t, err)
	fresh, err = m.GetConversation(0 /** id **/, conv.UUID, "" /** refNum **/)
	require.NoError(t, err)
	require.False(t, fresh.SLABreached)
	_, err = m.db.Exec(`INSERT INTO sla_events (applied_sla_id, sla_policy_id, type, deadline_at)
		VALUES ($1, $2, 'next_response', NOW() - INTERVAL '1 hour')`, appliedID, policyID)
	require.NoError(t, err)
	fresh, err = m.GetConversation(0 /** id **/, conv.UUID, "" /** refNum **/)
	require.NoError(t, err)
	require.True(t, fresh.SLABreached)
}

func TestAutomationSLACompletionTimes(t *testing.T) {
	m, conv, _ := automationActionFixture(t, "automation_sla_completion")
	var policyID int
	require.NoError(t, m.db.Get(&policyID, `INSERT INTO sla_policies (name, first_response_time, resolution_time) VALUES ('Test policy', '1h', '4h') RETURNING id`))
	deadline := time.Now().Add(-time.Hour).Truncate(time.Second)
	var id int
	require.NoError(t, m.db.Get(&id, `INSERT INTO applied_slas (conversation_id, sla_policy_id, first_response_deadline_at, resolution_deadline_at)
		VALUES ($1, $2, $3, $3) RETURNING id`, conv.ID, policyID, deadline))
	early := deadline.Add(-time.Minute)
	late := deadline.Add(time.Minute)
	for _, tc := range []struct {
		name              string
		reply, resolution time.Time
		breached          bool
	}{
		{"on time", early, early, false},
		{"exact deadline", deadline, deadline, false},
		{"late reply", late, early, true},
		{"late resolution", early, late, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.db.MustExec(`UPDATE conversations SET first_reply_at = $2, resolved_at = $3 WHERE id = $1`, conv.ID, tc.reply, tc.resolution)
			m.db.MustExec(`UPDATE applied_slas SET first_response_met_at = NULL, resolution_met_at = NULL WHERE id = $1`, id)
			check := func() {
				t.Helper()
				fresh, err := m.GetConversation(conv.ID, "" /** uuid **/, "" /** refNum **/)
				require.NoError(t, err)
				assert.Equal(t, tc.breached, fresh.SLABreached)
			}
			check()
			if !tc.breached {
				m.db.MustExec(`UPDATE applied_slas SET first_response_met_at = NOW(), resolution_met_at = NOW() WHERE id = $1`, id)
				check()
			}
		})
	}
}

func TestAutomationChangeEvents(t *testing.T) {
	data, err := os.ReadFile("../automation/testdata/rules.json")
	require.NoError(t, err)
	var rules map[string]amodels.RuleRecord
	require.NoError(t, json.Unmarshal(data, &rules))

	for _, tc := range []struct {
		name  string
		rules []string
	}{
		{"tags", []string{"tags"}},
		{"conversation", []string{"conversation"}},
		{"contact", []string{"contact"}},
		{"csat", []string{"csat"}},
		{"handoff_contact", []string{"contact"}},
		{"handoff_both", []string{"contact", "conversation"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, conv, actor := automationActionFixture(t, "automation_events_"+tc.name)
			// The saved actions refer to attribute definitions by ID, while conditions use keys.
			m.db.MustExec(`INSERT INTO custom_attribute_definitions (id, name, description, applies_to, key, data_type, regex, regex_hint) VALUES
				(101, 'Automation contact flag', '', 'contact', 'automation_contact', 'checkbox', '', ''),
				(102, 'Automation conversation flag', '', 'conversation', 'automation_conversation', 'checkbox', '', ''),
				(103, 'Automation amount', '', 'conversation', 'automation_amount', 'number', '', '')`)
			for _, name := range tc.rules {
				_, err := m.automation.CreateRule(rules[name])
				require.NoError(t, err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				m.automation.Run(ctx, 1 /** workerCount **/)
				close(done)
			}()
			t.Cleanup(func() {
				cancel()
				<-done
				m.automation.Close()
			})

			switch tc.name {
			case "tags":
				m.db.MustExec(`INSERT INTO tags (name) VALUES ('Billing, refunds')`)
				require.NoError(t, m.SetConversationTags(conv.UUID, amodels.ActionAddTags, []string{"Billing, refunds"}, actor))
			case "conversation":
				m.db.MustExec(`UPDATE conversations SET assigned_user_id = $1 WHERE id = $2`, actor.ID, conv.ID)
				require.NoError(t, m.UpdateConversationCustomAttributes(conv.UUID, map[string]any{"automation_conversation": false}, actor))
			case "contact":
				var teamID int
				require.NoError(t, m.db.Get(&teamID, `INSERT INTO teams (name, conversation_assignment_type) VALUES ('Support', 'Manual') RETURNING id`))
				m.db.MustExec(`UPDATE conversations SET assigned_team_id = $1 WHERE id = $2`, teamID, conv.ID)
				require.NoError(t, m.ApplyAction(amodels.RuleAction{Type: amodels.ActionSetContactAttribute, Value: []string{"101", "false"}}, conv, actor))
			case "handoff_contact", "handoff_both":
				m.db.MustExec(`UPDATE conversations SET assigned_user_id = $1 WHERE id = $2`, actor.ID, conv.ID)
				conv.AssignedUserID = null.IntFrom(actor.ID)
				form := models.ChatForm{ContactAttributes: map[string]any{"automation_contact": false}}
				if tc.name == "handoff_both" {
					form.ConversationAttributes = map[string]any{"automation_conversation": false}
				}
				require.NoError(t, m.db.Get(&form.HandoffPromptID, `INSERT INTO conversation_messages
					(type, status, conversation_id, sender_id, sender_type, content, meta)
					VALUES ('outgoing', 'sent', $1, $2, 'agent', 'Please fill the form', '{"handoff_form_pending":true}') RETURNING id`, conv.ID, actor.ID))
				require.NoError(t, m.SubmitHandoffForm(conv, form))
				m.EvaluateHandoffFormRules(conv, form)
			case "csat":
				csats, err := csat.New(csat.Opts{DB: m.db, Lo: m.lo, I18n: m.i18n})
				require.NoError(t, err)
				m.csatStore = csats
				response, err := csats.Create(conv.ID)
				require.NoError(t, err)
				require.NoError(t, m.UpdateCSATResponse(response.UUID, 0 /** rating **/, "Need help", nil /** meta **/))
			}

			require.EventuallyWithT(t, func(check *assert.CollectT) {
				fresh, err := m.GetConversation(conv.ID, "" /** uuid **/, "" /** refNum **/)
				require.NoError(check, err)
				switch tc.name {
				case "tags":
					assert.Equal(check, "Refund requested", fresh.Subject.String)
					assert.JSONEq(check, "[]", string(fresh.Tags.JSON))
				case "conversation":
					assert.JSONEq(check, `{"keep":"untouched","automation_contact":false}`, string(fresh.Contact.CustomAttributes))
					assert.JSONEq(check, `{}`, string(fresh.CustomAttributes))
					assert.False(check, fresh.AssignedUserID.Valid)
				case "contact":
					assert.JSONEq(check, `{"keep":"untouched","automation_amount":0}`, string(fresh.CustomAttributes))
					assert.JSONEq(check, `{"keep":"untouched"}`, string(fresh.Contact.CustomAttributes))
					assert.False(check, fresh.AssignedTeamID.Valid)
				case "handoff_contact", "handoff_both":
					assert.JSONEq(check, `{"keep":"untouched","automation_amount":0}`, string(fresh.CustomAttributes))
					assert.Equal(check, tc.name == "handoff_contact", fresh.AssignedUserID.Valid)
				case "csat":
					assert.Equal(check, "Customer needs help", fresh.Subject.String)
				}
			}, 2*time.Second, 10*time.Millisecond)
		})
	}
}

func TestAutomationUnassignRunsOnce(t *testing.T) {
	m, conv, actor := automationActionFixture(t, "automation_unassign_once")
	webhook := &countingWebhook{}
	m.webhookStore = webhook
	var teamID int
	require.NoError(t, m.db.Get(&teamID, `INSERT INTO teams (name, conversation_assignment_type) VALUES ('Support', 'Manual') RETURNING id`))
	m.db.MustExec(`UPDATE conversations SET assigned_user_id = $1, assigned_team_id = $2 WHERE id = $3`, actor.ID, teamID, conv.ID)
	for _, action := range []string{amodels.ActionUnassignUser, amodels.ActionUnassignTeam} {
		require.NoError(t, m.ApplyAction(amodels.RuleAction{Type: action}, conv, actor))
	}
	require.Equal(t, 1, webhook.unassigned)
	before, err := m.GetConversation(conv.ID, "" /** uuid **/, "" /** refNum **/)
	require.NoError(t, err)
	require.False(t, before.AssignedUserID.Valid)
	require.False(t, before.AssignedTeamID.Valid)

	for _, action := range []string{amodels.ActionUnassignUser, amodels.ActionUnassignTeam} {
		require.NoError(t, m.ApplyAction(amodels.RuleAction{Type: action}, conv, actor))
	}
	after, err := m.GetConversation(conv.ID, "" /** uuid **/, "" /** refNum **/)
	require.NoError(t, err)
	require.Equal(t, 1, webhook.unassigned)
	require.True(t, before.UpdatedAt.Equal(after.UpdatedAt))
}

func TestLastIncomingTime(t *testing.T) {
	m, conv, actor := automationActionFixture(t, "automation_last_incoming")
	require.False(t, conv.LastIncomingAt.Valid)
	insert := func(kind, senderType string, senderID int, hoursAgo int) {
		m.db.MustExec(`INSERT INTO conversation_messages (type, status, conversation_id, sender_id, sender_type, content, created_at)
			VALUES ($1, 'sent', $2, $3, $4, 'Hello', NOW() - make_interval(hours => $5))`, kind, conv.ID, senderID, senderType, hoursAgo)
	}
	insert(models.MessageIncoming, models.SenderTypeContact, conv.ContactID, 72)
	insert(models.MessageIncoming, models.SenderTypeContact, conv.ContactID, 50)
	insert(models.MessageOutgoing, models.SenderTypeAgent, actor.ID, 1)
	fresh, err := m.GetConversation(conv.ID, "" /** uuid **/, "" /** refNum **/)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(-50*time.Hour), fresh.LastIncomingAt.Time, time.Minute)
	require.False(t, fresh.ContactLastInboundAt.Valid, "only WhatsApp messages open the reply window")
}

func TestAutomationPublicMessageTimestamps(t *testing.T) {
	m, conv, actor := automationActionFixture(t, "automation_public_message")
	publicAt := time.Now().Add(-26 * time.Hour).Truncate(time.Millisecond)
	_, err := m.db.Exec(`UPDATE conversations SET last_message_at = $2, last_interaction_at = $2,
		last_message_sender = 'contact', last_interaction_sender = 'contact' WHERE id = $1`, conv.ID, publicAt)
	require.NoError(t, err)
	for _, kind := range []string{models.MessageOutgoing, models.MessageActivity} {
		message := models.Message{
			ConversationID: conv.ID, ConversationUUID: conv.UUID, SenderID: actor.ID,
			SenderType: models.SenderTypeAgent, Type: kind, Private: true, Content: "Internal update",
		}
		require.NoError(t, m.InsertMessage(&message))
		fresh, err := m.GetConversation(0 /** id **/, conv.UUID, "" /** refNum **/)
		require.NoError(t, err)
		require.True(t, publicAt.Equal(fresh.LastInteractionAt.Time))
		require.Equal(t, "contact", fresh.LastInteractionSender.String)
		require.True(t, fresh.LastMessageAt.Time.After(publicAt))
		require.Equal(t, "agent", fresh.LastMessageSender.String)
	}
	publicReply := models.Message{
		ConversationID: conv.ID, ConversationUUID: conv.UUID, SenderID: actor.ID,
		SenderType: models.SenderTypeAgent, Type: models.MessageOutgoing, Status: models.MessageStatusSent, Content: "Public reply",
	}
	require.NoError(t, m.InsertMessage(&publicReply))
	fresh, err := m.GetConversation(0 /** id **/, conv.UUID, "" /** refNum **/)
	require.NoError(t, err)
	require.True(t, fresh.LastInteractionAt.Time.After(publicAt))
	require.Equal(t, "agent", fresh.LastInteractionSender.String)
}

func automationActionFixture(t *testing.T, name string) (*Manager, models.Conversation, umodels.User) {
	t.Helper()
	db := testutil.NewDB(t, name)
	lo := logf.New(logf.Opts{Level: logf.ErrorLevel})
	lang := testutil.NewI18n(t)
	users, err := user.New(lang, user.Opts{DB: db, Lo: &lo})
	require.NoError(t, err)
	attributes, err := customAttribute.New(customAttribute.Opts{DB: db, Lo: &lo, I18n: lang})
	require.NoError(t, err)
	inboxes, err := inbox.New(&lo, db, lang, "0123456789abcdef0123456789abcdef")
	require.NoError(t, err)
	engine, err := automation.New(automation.Opts{DB: db, Lo: &lo, I18n: lang})
	require.NoError(t, err)
	m := &Manager{db: db, lo: &lo, i18n: lang, userStore: users, inboxStore: inboxes, automation: engine,
		customAttributeStore: attributes, webhookStore: whatsAppReplyWebhook{}, wsHub: ws.NewHub(&lo, users),
		mediaStore: whatsAppReplyMedia{}, template: &template.Manager{}, slaStore: webhookSLAStore{}}
	require.NoError(t, dbutil.ScanSQLFile("queries.sql", &m.q, db, efs))
	engine.SetConversationStore(m)
	var contactID, actorID, inboxID int
	require.NoError(t, db.Get(&contactID, `INSERT INTO users (type, first_name, last_name, custom_attributes)
		VALUES ('contact', 'Customer', '', '{"keep":"untouched"}') RETURNING id`))
	require.NoError(t, db.Get(&actorID, `INSERT INTO users (type, first_name, last_name, email) VALUES ('agent', 'Agent', '', 'System') RETURNING id`))
	require.NoError(t, db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Test chat', 'livechat') RETURNING id`))
	var uuid string
	require.NoError(t, db.Get(&uuid, `INSERT INTO conversations (contact_id, inbox_id, status_id, subject, custom_attributes)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE category = 'open' LIMIT 1), 'Original', '{"keep":"untouched"}') RETURNING uuid`, contactID, inboxID))
	conv, err := m.GetConversation(0 /** id **/, uuid, "" /** refNum **/)
	require.NoError(t, err)
	engine.SetSystemUserID(actorID)
	return m, conv, umodels.User{ID: actorID, FirstName: "Agent"}
}

func TestDisabledAgentGetsNoConversations(t *testing.T) {
	db := testutil.NewDB(t, "disabled_assignee")
	lo := logf.New(logf.Opts{})
	m := &Manager{lo: &lo, i18n: testutil.NewI18n(t)}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	var contact, active, disabled, deleted, inbox int
	for id, columns := range map[*int]string{
		&contact:  `('contact', 'Contact', '', true, NULL)`,
		&active:   `('agent', 'Active', '', true, NULL)`,
		&disabled: `('agent', 'Disabled', '', false, NULL)`,
		&deleted:  `('agent', 'Deleted', '', true, NOW())`,
	} {
		if err := db.Get(id, `INSERT INTO users (type, first_name, last_name, enabled, deleted_at) VALUES `+columns+` RETURNING id`); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Get(&inbox, `INSERT INTO inboxes (name, channel) VALUES ('Inbox', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	newConversation := func(status string, assignee int) string {
		var uuid string
		if err := db.Get(&uuid, `INSERT INTO conversations (contact_id, inbox_id, status_id, assigned_user_id)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE name = $3), NULLIF($4, 0)) RETURNING uuid`, contact, inbox, status, assignee); err != nil {
			t.Fatal(err)
		}
		return uuid
	}
	assignee := func(uuid string) int {
		var id int
		if err := db.Get(&id, `SELECT COALESCE(assigned_user_id, 0) FROM conversations WHERE uuid = $1`, uuid); err != nil {
			t.Fatal(err)
		}
		return id
	}

	for name, tt := range map[string]struct{ assignee, want int }{
		"active agent keeps a reopened conversation":    {active, active},
		"disabled agent loses a reopened conversation":  {disabled, 0},
		"deleted agent loses a reopened conversation":   {deleted, 0},
		"unassigned conversation reopens as unassigned": {0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			uuid := newConversation("Resolved", tt.assignee)
			var (
				id       int
				previous string
			)
			if err := m.q.ReOpenConversation.QueryRow(uuid, nil /** actor_id **/).Scan(&id, &previous); err != nil {
				t.Fatal(err)
			}
			if previous != "Resolved" {
				t.Fatalf("previous status = %q, want Resolved", previous)
			}
			if got := assignee(uuid); got != tt.want {
				t.Fatalf("assignee after reopen = %d, want %d", got, tt.want)
			}
		})
	}

	t.Run("assigning to a disabled agent is rejected", func(t *testing.T) {
		uuid := newConversation("Open", active)
		m.userStore = replyUserStore{agent: umodels.User{ID: disabled}}
		if err := m.UpdateConversationUserAssignee(uuid, disabled, umodels.User{ID: active}); err == nil {
			t.Fatal("assignment to a disabled agent succeeded")
		}
		if got := assignee(uuid); got != active {
			t.Fatalf("assignee = %d, want it unchanged at %d", got, active)
		}
	})

	t.Run("disabled agent is dropped from notification recipients", func(t *testing.T) {
		render := func(umodels.User) (string, string, error) { return "", "", nil }
		m.userStore = replyUserStore{agent: umodels.User{ID: disabled}}
		if got := m.buildNotificationRecipients([]int{disabled}, render); len(got) != 0 {
			t.Fatalf("recipients = %+v, want none", got)
		}
		m.userStore = replyUserStore{agent: umodels.User{ID: active, Enabled: true}}
		if got := m.buildNotificationRecipients([]int{active}, render); len(got) != 1 {
			t.Fatalf("recipients = %+v, want the active agent", got)
		}
	})
}

func TestAwayReassigningAssigneeFollowsBlockSetting(t *testing.T) {
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	m := &Manager{lo: &lo, i18n: testutil.NewI18n(t)}
	away := umodels.User{ID: 1, Enabled: true, AvailabilityStatus: umodels.AwayAndReassigning}

	for name, tt := range map[string]struct {
		agent   umodels.User
		setting string
		wantErr bool
	}{
		"online agent is assignable with the setting on":                {umodels.User{Enabled: true, AvailabilityStatus: umodels.Online}, `true`, false},
		"manually away agent is assignable with the setting on":         {umodels.User{Enabled: true, AvailabilityStatus: umodels.AwayManual}, `true`, false},
		"away and reassigning agent is rejected with the setting on":    {away, `true`, true},
		"away and reassigning agent is assignable with the setting off": {away, `false`, false},
		"disabled agent is rejected with the setting off":               {umodels.User{AvailabilityStatus: umodels.Online}, `false`, true},
	} {
		t.Run(name, func(t *testing.T) {
			m.userStore = replyUserStore{agent: tt.agent}
			m.settingsStore = assigneeSettingsStore{blockAwayReassigning: tt.setting}
			if err := m.ValidateUserAssignee(tt.agent.ID); (err != nil) != tt.wantErr {
				t.Fatalf("ValidateUserAssignee() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}

	t.Run("assign user action is rejected for an away and reassigning agent", func(t *testing.T) {
		db := testutil.NewDB(t, "away_assignee")
		if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
			t.Fatal(err)
		}
		var contact, inbox int
		if err := db.Get(&contact, `INSERT INTO users (type, first_name, last_name) VALUES ('contact', 'Contact', '') RETURNING id`); err != nil {
			t.Fatal(err)
		}
		if err := db.Get(&away.ID, `INSERT INTO users (type, first_name, last_name, availability_status) VALUES ('agent', 'Away', '', 'away_and_reassigning') RETURNING id`); err != nil {
			t.Fatal(err)
		}
		if err := db.Get(&inbox, `INSERT INTO inboxes (name, channel) VALUES ('Inbox', 'email') RETURNING id`); err != nil {
			t.Fatal(err)
		}
		var conv models.Conversation
		if err := db.Get(&conv.UUID, `INSERT INTO conversations (contact_id, inbox_id, status_id)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE name = 'Open')) RETURNING uuid`, contact, inbox); err != nil {
			t.Fatal(err)
		}
		m.userStore = replyUserStore{agent: away}
		m.settingsStore = assigneeSettingsStore{blockAwayReassigning: `true`}

		action := amodels.RuleAction{Type: amodels.ActionAssignUser, Value: []string{fmt.Sprint(away.ID)}}
		if err := m.ApplyAction(action, conv, umodels.User{ID: contact}); err == nil {
			t.Fatal("assign user action to an away and reassigning agent succeeded")
		}
		var assigned int
		if err := db.Get(&assigned, `SELECT COALESCE(assigned_user_id, 0) FROM conversations WHERE uuid = $1`, conv.UUID); err != nil {
			t.Fatal(err)
		}
		if assigned != 0 {
			t.Fatalf("assignee = %d, want the conversation left unassigned", assigned)
		}
	})
}

func TestUnassignOpenUnassignsEachOpenConversation(t *testing.T) {
	db := testutil.NewDB(t, "unassign_open")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	lang := testutil.NewI18n(t)
	inboxes, err := inbox.New(&lo, db, lang, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	users, err := user.New(lang, user.Opts{DB: db, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	webhooks := &unassignWebhook{}
	m := &Manager{
		db: db, lo: &lo, i18n: lang, inboxStore: inboxes, userStore: users,
		webhookStore: webhooks, wsHub: ws.NewHub(&lo, nil /** userStore **/),
	}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	var contact, leaving, staying, inboxID int
	for id, name := range map[*int]string{&contact: "Contact", &leaving: "Leaving", &staying: "Staying"} {
		if err := db.Get(id, `INSERT INTO users (type, first_name, last_name) VALUES ('agent', $1, '') RETURNING id`, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Inbox', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', $1, 'System', '')`, umodels.SystemUserEmail)
	assignees := map[string]int{}
	for subject, tt := range map[string]struct {
		status   string
		assignee int
	}{
		"open":           {"Open", leaving},
		"snoozed":        {"Snoozed", leaving},
		"resolved":       {"Resolved", leaving},
		"other agent's":  {"Open", staying},
		"never assigned": {"Open", 0},
	} {
		if _, err := db.Exec(`INSERT INTO conversations (contact_id, inbox_id, status_id, subject, assigned_user_id)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE name = $3), $4, NULLIF($5, 0))`, contact, inboxID, tt.status, subject, tt.assignee); err != nil {
			t.Fatal(err)
		}
		assignees[subject] = tt.assignee
	}
	assignees["open"], assignees["snoozed"] = 0, 0

	// A second run finds nothing left to unassign.
	for range 2 {
		if err := m.UnassignOpen(leaving); err != nil {
			t.Fatal(err)
		}
	}

	for subject, want := range assignees {
		var got int
		if err := db.Get(&got, `SELECT COALESCE(assigned_user_id, 0) FROM conversations WHERE subject = $1`, subject); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s conversation assignee = %d, want %d", subject, got, want)
		}
	}
	if len(webhooks.events) != 2 {
		t.Fatalf("unassigned events = %d, want one each for the open and snoozed conversations", len(webhooks.events))
	}
	for _, event := range webhooks.events {
		if event != wmodels.EventConversationUnassigned {
			t.Fatalf("event = %s, want %s", event, wmodels.EventConversationUnassigned)
		}
	}

	// A conversation that changed hands or got resolved after the open list was read is left alone.
	for subject, want := range map[string]int{"other agent's": staying, "resolved": leaving} {
		var uuid string
		if err := db.Get(&uuid, `SELECT uuid FROM conversations WHERE subject = $1`, subject); err != nil {
			t.Fatal(err)
		}
		if err := m.unassignIfStillOpen(uuid, leaving, umodels.User{}); err != nil {
			t.Fatal(err)
		}
		var got int
		if err := db.Get(&got, `SELECT COALESCE(assigned_user_id, 0) FROM conversations WHERE uuid = $1`, uuid); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s conversation assignee = %d, want %d", subject, got, want)
		}
	}
	if len(webhooks.events) != 2 {
		t.Fatalf("unassigned events = %d, want none added for conversations left alone", len(webhooks.events))
	}
}

func TestViewTimestampFilters(t *testing.T) {
	m, conv, agent := automationActionFixture(t, "view_timestamps")
	m.settingsStore = stubSettingsStore{}
	db := m.db

	var policy, assistant int
	require.NoError(t, db.Get(&policy, `INSERT INTO sla_policies (name, first_response_time, resolution_time)
		VALUES ('Support', '1h', '4h') RETURNING id`))
	require.NoError(t, db.Get(&assistant, `INSERT INTO ai_assistants (user_id) VALUES ($1) RETURNING id`, agent.ID))

	// A ticket with an unanswered survey and breaches only on a previous SLA has no current timestamps for either.
	db.MustExec(`INSERT INTO csat_responses (conversation_id) VALUES ($1)`, conv.ID)
	db.MustExec(`UPDATE conversations SET sla_policy_id = $2 WHERE id = $1`, conv.ID, policy)
	db.MustExec(`WITH previous AS (
		INSERT INTO applied_slas (conversation_id, sla_policy_id, status, created_at, first_response_breached_at, resolution_breached_at)
		VALUES ($1, $2, 'breached', NOW() - INTERVAL '3 days', NOW() - INTERVAL '2 days', NOW() - INTERVAL '1 day')
		RETURNING id
	)
	INSERT INTO sla_events (applied_sla_id, sla_policy_id, type, status, deadline_at, breached_at)
	SELECT id, $2, 'next_response', 'breached', NOW(), NOW() FROM previous`, conv.ID, policy)
	db.MustExec(`INSERT INTO applied_slas (conversation_id, sla_policy_id) VALUES ($1, $2)`, conv.ID, policy)

	// Populate one field at a time so a filter reading the wrong timestamp returns different IDs.
	addTicket := func(t *testing.T, field string, at time.Time) int {
		t.Helper()
		var id int
		require.NoError(t, db.Get(&id, `INSERT INTO conversations (contact_id, inbox_id, status_id, sla_policy_id)
			SELECT contact_id, inbox_id, status_id, sla_policy_id FROM conversations WHERE id = $1 RETURNING id`, conv.ID))
		t.Cleanup(func() { db.MustExec(`DELETE FROM conversations WHERE id = $1`, id) })
		earlier, later := at.Add(-24*time.Hour), at.Add(24*time.Hour)
		switch field {
		case "last_incoming_at":
			db.MustExec(`INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type, created_at)
				VALUES ($1, 'incoming', 'received', $2, 'contact', $4),
				       ($1, 'incoming', 'received', $2, 'contact', $5),
				       ($1, 'outgoing', 'sent', $3, 'agent', $6)`, id, conv.ContactID, agent.ID, earlier, at, later)
		case "csat_responded_at":
			db.MustExec(`INSERT INTO csat_responses (conversation_id, rating, response_timestamp)
				VALUES ($1, 2, $2), ($1, 4, $3), ($1, 0, NULL)`, id, earlier, at)
		case "last_ai_handoff_at":
			db.MustExec(`INSERT INTO ai_agent_events (assistant_id, conversation_id, type, created_at)
				VALUES ($1, $2, 'handoff', $3), ($1, $2, 'handoff', $4), ($1, $2, 'resolve', $5)`, assistant, id, earlier, at, later)
		case "first_response_breached_at", "resolution_breached_at":
			db.MustExec(`INSERT INTO applied_slas (conversation_id, sla_policy_id, `+field+`) VALUES ($1, $2, $3)`, id, policy, at)
		case "next_response_breached_at":
			var applied int
			require.NoError(t, db.Get(&applied, `INSERT INTO applied_slas (conversation_id, sla_policy_id)
				VALUES ($1, $2) RETURNING id`, id, policy))
			db.MustExec(`INSERT INTO sla_events (applied_sla_id, sla_policy_id, type, status, deadline_at, breached_at)
				VALUES ($1, $2, 'next_response', 'breached', $3, $3),
				       ($1, $2, 'next_response', 'breached', $4, $4),
				       ($1, $2, 'next_response', 'pending', $5, NULL),
				       ($1, $2, 'resolution', 'breached', $5, $5)`, applied, policy, earlier, at, later)
		default:
			db.MustExec(`UPDATE conversations SET `+field+` = $2 WHERE id = $1`, id, at)
		}
		return id
	}

	now := conv.CreatedAt.UTC()
	past := now.AddDate(0, 0, -3)
	future := now.AddDate(0, 0, 3)
	pastDate := past.Format(time.DateOnly)
	futureDate := future.Format(time.DateOnly)
	for _, field := range []string{
		"created_at", "waiting_since", "snoozed_until", "last_message_at", "last_interaction_at", "next_sla_deadline_at",
		"first_reply_at", "last_resolved_at", "last_incoming_at", "csat_responded_at", "last_ai_handoff_at",
		"first_response_breached_at", "next_response_breached_at", "resolution_breached_at",
	} {
		t.Run(field, func(t *testing.T) {
			old := addTicket(t, field, past)
			soon := addTicket(t, field, now.Add(30*time.Minute))
			later := addTicket(t, field, future)
			recent := conv.ID
			var missing []int
			if field != "created_at" {
				recent = addTicket(t, field, now.Add(-30*time.Minute))
				missing = []int{conv.ID}
			}

			for _, tc := range []struct {
				operator, value string
				want            []int
			}{
				{"older than", "48h", []int{old}},
				{"within the last", "1h30m", []int{recent}},
				{"within the next", "1h", []int{soon}},
				{"equals", pastDate, []int{old}},
				{"not equals", pastDate, []int{recent, soon, later}},
				{"less than", futureDate, []int{old, recent, soon}},
				{"greater than", pastDate, []int{recent, soon, later}},
				{"between", pastDate + "," + now.AddDate(0, 0, 1).Format(time.DateOnly), []int{old, recent, soon}},
				{"set", "", []int{old, recent, soon, later}},
				{"not set", "", missing},
			} {
				t.Run(tc.operator, func(t *testing.T) {
					filter := fmt.Sprintf(`{"logic":"AND","rules":[{"logic":"AND","rules":[
						{"model":"conversations","field":%q,"operator":%q,"value":%q}]}]}`, field, tc.operator, tc.value)
					require.NoError(t, m.ValidateListFilters(filter))
					lists := []string{models.AllConversations}
					rows, err := m.GetViewConversationsList(agent.ID, agent.ID, nil /** teamIDs **/, lists, "desc", "conversations.created_at", filter, 1 /** page **/, 25 /** pageSize **/)
					require.NoError(t, err)
					var ids []int
					for _, row := range rows {
						ids = append(ids, row.ID)
						require.Equal(t, len(tc.want), row.Total)
					}
					require.ElementsMatch(t, tc.want, ids)
					view := vmodels.View{ID: 1, Filters: json.RawMessage(filter)}
					count, err := m.GetViewCount(agent.ID, []string{am.PermConversationsReadAll}, nil /** teamIDs **/, view)
					require.NoError(t, err)
					require.Equal(t, len(tc.want), count)
				})
			}
		})
	}
}

func TestConversationListPaginationBeforeDetails(t *testing.T) {
	db := testutil.NewDB(t, "conversation_list_pagination")
	lo := logf.New(logf.Opts{})
	m := &Manager{db: db, lo: &lo, i18n: testutil.NewI18n(t), settingsStore: stubSettingsStore{}}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	var contact, agent, other, inbox, team, policy int
	for i, id := range []*int{&contact, &agent, &other} {
		if err := db.Get(id, `INSERT INTO users (type, first_name, last_name, email) VALUES ($1, $2, '', $3) RETURNING id`,
			[]string{"contact", "agent", "agent"}[i], fmt.Sprint(i), fmt.Sprintf("user%d@example.com", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Get(&inbox, `INSERT INTO inboxes (name, channel) VALUES ('Inbox', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&team, `INSERT INTO teams (name, conversation_assignment_type) VALUES ('Team', 'Manual') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)`, team, agent); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&policy, `INSERT INTO sla_policies (name, first_response_time, resolution_time) VALUES ('SLA', '1h', '1d') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	deadline := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	latest := map[string]int{}
	for n := 1; n <= 72; n++ {
		status := "Closed"
		if n > 64 {
			status = "Open"
		}
		assigned := 0
		if n%4 == 0 {
			assigned = agent
		} else if n%4 == 1 {
			assigned = other
		}
		assignedTeam := 0
		if n%4 == 2 {
			assignedTeam = team
		}
		var conversationID, appliedID, messageID int
		if err := db.Get(&conversationID, `INSERT INTO conversations
			(contact_id, inbox_id, status_id, subject, assigned_user_id, assigned_team_id, last_message_at, created_at)
			VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE name = $3), $4, NULLIF($5, 0), NULLIF($6, 0),
			$7::timestamptz + $8 * interval '1 minute', $7::timestamptz + $8 * interval '1 minute') RETURNING id`,
			contact, inbox, status, fmt.Sprint(n), assigned, assignedTeam, deadline, n); err != nil {
			t.Fatal(err)
		}
		for _, history := range []bool{true, false} {
			if err := db.Get(&appliedID, `INSERT INTO applied_slas
				(conversation_id, sla_policy_id, status, created_at, first_response_deadline_at, resolution_deadline_at)
				VALUES ($1, $2, CASE WHEN $3 THEN 'met'::applied_sla_status ELSE 'pending'::applied_sla_status END,
				$4::timestamptz - CASE WHEN $3 THEN interval '1 day' ELSE interval '0 days' END, $4, $4) RETURNING id`,
				conversationID, policy, history, deadline); err != nil {
				t.Fatal(err)
			}
		}
		latest[fmt.Sprint(n)] = appliedID
		if _, err := db.Exec(`INSERT INTO sla_events (applied_sla_id, sla_policy_id, type, deadline_at) VALUES ($1, $2, 'next_response', $3)`, appliedID, policy, deadline); err != nil {
			t.Fatal(err)
		}
		if err := db.Get(&messageID, `INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type) VALUES ($1, 'incoming', 'sent', $2, 'contact') RETURNING id`, conversationID, contact); err != nil {
			t.Fatal(err)
		}
		if n%4 == 0 {
			if _, err := db.Exec(`INSERT INTO conversation_mentions (conversation_id, message_id, mentioned_user_id, mentioned_by_user_id) VALUES ($1, $2, $3, $4)`, conversationID, messageID, agent, other); err != nil {
				t.Fatal(err)
			}
		}
		if n == 67 || n == 68 {
			if _, err := db.Exec(`INSERT INTO conversation_mentions (conversation_id, message_id, mentioned_team_id, mentioned_by_user_id) VALUES ($1, $2, $3, $4)`, conversationID, messageID, team, other); err != nil {
				t.Fatal(err)
			}
		}
	}
	var tags [2]int
	for n := range tags {
		if err := db.Get(&tags[n], `INSERT INTO tags (name) VALUES ($1) RETURNING id`, fmt.Sprintf("Tag %d", n)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO conversation_tags (conversation_id, tag_id)
			SELECT id, $1 FROM conversations WHERE subject::int % $2 = 0`, tags[n], n+2); err != nil {
			t.Fatal(err)
		}
	}
	tagFilter := fmt.Sprintf(`[{"model":"conversations","field":"tags","operator":"contains","value":"[%d,%d,%d]"}]`, tags[0], tags[0], tags[1])
	closedFilter := `[{"model":"conversation_statuses","field":"name","operator":"equals","value":"Closed"}]`
	openFilter := `[{"model":"conversation_statuses","field":"name","operator":"equals","value":"Open"}]`
	for _, tt := range []struct {
		name, listType, order, orderBy, filters string
		page, total                             int
		want                                    []string
	}{
		{"closed second page", models.AllConversations, "desc", "", closedFilter, 2, 64, []string{"62", "61"}},
		{"ascending", models.AllConversations, "asc", "conversations.created_at", closedFilter, 1, 64, []string{"1", "2"}},
		{"assigned", models.AssignedConversations, "desc", "", closedFilter, 2, 16, []string{"56", "52"}},
		{"assigned sparse open", models.AssignedConversations, "desc", "", openFilter, 1, 2, []string{"72", "68"}},
		{"assigned sparse ascending", models.AssignedConversations, "asc", "", openFilter, 1, 2, []string{"68", "72"}},
		{"assigned sparse past last page", models.AssignedConversations, "desc", "", openFilter, 2, 0, nil},
		{"assigned tag union", models.AssignedConversations, "desc", "", tagFilter, 1, 18, []string{"72", "68"}},
		{"assigned no filters", models.AssignedConversations, "desc", "", "", 1, 18, []string{"72", "68"}},
		{"assigned no matches", models.AssignedConversations, "desc", "", `[{"model":"users","field":"email","operator":"equals","value":"missing@example.com"}]`, 1, 0, nil},
		{"team", models.TeamUnassignedConversations, "desc", "", closedFilter, 1, 16, []string{"62", "58"}},
		{"unassigned", models.UnassignedConversations, "desc", "", closedFilter, 1, 16, []string{"63", "59"}},
		{"mentioned", models.MentionedConversations, "desc", "", closedFilter, 1, 16, []string{"64", "60"}},
		{"mentioned open direct and team", models.MentionedConversations, "desc", "", openFilter, 1, 3, []string{"72", "68"}},
		{"mentioned open second page", models.MentionedConversations, "desc", "", openFilter, 2, 3, []string{"67"}},
		{"mentioned open ascending", models.MentionedConversations, "asc", "", openFilter, 1, 3, []string{"67", "68"}},
		{"mentioned past last page", models.MentionedConversations, "desc", "", openFilter, 3, 0, nil},
		{"mentioned no filters", models.MentionedConversations, "desc", "", "", 1, 19, []string{"72", "68"}},
		{"mentioned no matches", models.MentionedConversations, "desc", "", `[{"model":"users","field":"email","operator":"equals","value":"missing@example.com"}]`, 1, 0, nil},
		{"date filter", models.AllConversations, "desc", "", `[{"model":"conversations","field":"created_at","operator":"equals","value":"2026-01-01"}]`, 1, 72, []string{"72", "71"}},
		{"contact filter", models.AllConversations, "desc", "", `[{"model":"users","field":"email","operator":"equals","value":"user0@example.com"}]`, 1, 72, []string{"72", "71"}},
		{"tag union", models.AllConversations, "desc", "", tagFilter, 1, 48, []string{"72", "70"}},
		{"no filters", models.AllConversations, "", "", "", 1, 72, []string{"72", "71"}},
		{"last page", models.AllConversations, "desc", "", closedFilter, 32, 64, []string{"2", "1"}},
		{"past last page", models.AllConversations, "desc", "", closedFilter, 33, 0, nil},
		{"no matches", models.AllConversations, "desc", "", `[{"model":"users","field":"email","operator":"equals","value":"missing@example.com"}]`, 1, 0, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rows, err := m.GetConversations(agent, agent, []int{team}, []string{tt.listType}, tt.order, tt.orderBy, tt.filters, tt.page, 2 /** pageSize **/)
			if err != nil {
				t.Fatal(err)
			}
			var subjects []string
			for _, row := range rows {
				subjects = append(subjects, row.Subject.String)
				if row.Total != tt.total || row.AppliedSLAID.Int != latest[row.Subject.String] || row.UnreadMessageCount != 1 || !row.FirstResponseDueAt.Time.Equal(deadline) || !row.NextResponseDueAt.Time.Equal(deadline) {
					t.Fatalf("incorrect total, unread count, or SLA details: %+v", row)
				}
				if (tt.listType == models.MentionedConversations) != row.MentionedMessageUUID.Valid {
					t.Fatalf("incorrect mentioned message: %+v", row.MentionedMessageUUID)
				}
			}
			if !slices.Equal(subjects, tt.want) {
				t.Fatalf("subjects = %v, want %v", subjects, tt.want)
			}
		})
	}

	if _, err := db.Exec(`UPDATE conversations SET last_message_at = NULL WHERE subject = '68'`); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		listType, order string
		want            []string
	}{
		{models.AssignedConversations, "asc", []string{"72", "68"}},
		{models.AssignedConversations, "desc", []string{"72", "68"}},
		{models.MentionedConversations, "asc", []string{"67", "72", "68"}},
		{models.MentionedConversations, "desc", []string{"72", "67", "68"}},
	} {
		t.Run(tt.listType+" null activity "+tt.order, func(t *testing.T) {
			rows, err := m.GetConversations(agent, agent, nil /** teamIDs **/, []string{tt.listType}, tt.order, "", openFilter, 1 /** page **/, 3 /** pageSize **/)
			if err != nil {
				t.Fatal(err)
			}
			var subjects []string
			for _, row := range rows {
				subjects = append(subjects, row.Subject.String)
				if row.Total != len(tt.want) {
					t.Fatalf("total = %d, want %d", row.Total, len(tt.want))
				}
			}
			if !slices.Equal(subjects, tt.want) || rows[len(rows)-1].LastMessageAt.Valid {
				t.Fatalf("incorrect null ordering: %v", subjects)
			}
		})
	}
	if _, err := db.Exec(`UPDATE conversations SET last_message_at = created_at WHERE subject = '68'`); err != nil {
		t.Fatal(err)
	}

	for _, orderBy := range []string{"users.email", "users.external_user_id", "inboxes.channel", "conversation_statuses.name", "conversations.next_sla_deadline_at"} {
		for _, listType := range []string{models.AllConversations, models.AssignedConversations, models.MentionedConversations} {
			t.Run(listType+" "+orderBy, func(t *testing.T) {
				rows, err := m.GetConversations(agent, agent, nil /** teamIDs **/, []string{listType}, "desc", orderBy, closedFilter, 1 /** page **/, 2 /** pageSize **/)
				wantTotal := 16
				if listType == models.AllConversations {
					wantTotal = 64
				}
				if err != nil || len(rows) != 2 || rows[0].Total != wantTotal {
					t.Fatalf("joined ordering: rows=%d err=%v", len(rows), err)
				}
			})
		}
	}
	for _, orderBy := range []string{"conversations.id; SELECT 1", "missing.column"} {
		if _, _, err := m.makeConversationsListQuery(agent, agent, nil /** teamIDs **/, []string{models.AllConversations}, m.q.GetConversations, "desc", orderBy, 1 /** page **/, 2 /** pageSize **/, closedFilter); err == nil {
			t.Fatalf("invalid ordering accepted: %s", orderBy)
		}
	}

	type planNode struct {
		Relation string     `json:"Relation Name"`
		Subplan  string     `json:"Subplan Name"`
		Loops    int        `json:"Actual Loops"`
		Rows     int        `json:"Actual Rows"`
		Plans    []planNode `json:"Plans"`
	}
	for _, listType := range []string{models.AllConversations, models.AssignedConversations, models.MentionedConversations, models.UnassignedConversations, models.TeamUnassignedConversations, models.TeamAllConversations} {
		t.Run(listType+" plan", func(t *testing.T) {
			query, args, err := m.makeConversationsListQuery(agent, agent, []int{team}, []string{listType}, m.q.GetConversations, "desc", "", 1 /** page **/, 2 /** pageSize **/, closedFilter)
			if err != nil {
				t.Fatal(err)
			}
			var raw []byte
			if err := db.Get(&raw, "EXPLAIN (ANALYZE, FORMAT JSON) "+query, args...); err != nil {
				t.Fatal(err)
			}
			var plan []struct{ Plan planNode }
			if err := jsonv2.Unmarshal(raw, &plan); err != nil {
				t.Fatal(err)
			}
			pending := []planNode{plan[0].Plan}
			seen := map[string]bool{}
			materialized := false
			for len(pending) > 0 {
				node := pending[0]
				pending = append(pending[1:], node.Plans...)
				if node.Subplan == "CTE matching" {
					materialized = true
					want := 16
					if listType == models.AllConversations {
						want = 64
					}
					if node.Rows != want || node.Loops != 1 {
						t.Fatalf("filtered %d rows %d times, want %d rows once", node.Rows, node.Loops, want)
					}
				}
				if node.Relation == "applied_slas" || node.Relation == "sla_events" {
					seen[node.Relation] = true
					if node.Loops > 2 {
						t.Fatalf("%s looked up %d times for a two ticket page", node.Relation, node.Loops)
					}
				}
			}
			if !materialized {
				t.Fatalf("incorrect filtering boundary for %s: %s", listType, raw)
			}
			if len(seen) != 2 {
				t.Fatalf("missing SLA lookups in plan: %s", raw)
			}
		})
	}
	if _, err := db.Exec(`DELETE FROM applied_slas WHERE conversation_id IN (SELECT id FROM conversations WHERE subject = '64')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE conversations SET last_message_at = NULL WHERE subject = '64'`); err != nil {
		t.Fatal(err)
	}
	rows, err := m.GetAllConversationsList(agent, "desc", "", closedFilter, 32 /** page **/, 2 /** pageSize **/)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Subject.String != "1" || rows[1].Subject.String != "64" || rows[1].Total != 64 || rows[1].LastMessageAt.Valid || rows[1].AppliedSLAID.Valid || rows[1].NextResponseDueAt.Valid {
		t.Fatalf("incorrect null ordering or missing SLA details: %+v", rows)
	}
	if _, err := db.Exec(`INSERT INTO conversation_statuses (name) VALUES ('Waiting for approval');
		UPDATE conversations SET status_id = (SELECT id FROM conversation_statuses WHERE name = 'Waiting for approval')
		WHERE subject IN ('1', '2', '3', '4')`); err != nil {
		t.Fatal(err)
	}
	rareFilter := `[{"model":"conversation_statuses","field":"name","operator":"equals","value":"Waiting for approval"}]`
	for _, tt := range []struct {
		name  string
		lists []string
		want  []string
	}{
		{"all", []string{models.AllConversations}, []string{"4", "3", "2", "1"}},
		{"assigned", []string{models.AssignedConversations}, []string{"4"}},
		{"mentioned", []string{models.MentionedConversations}, []string{"4"}},
		{"unassigned", []string{models.UnassignedConversations}, []string{"3"}},
		{"team inbox", []string{models.TeamUnassignedConversations}, []string{"2"}},
		{"team all", []string{models.TeamAllConversations}, []string{"2"}},
		{"combined view", []string{models.AssignedConversations, models.UnassignedConversations, models.TeamUnassignedConversations}, []string{"4", "3", "2"}},
		{"overlapping view", []string{models.AssignedConversations, models.MentionedConversations}, []string{"4"}},
	} {
		t.Run("rare status "+tt.name, func(t *testing.T) {
			rows, err := m.GetViewConversationsList(agent, agent, []int{team}, tt.lists, "desc", "", rareFilter, 1 /** page **/, 25 /** pageSize **/)
			if err != nil {
				t.Fatal(err)
			}
			var subjects []string
			for _, row := range rows {
				subjects = append(subjects, row.Subject.String)
				if row.Total != len(tt.want) {
					t.Fatalf("total = %d, want %d", row.Total, len(tt.want))
				}
			}
			if !slices.Equal(subjects, tt.want) {
				t.Fatalf("subjects = %v, want %v", subjects, tt.want)
			}
		})
	}
	viewFilter := fmt.Sprintf(`{"logic":"AND","rules":[
		{"model":"conversation_statuses","field":"name","operator":"equals","value":"Waiting for approval"},
		{"logic":"OR","rules":[
			{"model":"conversations","field":"tags","operator":"contains","value":"[%d,%d]"},
			{"model":"users","field":"email","operator":"equals","value":"missing@example.com"}
		]},
		{"model":"inboxes","field":"channel","operator":"equals","value":"email"}
	]}`, tags[0], tags[0])
	rows, err = m.GetViewConversationsList(agent, agent, []int{team}, []string{models.AllConversations}, "desc", "", viewFilter, 1 /** page **/, 25 /** pageSize **/)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Subject.String != "4" || rows[1].Subject.String != "2" || rows[0].Total != 2 {
		t.Fatalf("incorrect filtered view: %+v", rows)
	}
}

func TestAutoassignmentQuerySkipsManualTeams(t *testing.T) {
	db := testutil.NewDB(t, "autoassignment_query")
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		t.Fatal(err)
	}
	var contact, inbox int
	if err := db.Get(&contact, `INSERT INTO users (type, first_name) VALUES ('contact', 'Contact') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inbox, `INSERT INTO inboxes (name, channel) VALUES ('Inbox', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, kind := range []string{"Manual", "Round robin"} {
		var team int
		if err := db.Get(&team, `INSERT INTO teams (name, conversation_assignment_type) VALUES ($1::text, $1::text::conversation_assignment_type) RETURNING id`, kind); err != nil {
			t.Fatal(err)
		}
		var uuid string
		if err := db.Get(&uuid, `INSERT INTO conversations (contact_id, inbox_id, status_id, assigned_team_id) VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1), $3) RETURNING uuid`, contact, inbox, team); err != nil {
			t.Fatal(err)
		}
		if kind == "Round robin" {
			want = append(want, uuid)
		}
		if _, err := db.Exec(`INSERT INTO conversations (contact_id, inbox_id, status_id, assigned_team_id, assigned_user_id) VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1), $3, $1)`, contact, inbox, team); err != nil {
			t.Fatal(err)
		}
	}
	var rows []models.Conversation
	if err := q.GetUnassignedConversations.Select(&rows); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, row := range rows {
		got = append(got, row.UUID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("assignment candidates = %v, want %v", got, want)
	}
}

func TestConversationWebhooks(t *testing.T) {
	db := testutil.NewDB(t, "conversation_webhooks")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	lang := testutil.NewI18n(t)
	webhooks := &webhookRecorder{}
	users, err := user.New(lang, user.Opts{DB: db, Lo: &lo, Webhook: webhooks})
	if err != nil {
		t.Fatal(err)
	}
	rules, err := automation.New(automation.Opts{DB: db, Lo: &lo, I18n: lang})
	if err != nil {
		t.Fatal(err)
	}
	inboxes, err := inbox.New(&lo, db, lang, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{
		db: db, lo: &lo, i18n: lang, userStore: users, inboxStore: inboxes, teamStore: webhookTeamStore{}, slaStore: webhookSLAStore{},
		automation: rules, mediaStore: whatsAppReplyMedia{}, webhookStore: webhooks, wsHub: ws.NewHub(&lo, nil /** userStore **/),
	}
	rules.SetConversationStore(m)
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	var contact, agent, system, inboxID, team int
	db.MustExec(`INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'System', 'System', '') ON CONFLICT DO NOTHING`)
	for id, query := range map[*int]string{
		&contact: `INSERT INTO users (type, email, first_name, last_name) VALUES ('contact', 'customer@example.com', 'Customer', '') RETURNING id`,
		&agent:   `INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'agent@example.com', 'Agent', '') RETURNING id`,
		&system:  `SELECT id FROM users WHERE email = 'System'`,
		&inboxID: `INSERT INTO inboxes (name, channel, config) VALUES ('WhatsApp', 'whatsapp', '{"waba_id": "waba", "phone_number_id": "phone"}') RETURNING id`,
		&team:    `INSERT INTO teams (name, conversation_assignment_type) VALUES ('Support', 'Manual') RETURNING id`,
	} {
		if err := db.Get(id, query); err != nil {
			t.Fatal(err)
		}
	}
	actor := umodels.User{ID: agent, FirstName: "Agent"}
	newConversation := func(status string) models.Conversation {
		t.Helper()
		var conv models.Conversation
		if err := db.Get(&conv, `INSERT INTO conversations (contact_id, inbox_id, status_id)
			VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE name = $3)) RETURNING id, uuid`, contact, inboxID, status); err != nil {
			t.Fatal(err)
		}
		return conv
	}
	// expect checks that exactly one webhook of the event was sent, ignoring the activity messages each change adds.
	expect := func(t *testing.T, event wmodels.WebhookEvent, uuid string, want map[string]any) {
		t.Helper()
		var found []sentWebhook
		for _, sent := range webhooks.take() {
			if sent.event == event {
				found = append(found, sent)
			}
		}
		if len(found) != 1 {
			t.Fatalf("%s sent %d times, want 1", event, len(found))
		}
		data := found[0].data
		if conv, ok := data["conversation"].(models.Conversation); !ok || conv.UUID != uuid || data["conversation_uuid"] != uuid {
			t.Fatalf("%s has the wrong conversation: %+v", event, data)
		}
		for key, value := range want {
			if fmt.Sprint(data[key]) != fmt.Sprint(value) {
				t.Fatalf("%s %s = %v, want %v", event, key, data[key], value)
			}
		}
	}
	expectNone := func(t *testing.T, event wmodels.WebhookEvent) {
		t.Helper()
		for _, sent := range webhooks.take() {
			if sent.event == event {
				t.Fatalf("unexpected %s", event)
			}
		}
	}

	t.Run("reopen sends the status it left", func(t *testing.T) {
		conv := newConversation("Resolved")
		for _, wantReopened := range []bool{true, false} {
			reopened, err := m.ReOpenConversation(conv.UUID, umodels.User{ID: system})
			if err != nil || reopened != wantReopened {
				t.Fatalf("reopened = %v, %v", reopened, err)
			}
			if wantReopened {
				expect(t, wmodels.EventConversationStatusChanged, conv.UUID, map[string]any{"previous_status": "Resolved", "new_status": "Open", "actor_id": system})
			} else {
				expectNone(t, wmodels.EventConversationStatusChanged)
			}
		}
	})

	t.Run("resolving and reopening are kept for reports", func(t *testing.T) {
		type event struct {
			Type            string `db:"type"`
			UserID          *int   `db:"user_id"`
			IsFirst         bool   `db:"is_first"`
			Seconds         *int   `db:"seconds"`
			BusinessSeconds *int   `db:"business_seconds"`
		}
		conv := newConversation("Open")
		db.MustExec(`UPDATE conversations SET created_at = NOW() - interval '2 hours' WHERE id = $1`, conv.ID)
		for _, status := range []string{"Resolved", "Closed", "Open", "Resolved"} {
			require.NoError(t, m.UpdateConversationStatus(conv.UUID, 0 /** statusID **/, status, "" /** snoozeDur **/, actor))
		}
		webhooks.take()
		var events []event
		require.NoError(t, db.Select(&events, `SELECT type, user_id, is_first, seconds, business_seconds FROM conversation_events WHERE conversation_id = $1 ORDER BY id`, conv.ID))
		// Closing a resolved conversation is not a second resolution.
		require.Len(t, events, 3)
		require.Equal(t, []string{"resolved", "reopened", "resolved"}, []string{events[0].Type, events[1].Type, events[2].Type})
		require.Equal(t, agent, *events[0].UserID)
		require.True(t, events[0].IsFirst)
		require.InDelta(t, 7200, *events[0].Seconds, 5)
		require.InDelta(t, 3600, *events[0].BusinessSeconds, 5)
		require.False(t, events[2].IsFirst)
		require.InDelta(t, 7200, *events[2].Seconds, 5)

		// Snoozing a resolved conversation reopens it and starts a pause.
		require.NoError(t, m.UpdateConversationStatus(conv.UUID, 0 /** statusID **/, models.StatusSnoozed, "1h" /** snoozeDur **/, actor))
		webhooks.take()
		var types []string
		require.NoError(t, db.Select(&types, `SELECT type FROM conversation_events WHERE conversation_id = $1 ORDER BY id`, conv.ID))
		require.Equal(t, []string{"resolved", "reopened", "resolved", "reopened", "paused"}, types)
	})

	t.Run("each new owner is kept for reports", func(t *testing.T) {
		conv := newConversation("Open")
		var second int
		require.NoError(t, db.Get(&second, `INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'second-owner@example.com', 'Second', '') RETURNING id`))
		db.MustExec(`UPDATE conversations SET created_at = NOW() - interval '1 hour', assigned_user_id = NULL WHERE id = $1`, conv.ID)
		db.MustExec(`DELETE FROM conversation_events WHERE conversation_id = $1`, conv.ID)
		for _, assignee := range []int{agent, agent} {
			require.NoError(t, m.UpdateConversationUserAssignee(conv.UUID, assignee, actor))
		}
		// Assigning someone else would also send them a notification.
		require.NoError(t, m.UpdateConversationUserAssignee(conv.UUID, second, umodels.User{ID: second, FirstName: "Second"}))
		require.NoError(t, m.RemoveConversationAssignee(conv.UUID, models.AssigneeTypeUser, actor))
		webhooks.take()
		var events []struct {
			UserID  null.Int `db:"user_id"`
			ActorID int      `db:"actor_id"`
			IsFirst bool     `db:"is_first"`
			Seconds null.Int `db:"seconds"`
		}
		require.NoError(t, db.Select(&events, `SELECT user_id, actor_id, is_first, seconds FROM conversation_events WHERE conversation_id = $1 AND type = 'assigned' ORDER BY id`, conv.ID))
		// Assigning the same agent again changes nothing.
		require.Len(t, events, 3)
		require.Equal(t, []null.Int{null.IntFrom(agent), null.IntFrom(second), {}}, []null.Int{events[0].UserID, events[1].UserID, events[2].UserID})
		require.Equal(t, actor.ID, events[0].ActorID)
		require.True(t, events[0].IsFirst)
		require.InDelta(t, 3600, events[0].Seconds.Int, 5)
		require.False(t, events[1].IsFirst || events[1].Seconds.Valid)
	})

	t.Run("only waits an agent ended count as reply times", func(t *testing.T) {
		conv := newConversation("Open")
		var assistant int
		require.NoError(t, db.Get(&assistant, `INSERT INTO users (type, first_name, last_name) VALUES ('ai_assistant', 'Nova', '') RETURNING id`))
		now := time.Now()
		wait := null.TimeFrom(now.Add(-10 * time.Minute))
		m.recordReplyEvent(models.Message{ConversationID: conv.ID, SenderID: assistant, CreatedAt: now}, wait, 0 /** teamID **/)
		m.recordReplyEvent(models.Message{ConversationID: conv.ID, SenderID: agent, CreatedAt: now, Meta: json.RawMessage(`{"is_automated": true}`)}, wait, 0 /** teamID **/)
		m.recordReplyEvent(models.Message{ConversationID: conv.ID, SenderID: agent, CreatedAt: now}, wait, 0 /** teamID **/)
		m.recordReplyEvent(models.Message{ConversationID: conv.ID, SenderID: agent, CreatedAt: now.Add(time.Minute)}, null.Time{}, 0 /** teamID **/)
		var seconds []null.Int
		require.NoError(t, db.Select(&seconds, `SELECT seconds FROM conversation_events WHERE conversation_id = $1 AND type = 'replied' ORDER BY id`, conv.ID))
		require.Equal(t, []null.Int{null.IntFrom(600), {}}, seconds)
	})

	t.Run("the first reply is the first one a customer waited for", func(t *testing.T) {
		conv := newConversation("Open")
		now := time.Now()
		reply := func(at time.Time, waitStartedAt null.Time) {
			m.recordReplyEvent(models.Message{ConversationID: conv.ID, SenderID: agent, CreatedAt: at}, waitStartedAt, 0 /** teamID **/)
		}
		reply(now.Add(-time.Hour), null.Time{})
		reply(now, null.TimeFrom(now.Add(-10*time.Minute)))
		reply(now.Add(time.Minute), null.TimeFrom(now))
		var isFirst []bool
		require.NoError(t, db.Select(&isFirst, `SELECT is_first FROM conversation_events WHERE conversation_id = $1 AND type = 'replied' ORDER BY id`, conv.ID))
		require.Equal(t, []bool{false, true, false}, isFirst)
	})

	t.Run("only an expired snooze sends a status change", func(t *testing.T) {
		expired, waiting := newConversation("Snoozed"), newConversation("Snoozed")
		db.MustExec(`UPDATE conversations SET snoozed_until = NOW() - interval '1 minute' WHERE id = $1`, expired.ID)
		db.MustExec(`UPDATE conversations SET snoozed_until = NOW() + interval '1 hour' WHERE id = $1`, waiting.ID)
		m.unsnoozeAll(t.Context())
		expect(t, wmodels.EventConversationStatusChanged, expired.UUID, map[string]any{"previous_status": "Snoozed", "new_status": "Open", "actor_id": system})
		m.unsnoozeAll(t.Context())
		expectNone(t, wmodels.EventConversationStatusChanged)
	})

	t.Run("campaign replies announce the selected team once", func(t *testing.T) {
		for _, teamID := range []int{team, 0} {
			snapshot, err := json.Marshal(proactive.Snapshot{SenderID: agent, TeamID: teamID, Message: "Hello"})
			require.NoError(t, err)
			delivery := proactive.Delivery{InboxID: inboxID, Snapshot: snapshot}
			require.NoError(t, db.Get(&delivery, `INSERT INTO widget_campaign_deliveries
				(campaign_id, inbox_id, browser_key, session_key, snapshot)
				VALUES (gen_random_uuid(), $1, gen_random_uuid(), gen_random_uuid(), $2)
				RETURNING id, campaign_id`, inboxID, string(snapshot)))
			reply := func() models.Message {
				msg, err := m.CreateProactiveConversation(delivery, contact, "Hi", nil /** attrs **/, map[string]any{"campaign_id": delivery.CampaignID}, 0 /** maxConversations **/, time.Hour)
				require.NoError(t, err)
				return msg
			}
			first := reply()
			if teamID > 0 {
				expect(t, wmodels.EventConversationTeamAssigned, first.ConversationUUID, map[string]any{"assigned_team_id": teamID, "actor_id": system})
			} else {
				expectNone(t, wmodels.EventConversationTeamAssigned)
			}
			require.Equal(t, first.ConversationUUID, reply().ConversationUUID)
			expectNone(t, wmodels.EventConversationTeamAssigned)
		}
	})

	t.Run("team assignment has its own event", func(t *testing.T) {
		conv := newConversation("Open")
		if err := m.UpdateConversationTeamAssignee(conv.UUID, team, actor); err != nil {
			t.Fatal(err)
		}
		for _, sent := range webhooks.sent {
			if sent.event == wmodels.EventConversationAssigned {
				t.Fatal("team assignment sent the agent assignment event")
			}
		}
		expect(t, wmodels.EventConversationTeamAssigned, conv.UUID, map[string]any{"assigned_team_id": team, "actor_id": agent})
		if err := m.UpdateConversationTeamAssignee(conv.UUID, team, actor); err != nil {
			t.Fatal(err)
		}
		expectNone(t, wmodels.EventConversationTeamAssigned)
		for _, wantSent := range []bool{true, false} {
			if err := m.RemoveConversationAssignee(conv.UUID, models.AssigneeTypeTeam, actor); err != nil {
				t.Fatal(err)
			}
			if wantSent {
				expect(t, wmodels.EventConversationTeamUnassigned, conv.UUID, map[string]any{"actor_id": agent})
			} else {
				expectNone(t, wmodels.EventConversationTeamUnassigned)
			}
		}
	})

	t.Run("priority", func(t *testing.T) {
		conv := newConversation("Open")
		if err := m.UpdateConversationPriority(conv.UUID, 0 /** priorityID **/, "High", actor); err != nil {
			t.Fatal(err)
		}
		expect(t, wmodels.EventConversationPriorityChanged, conv.UUID, map[string]any{"new_priority": "High", "actor_id": agent})
		if err := m.UpdateConversationPriority(conv.UUID, 0 /** priorityID **/, "High", actor); err != nil {
			t.Fatal(err)
		}
		expectNone(t, wmodels.EventConversationPriorityChanged)
	})

	t.Run("custom attributes", func(t *testing.T) {
		conv := newConversation("Open")
		attributes := map[string]any{"plan": "pro", "seats": 3}
		if err := m.UpdateConversationCustomAttributes(conv.UUID, attributes, actor); err != nil {
			t.Fatal(err)
		}
		expect(t, wmodels.EventConversationAttributesChanged, conv.UUID, map[string]any{"custom_attributes": attributes, "actor_id": agent})
		if err := m.UpdateConversationCustomAttributes(conv.UUID, attributes, actor); err != nil {
			t.Fatal(err)
		}
		expectNone(t, wmodels.EventConversationAttributesChanged)
		for _, wantSent := range []bool{true, false} {
			if err := m.MergeConversationCustomAttributes(conv.UUID, map[string]any{"plan": nil}, actor); err != nil {
				t.Fatal(err)
			}
			if wantSent {
				expect(t, wmodels.EventConversationAttributesChanged, conv.UUID, map[string]any{"custom_attributes": json.RawMessage(`{"seats": 3}`), "actor_id": agent})
			} else {
				expectNone(t, wmodels.EventConversationAttributesChanged)
			}
		}
	})

	t.Run("custom attributes changed by a rule", func(t *testing.T) {
		attributes, err := customAttribute.New(customAttribute.Opts{DB: db, Lo: &lo, I18n: lang})
		if err != nil {
			t.Fatal(err)
		}
		m.customAttributeStore = attributes
		conv := newConversation("Open")
		conv.ContactID = contact
		for _, tt := range []struct {
			appliesTo, set, remove string
			event                  wmodels.WebhookEvent
		}{
			{"conversation", amodels.ActionSetConversationAttribute, amodels.ActionRemoveConversationAttribute, wmodels.EventConversationAttributesChanged},
			{"contact", amodels.ActionSetContactAttribute, amodels.ActionRemoveContactAttribute, wmodels.EventContactAttributesChanged},
		} {
			var id int
			if err := db.Get(&id, `INSERT INTO custom_attribute_definitions (name, description, applies_to, key, data_type, regex, regex_hint) VALUES ('Plan', '', $1, 'plan', 'text', '', '') RETURNING id`, tt.appliesTo); err != nil {
				t.Fatal(err)
			}
			set := amodels.RuleAction{Type: tt.set, Value: []string{fmt.Sprint(id), "pro"}}
			remove := amodels.RuleAction{Type: tt.remove, Value: []string{fmt.Sprint(id)}}
			for i, action := range []amodels.RuleAction{set, set, remove, remove} {
				if err := m.applyCustomAttributeAction(action, conv, actor); err != nil {
					t.Fatal(err)
				}
				var count int
				for _, sent := range webhooks.take() {
					if sent.event == tt.event {
						count++
					}
				}
				if want := 1 - i%2; count != want {
					t.Fatalf("%s number %d sent %d webhooks, want %d", action.Type, i+1, count, want)
				}
			}
		}
	})

	t.Run("sla applied, sla breached and ai handoff", func(t *testing.T) {
		conv := newConversation("Open")
		if err := m.ApplySLA(conv, 4 /** policyID **/, actor); err != nil {
			t.Fatal(err)
		}
		expect(t, wmodels.EventSLAApplied, conv.UUID, map[string]any{"sla_policy_id": 4, "sla_policy_name": "Premium", "actor_id": agent})
		m.SendSLABreachedWebhook(conv.ID, slaModels.Breach{SLAPolicyID: 4, Metric: "resolution"})
		expect(t, wmodels.EventSLABreached, conv.UUID, map[string]any{"sla_policy_id": 4, "metric": "resolution"})
		m.SendAIHandedOffWebhook(conv.UUID, 7 /** assistantID **/, "Nova", "Asked for a person", agent)
		expect(t, wmodels.EventAIHandedOff, conv.UUID, map[string]any{"assistant_id": 7, "assistant_name": "Nova", "reason": "Asked for a person"})
	})

	t.Run("deleted private note", func(t *testing.T) {
		conv := newConversation("Open")
		var note string
		if err := db.Get(&note, `INSERT INTO conversation_messages (type, status, conversation_id, sender_id, sender_type, content, text_content, content_type, private)
			VALUES ('outgoing', 'sent', $1, $2, 'agent', 'Internal', 'Internal', 'text', true) RETURNING uuid`, conv.ID, agent); err != nil {
			t.Fatal(err)
		}
		if _, err := m.DeletePrivateMessage(conv.UUID, note, 0 /** senderID **/); err != nil {
			t.Fatal(err)
		}
		sent := webhooks.take()
		if len(sent) != 1 || sent[0].event != wmodels.EventMessageDeleted || sent[0].message.UUID != note || sent[0].message.ConversationUUID != conv.UUID {
			t.Fatalf("webhooks = %+v, want one message.deleted", sent)
		}
		if sent[0].message.Content == "Internal" || sent[0].message.TextContent == "Internal" {
			t.Fatal("message.deleted sent the deleted text")
		}
		if _, err := m.DeletePrivateMessage(conv.UUID, note, 0 /** senderID **/); err == nil {
			t.Fatal("deleted the same note twice")
		}
		expectNone(t, wmodels.EventMessageDeleted)
	})
}

func TestWhatsAppStatusWebhooks(t *testing.T) {
	db := testutil.NewDB(t, "whatsapp_status_webhooks")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	webhooks := &webhookRecorder{}
	m := &Manager{db: db, lo: &lo, i18n: testutil.NewI18n(t), webhookStore: webhooks, wsHub: ws.NewHub(&lo, nil /** userStore **/)}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`WITH contact AS (
			INSERT INTO users (type, first_name, last_name) VALUES ('contact', 'Customer', '') RETURNING id
		), inb AS (
			INSERT INTO inboxes (name, channel, config) VALUES ('WhatsApp', 'whatsapp', '{}') RETURNING id
		), conv AS (
			INSERT INTO conversations (contact_id, inbox_id, status_id)
			SELECT contact.id, inb.id, (SELECT id FROM conversation_statuses LIMIT 1) FROM contact, inb RETURNING id, contact_id
		)
		INSERT INTO conversation_messages (type, status, conversation_id, sender_id, sender_type, content, text_content, content_type, source_id)
		SELECT 'outgoing', 'sent', id, contact_id, 'agent', 'Hello', 'Hello', 'text', 'wamid.1' FROM conv`)
	t.Run("duplicate receipt waits for the first update", func(t *testing.T) {
		tx, err := db.Beginx()
		require.NoError(t, err)
		defer tx.Rollback()
		args := []any{"wamid.1", WhatsAppStatusSent, `{"provider_status":"sent"}`, "" /** wabaID **/, "" /** phoneNumberID **/}
		_, err = tx.Stmtx(m.q.ApplyWhatsAppMessageStatus).Exec(args...)
		require.NoError(t, err)

		var receipt struct {
			models.Message
			Changed bool `db:"changed"`
		}
		done := make(chan error, 1)
		go func() {
			done <- m.q.ApplyWhatsAppMessageStatus.Get(&receipt, args...)
		}()
		require.Eventually(t, func() bool {
			var waiting bool
			err := db.Get(&waiting, `SELECT EXISTS (
				SELECT 1 FROM pg_stat_activity WHERE datname = current_database()
				AND wait_event_type = 'Lock' AND query LIKE '%UPDATE conversation_messages%'
			)`)
			return err == nil && waiting
		}, 5*time.Second, 10*time.Millisecond)
		require.NoError(t, tx.Commit())
		require.NoError(t, <-done)
		require.False(t, receipt.Changed)
	})

	at := time.Now().Truncate(time.Second)
	for _, tt := range []struct {
		name   string
		status string
		want   int
	}{
		{"delivered", WhatsAppStatusDelivered, 1},
		{"delivered repeated", WhatsAppStatusDelivered, 0},
		{"read", WhatsAppStatusRead, 1},
		{"delivered after read", WhatsAppStatusDelivered, 0},
		{"failed", WhatsAppStatusFailed, 1},
		{"read after failed", WhatsAppStatusRead, 0},
	} {
		if _, err := m.ApplyWhatsAppMessageStatus(whatsapp.ParsedStatus{MessageID: "wamid.1", Status: tt.status, Timestamp: at}); err != nil {
			t.Fatal(err)
		}
		sent := webhooks.take()
		if len(sent) != tt.want || (tt.want == 1 && sent[0].event != wmodels.EventMessageUpdated) {
			t.Fatalf("%s sent %+v, want %d message.updated", tt.name, sent, tt.want)
		}
		if tt.want == 1 && !strings.Contains(string(sent[0].message.Meta), `"provider": "whatsapp"`) {
			t.Fatalf("%s sent no provider: %s", tt.name, sent[0].message.Meta)
		}
	}
}

func TestConversationCustomAttributesMergeAndReplace(t *testing.T) {
	m, conv, actor := automationActionFixture(t, "update_conversation_attributes")
	saved := func() string {
		fresh, err := m.GetConversation(conv.ID, "" /** uuid **/, "" /** refNum **/)
		require.NoError(t, err)
		return string(fresh.CustomAttributes)
	}
	require.NoError(t, m.MergeConversationCustomAttributes(conv.UUID, map[string]any{"plan": "basic", "paid": false}, actor))
	require.NoError(t, m.MergeConversationCustomAttributes(conv.UUID, map[string]any{"plan": nil}, actor))
	assert.JSONEq(t, `{"keep":"untouched","paid":false}`, saved())
	require.NoError(t, m.UpdateConversationCustomAttributes(conv.UUID, map[string]any{"plan": "pro"}, actor))
	assert.JSONEq(t, `{"plan":"pro"}`, saved())
}
