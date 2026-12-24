// Package automation automatically evaluates and applies rules to conversations based on events like new conversations, updates, and time triggers,
// and performs some actions if they are true.
package automation

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/abhinavxd/libredesk/internal/automation/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/lib/pq"
	"github.com/zerodha/logf"
)

const (
	NewConversation    TaskType = "new"
	UpdateConversation TaskType = "update"
	TimeTrigger        TaskType = "time-trigger"

	timeTriggerBatchSize           = 1000
	defaultTimeTriggerLookbackDays = 90
)

var (
	//go:embed queries.sql
	efs          embed.FS
	MaxQueueSize = 10000
)

type TaskType string

// ConversationTask represents a unit of work for processing conversations.
type ConversationTask struct {
	taskType       TaskType
	eventType      string
	conversation   cmodels.Conversation
	previousValues map[string]string
}

type Engine struct {
	rules                   []models.Rule
	rulesMu                 sync.RWMutex
	q                       queries
	lo                      *logf.Logger
	i18n                    *i18n.I18n
	conversationStore       conversationStore
	systemUserID            int
	taskQueue               chan ConversationTask
	closed                  bool
	closedMu                sync.RWMutex
	wg                      sync.WaitGroup
	timeTriggerLookbackDays int
	businessHoursChecker    func(int, time.Time) (bool, error)

	suppressed   map[string]int
	suppressedMu sync.Mutex
}

type Opts struct {
	DB                      *sqlx.DB
	Lo                      *logf.Logger
	I18n                    *i18n.I18n
	TimeTriggerLookbackDays int
}

type conversationStore interface {
	ApplyAction(action models.RuleAction, conversation cmodels.Conversation, user umodels.User) error
	GetConversation(teamID int, uuid, refNum string) (cmodels.Conversation, error)
	GetConversationsCreatedAfter(after time.Time, afterID, limit int) ([]cmodels.ConversationRef, error)
}

type silenceStore interface {
	IsEmailSilenced(email string) (bool, error)
	AutoCloseSilencedConversation(conv cmodels.Conversation) error
}

type queries struct {
	GetAll                  *sqlx.Stmt `query:"get-all"`
	GetRule                 *sqlx.Stmt `query:"get-rule"`
	InsertRule              *sqlx.Stmt `query:"insert-rule"`
	UpdateRule              *sqlx.Stmt `query:"update-rule"`
	DeleteRule              *sqlx.Stmt `query:"delete-rule"`
	ToggleRule              *sqlx.Stmt `query:"toggle-rule"`
	GetEnabledRules         *sqlx.Stmt `query:"get-enabled-rules"`
	UpdateRuleWeight        *sqlx.Stmt `query:"update-rule-weight"`
	UpdateRuleExecutionMode *sqlx.Stmt `query:"update-rule-execution-mode"`
}

// New initializes a new Engine.
func New(opt Opts) (*Engine, error) {
	var (
		q queries
		e = &Engine{
			lo:                      opt.Lo,
			i18n:                    opt.I18n,
			taskQueue:               make(chan ConversationTask, MaxQueueSize),
			timeTriggerLookbackDays: opt.TimeTriggerLookbackDays,
		}
	)
	if err := dbutil.ScanSQLFile("queries.sql", &q, opt.DB, efs); err != nil {
		return nil, err
	}
	e.q = q
	e.rules = e.queryRules()
	return e, nil
}

// SetConversationStore sets conversations store.
func (e *Engine) SetConversationStore(store conversationStore) {
	e.conversationStore = store
}

// SetSystemUserID sets the system user ID used to identify events raised by automation actions.
func (e *Engine) SetSystemUserID(id int) {
	e.systemUserID = id
}

func (e *Engine) SetBusinessHoursChecker(check func(int, time.Time) (bool, error)) {
	e.businessHoursChecker = check
}

// ReloadRules reloads automation rules from DB.
func (e *Engine) ReloadRules() {
	e.rulesMu.Lock()
	defer e.rulesMu.Unlock()
	e.lo.Debug("reloading automation engine rules")
	e.rules = e.queryRules()
}

// Run starts the Engine with a worker pool to evaluate rules based on events.
func (e *Engine) Run(ctx context.Context, workerCount int) {
	// Spawn worker pool.
	for i := 0; i < workerCount; i++ {
		e.wg.Add(1)
		go e.worker(ctx)
	}

	// Hourly ticker for timed triggers.
	ticker := time.NewTicker(1 * time.Hour)
	defer func() {
		ticker.Stop()
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.lo.Info("queuing time triggers")
			e.taskQueue <- ConversationTask{taskType: TimeTrigger}
		}
	}
}

