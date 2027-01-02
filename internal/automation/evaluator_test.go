package automation

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/automation/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

// mockConversationStore tracks all ApplyAction calls for verification
type mockConversationStore struct {
	mock.Mock
	appliedActions []models.RuleAction
	callCount      int
}

func (m *mockConversationStore) ApplyAction(action models.RuleAction, conversation cmodels.Conversation, user umodels.User) error {
	m.callCount++
	m.appliedActions = append(m.appliedActions, action)
	args := m.Called(action, conversation, user)
	return args.Error(0)
}

func (m *mockConversationStore) GetConversation(teamID int, uuid, refNum string) (cmodels.Conversation, error) {
	args := m.Called(teamID, uuid, refNum)
	return args.Get(0).(cmodels.Conversation), args.Error(1)
}

func (m *mockConversationStore) GetConversationsCreatedAfter(t time.Time, afterID, limit int) ([]cmodels.ConversationRef, error) {
	args := m.Called(t, afterID, limit)
	return args.Get(0).([]cmodels.ConversationRef), args.Error(1)
}

func TestAdditionalConversationConditions(t *testing.T) {
	engine := createTestEngine(new(mockConversationStore))
	conv := createTestConversation(func(c *cmodels.Conversation) {
		c.InboxChannel = "whatsapp"
		c.StatusCategory = null.StringFrom("open")
		// A private note follows the last public message from the contact.
		c.LastMessageSender = null.StringFrom("agent")
		c.LastInteractionSender = null.StringFrom("contact")
		c.WaitingSince = null.TimeFrom(time.Now().Add(-90 * time.Minute))
		c.LastMessageAt = null.TimeFrom(time.Now().Add(-30 * time.Minute))
		c.LastInteractionAt = null.TimeFrom(time.Now().Add(-26 * time.Hour))
		c.LastIncomingAt = c.LastInteractionAt
		c.SLAPolicyID = null.IntFrom(7)
		c.SLABreached = true
		c.NextSLADeadlineAt = null.TimeFrom(time.Now().Add(30 * time.Minute))
		c.CSATRating = null.IntFrom(1)
		c.CSATFeedback = null.StringFrom("Needs help")
		c.CSATRespondedAt = null.TimeFrom(time.Now())
		c.Contact.Country = null.StringFrom("JP")
		c.Contact.ExternalUserID = null.StringFrom("customer-123")
		c.Contact.PhoneNumber = null.StringFrom("9876543210")
		c.Contact.Type = "contact"
	})
	data, err := os.ReadFile("testdata/conditions.json")
	require.NoError(t, err)
	var conditions []models.RuleDetail
	require.NoError(t, json.Unmarshal(data, &conditions))
	require.NotEmpty(t, conditions)
	engine.SetBusinessHoursChecker(func(int, time.Time) (bool, error) { return false, nil })
	for _, condition := range conditions {
		t.Run(condition.Field, func(t *testing.T) {
			assert.True(t, engine.evaluateRule(condition, conv, nil /** previousValues **/))
		})
	}

	for _, condition := range []models.RuleDetail{
		{Field: models.ConversationChannel, Operator: models.RuleOperatorEquals, Value: "email"},
		{Field: models.ConversationHoursWaiting, Operator: models.RuleOperatorGreaterThan, Value: "2"},
		{Field: models.ConversationHoursUntilSLADeadline, Operator: models.RuleOperatorLessThan, Value: "0"},
	} {
		assert.False(t, engine.evaluateRule(condition, conv, nil /** previousValues **/), condition.Field)
	}
	assert.True(t, engine.evaluateRule(models.RuleDetail{Field: models.ConversationCSATRating, Operator: models.RuleOperatorEquals, Value: "1"}, conv, nil /** previousValues **/))
	for _, field := range []string{models.ConversationHoursWaiting, models.ConversationHoursSinceLastMessage,
		models.ConversationHoursSinceLastIncoming, models.ConversationHoursSinceLastActivity,
		models.ConversationHoursUntilSLADeadline, models.ConversationCSATRating} {
		t.Run(field+"/unset", func(t *testing.T) {
			empty := cmodels.Conversation{}
			assert.True(t, engine.evaluateRule(models.RuleDetail{Field: field, Operator: models.RuleOperatorNotSet}, empty, nil))
			assert.False(t, engine.evaluateRule(models.RuleDetail{Field: field, Operator: models.RuleOperatorSet}, empty, nil))
			assert.False(t, engine.evaluateRule(models.RuleDetail{Field: field, Operator: models.RuleOperatorLessThan, Value: "5"}, empty, nil))
		})
	}
	conv.CSATRespondedAt = null.Time{}
	assert.False(t, engine.evaluateRule(models.RuleDetail{Field: models.ConversationCSATRating, Operator: models.RuleOperatorSet}, conv, nil))
	conv.CSATRespondedAt = null.TimeFrom(time.Now())
	conv.CSATRating = null.IntFrom(0)
	assert.False(t, engine.evaluateRule(models.RuleDetail{Field: models.ConversationCSATRating, Operator: models.RuleOperatorSet}, conv, nil))
	assert.False(t, engine.evaluateRule(models.RuleDetail{Field: models.ConversationCSATRating, Operator: models.RuleOperatorLessThan, Value: "3"}, conv, nil))
}

func TestContentIgnoresInternalMessages(t *testing.T) {
	engine := createTestEngine(new(mockConversationStore))
	conv := createTestConversation(func(c *cmodels.Conversation) {
		c.LastInteraction = null.StringFrom("I want a refund")
		c.LastMessage = null.StringFrom("Agent added tag billing")
	})
	condition := models.RuleDetail{Field: models.ConversationContent, Operator: models.RuleOperatorContains, Value: "refund"}
	assert.True(t, engine.evaluateRule(condition, conv, nil /** previousValues **/))
	condition.Value = "billing"
	assert.False(t, engine.evaluateRule(condition, conv, nil /** previousValues **/))
}

func TestHoursWaitingOnlyCountsOpenConversations(t *testing.T) {
	engine := createTestEngine(new(mockConversationStore))
	for category, waiting := range map[string]bool{"open": true, "waiting": false, "resolved": false} {
		conv := cmodels.Conversation{
			StatusCategory: null.StringFrom(category),
			WaitingSince:   null.TimeFrom(time.Now().Add(-5 * time.Hour)),
		}
		assert.Equal(t, waiting, engine.evaluateRule(models.RuleDetail{Field: models.ConversationHoursWaiting, Operator: models.RuleOperatorGreaterThan, Value: "4"}, conv, nil /** previousValues **/), category)
		assert.Equal(t, !waiting, engine.evaluateRule(models.RuleDetail{Field: models.ConversationHoursWaiting, Operator: models.RuleOperatorNotSet}, conv, nil /** previousValues **/), category)
	}
}

