package automation

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/automation/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

type mockSilencingConversationStore struct {
	mockConversationStore
	silenced  map[string]bool
	autoClose int
}

func (m *mockSilencingConversationStore) IsEmailSilenced(email string) (bool, error) {
	return m.silenced[email], nil
}

func (m *mockSilencingConversationStore) AutoCloseSilencedConversation(conv cmodels.Conversation) error {
	m.autoClose++
	return nil
}

func TestSilencedSenderAutoClosesAndSkipsNotifications(t *testing.T) {
	store := &mockSilencingConversationStore{
		silenced: map[string]bool{"noisy@example.com": true},
	}
	logger := logf.New(logf.Opts{Level: logf.DebugLevel})
	engine := &Engine{
		conversationStore: store,
		lo:                &logger,
		systemUserID:      testSystemUserID,
		taskQueue:         make(chan ConversationTask, 10),
		rules: []models.Rule{
			{
				ID:            1,
				Type:          models.RuleTypeNewConversation,
				GroupOperator: models.OperatorAnd,
				Actions: []models.RuleAction{
					{Type: models.ActionNotify, Subject: "New", Message: "Hi", Recipients: []string{"user:1"}},
				},
			},
			{
				ID:            2,
				Type:          models.RuleTypeConversationUpdate,
				Events:        []string{models.EventConversationMessageIncoming},
				GroupOperator: models.OperatorAnd,
				Actions: []models.RuleAction{
					{Type: models.ActionNotify, Subject: "Reply", Message: "Hi", Recipients: []string{"user:1"}},
				},
			},
		},
	}

	silencedConv := createTestConversation(func(c *cmodels.Conversation) {
		c.Contact.Email = null.StringFrom("noisy@example.com")
	})

	engine.handleNewConversation(silencedConv)
	engine.handleUpdateConversation(silencedConv, models.EventConversationMessageIncoming, nil)

	assert.Equal(t, 2, store.autoClose, "silenced sender should be auto-closed on both new conversation and incoming reply")
	assert.Equal(t, 0, store.callCount, "notification rules must not run for silenced senders")

	// Normal sender still triggers notification rules.
	normalConv := createTestConversation(func(c *cmodels.Conversation) {
		c.UUID = "normal-uuid"
		c.Contact.Email = null.StringFrom("customer@example.com")
	})
	store.On("ApplyAction", mock.Anything, mock.Anything, mock.AnythingOfType("models.User")).Return(nil)
	engine.handleNewConversation(normalConv)
	assert.Equal(t, 1, store.callCount, "non-silenced sender must still run notification rules")
}
