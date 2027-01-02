package automation

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/automation/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/stretchr/testify/assert"
	"github.com/volatiletech/null/v9"
)

// Covers every rule field except tags, which has no equals operator and is tested on its own.
func TestEveryField(t *testing.T) {
	// Five minutes past the hour keeps rounded and exact hours on the same number.
	hourAgo := null.TimeFrom(time.Now().Add(-65 * time.Minute))
	filled := cmodels.Conversation{
		InboxID: 3, InboxChannel: "email", CreatedAt: hourAgo.Time, IncomingTo: []string{"support@example.com"},
		Subject: null.StringFrom("Refund"), LastInteraction: null.StringFrom("Hello"), LastInteractionSender: null.StringFrom("contact"),
		StatusID: null.IntFrom(1), StatusCategory: null.StringFrom("open"), PriorityID: null.IntFrom(2),
		AssignedTeamID: null.IntFrom(5), AssignedUserID: null.IntFrom(9),
		FirstReplyAt: hourAgo, LastReplyAt: hourAgo, ResolvedAt: hourAgo, LastResolvedAt: hourAgo,
		WaitingSince: hourAgo, LastInteractionAt: hourAgo, LastIncomingAt: hourAgo, LastMessageAt: hourAgo,
		SLAPolicyID: null.IntFrom(7), SLABreached: true, NextSLADeadlineAt: null.TimeFrom(time.Now().Add(55 * time.Minute)),
		CSATRating: null.IntFrom(4), CSATFeedback: null.StringFrom("Great"), CSATRespondedAt: hourAgo,
		Contact: cmodels.ConversationContact{
			Type: "contact", Email: null.StringFrom("customer@example.com"), Country: null.StringFrom("IN"),
			ExternalUserID: null.StringFrom("customer-1"), PhoneNumber: null.StringFrom("9876543210"),
		},
	}
	missing := cmodels.Conversation{}
	engine := createTestEngine(new(mockConversationStore))
	engine.SetBusinessHoursChecker(func(int, time.Time) (bool, error) { return true, nil })

	for _, tc := range []struct {
		field, value, other string
		alwaysPresent       bool
	}{
		{field: models.ConversationSubject, value: "refund", other: "invoice"},
		{field: models.ConversationContent, value: "hello", other: "bye"},
		{field: models.ConversationStatus, value: "1", other: "2", alwaysPresent: true},
		{field: models.ConversationStatusCategory, value: "open", other: "resolved", alwaysPresent: true},
		{field: models.ConversationPriority, value: "2", other: "3"},
		{field: models.ConversationAssignedTeam, value: "5", other: "6"},
		{field: models.ConversationAssignedUser, value: "9", other: "10"},
		{field: models.ConversationInbox, value: "3", other: "4", alwaysPresent: true},
		{field: models.ConversationChannel, value: "email", other: "whatsapp", alwaysPresent: true},
		{field: models.ConversationIncomingTo, value: "support@example.com", other: "sales@example.com"},
		{field: models.ConversationLastMessageSender, value: "contact", other: "agent"},
		{field: models.ConversationHoursSinceCreated, value: "1", other: "5", alwaysPresent: true},
		{field: models.ConversationHoursSinceFirstReply, value: "1", other: "5"},
		{field: models.ConversationHoursSinceLastReply, value: "1", other: "5"},
		{field: models.ConversationHoursSinceResolved, value: "1", other: "5"},
		{field: models.ConversationHoursSinceLastResolved, value: "1", other: "5"},
		{field: models.ConversationHoursWaiting, value: "1", other: "5"},
		{field: models.ConversationHoursSinceLastMessage, value: "1", other: "5"},
		{field: models.ConversationHoursSinceLastIncoming, value: "1", other: "5"},
		{field: models.ConversationHoursSinceLastActivity, value: "1", other: "5"},
		{field: models.ConversationHoursUntilSLADeadline, value: "1", other: "5"},
		{field: models.ConversationSLAPolicy, value: "7", other: "8"},
		{field: models.ConversationSLABreached, value: "true", other: "false", alwaysPresent: true},
		{field: models.ConversationWithinBusinessHours, value: "true", other: "false", alwaysPresent: true},
		{field: models.ConversationCSATRating, value: "4", other: "5"},
		{field: models.ConversationCSATFeedback, value: "great", other: "bad"},
		{field: models.ContactType, value: "contact", other: "visitor", alwaysPresent: true},
		{field: models.ContactEmail, value: "customer@example.com", other: "other@example.com"},
		{field: models.ContactCountry, value: "IN", other: "JP"},
		{field: models.ContactExternalID, value: "customer-1", other: "customer-2"},
		{field: models.ContactPhone, value: "9876543210", other: "1234567890"},
		{field: models.ConversationPreviousStatus, value: "1", other: "2", alwaysPresent: true},
		{field: models.ConversationPreviousPriority, value: "2", other: "3"},
		{field: models.ConversationPreviousAssignedTeam, value: "5", other: "6"},
		{field: models.ConversationPreviousAssignedUser, value: "9", other: "10"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			check := func(want bool, conv cmodels.Conversation, operator, value string) {
				t.Helper()
				rule := models.RuleDetail{Field: tc.field, Operator: operator, Value: value}
				assert.Equal(t, want, engine.evaluateRule(rule, conv, models.PreviousValues(conv)), "%s %q", operator, value)
			}
			check(true, filled, models.RuleOperatorEquals, tc.value)
			check(false, filled, models.RuleOperatorEquals, tc.other)
			check(false, filled, models.RuleOperatorNotEqual, tc.value)
			check(true, filled, models.RuleOperatorNotEqual, tc.other)
			check(true, filled, models.RuleOperatorSet, "")
			check(false, filled, models.RuleOperatorNotSet, "")
			if tc.alwaysPresent {
				return
			}
			check(false, missing, models.RuleOperatorSet, "")
			check(true, missing, models.RuleOperatorNotSet, "")
			// Zero catches a missing value that is read as the number 0.
			check(false, missing, models.RuleOperatorEquals, "0")
			check(false, missing, models.RuleOperatorContains, "0")
			check(false, missing, models.RuleOperatorStartsWith, "0")
			check(false, missing, models.RuleOperatorGreaterThan, "-1")
			check(false, missing, models.RuleOperatorLessThan, "5")
		})
	}
}