func TestDurationConditions(t *testing.T) {
	engine := createTestEngine(new(mockConversationStore))
	now := time.Now()
	past := null.TimeFrom(now.Add(-24*time.Hour - time.Second))
	conv := cmodels.Conversation{
		StatusCategory: null.StringFrom("open"), WaitingSince: past, LastInteractionAt: past, LastIncomingAt: past, LastMessageAt: past,
		NextSLADeadlineAt: null.TimeFrom(now.Add(24*time.Hour - time.Second)),
	}
	for _, field := range []string{models.ConversationHoursWaiting, models.ConversationHoursSinceLastMessage,
		models.ConversationHoursSinceLastIncoming, models.ConversationHoursSinceLastActivity, models.ConversationHoursUntilSLADeadline} {
		t.Run(field, func(t *testing.T) {
			countdown := field == models.ConversationHoursUntilSLADeadline
			for _, tc := range []struct {
				operator, value string
				want            bool
			}{
				{models.RuleOperatorEquals, "24", true},
				{models.RuleOperatorNotEqual, "24", false},
				{models.RuleOperatorEquals, "23", false},
				{models.RuleOperatorEquals, "25", false},
				{models.RuleOperatorEquals, "23.5", !countdown},
				{models.RuleOperatorEquals, "24.5", countdown},
				{models.RuleOperatorNotEqual, "25", true},
				{models.RuleOperatorGreaterThan, "24", !countdown},
				{models.RuleOperatorLessThan, "24", countdown},
				{models.RuleOperatorNotEqual, "NaN", false},
			} {
				rule := models.RuleDetail{Field: field, Operator: tc.operator, Value: tc.value}
				assert.Equal(t, tc.want, engine.evaluateRule(rule, conv, nil /** previousValues **/), "%s %s", tc.operator, tc.value)
			}
		})
	}
}

func TestDurationValues(t *testing.T) {
	engine := createTestEngine(new(mockConversationStore))
	ago := func(d time.Duration) null.Time { return null.TimeFrom(time.Now().Add(-d)) }
	elapsed := 2*time.Hour + 20*time.Minute
	conv := cmodels.Conversation{
		StatusCategory: null.StringFrom("open"), CreatedAt: time.Now().Add(-elapsed),
		FirstReplyAt: ago(elapsed), LastReplyAt: ago(elapsed), ResolvedAt: ago(elapsed), LastResolvedAt: ago(elapsed),
		WaitingSince: ago(elapsed), LastInteractionAt: ago(elapsed), LastIncomingAt: ago(elapsed), LastMessageAt: ago(elapsed),
	}
	rounded := []string{models.ConversationHoursSinceCreated, models.ConversationHoursSinceFirstReply, models.ConversationHoursSinceLastReply,
		models.ConversationHoursSinceResolved, models.ConversationHoursSinceLastResolved}
	exact := []string{models.ConversationHoursWaiting, models.ConversationHoursSinceLastMessage,
		models.ConversationHoursSinceLastIncoming, models.ConversationHoursSinceLastActivity}
	for _, field := range slices.Concat(rounded, exact) {
		for _, tc := range []struct {
			operator, value string
			want            bool
		}{
			{models.RuleOperatorGreaterThan, "23m", true},
			{models.RuleOperatorGreaterThan, "2h19m", true},
			{models.RuleOperatorGreaterThan, "2h21m", false},
			{models.RuleOperatorLessThan, "2h21m", true},
			{models.RuleOperatorLessThan, " 150m ", true},
			{models.RuleOperatorEquals, "2h", true},
			{models.RuleOperatorEquals, "1h", false},
			{models.RuleOperatorNotEqual, "1h", true},
			{models.RuleOperatorGreaterThan, "soon", false},
			{models.RuleOperatorGreaterThan, "1", true},
			{models.RuleOperatorLessThan, "3", true},
			{models.RuleOperatorEquals, "2", true},
			// Older fields round 2h20m down to 2 hours before comparing a plain number.
			{models.RuleOperatorGreaterThan, "2", slices.Contains(exact, field)},
		} {
			rule := models.RuleDetail{Field: field, Operator: tc.operator, Value: tc.value}
			assert.Equal(t, tc.want, engine.evaluateRule(rule, conv, nil /** previousValues **/), "%s %s %q", field, tc.operator, tc.value)
		}
		if field != models.ConversationHoursSinceCreated {
			rule := models.RuleDetail{Field: field, Operator: models.RuleOperatorLessThan, Value: "23m"}
			assert.False(t, engine.evaluateRule(rule, cmodels.Conversation{}, nil /** previousValues **/), field)
		}
	}

	conv.NextSLADeadlineAt = ago(time.Hour)
	overdue := models.RuleDetail{Field: models.ConversationHoursUntilSLADeadline, Operator: models.RuleOperatorLessThan, Value: "-30m"}
	assert.True(t, engine.evaluateRule(overdue, conv, nil /** previousValues **/))
	overdue.Value = "-1h30m"
	assert.False(t, engine.evaluateRule(overdue, conv, nil /** previousValues **/))
}

func TestAutomationTagConditions(t *testing.T) {
	engine := createTestEngine(new(mockConversationStore))
	for _, tc := range []struct {
		name, tags, operator, value string
		want                        bool
	}{
		{"any match", `["billing","vip"]`, models.RuleOperatorContains, `["refund","vip"]`, true},
		{"whole names", `["billing"]`, models.RuleOperatorContains, `["bill"]`, false},
		{"comma in name", `["billing,refund"]`, models.RuleOperatorContains, `["billing,refund"]`, true},
		{"comma is not a separator", `["billing,refund"]`, models.RuleOperatorContains, `["billing","refund"]`, false},
		{"duplicates", `["vip","vip"]`, models.RuleOperatorContains, `["vip","vip"]`, true},
		{"none match", `["billing"]`, models.RuleOperatorNotContains, `["vip","refund"]`, true},
		{"one disallowed", `["billing","vip"]`, models.RuleOperatorNotContains, `["vip","refund"]`, false},
		{"empty tags", `[]`, models.RuleOperatorNotContains, `["vip"]`, true},
		{"empty selection", `["vip"]`, models.RuleOperatorNotContains, `[]`, false},
		{"invalid selection", `["vip"]`, models.RuleOperatorContains, `vip`, false},
		{"is set", `["vip"]`, models.RuleOperatorSet, "", true},
		{"is not set", `[]`, models.RuleOperatorNotSet, "", true},
		{"malformed data", `{}`, models.RuleOperatorNotSet, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conv := cmodels.Conversation{Tags: null.JSONFrom([]byte(tc.tags))}
			assert.Equal(t, tc.want, engine.evaluateRule(models.RuleDetail{Field: models.ConversationTags, Operator: tc.operator, Value: tc.value}, conv, nil))
		})
	}
}

func TestConversationAttributeConditions(t *testing.T) {
	engine := createTestEngine(new(mockConversationStore))
	conv := cmodels.Conversation{
		CustomAttributes: json.RawMessage(`{"plan":"conversation","score":1.5,"enabled":false,"zero":0,"date":"2026-10-25","empty":null}`),
		Contact:          cmodels.ConversationContact{CustomAttributes: json.RawMessage(`{"plan":"contact"}`)},
	}
	for _, tc := range []struct {
		field, operator, value string
		want                   bool
	}{
		{"plan", models.RuleOperatorEquals, "conversation", true},
		{"plan", models.RuleOperatorEquals, "contact", false},
		{"score", models.RuleOperatorGreaterThan, "1.25", true},
		{"score", models.RuleOperatorEquals, "1.5", true},
		{"enabled", models.RuleOperatorEquals, "false", true},
		{"enabled", models.RuleOperatorSet, "", true},
		{"zero", models.RuleOperatorEquals, "0", true},
		{"zero", models.RuleOperatorSet, "", true},
		{"date", models.RuleOperatorGreaterThan, "2026-10-24", true},
		{"date", models.RuleOperatorLessThan, "2026-10-26", true},
		{"date", models.RuleOperatorGreaterThan, "2026-10-25", false},
		{"date", models.RuleOperatorGreaterThan, "bad date", false},
		{"empty", models.RuleOperatorNotSet, "", true},
		{"empty", models.RuleOperatorSet, "", false},
		{"missing", models.RuleOperatorLessThan, "10", false},
	} {
		t.Run(tc.field+"/"+tc.operator+"/"+tc.value, func(t *testing.T) {
			assert.Equal(t, tc.want, engine.evaluateRule(models.RuleDetail{Field: tc.field, FieldType: models.FieldTypeConversationCustomAttribute, Operator: tc.operator, Value: tc.value}, conv, nil))
		})
	}
}

