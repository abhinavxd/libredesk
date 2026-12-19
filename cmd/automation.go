package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	almodels "github.com/abhinavxd/libredesk/internal/activity_log/models"
	amodels "github.com/abhinavxd/libredesk/internal/automation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

type updateAutomationRuleExecutionModeReq struct {
	Mode string `json:"mode"`
}

// handleGetAutomationRules gets all automation rules
func handleGetAutomationRules(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		typ = r.RequestCtx.QueryArgs().Peek("type")
	)
	out, err := app.automation.GetAllRules(typ)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(out)
}

// handleGetAutomationRuleByID gets an automation rule by ID
func handleGetAutomationRule(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		id, _ = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	)
	out, err := app.automation.GetRule(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(out)
}

// handleToggleAutomationRule toggles an automation rule
func handleToggleAutomationRule(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		id, _ = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	)
	toggledRule, err := app.automation.ToggleRule(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	toggleKey := "activityLog.automationRuleDisabled"
	if toggledRule.Enabled {
		toggleKey = "activityLog.automationRuleEnabled"
	}
	app.activityLog.Record(almodels.AutomationRuleUpdated, activityActor(r), almodels.TargetAutomationRule, id, toggleKey,
		"name", toggledRule.Name,
		"id", fmt.Sprintf("#%d", id))
	return r.SendEnvelope(toggledRule)
}

// handleUpdateAutomationRule updates an automation rule
func handleUpdateAutomationRule(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		rule    = amodels.RuleRecord{}
		id, err = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	)
	if err != nil || id == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}

	if err := r.Decode(&rule, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}

	before, err := app.automation.GetRule(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	updatedRule, err := app.automation.UpdateRule(id, rule)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	logAutomationRuleChanges(r, before, updatedRule)

	return r.SendEnvelope(updatedRule)
}

// handleCreateAutomationRule creates a new automation rule
func handleCreateAutomationRule(r *fastglue.Request) error {
	var (
		app  = r.Context.(*App)
		rule = amodels.RuleRecord{}
	)
	if err := r.Decode(&rule, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}
	createdRule, err := app.automation.CreateRule(rule)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(createdRule)
}

// handleDeleteAutomationRule deletes an automation rule
func handleDeleteAutomationRule(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)

		id, err = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	)
	if err != nil || id == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	rule, err := app.automation.GetRule(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err = app.automation.DeleteRule(id); err != nil {
		return sendErrorEnvelope(r, err)
	}

	app.activityLog.Record(almodels.AutomationRuleDeleted, activityActor(r), almodels.TargetAutomationRule, id, "activityLog.automationRuleDeleted",
		"name", rule.Name,
		"id", fmt.Sprintf("#%d", id))

	return r.SendEnvelope(true)
}

// handleUpdateAutomationRuleWeights updates the weights of the automation rules
func handleUpdateAutomationRuleWeights(r *fastglue.Request) error {
	var (
		app     = r.Context.(*App)
		weights = make(map[int]int)
	)
	if err := r.Decode(&weights, "json"); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("errors.parsingRequest"), nil, envelope.InputError)
	}
	err := app.automation.UpdateRuleWeights(weights)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleUpdateAutomationRuleExecutionMode updates the execution mode of the automation rules for a given type
func handleUpdateAutomationRuleExecutionMode(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req = updateAutomationRuleExecutionModeReq{}
	)

	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}

	if req.Mode != amodels.ExecutionModeAll && req.Mode != amodels.ExecutionModeFirstMatch {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("automation.invalidRuleExecutionMode"), nil, envelope.InputError)
	}

	oldMode := currentExecutionMode(app)

	// Only new conversation rules can be updated as they are the only ones that have execution mode.
	if err := app.automation.UpdateRuleExecutionMode(amodels.RuleTypeNewConversation, req.Mode); err != nil {
		return sendErrorEnvelope(r, err)
	}

	// With no new conversation rules there's no stored mode, and the update changes nothing.
	if oldMode != "" && oldMode != req.Mode {
		app.activityLog.Record(almodels.AutomationRuleUpdated, activityActor(r), almodels.TargetAutomationRule, 0 /** target_model_id **/, "activityLog.automationExecutionModeChanged",
			"old", executionModeLabel(app, oldMode),
			"new", executionModeLabel(app, req.Mode))
	}

	return r.SendEnvelope(true)
}

// logAutomationRuleChanges records the name, events, conditions and actions that differ between two versions of a rule.
func logAutomationRuleChanges(r *fastglue.Request, before, after amodels.RuleRecord) {
	var (
		app     = r.Context.(*App)
		changes = app.activityLog.NewChanges()
	)
	beforeConditions, beforeActions := describeRules(before.Rules)
	afterConditions, afterActions := describeRules(after.Rules)

	changes.Value(app.i18n.T("globals.terms.name"), before.Name, after.Name)
	changes.Bool(app.i18n.T("globals.terms.enabled"), before.Enabled, after.Enabled)
	changes.List(app.i18n.Tc("globals.terms.event", 2), before.Events, after.Events)
	changes.List(app.i18n.Tc("globals.terms.condition", 2), beforeConditions, afterConditions)
	changes.List(app.i18n.Tc("globals.terms.action", 2), beforeActions, afterActions)
	// Reordered actions and changed match operators keep the same condition and action lists.
	changes.SecretChanged(app.i18n.T("activityLog.field.otherSettings"), changes.Empty() && !jsonEqual(before.Rules, after.Rules))
	if changes.Empty() {
		return
	}
	app.activityLog.Record(almodels.AutomationRuleUpdated, activityActor(r), almodels.TargetAutomationRule, after.ID, "activityLog.automationRuleUpdated",
		"name", after.Name,
		"id", fmt.Sprintf("#%d", after.ID),
		"changes", changes.String())
}

// currentExecutionMode returns the execution mode stored on new conversation rules, or "" when there are none.
func currentExecutionMode(app *App) string {
	rules, err := app.automation.GetAllRules([]byte(amodels.RuleTypeNewConversation))
	if err != nil || len(rules) == 0 {
		return ""
	}
	return rules[0].ExecutionMode
}

// executionModeLabel returns the label the automation settings page shows for an execution mode.
func executionModeLabel(app *App, mode string) string {
	switch mode {
	case amodels.ExecutionModeAll:
		return app.i18n.T("admin.automation.executeAllMatchingRules")
	case amodels.ExecutionModeFirstMatch:
		return app.i18n.T("admin.automation.executeFirstMatchingRule")
	}
	return mode
}

// describeRules renders each condition as "field operator value" and each action as its type followed by its values, from a stored rules JSON.
func describeRules(raw json.RawMessage) (conditions, actions []string) {
	var rules []amodels.Rule
	if err := json.Unmarshal(raw, &rules); err != nil {
		return nil, nil
	}
	for _, rule := range rules {
		for _, group := range rule.Groups {
			for _, c := range group.Rules {
				conditions = append(conditions, strings.TrimSpace(c.Field+" "+c.Operator+" "+c.Value))
			}
		}
		for _, a := range rule.Actions {
			parts := append([]string{a.Type}, a.Value...)
			parts = append(parts, a.Recipients...)
			if a.Subject != "" {
				parts = append(parts, a.Subject)
			}
			if a.Message != "" {
				parts = append(parts, a.Message)
			}
			actions = append(actions, strings.Join(parts, " "))
		}
	}
	return conditions, actions
}
