package automation

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/automation/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/volatiletech/null/v9"
)

func TestTimeTriggerWaitingForReply(t *testing.T) {
	data, err := os.ReadFile("testdata/rules.json")
	require.NoError(t, err)
	var rules map[string]models.RuleRecord
	require.NoError(t, json.Unmarshal(data, &rules))

	store := &mockConversationStore{}
	engine := createTestEngine(store)
	record := rules["waiting"]
	require.NoError(t, json.Unmarshal(record.Rules, &engine.rules))
	engine.rules[0].Type = record.Type

	refs := makeRefs(1 /** fromID **/, 2 /** n **/)
	store.On("GetConversationsCreatedAfter", mock.Anything, 0 /** afterID **/, timeTriggerBatchSize).Return(refs, nil).Once()
	for i, minutes := range []int{29, 31} {
		conv := cmodels.Conversation{
			UUID:           refs[i].UUID,
			WaitingSince:   null.TimeFrom(time.Now().Add(-time.Duration(minutes) * time.Minute)),
			StatusCategory: null.StringFrom("open"),
		}
		store.On("GetConversation", 0 /** id **/, conv.UUID, "" /** refNum **/).Return(conv, nil).Once()
		if minutes == 31 {
			action := models.RuleAction{Type: models.ActionSetConversationAttribute, Value: []string{"103", "1.5"}}
			store.On("ApplyAction", action, conv, mock.Anything).Return(nil).Once()
		}
	}

	engine.handleTimeTrigger()
	store.AssertExpectations(t)
}

func TestTimeTrigger_NoRules_SkipsFetch(t *testing.T) {
	store := &mockConversationStore{}
	engine := createTestEngine(store)

	engine.handleTimeTrigger()

	store.AssertNotCalled(t, "GetConversationsCreatedAfter", mock.Anything, mock.Anything, mock.Anything)
}

func TestTimeTrigger_PagesUntilShortBatch(t *testing.T) {
	store := &mockConversationStore{}
	engine := timeTriggerEngine(store)

	batch1 := makeRefs(1, timeTriggerBatchSize)
	batch2 := makeRefs(timeTriggerBatchSize+1, 3)
	var cutoff time.Time
	store.On("GetConversationsCreatedAfter", mock.Anything, 0, timeTriggerBatchSize).
		Run(func(args mock.Arguments) { cutoff = args.Get(0).(time.Time) }).Return(batch1, nil).Once()
	store.On("GetConversationsCreatedAfter", mock.MatchedBy(func(after time.Time) bool {
		return after.Equal(cutoff)
	}), timeTriggerBatchSize, timeTriggerBatchSize).Return(batch2, nil).Once()
	store.On("GetConversation", 0, mock.Anything, "").Return(cmodels.Conversation{}, nil)

	engine.handleTimeTrigger()

	store.AssertExpectations(t)
	store.AssertNumberOfCalls(t, "GetConversation", timeTriggerBatchSize+3)
}

func TestTimeTrigger_EmptyBatch_StopsWithoutFetchingConversations(t *testing.T) {
	store := &mockConversationStore{}
	engine := timeTriggerEngine(store)

	store.On("GetConversationsCreatedAfter", mock.Anything, 0, timeTriggerBatchSize).Return([]cmodels.ConversationRef{}, nil).Once()

	engine.handleTimeTrigger()

	store.AssertExpectations(t)
	store.AssertNotCalled(t, "GetConversation", mock.Anything, mock.Anything, mock.Anything)
}

func TestTimeTrigger_FetchError_Stops(t *testing.T) {
	store := &mockConversationStore{}
	engine := timeTriggerEngine(store)

	store.On("GetConversationsCreatedAfter", mock.Anything, 0, timeTriggerBatchSize).Return([]cmodels.ConversationRef{}, errors.New("db down")).Once()

	engine.handleTimeTrigger()

	store.AssertExpectations(t)
	store.AssertNotCalled(t, "GetConversation", mock.Anything, mock.Anything, mock.Anything)
}

func TestTimeTrigger_ConversationFetchError_ContinuesBatch(t *testing.T) {
	store := &mockConversationStore{}
	engine := timeTriggerEngine(store)

	store.On("GetConversationsCreatedAfter", mock.Anything, 0, timeTriggerBatchSize).Return(makeRefs(1, 2), nil).Once()
	store.On("GetConversation", 0, "uuid-1", "").Return(cmodels.Conversation{}, errors.New("gone")).Once()
	store.On("GetConversation", 0, "uuid-2", "").Return(cmodels.Conversation{}, nil).Once()

	engine.handleTimeTrigger()

	store.AssertExpectations(t)
}

func TestTimeTriggerLookback(t *testing.T) {
	tests := []struct {
		name       string
		configured int
		wantDays   int
	}{
		{"unset", 0, 90},
		{"negative", -1, 90},
		{"one day", 1, 1},
		{"previous cutoff", 30, 30},
		{"ninety days", 90, 90},
		{"longer cutoff", 180, 180},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := new(mockConversationStore)
			engine := timeTriggerEngine(store)
			engine.timeTriggerLookbackDays = tt.configured
			var cutoff time.Time
			store.On("GetConversationsCreatedAfter", mock.Anything, 0, timeTriggerBatchSize).
				Run(func(args mock.Arguments) { cutoff = args.Get(0).(time.Time) }).
				Return([]cmodels.ConversationRef{}, nil).Once()

			before := time.Now()
			engine.handleTimeTrigger()
			after := time.Now()

			lookback := time.Duration(tt.wantDays) * 24 * time.Hour
			if cutoff.Before(before.Add(-lookback)) || cutoff.After(after.Add(-lookback)) {
				t.Fatalf("cutoff %s does not match a %d-day lookback", cutoff, tt.wantDays)
			}
			store.AssertExpectations(t)
		})
	}
}

func makeRefs(fromID, n int) []cmodels.ConversationRef {
	refs := make([]cmodels.ConversationRef, 0, n)
	for i := range n {
		id := fromID + i
		refs = append(refs, cmodels.ConversationRef{ID: id, UUID: fmt.Sprintf("uuid-%d", id)})
	}
	return refs
}

func timeTriggerEngine(store *mockConversationStore) *Engine {
	e := createTestEngine(store)
	e.rules = []models.Rule{{Type: models.RuleTypeTimeTrigger}}
	return e
}