func TestBusinessHoursConditionErrorsDoNotMatch(t *testing.T) {
	engine := createTestEngine(new(mockConversationStore))
	conv := cmodels.Conversation{AssignedTeamID: null.IntFrom(7)}
	condition := models.RuleDetail{Field: models.ConversationWithinBusinessHours, Operator: models.RuleOperatorEquals, Value: "false"}
	assert.False(t, engine.evaluateRule(condition, conv, nil))
	engine.SetBusinessHoursChecker(func(teamID int, at time.Time) (bool, error) {
		assert.Equal(t, 7, teamID)
		assert.WithinDuration(t, time.Now(), at, time.Second)
		return false, nil
	})
	assert.True(t, engine.evaluateRule(condition, conv, nil))
	engine.SetBusinessHoursChecker(func(int, time.Time) (bool, error) { return true, nil })
	assert.False(t, engine.evaluateRule(condition, conv, nil))
	engine.SetBusinessHoursChecker(func(int, time.Time) (bool, error) { return false, fmt.Errorf("missing schedule") })
	assert.False(t, engine.evaluateRule(condition, conv, nil))
}

func TestRuleComparisonRejectsInvalidNumbers(t *testing.T) {
	for _, value := range []string{"", "invalid", "NaN", "Inf", "-Inf"} {
		_, ok := compareRuleValues(value, "5")
		assert.False(t, ok, value)
		_, ok = compareRuleValues("5", value)
		assert.False(t, ok, value)
	}
}

// Test Helpers
func createTestEngine(store *mockConversationStore) *Engine {
	logger := logf.New(logf.Opts{Level: logf.DebugLevel})
	return &Engine{
		conversationStore: store,
		lo:                &logger,
	}
}

func createTestConversation(opts ...func(*cmodels.Conversation)) cmodels.Conversation {
	conv := cmodels.Conversation{
		ID:        1,
		UUID:      "test-uuid-123",
		CreatedAt: time.Now().Add(-2 * time.Hour),
		InboxID:   1,
		StatusID:  null.IntFrom(1),
		Contact: cmodels.ConversationContact{
			ID:        1,
			Email:     null.StringFrom("test@example.com"),
			FirstName: "Test",
			LastName:  "User",
		},
	}

	for _, opt := range opts {
		opt(&conv)
	}

	return conv
}

func createTestRule(groups []models.RuleGroup, actions []models.RuleAction, groupOp string) models.Rule {
	return models.Rule{
		Groups:        groups,
		Actions:       actions,
		GroupOperator: groupOp,
		ExecutionMode: models.ExecutionModeAll,
	}
}

// Test: Basic AND operator within a group - all conditions must pass
func TestEvaluateGroup_AND_AllTrue(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
		c.PriorityID = null.IntFrom(2)
	})

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{
				{
					LogicalOp: models.OperatorAnd,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
						{Field: models.ConversationPriority, Operator: models.RuleOperatorEquals, Value: "2", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			[]models.RuleAction{
				{Type: models.ActionSetStatus, Value: []string{"2"}},
			},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "ApplyAction should be called once")
	assert.Equal(t, models.ActionSetStatus, mockStore.appliedActions[0].Type)
}

// Test: AND operator short-circuit - stops on first false
func TestEvaluateGroup_AND_ShortCircuit(t *testing.T) {
	mockStore := new(mockConversationStore)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
		c.PriorityID = null.IntFrom(3) // Different from expected
	})

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{
				{
					LogicalOp: models.OperatorAnd,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
						{Field: models.ConversationPriority, Operator: models.RuleOperatorEquals, Value: "2", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			[]models.RuleAction{
				{Type: models.ActionSetStatus, Value: []string{"2"}},
			},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 0, mockStore.callCount, "ApplyAction should not be called when AND conditions fail")
}

// Test: OR operator - at least one condition must pass
func TestEvaluateGroup_OR_OnlyOneTrue(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
		c.PriorityID = null.IntFrom(3) // Different, but OR should still pass
	})

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
						{Field: models.ConversationPriority, Operator: models.RuleOperatorEquals, Value: "2", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			[]models.RuleAction{
				{Type: models.ActionAssignUser, Value: []string{"100"}},
			},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "ApplyAction should be called once for OR condition")
}

// Test: Two groups with AND group operator
func TestTwoGroups_AND_BothMustPass(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
		c.PriorityID = null.IntFrom(2)
		c.InboxID = 11
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
					},
				},
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationInbox, Operator: models.RuleOperatorEquals, Value: "11", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSendPrivateNote, Value: []string{"Both groups matched!"}},
			},
			GroupOperator: models.OperatorAnd,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "ApplyAction should be called when both groups pass")
}

// Test: Empty group handling
func TestEmptyGroup_Skipped(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
					},
				},
				{
					LogicalOp: models.OperatorOR,
					Rules:     []models.RuleDetail{}, // Empty group
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetPriority, Value: []string{"3"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "ApplyAction should be called, empty group is skipped")
}

func TestTwoGroups_Combinations(t *testing.T) {
	const match, miss, empty = "1", "9", ""
	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
	})
	group := func(statusID string) models.RuleGroup {
		if statusID == empty {
			return models.RuleGroup{LogicalOp: models.OperatorOR}
		}
		return models.RuleGroup{LogicalOp: models.OperatorOR, Rules: []models.RuleDetail{
			{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: statusID},
		}}
	}
	for _, tt := range []struct {
		operator, first, second string
		want                    int
	}{
		{models.OperatorOR, match, miss, 1},
		{models.OperatorOR, miss, match, 1},
		{models.OperatorOR, miss, miss, 0},
		{models.OperatorOR, empty, match, 1},
		{models.OperatorOR, empty, miss, 0},
		{models.OperatorAnd, match, match, 1},
		{models.OperatorAnd, match, miss, 0},
		{models.OperatorAnd, miss, match, 0},
		{models.OperatorAnd, match, empty, 1},
		{models.OperatorAnd, miss, empty, 0},
	} {
		store := new(mockConversationStore)
		store.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
		rule := createTestRule([]models.RuleGroup{group(tt.first), group(tt.second)}, []models.RuleAction{{Type: models.ActionSendCSAT}}, tt.operator)

		createTestEngine(store).evalConversationRules([]models.Rule{rule}, conversation, nil /** previousValues **/)

		assert.Equal(t, tt.want, store.callCount, "%s %q %q", tt.operator, tt.first, tt.second)
	}
}

