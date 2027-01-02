package automation

import (
	"encoding/json"
	"testing"

	"github.com/abhinavxd/libredesk/internal/automation/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/stretchr/testify/require"
	"github.com/zerodha/logf"
)

func TestLoadsEnabledRules(t *testing.T) {
	engine := newDBEngine(t, "automation_load_rules")
	create := func(name string, events ...string) int {
		return createDBRule(t, engine, name, models.RuleTypeConversationUpdate, events...).ID
	}
	ids := func(ruleType, event string) []int {
		out := []int{}
		for _, rule := range engine.filterRulesByType(ruleType, event) {
			out = append(out, rule.ID)
		}
		return out
	}
	last := create("Runs last", models.EventConversationStatusChange, models.EventConversationTagsChange)
	disabled := create("Disabled", models.EventConversationStatusChange)
	first := create("Runs first", models.EventConversationStatusChange)
	_, err := engine.ToggleRule(disabled)
	require.NoError(t, err)
	require.NoError(t, engine.UpdateRuleWeights(map[int]int{first: 1, disabled: 2, last: 3}))

	require.Equal(t, []int{first, last}, ids(models.RuleTypeConversationUpdate, models.EventConversationStatusChange))
	require.Equal(t, []int{last}, ids(models.RuleTypeConversationUpdate, models.EventConversationTagsChange))
	require.Empty(t, ids(models.RuleTypeConversationUpdate, models.EventConversationPriorityChange))
	require.Empty(t, ids(models.RuleTypeNewConversation, ""))
}

func TestNewRuleTakesExecutionModeOfItsType(t *testing.T) {
	engine := newDBEngine(t, "automation_execution_mode")
	require.Equal(t, models.ExecutionModeAll, createDBRule(t, engine, "First", models.RuleTypeNewConversation).ExecutionMode)
	for _, mode := range []string{models.ExecutionModeFirstMatch, models.ExecutionModeAll} {
		changed, err := engine.UpdateRuleExecutionMode(models.RuleTypeNewConversation, mode)
		require.NoError(t, err)
		require.True(t, changed)
		require.Equal(t, mode, createDBRule(t, engine, "Added in "+mode, models.RuleTypeNewConversation).ExecutionMode)
		require.Equal(t, models.ExecutionModeAll, createDBRule(t, engine, "Update rule", models.RuleTypeConversationUpdate).ExecutionMode)
	}
}

func newDBEngine(t *testing.T, name string) *Engine {
	t.Helper()
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	engine, err := New(Opts{DB: testutil.NewDB(t, name), Lo: &lo, I18n: testutil.NewI18n(t)})
	require.NoError(t, err)
	return engine
}

func createDBRule(t *testing.T, engine *Engine, name, ruleType string, events ...string) models.RuleRecord {
	t.Helper()
	rule, err := engine.CreateRule(models.RuleRecord{
		Name: name, Type: ruleType, Events: events,
		Rules: json.RawMessage(`[{"group_operator":"OR","groups":[],"actions":[]}]`),
	})
	require.NoError(t, err)
	return rule
}