func TestNotEqualsMatchesMissingSelection(t *testing.T) {
	for _, field := range []string{models.ConversationPriority, models.ConversationAssignedTeam, models.ConversationAssignedUser, models.ConversationSLAPolicy} {
		rule := models.RuleDetail{Field: field, Operator: models.RuleOperatorNotEqual, Value: "3"}
		assert.Equal(t, 1, runSingleRule(t, createTestConversation(), rule), field)
	}
}

func TestMissingCustomAttributeOnlyMatchesNotSet(t *testing.T) {
	conversation := createTestConversation(func(c *cmodels.Conversation) {
		c.CustomAttributes = json.RawMessage(`{"other":"pro"}`)
		c.Contact.CustomAttributes = json.RawMessage(`{"other":"pro"}`)
	})
	for _, fieldType := range []string{models.FieldTypeContactCustomAttribute, models.FieldTypeConversationCustomAttribute} {
		for operator, want := range map[string]int{
			models.RuleOperatorNotSet: 1, models.RuleOperatorSet: 0,
			models.RuleOperatorEquals: 0, models.RuleOperatorNotEqual: 0,
			models.RuleOperatorContains: 0, models.RuleOperatorNotContains: 0, models.RuleOperatorStartsWith: 0,
			models.RuleOperatorGreaterThan: 0, models.RuleOperatorLessThan: 0,
		} {
			rule := models.RuleDetail{Field: "plan", FieldType: fieldType, Operator: operator, Value: "5"}
			assert.Equal(t, want, runSingleRule(t, conversation, rule), "%s %s", fieldType, operator)
		}
	}
}