func TestFailedActionDoesNotStopTheRest(t *testing.T) {
	store := new(mockConversationStore)
	store.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(assert.AnError)
	engine := createTestEngine(store)
	conversation := createTestConversation()
	isOpen := models.RuleDetail{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1"}
	rules := append(singleRule(isOpen), singleRule(isOpen)...)
	rules[0].Actions = []models.RuleAction{{Type: models.ActionSetPriority}, {Type: models.ActionAddTags}}
	rules[1].Actions = []models.RuleAction{{Type: models.ActionSendCSAT}}

	engine.evalConversationRules(rules, conversation, nil /** previousValues **/)

	var applied []string
	for _, action := range store.appliedActions {
		applied = append(applied, action.Type)
	}
	assert.Equal(t, []string{models.ActionSetPriority, models.ActionAddTags, models.ActionSendCSAT}, applied)
	assert.False(t, engine.isSuppressed(conversation.UUID))
}

// Test: First match execution mode
func TestExecutionMode_FirstMatch(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetStatus, Value: []string{"2"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeFirstMatch,
		},
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetPriority, Value: []string{"3"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeFirstMatch,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "Only first matching rule should execute in first_match mode")
	assert.Equal(t, models.ActionSetStatus, mockStore.appliedActions[0].Type)
}

// Test: All execution mode
func TestExecutionMode_All(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetStatus, Value: []string{"2"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetPriority, Value: []string{"3"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 2, mockStore.callCount, "All matching rules should execute in 'all' mode")
}

// Test: Null field handling with set/not set operators
func TestNullFields_SetNotSet(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.AssignedUserID = null.Int{} // Not set (null)
		c.StatusID = null.IntFrom(1)  // Set
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorAnd,
					Rules: []models.RuleDetail{
						{Field: models.ConversationAssignedUser, Operator: models.RuleOperatorNotSet, Value: "", FieldType: models.FieldTypeConversationField},
						{Field: models.ConversationStatus, Operator: models.RuleOperatorSet, Value: "", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionAssignUser, Value: []string{"100"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "Should handle null fields with set/not set operators")
}

// Test: Custom attributes - basic string comparison
func TestCustomAttributes_StringComparison(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	customAttrs := map[string]interface{}{
		"client_id": "YYYYYY",
		"region":    "US",
	}
	customJSON, _ := json.Marshal(customAttrs)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.Contact.CustomAttributes = customJSON
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorAnd,
					Rules: []models.RuleDetail{
						{Field: "client_id", Operator: models.RuleOperatorEquals, Value: "YYYYYY", FieldType: models.FieldTypeContactCustomAttribute},
						{Field: "region", Operator: models.RuleOperatorEquals, Value: "US", FieldType: models.FieldTypeContactCustomAttribute},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSendCSAT, Value: []string{"0"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "Custom attributes should be compared correctly")
	assert.Equal(t, models.ActionSendCSAT, mockStore.appliedActions[0].Type)
}

// Test: Custom attributes - missing field
func TestCustomAttributes_MissingField(t *testing.T) {
	mockStore := new(mockConversationStore)
	engine := createTestEngine(mockStore)

	customAttrs := map[string]interface{}{
		"client_id": "YYYYYY",
	}
	customJSON, _ := json.Marshal(customAttrs)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.Contact.CustomAttributes = customJSON
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: "non_existent_field", Operator: models.RuleOperatorEquals, Value: "test", FieldType: models.FieldTypeContactCustomAttribute},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetStatus, Value: []string{"2"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 0, mockStore.callCount, "Missing custom attribute should fail the rule")
}

func TestCustomAttributes_SetNotSet(t *testing.T) {
	tests := []struct {
		name      string
		attrs     json.RawMessage
		operator  string
		wantMatch bool
	}{
		{"missing field is not set", json.RawMessage(`{"client_id":"YYYYYY"}`), models.RuleOperatorNotSet, true},
		{"missing field is not set", json.RawMessage(`{"client_id":"YYYYYY"}`), models.RuleOperatorSet, false},
		{"empty value is not set", json.RawMessage(`{"plan":""}`), models.RuleOperatorNotSet, true},
		{"empty value is not set", json.RawMessage(`{"plan":""}`), models.RuleOperatorSet, false},
		{"contact with no attributes saved", nil, models.RuleOperatorNotSet, true},
		{"contact with no attributes saved", nil, models.RuleOperatorSet, false},
		{"filled value is set", json.RawMessage(`{"plan":"pro"}`), models.RuleOperatorNotSet, false},
		{"filled value is set", json.RawMessage(`{"plan":"pro"}`), models.RuleOperatorSet, true},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/"+tt.operator, func(t *testing.T) {
			mockStore := new(mockConversationStore)
			mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
			engine := createTestEngine(mockStore)
			conversation := createTestConversation(func(c *cmodels.Conversation) {
				c.Contact.CustomAttributes = tt.attrs
			})
			rules := []models.Rule{
				{
					Groups: []models.RuleGroup{
						{
							LogicalOp: models.OperatorAnd,
							Rules: []models.RuleDetail{
								{Field: "plan", Operator: tt.operator, FieldType: models.FieldTypeContactCustomAttribute},
							},
						},
					},
					Actions:       []models.RuleAction{{Type: models.ActionSetStatus, Value: []string{"2"}}},
					GroupOperator: models.OperatorAnd,
					ExecutionMode: models.ExecutionModeAll,
				},
			}

			engine.evalConversationRules(rules, conversation, nil)

			assert.Equal(t, tt.wantMatch, mockStore.callCount == 1)
		})
	}
}

// Test: Contains operator with multiple values
func TestContainsOperator_MultipleValues(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.Subject = null.StringFrom("Urgent: Need help with billing issue")
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationSubject, Operator: models.RuleOperatorContains, Value: "urgent, critical, emergency", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetPriority, Value: []string{"4"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "Contains operator should match with comma-separated values")
}

func TestContainsOperators_SkipBlankItems(t *testing.T) {
	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.Subject = null.StringFrom("Shipping question")
	})

	for _, tt := range []struct {
		operator string
		value    string
		want     int
	}{
		{models.RuleOperatorContains, "refund,invoice,", 0},
		{models.RuleOperatorContains, "refund, ,invoice", 0},
		{models.RuleOperatorContains, ",shipping", 1},
		{models.RuleOperatorNotContains, "refund,invoice,", 1},
		{models.RuleOperatorNotContains, ",shipping", 0},
		{models.RuleOperatorContains, " , ,", 0},
		{models.RuleOperatorNotContains, " , ,", 0},
	} {
		got := runSingleRule(t, conversation, models.RuleDetail{Field: models.ConversationSubject, Operator: tt.operator, Value: tt.value})
		assert.Equal(t, tt.want, got, "%s %q", tt.operator, tt.value)
	}
}

// Test: Not contains operator
func TestNotContainsOperator(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.Subject = null.StringFrom("Regular support request")
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationSubject, Operator: models.RuleOperatorNotContains, Value: "spam, test, ignore", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionAssignTeam, Value: []string{"1"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "Not contains operator should pass when values are not present")
}

// Test: Greater than and less than operators
func TestNumericComparisons(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.CreatedAt = time.Now().Add(-25 * time.Hour) // 25 hours ago
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationHoursSinceCreated, Operator: models.RuleOperatorGreaterThan, Value: "24", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetPriority, Value: []string{"4"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "Greater than operator should work with numeric comparisons")
}

// Test: Real-world CSAT automation
func TestRealWorld_CSATAutomation(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	customAttrs := map[string]interface{}{
		"client_id": "YYYYYY",
	}
	customJSON, _ := json.Marshal(customAttrs)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(5) // Resolved
		c.Contact.CustomAttributes = customJSON
	})

	// Simulating the SEND CSAT ON RESOLVE rule from the database
	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorAnd,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "5", FieldType: models.FieldTypeConversationField},
						{Field: "client_id", Operator: models.RuleOperatorEquals, Value: "YYYYYY", FieldType: models.FieldTypeContactCustomAttribute},
					},
				},
				{
					LogicalOp: models.OperatorAnd,
					Rules: []models.RuleDetail{
						{Field: "client_id", Operator: models.RuleOperatorEquals, Value: "XXXXXX", FieldType: models.FieldTypeContactCustomAttribute},
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "5", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSendCSAT, Value: []string{"0"}},
			},
			GroupOperator: models.OperatorOR, // Either group can match
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "CSAT should be sent when status is resolved and client_id matches")
	assert.Equal(t, models.ActionSendCSAT, mockStore.appliedActions[0].Type)
}