// worker processes tasks from the taskQueue until it's closed or context is done.
func (e *Engine) worker(ctx context.Context) {
	defer e.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case task, ok := <-e.taskQueue:
			if !ok {
				return
			}
			switch task.taskType {
			case NewConversation:
				e.handleNewConversation(task.conversation)
			case UpdateConversation:
				e.handleUpdateConversation(task.conversation, task.eventType, task.previousValues)
			case TimeTrigger:
				e.handleTimeTrigger()
			}
		}
	}
}

// Close signals the Engine to stop accepting any more messages and waits for all workers to finish.
func (e *Engine) Close() {
	e.closedMu.Lock()
	defer e.closedMu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	close(e.taskQueue)
	// Wait for all workers.
	e.wg.Wait()
}

// GetAllRules retrieves all rules of a specific type.
func (e *Engine) GetAllRules(typ []byte) ([]models.RuleRecord, error) {
	var rules = make([]models.RuleRecord, 0)
	if err := e.q.GetAll.Select(&rules, typ); err != nil {
		e.lo.Error("error fetching rules", "error", err)
		return rules, envelope.NewError(envelope.GeneralError, e.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return rules, nil
}

// GetRule retrieves a rule by ID.
func (e *Engine) GetRule(id int) (models.RuleRecord, error) {
	var rule models.RuleRecord
	if err := e.q.GetRule.Get(&rule, id); err != nil {
		if err == sql.ErrNoRows {
			return rule, envelope.NewError(envelope.InputError, e.i18n.T("validation.notFoundRule"), nil)
		}
		e.lo.Error("error fetching rule", "error", err)
		return rule, envelope.NewError(envelope.GeneralError, e.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return rule, nil
}

// ToggleRule toggles the active status of a rule by ID.
func (e *Engine) ToggleRule(id int) (models.RuleRecord, error) {
	var result models.RuleRecord
	if err := e.q.ToggleRule.Get(&result, id); err != nil {
		e.lo.Error("error toggling rule", "error", err)
		return models.RuleRecord{}, envelope.NewError(envelope.GeneralError, e.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	// Reload rules.
	e.ReloadRules()
	return result, nil
}

// UpdateRule updates an existing rule.
func (e *Engine) UpdateRule(id int, rule models.RuleRecord) (models.RuleRecord, error) {
	if rule.Events == nil {
		rule.Events = pq.StringArray{}
	}
	var result models.RuleRecord
	if err := e.q.UpdateRule.Get(&result, id, rule.Name, rule.Description, rule.Type, rule.Events, rule.Rules, rule.Enabled); err != nil {
		e.lo.Error("error updating rule", "error", err)
		return models.RuleRecord{}, envelope.NewError(envelope.GeneralError, e.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	// Reload rules.
	e.ReloadRules()
	return result, nil
}

// CreateRule creates a new rule.
func (e *Engine) CreateRule(rule models.RuleRecord) (models.RuleRecord, error) {
	if rule.Events == nil {
		rule.Events = pq.StringArray{}
	}
	var result models.RuleRecord
	if err := e.q.InsertRule.Get(&result, rule.Name, rule.Description, rule.Type, rule.Events, rule.Rules); err != nil {
		e.lo.Error("error creating rule", "error", err)
		return models.RuleRecord{}, envelope.NewError(envelope.GeneralError, e.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	// Reload rules.
	e.ReloadRules()
	return result, nil
}

// DeleteRule returns the name of the rule removed by this request.
func (e *Engine) DeleteRule(id int) (string, error) {
	var name string
	if err := e.q.DeleteRule.Get(&name, id); err != nil {
		if err == sql.ErrNoRows {
			return "", envelope.NewError(envelope.InputError, e.i18n.T("validation.notFoundRule"), nil)
		}
		e.lo.Error("error deleting rule", "error", err)
		return "", envelope.NewError(envelope.GeneralError, e.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	e.ReloadRules()
	return name, nil
}

// UpdateRuleWeights updates the weights of the automation rules.
func (e *Engine) UpdateRuleWeights(weights map[int]int) error {
	for id, weight := range weights {
		if _, err := e.q.UpdateRuleWeight.Exec(id, weight); err != nil {
			e.lo.Error("error updating rule weight", "error", err)
			return envelope.NewError(envelope.GeneralError, e.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	}
	// Reload rules.
	e.ReloadRules()
	return nil
}

// UpdateRuleExecutionMode reports whether any rule switched to the requested mode.
func (e *Engine) UpdateRuleExecutionMode(ruleType, mode string) (bool, error) {
	res, err := e.q.UpdateRuleExecutionMode.Exec(ruleType, mode)
	if err != nil {
		e.lo.Error("error updating rule execution mode", "error", err)
		return false, envelope.NewError(envelope.GeneralError, e.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return false, nil
	}
	e.ReloadRules()
	return true, nil
}

// EvaluateNewConversationRules enqueues a new conversation for rule evaluation.
func (e *Engine) EvaluateNewConversationRules(conversation cmodels.Conversation) {
	e.closedMu.RLock()
	defer e.closedMu.RUnlock()
	if e.closed {
		return
	}
	select {
	case e.taskQueue <- ConversationTask{
		taskType:     NewConversation,
		conversation: conversation,
	}:
	default:
		// Queue is full.
		e.lo.Error("EvaluateNewConversationRules: newConversationQ is full, unable to enqueue conversation", "conversation_uuid", conversation.UUID)
	}
}

// EvaluateConversationUpdateRules enqueues a conversation for rule evaluation. previousValues carries pre-change field values for filters like previous_status.
func (e *Engine) EvaluateConversationUpdateRules(conversation cmodels.Conversation, eventType string, previousValues map[string]string, actor umodels.User) {
	if eventType == "" {
		e.lo.Error("error evaluating conversation update rules: eventType is empty")
		return
	}
	// Drop only the engine's own in-flight events; a concurrent agent update on a suppressed conversation must still evaluate.
	if actor.ID == e.systemUserID && e.isSuppressed(conversation.UUID) {
		e.lo.Debug("automation suppressed for conversation, skipping update rule evaluation", "uuid", conversation.UUID, "event_type", eventType)
		return
	}
	e.closedMu.RLock()
	defer e.closedMu.RUnlock()
	if e.closed {
		return
	}
	select {
	case e.taskQueue <- ConversationTask{
		taskType:       UpdateConversation,
		eventType:      eventType,
		conversation:   conversation,
		previousValues: previousValues,
	}:
	default:
		e.lo.Error("EvaluateConversationUpdateRules: updateConversationQ is full, unable to enqueue conversation", "conversation_uuid", conversation.UUID, "event_type", eventType)
	}
}

// EvaluateConversationUpdateRulesByID fetches conversation by ID and enqueues for rule evaluation; it has no pre-change snapshot, so previous_* filters never match.
func (e *Engine) EvaluateConversationUpdateRulesByID(conversationID int, conversationUUID, eventType string, actor umodels.User) {
	conversation, err := e.conversationStore.GetConversation(conversationID, conversationUUID, "")
	if err != nil {
		e.lo.Error("error fetching conversation", "conversation_id", conversationID, "error", err)
		return
	}
	e.EvaluateConversationUpdateRules(conversation, eventType, nil, actor)
}

// handleSilencedConversation auto-closes and suppresses downstream rules when the sender is silenced.
func (e *Engine) handleSilencedConversation(conversation cmodels.Conversation) bool {
	ss, ok := e.conversationStore.(silenceStore)
	if !ok {
		return false
	}
	email := conversation.Contact.Email.String
	if email == "" {
		return false
	}
	silenced, err := ss.IsEmailSilenced(email)
	if err != nil {
		e.lo.Error("error checking silenced sender in automation", "uuid", conversation.UUID, "error", err)
		return false
	}
	if !silenced {
		return false
	}
	e.suppress(conversation.UUID)
	defer e.unsuppress(conversation.UUID)
	if err := ss.AutoCloseSilencedConversation(conversation); err != nil {
		e.lo.Error("error auto-closing silenced conversation in automation", "uuid", conversation.UUID, "error", err)
	}
	return true
}

// handleNewConversation handles new conversation events.
func (e *Engine) handleNewConversation(conversation cmodels.Conversation) {
	e.lo.Debug("handling new conversation for automation rule evaluation", "uuid", conversation.UUID)
	if e.handleSilencedConversation(conversation) {
		return
	}
	rules := e.filterRulesByType(models.RuleTypeNewConversation, "")
	if len(rules) == 0 {
		e.lo.Debug("no rules to evaluate for new conversation rule evaluation", "uuid", conversation.UUID)
		return
	}
	e.evalConversationRules(rules, conversation, nil)
}

// handleUpdateConversation handles update conversation events with specific eventType.
func (e *Engine) handleUpdateConversation(conversation cmodels.Conversation, eventType string, previousValues map[string]string) {
	e.lo.Debug("handling update conversation for automation rule evaluation", "uuid", conversation.UUID, "event_type", eventType)
	if eventType == models.EventConversationMessageIncoming && e.handleSilencedConversation(conversation) {
		return
	}
	rules := e.filterRulesByType(models.RuleTypeConversationUpdate, eventType)
	if len(rules) == 0 {
		e.lo.Debug("no rules to evaluate for conversation update", "uuid", conversation.UUID, "event_type", eventType)
		return
	}
	e.evalConversationRules(rules, conversation, previousValues)
}

// handleTimeTrigger handles time trigger events.
func (e *Engine) handleTimeTrigger() {
	rules := e.filterRulesByType(models.RuleTypeTimeTrigger, "")
	if len(rules) == 0 {
		e.lo.Debug("no rules to evaluate for time trigger")
		return
	}
	lookbackDays := e.timeTriggerLookbackDays
	if lookbackDays <= 0 {
		lookbackDays = defaultTimeTriggerLookbackDays
	}
	var (
		createdAfter = time.Now().Add(-time.Duration(lookbackDays) * 24 * time.Hour)
		afterID      = 0
		total        = 0
		batch        = 0
	)
	e.lo.Info("starting conversation evaluation for time triggers", "rules_count", len(rules), "lookback_days", lookbackDays)
	for {
		refs, err := e.conversationStore.GetConversationsCreatedAfter(createdAfter, afterID, timeTriggerBatchSize)
		if err != nil {
			e.lo.Error("error fetching conversations for time trigger", "after_id", afterID, "batch", batch, "error", err)
			return
		}
		batch++
		e.lo.Debug("fetched conversation batch for time trigger", "batch", batch, "after_id", afterID, "count", len(refs))
		if len(refs) == 0 {
			break
		}
		for _, ref := range refs {
			conversation, err := e.conversationStore.GetConversation(0, ref.UUID, "")
			if err != nil {
				e.lo.Error("error fetching conversation for time trigger", "uuid", ref.UUID, "error", err)
				continue
			}
			e.evalConversationRules(rules, conversation, nil)
		}
		afterID = refs[len(refs)-1].ID
		total += len(refs)
		if len(refs) < timeTriggerBatchSize {
			break
		}
	}
	e.lo.Info("evaluated conversations for time triggers", "conversations_count", total, "batches", batch, "rules_count", len(rules))
}

// suppress marks a conversation as having automation actions in flight.
func (e *Engine) suppress(conversationUUID string) {
	e.suppressedMu.Lock()
	defer e.suppressedMu.Unlock()
	if e.suppressed == nil {
		e.suppressed = map[string]int{}
	}
	e.suppressed[conversationUUID]++
}

// unsuppress releases one in-flight claim on a conversation.
func (e *Engine) unsuppress(conversationUUID string) {
	e.suppressedMu.Lock()
	defer e.suppressedMu.Unlock()
	if e.suppressed[conversationUUID] <= 1 {
		delete(e.suppressed, conversationUUID)
		return
	}
	e.suppressed[conversationUUID]--
}

func (e *Engine) isSuppressed(conversationUUID string) bool {
	e.suppressedMu.Lock()
	defer e.suppressedMu.Unlock()
	return e.suppressed[conversationUUID] > 0
}

// queryRules fetches automation rules from the database.
func (e *Engine) queryRules() []models.Rule {
	var (
		rules         []models.RuleRecord
		filteredRules []models.Rule
	)
	err := e.q.GetEnabledRules.Select(&rules)
	if err != nil {
		e.lo.Error("error fetching automation rules", "error", err)
		return filteredRules
	}

	for _, rule := range rules {
		var rulesBatch []models.Rule
		if err := json.Unmarshal([]byte(rule.Rules), &rulesBatch); err != nil {
			e.lo.Error("error unmarshalling rule JSON", "error", err)
			continue
		}
		// Set values from DB.
		for i := range rulesBatch {
			rulesBatch[i].ID = rule.ID
			rulesBatch[i].Type = rule.Type
			rulesBatch[i].Events = rule.Events
			rulesBatch[i].ExecutionMode = rule.ExecutionMode
		}
		filteredRules = append(filteredRules, rulesBatch...)
	}
	return filteredRules
}

// filterRulesByType filters rules by type and event.
func (e *Engine) filterRulesByType(ruleType, eventType string) []models.Rule {
	e.rulesMu.RLock()
	defer e.rulesMu.RUnlock()

	var filteredRules []models.Rule
	for _, rule := range e.rules {
		if rule.Type == ruleType && (eventType == "" || slices.Contains(rule.Events, eventType)) {
			filteredRules = append(filteredRules, rule)
		}
	}
	return filteredRules
}