// Test: Real-world NEW TICKET automation
func TestRealWorld_NewTicketAutomation(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil).Times(2)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1) // New
	})

	// Simulating the NEW TICKET rule from the database
	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSendPrivateNote, Value: []string{"<p>New ticket!</p>"}},
				{Type: models.ActionSetSLA, Value: []string{"11"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 2, mockStore.callCount, "Both actions should be executed for new ticket")
	assert.Equal(t, models.ActionSendPrivateNote, mockStore.appliedActions[0].Type)
	assert.Equal(t, models.ActionSetSLA, mockStore.appliedActions[1].Type)
}

// Test: Case sensitivity for Contains/NotContains operators
func TestCaseSensitivity_ContainsOperators(t *testing.T) {
	testCases := []struct {
		name          string
		subject       string
		searchValue   string
		caseSensitive bool
		operator      string
		shouldMatch   bool
	}{
		{
			name:          "Contains case-sensitive: TEST != test",
			subject:       "This is a TEST message",
			searchValue:   "test",
			caseSensitive: true,
			operator:      models.RuleOperatorContains,
			shouldMatch:   false,
		},
		{
			name:          "Contains case-insensitive: TEST == test",
			subject:       "This is a TEST message",
			searchValue:   "test",
			caseSensitive: false,
			operator:      models.RuleOperatorContains,
			shouldMatch:   true,
		},
		{
			name:          "NotContains case-sensitive: TEST != test",
			subject:       "This is a TEST message",
			searchValue:   "test",
			caseSensitive: true,
			operator:      models.RuleOperatorNotContains,
			shouldMatch:   true,
		},
		{
			name:          "NotContains case-insensitive: TEST == test",
			subject:       "This is a TEST message",
			searchValue:   "test",
			caseSensitive: false,
			operator:      models.RuleOperatorNotContains,
			shouldMatch:   false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mockStore := new(mockConversationStore)
			if tc.shouldMatch {
				mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
			}
			engine := createTestEngine(mockStore)

			conversation := createTestConversation(func(c *cmodels.Conversation) {
				c.Subject = null.StringFrom(tc.subject)
			})

			rules := []models.Rule{
				{
					Groups: []models.RuleGroup{
						{
							LogicalOp: models.OperatorOR,
							Rules: []models.RuleDetail{
								{
									Field:              models.ConversationSubject,
									Operator:           tc.operator,
									Value:              tc.searchValue,
									FieldType:          models.FieldTypeConversationField,
									CaseSensitiveMatch: tc.caseSensitive,
								},
							},
						},
					},
					Actions: []models.RuleAction{
						{Type: models.ActionSetStatus, Value: []string{"2"}},
					},
					GroupOperator: models.OperatorOR,
					ExecutionMode: models.ExecutionModeAll,
				},
			}

			engine.evalConversationRules(rules, conversation, nil)

			if tc.shouldMatch {
				assert.Equal(t, 1, mockStore.callCount, "Expected action to be triggered")
			} else {
				assert.Equal(t, 0, mockStore.callCount, "Expected action NOT to be triggered")
			}
		})
	}
}

// Test: Case sensitivity for equals operator
func TestCaseSensitivity_Equals(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.Contact.Email = null.StringFrom("Test@Example.COM")
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{
							Field:              models.ContactEmail,
							Operator:           models.RuleOperatorEquals,
							Value:              "test@example.com",
							FieldType:          models.FieldTypeConversationField,
							CaseSensitiveMatch: false,
						},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionAssignUser, Value: []string{"100"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "Case insensitive comparison should match")
}

// Test: Invalid operator handling
func TestInvalidOperator(t *testing.T) {
	mockStore := new(mockConversationStore)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation()

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: "invalid_operator", Value: "1", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetStatus, Value: []string{"2"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 0, mockStore.callCount, "Invalid operator should not trigger action")
}

// Test: Contradictory conditions
func TestContradictoryConditions(t *testing.T) {
	mockStore := new(mockConversationStore)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorAnd,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "2", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetStatus, Value: []string{"3"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 0, mockStore.callCount, "Contradictory conditions should never match")
}

// Test: Tautology - always true condition
func TestTautologyCondition(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
						{Field: models.ConversationStatus, Operator: models.RuleOperatorNotEqual, Value: "1", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetPriority, Value: []string{"2"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "Tautology condition should always match")
}

// Test: Custom attribute type conversion
func TestCustomAttributeTypes(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	customAttrs := map[string]interface{}{
		"age":        25,         // int
		"score":      98.5,       // float64
		"is_premium": true,       // bool
		"name":       "TestUser", // string
	}
	customJSON, _ := json.Marshal(customAttrs)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.Contact.CustomAttributes = customJSON
	})

	t.Run("Integer comparison", func(t *testing.T) {
		rules := []models.Rule{
			{
				Groups: []models.RuleGroup{
					{
						LogicalOp: models.OperatorOR,
						Rules: []models.RuleDetail{
							{Field: "age", Operator: models.RuleOperatorEquals, Value: "25", FieldType: models.FieldTypeContactCustomAttribute},
						},
					},
				},
				Actions: []models.RuleAction{
					{Type: models.ActionSetStatus, Value: []string{"2"}},
				},
				GroupOperator: models.OperatorOR,
				ExecutionMode: models.ExecutionModeAll,
			},
		}
		mockStore.appliedActions = nil
		mockStore.callCount = 0
		engine.evalConversationRules(rules, conversation, nil)
		assert.Equal(t, 1, mockStore.callCount, "Integer custom attribute should be compared correctly")
	})

	t.Run("Float comparison", func(t *testing.T) {
		rules := []models.Rule{
			{
				Groups: []models.RuleGroup{
					{
						LogicalOp: models.OperatorOR,
						Rules: []models.RuleDetail{
							{Field: "score", Operator: models.RuleOperatorEquals, Value: "98.5", FieldType: models.FieldTypeContactCustomAttribute},
						},
					},
				},
				Actions: []models.RuleAction{
					{Type: models.ActionSetStatus, Value: []string{"2"}},
				},
				GroupOperator: models.OperatorOR,
				ExecutionMode: models.ExecutionModeAll,
			},
		}
		mockStore.appliedActions = nil
		mockStore.callCount = 0
		engine.evalConversationRules(rules, conversation, nil)
		assert.Equal(t, 1, mockStore.callCount, "Float custom attribute should retain its decimal value")
	})

	t.Run("Boolean comparison", func(t *testing.T) {
		rules := []models.Rule{
			{
				Groups: []models.RuleGroup{
					{
						LogicalOp: models.OperatorOR,
						Rules: []models.RuleDetail{
							{Field: "is_premium", Operator: models.RuleOperatorEquals, Value: "true", FieldType: models.FieldTypeContactCustomAttribute},
						},
					},
				},
				Actions: []models.RuleAction{
					{Type: models.ActionSetStatus, Value: []string{"2"}},
				},
				GroupOperator: models.OperatorOR,
				ExecutionMode: models.ExecutionModeAll,
			},
		}
		mockStore.appliedActions = nil
		mockStore.callCount = 0
		engine.evalConversationRules(rules, conversation, nil)
		assert.Equal(t, 1, mockStore.callCount, "Boolean custom attribute should be compared correctly")
	})
}

// Test: Hours since fields with null values
func TestHoursSinceFields_NullHandling(t *testing.T) {
	mockStore := new(mockConversationStore)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.ResolvedAt = null.Time{} // Not resolved yet
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationHoursSinceResolved, Operator: models.RuleOperatorGreaterThan, Value: "24", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSendCSAT, Value: []string{"0"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 0, mockStore.callCount, "Should not trigger action when time field is null")
}

// Test: Multiple actions per rule
func TestMultipleActions(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil).Times(4)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetStatus, Value: []string{"2"}},
				{Type: models.ActionSetPriority, Value: []string{"3"}},
				{Type: models.ActionAssignUser, Value: []string{"100"}},
				{Type: models.ActionSendPrivateNote, Value: []string{"Multiple actions triggered"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 4, mockStore.callCount, "All actions should be executed")
	assert.Equal(t, models.ActionSetStatus, mockStore.appliedActions[0].Type)
	assert.Equal(t, models.ActionSetPriority, mockStore.appliedActions[1].Type)
	assert.Equal(t, models.ActionAssignUser, mockStore.appliedActions[2].Type)
	assert.Equal(t, models.ActionSendPrivateNote, mockStore.appliedActions[3].Type)
}

// Test: evaluateFinalResult function
func TestEvaluateFinalResult(t *testing.T) {
	t.Run("AND operator - all true", func(t *testing.T) {
		result := evaluateFinalResult([]bool{true, true, true}, models.OperatorAnd)
		assert.True(t, result, "AND with all true should return true")
	})

	t.Run("AND operator - one false", func(t *testing.T) {
		result := evaluateFinalResult([]bool{true, false, true}, models.OperatorAnd)
		assert.False(t, result, "AND with one false should return false")
	})

	t.Run("OR operator - all false", func(t *testing.T) {
		result := evaluateFinalResult([]bool{false, false, false}, models.OperatorOR)
		assert.False(t, result, "OR with all false should return false")
	})

	t.Run("OR operator - one true", func(t *testing.T) {
		result := evaluateFinalResult([]bool{false, true, false}, models.OperatorOR)
		assert.True(t, result, "OR with one true should return true")
	})

	t.Run("Invalid operator", func(t *testing.T) {
		result := evaluateFinalResult([]bool{true, true}, "INVALID")
		assert.False(t, result, "Invalid operator should return false")
	})
}

// Test: Contains operator with text normalization
func TestContainsOperator_TextNormalization(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.LastInteraction = null.StringFrom("This   has    multiple     spaces")
	})

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationContent, Operator: models.RuleOperatorContains, Value: "has multiple spaces", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSetStatus, Value: []string{"2"}},
			},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "Contains should normalize whitespace and match")
}

// Test: Mock verification precision (The Mock Verifier's Gauntlet)
func TestMockVerificationPrecision(t *testing.T) {
	mockStore := new(mockConversationStore)

	expectedAction := models.RuleAction{
		Type:  models.ActionReply,
		Value: []string{"<p>Test reply automation!</p>"},
	}

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.Contact.Email = null.StringFrom("libredesk.io@gmail.com")
	})

	// Set up precise expectation
	mockStore.On("ApplyAction", expectedAction, conversation, umodels.User{}).Return(nil).Once()

	engine := createTestEngine(mockStore)

	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ContactEmail, Operator: models.RuleOperatorEquals, Value: "libredesk.io@gmail.com", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions:       []models.RuleAction{expectedAction},
			GroupOperator: models.OperatorOR,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	// This will verify the exact parameters were passed
	mockStore.AssertExpectations(t)
	assert.Equal(t, 1, mockStore.callCount, "Action should be called exactly once")
	assert.Equal(t, expectedAction, mockStore.appliedActions[0], "Action should match exactly")
}

// Test: Complex real-world scenario with multiple groups and operators
func TestComplexRealWorldScenario(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	customAttrs := map[string]interface{}{
		"client_id": "XXXXXX",
		"tier":      "premium",
	}
	customJSON, _ := json.Marshal(customAttrs)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(5) // Resolved
		c.CreatedAt = time.Now().Add(-48 * time.Hour)
		c.Contact.CustomAttributes = customJSON
		c.InboxID = 11
	})

	// Complex rule: (status=resolved AND client is premium) AND (created > 24h ago OR inbox=11)
	rules := []models.Rule{
		{
			Groups: []models.RuleGroup{
				{
					LogicalOp: models.OperatorAnd,
					Rules: []models.RuleDetail{
						{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "5", FieldType: models.FieldTypeConversationField},
						{Field: "tier", Operator: models.RuleOperatorEquals, Value: "premium", FieldType: models.FieldTypeContactCustomAttribute},
					},
				},
				{
					LogicalOp: models.OperatorOR,
					Rules: []models.RuleDetail{
						{Field: models.ConversationHoursSinceCreated, Operator: models.RuleOperatorGreaterThan, Value: "24", FieldType: models.FieldTypeConversationField},
						{Field: models.ConversationInbox, Operator: models.RuleOperatorEquals, Value: "11", FieldType: models.FieldTypeConversationField},
					},
				},
			},
			Actions: []models.RuleAction{
				{Type: models.ActionSendCSAT, Value: []string{"0"}},
				{Type: models.ActionSetTags, Value: []string{"premium-resolved"}},
			},
			GroupOperator: models.OperatorAnd,
			ExecutionMode: models.ExecutionModeAll,
		},
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 2, mockStore.callCount, "Complex conditions met, both actions should trigger")
	assert.Equal(t, models.ActionSendCSAT, mockStore.appliedActions[0].Type)
	assert.Equal(t, models.ActionSetTags, mockStore.appliedActions[1].Type)
}

func TestPreviousStatus_Equals(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(2)
	})
	previousValues := map[string]string{models.ConversationPreviousStatus: "1"}

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorAnd,
				Rules: []models.RuleDetail{
					{Field: models.ConversationPreviousStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
					{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "2", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{{Type: models.ActionSetPriority, Value: []string{"3"}}},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, previousValues)

	assert.Equal(t, 1, mockStore.callCount, "Status transition 1→2 should fire action")
}

func TestPreviousStatus_NotEqual(t *testing.T) {
	mockStore := new(mockConversationStore)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(2)
	})
	previousValues := map[string]string{models.ConversationPreviousStatus: "1"}

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorOR,
				Rules: []models.RuleDetail{
					{Field: models.ConversationPreviousStatus, Operator: models.RuleOperatorNotEqual, Value: "1", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{{Type: models.ActionSetPriority, Value: []string{"3"}}},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, previousValues)

	assert.Equal(t, 0, mockStore.callCount, "previous_status != 1 should not match when previous was 1")
}

func TestStatusTransition_OpenToResolved(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(5)
	})
	previousValues := map[string]string{models.ConversationPreviousStatus: "1"}

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorAnd,
				Rules: []models.RuleDetail{
					{Field: models.ConversationPreviousStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
					{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "5", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{{Type: models.ActionSendCSAT, Value: []string{"0"}}},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, previousValues)

	assert.Equal(t, 1, mockStore.callCount, "Open→Resolved transition should fire CSAT")
}

func TestPreviousPriority_Equals(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.PriorityID = null.IntFrom(4)
	})
	previousValues := map[string]string{models.ConversationPreviousPriority: "2"}

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorOR,
				Rules: []models.RuleDetail{
					{Field: models.ConversationPreviousPriority, Operator: models.RuleOperatorEquals, Value: "2", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{{Type: models.ActionSendPrivateNote, Value: []string{"escalated"}}},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, previousValues)

	assert.Equal(t, 1, mockStore.callCount, "Previous priority filter should fire")
}

func TestPreviousAssignedUser_Equals(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.AssignedUserID = null.IntFrom(20)
	})
	previousValues := map[string]string{models.ConversationPreviousAssignedUser: "10"}

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorAnd,
				Rules: []models.RuleDetail{
					{Field: models.ConversationPreviousAssignedUser, Operator: models.RuleOperatorEquals, Value: "10", FieldType: models.FieldTypeConversationField},
					{Field: models.ConversationAssignedUser, Operator: models.RuleOperatorEquals, Value: "20", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{{Type: models.ActionSendPrivateNote, Value: []string{"reassigned"}}},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, previousValues)

	assert.Equal(t, 1, mockStore.callCount, "Previous assigned user filter should fire on reassignment")
}

func TestPreviousAssignedTeam_Equals(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.AssignedTeamID = null.IntFrom(7)
	})
	previousValues := map[string]string{models.ConversationPreviousAssignedTeam: "3"}

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorOR,
				Rules: []models.RuleDetail{
					{Field: models.ConversationPreviousAssignedTeam, Operator: models.RuleOperatorEquals, Value: "3", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{{Type: models.ActionSendPrivateNote, Value: []string{"team moved"}}},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, previousValues)

	assert.Equal(t, 1, mockStore.callCount, "Previous assigned team filter should fire")
}

func TestPreviousValue_NotSet(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.AssignedUserID = null.IntFrom(50)
	})

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorAnd,
				Rules: []models.RuleDetail{
					{Field: models.ConversationPreviousAssignedUser, Operator: models.RuleOperatorNotSet, Value: "", FieldType: models.FieldTypeConversationField},
					{Field: models.ConversationAssignedUser, Operator: models.RuleOperatorSet, Value: "", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{{Type: models.ActionSendPrivateNote, Value: []string{"first assignment"}}},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, map[string]string{models.ConversationPreviousAssignedUser: ""})

	assert.Equal(t, 1, mockStore.callCount, "First assignment (unassigned→assigned) should match")
}

func TestPreviousValue_MissingKeyReturnsFalse(t *testing.T) {
	mockStore := new(mockConversationStore)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(2)
	})

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorOR,
				Rules: []models.RuleDetail{
					{Field: models.ConversationPreviousStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{{Type: models.ActionSetPriority, Value: []string{"3"}}},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 0, mockStore.callCount, "Missing previousValues key should not match equals comparison")
}

func TestPreviousAssignedUser_PreviouslyNull(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.AssignedUserID = null.IntFrom(99)
	})

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorOR,
				Rules: []models.RuleDetail{
					{Field: models.ConversationPreviousAssignedUser, Operator: models.RuleOperatorNotSet, Value: "", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{{Type: models.ActionSendPrivateNote, Value: []string{"first time"}}},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, map[string]string{models.ConversationPreviousAssignedUser: ""})

	assert.Equal(t, 1, mockStore.callCount, "previous_assigned_user not_set matches when it was empty")
}

func TestStartsWithOperator(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.Subject = null.StringFrom("URGENT: server down")
	})

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorOR,
				Rules: []models.RuleDetail{
					{Field: models.ConversationSubject, Operator: models.RuleOperatorStartsWith, Value: "urgent", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{{Type: models.ActionSetPriority, Value: []string{"4"}}},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 1, mockStore.callCount, "starts_with should match prefix case-insensitively by default")
}

func TestNotifyAction_PassedThrough(t *testing.T) {
	mockStore := new(mockConversationStore)
	expected := models.RuleAction{Type: models.ActionNotify, Subject: "subject", Message: "message", Recipients: []string{"assignee", "team:5"}}
	mockStore.On("ApplyAction", expected, mock.Anything, mock.Anything).Return(nil).Once()
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
	})

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorOR,
				Rules: []models.RuleDetail{
					{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{expected},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, nil)

	mockStore.AssertExpectations(t)
	assert.Equal(t, 1, mockStore.callCount)
	assert.Equal(t, expected, mockStore.appliedActions[0])
}

func TestMultipleNotifyActions(t *testing.T) {
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
	})

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorOR,
				Rules: []models.RuleDetail{
					{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{
				{Type: models.ActionNotify, Subject: "subject", Message: "message", Recipients: []string{"assignee"}},
				{Type: models.ActionNotify, Subject: "subject", Message: "message", Recipients: []string{"team:5"}},
			},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, nil)

	assert.Equal(t, 2, mockStore.callCount, "Both notify actions should dispatch")
}

func TestSnoozeAction_PassedThrough(t *testing.T) {
	mockStore := new(mockConversationStore)
	expected := models.RuleAction{Type: models.ActionSnooze, Value: []string{"3h"}}
	mockStore.On("ApplyAction", expected, mock.Anything, mock.Anything).Return(nil).Once()
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
	})

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorOR,
				Rules: []models.RuleDetail{
					{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{expected},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, nil)

	mockStore.AssertExpectations(t)
	assert.Equal(t, 1, mockStore.callCount)
}

func TestTriggerWebhookAction_PassedThrough(t *testing.T) {
	mockStore := new(mockConversationStore)
	expected := models.RuleAction{Type: models.ActionTriggerWebhook, Value: []string{"3", "priority_escalated"}}
	mockStore.On("ApplyAction", expected, mock.Anything, mock.Anything).Return(nil).Once()
	engine := createTestEngine(mockStore)

	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.StatusID = null.IntFrom(1)
	})

	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: models.OperatorOR,
				Rules: []models.RuleDetail{
					{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{expected},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, conversation, nil)

	mockStore.AssertExpectations(t)
	assert.Equal(t, 1, mockStore.callCount)
}
func singleRule(detail models.RuleDetail) []models.Rule {
	return []models.Rule{
		createTestRule(
			[]models.RuleGroup{{LogicalOp: models.OperatorAnd, Rules: []models.RuleDetail{detail}}},
			[]models.RuleAction{{Type: models.ActionSetPriority, Value: []string{"1"}}},
			models.OperatorOR,
		),
	}
}

func runSingleRule(t *testing.T, conv cmodels.Conversation, detail models.RuleDetail) int {
	t.Helper()
	mockStore := new(mockConversationStore)
	mockStore.On("ApplyAction", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	engine := createTestEngine(mockStore)
	engine.evalConversationRules(singleRule(detail), conv, nil)
	return mockStore.callCount
}

func TestLessThanOperator(t *testing.T) {
	conv := createTestConversation(func(c *cmodels.Conversation) {
		c.CreatedAt = time.Now().Add(-2 * time.Hour)
	})

	match := runSingleRule(t, conv, models.RuleDetail{
		Field: models.ConversationHoursSinceCreated, Operator: models.RuleOperatorLessThan, Value: "5", FieldType: models.FieldTypeConversationField,
	})
	assert.Equal(t, 1, match, "2 hours < 5 should match")

	noMatch := runSingleRule(t, conv, models.RuleDetail{
		Field: models.ConversationHoursSinceCreated, Operator: models.RuleOperatorLessThan, Value: "1", FieldType: models.FieldTypeConversationField,
	})
	assert.Equal(t, 0, noMatch, "2 hours < 1 should not match")

	equal := runSingleRule(t, conv, models.RuleDetail{
		Field: models.ConversationHoursSinceCreated, Operator: models.RuleOperatorLessThan, Value: "2", FieldType: models.FieldTypeConversationField,
	})
	assert.Equal(t, 0, equal, "less than is strict, equal value should not match")
}

func TestGreaterThanOperator_EqualValueIsStrict(t *testing.T) {
	conv := createTestConversation(func(c *cmodels.Conversation) {
		c.CreatedAt = time.Now().Add(-2 * time.Hour)
	})

	equal := runSingleRule(t, conv, models.RuleDetail{
		Field: models.ConversationHoursSinceCreated, Operator: models.RuleOperatorGreaterThan, Value: "2", FieldType: models.FieldTypeConversationField,
	})
	assert.Equal(t, 0, equal, "greater than is strict, equal value should not match")
}

func TestNumericOperators_NonNumericValues(t *testing.T) {
	conv := createTestConversation(func(c *cmodels.Conversation) {
		c.Subject = null.StringFrom("hello")
	})

	gt := runSingleRule(t, conv, models.RuleDetail{
		Field: models.ConversationSubject, Operator: models.RuleOperatorGreaterThan, Value: "5", FieldType: models.FieldTypeConversationField,
	})
	assert.Equal(t, 0, gt, "non-numeric values must not match numeric conditions")

	lt := runSingleRule(t, conv, models.RuleDetail{
		Field: models.ConversationSubject, Operator: models.RuleOperatorLessThan, Value: "5", FieldType: models.FieldTypeConversationField,
	})
	assert.Equal(t, 0, lt, "non-numeric values must not match numeric conditions")
}

func TestStartsWithOperator_CaseSensitive(t *testing.T) {
	conv := createTestConversation(func(c *cmodels.Conversation) {
		c.Subject = null.StringFrom("URGENT: server down")
	})

	noMatch := runSingleRule(t, conv, models.RuleDetail{
		Field: models.ConversationSubject, Operator: models.RuleOperatorStartsWith, Value: "urgent", FieldType: models.FieldTypeConversationField, CaseSensitiveMatch: true,
	})
	assert.Equal(t, 0, noMatch, "case-sensitive prefix with wrong case should not match")

	match := runSingleRule(t, conv, models.RuleDetail{
		Field: models.ConversationSubject, Operator: models.RuleOperatorStartsWith, Value: "URGENT", FieldType: models.FieldTypeConversationField, CaseSensitiveMatch: true,
	})
	assert.Equal(t, 1, match, "case-sensitive prefix with exact case should match")
}

func TestStartsWithOperator_NoMatchMidString(t *testing.T) {
	conv := createTestConversation(func(c *cmodels.Conversation) {
		c.Subject = null.StringFrom("server down URGENT")
	})

	got := runSingleRule(t, conv, models.RuleDetail{
		Field: models.ConversationSubject, Operator: models.RuleOperatorStartsWith, Value: "urgent", FieldType: models.FieldTypeConversationField,
	})
	assert.Equal(t, 0, got, "starts_with must anchor at the beginning, not substring-match")
}

func TestAssignedTeamField(t *testing.T) {
	conv := createTestConversation(func(c *cmodels.Conversation) {
		c.AssignedTeamID = null.IntFrom(5)
	})

	match := runSingleRule(t, conv, models.RuleDetail{
		Field: models.ConversationAssignedTeam, Operator: models.RuleOperatorEquals, Value: "5", FieldType: models.FieldTypeConversationField,
	})
	assert.Equal(t, 1, match)

	unassigned := createTestConversation()
	notSet := runSingleRule(t, unassigned, models.RuleDetail{
		Field: models.ConversationAssignedTeam, Operator: models.RuleOperatorNotSet, Value: "", FieldType: models.FieldTypeConversationField,
	})
	assert.Equal(t, 1, notSet, "invalid team ID should evaluate as not set")
}

func TestHoursSinceFirstAndLastReply(t *testing.T) {
	conv := createTestConversation(func(c *cmodels.Conversation) {
		c.FirstReplyAt = null.TimeFrom(time.Now().Add(-10 * time.Hour))
		c.LastReplyAt = null.TimeFrom(time.Now().Add(-3 * time.Hour))
	})

	first := runSingleRule(t, conv, models.RuleDetail{
		Field: models.ConversationHoursSinceFirstReply, Operator: models.RuleOperatorGreaterThan, Value: "5", FieldType: models.FieldTypeConversationField,
	})
	assert.Equal(t, 1, first, "10 hours since first reply > 5 should match")

	last := runSingleRule(t, conv, models.RuleDetail{
		Field: models.ConversationHoursSinceLastReply, Operator: models.RuleOperatorGreaterThan, Value: "5", FieldType: models.FieldTypeConversationField,
	})
	assert.Equal(t, 0, last, "3 hours since last reply > 5 should not match")
}

func TestUnknownField_NoMatch(t *testing.T) {
	got := runSingleRule(t, createTestConversation(), models.RuleDetail{
		Field: "nonexistent_field", Operator: models.RuleOperatorEquals, Value: "x", FieldType: models.FieldTypeConversationField,
	})
	assert.Equal(t, 0, got, "unknown conversation field must evaluate false")
}

func TestUnknownFieldType_NoMatch(t *testing.T) {
	got := runSingleRule(t, createTestConversation(), models.RuleDetail{
		Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: "bogus",
	})
	assert.Equal(t, 0, got, "unknown field type must evaluate false")
}

func TestEmptyFieldType_DefaultsToConversationField(t *testing.T) {
	got := runSingleRule(t, createTestConversation(), models.RuleDetail{
		Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1",
	})
	assert.Equal(t, 1, got, "empty field type must default to conversation field")
}

func TestInvalidGroupOperator_NoMatch(t *testing.T) {
	mockStore := new(mockConversationStore)
	engine := createTestEngine(mockStore)
	rules := []models.Rule{
		createTestRule(
			[]models.RuleGroup{{
				LogicalOp: "XOR",
				Rules: []models.RuleDetail{
					{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
				},
			}},
			[]models.RuleAction{{Type: models.ActionSetPriority, Value: []string{"1"}}},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, createTestConversation(), nil)

	assert.Equal(t, 0, mockStore.callCount, "invalid group logical operator must not run actions")
}

func TestMoreThanTwoGroups_RuleSkipped(t *testing.T) {
	mockStore := new(mockConversationStore)
	engine := createTestEngine(mockStore)
	group := models.RuleGroup{
		LogicalOp: models.OperatorAnd,
		Rules: []models.RuleDetail{
			{Field: models.ConversationStatus, Operator: models.RuleOperatorEquals, Value: "1", FieldType: models.FieldTypeConversationField},
		},
	}
	rules := []models.Rule{
		createTestRule([]models.RuleGroup{group, group, group},
			[]models.RuleAction{{Type: models.ActionSetPriority, Value: []string{"1"}}},
			models.OperatorOR,
		),
	}

	engine.evalConversationRules(rules, createTestConversation(), nil)

	assert.Equal(t, 0, mockStore.callCount, "rules with more than 2 groups must be skipped entirely")
}

func TestContactEmail_IgnoresCaseSensitiveFlag(t *testing.T) {
	engine := createTestEngine(new(mockConversationStore))
	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.Contact.Email = null.StringFrom("Customer@Example.com")
	})

	rule := models.RuleDetail{
		Field:              models.ContactEmail,
		FieldType:          models.FieldTypeConversationField,
		Operator:           models.RuleOperatorEquals,
		Value:              "customer@example.com",
		CaseSensitiveMatch: true,
	}

	assert.True(t, engine.evaluateRule(rule, conversation, nil))
}
