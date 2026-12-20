package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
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
	name, err := app.automation.DeleteRule(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	app.activityLog.Record(almodels.AutomationRuleDeleted, activityActor(r), almodels.TargetAutomationRule, id, "activityLog.automationRuleDeleted",
		"name", name,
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

	changed, err := app.automation.UpdateRuleExecutionMode(amodels.RuleTypeNewConversation, req.Mode)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	if changed {
		// Only rules using the opposite mode are updated.
		oldMode := amodels.ExecutionModeAll
		if req.Mode == amodels.ExecutionModeAll {
			oldMode = amodels.ExecutionModeFirstMatch
		}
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
	beforeConditions, beforeActions, beforeMatch := describeRules(before.Rules)
	afterConditions, afterActions, afterMatch := describeRules(after.Rules)

	changes.Value(app.i18n.T("globals.terms.name"), before.Name, after.Name)
	changes.Value(app.i18n.T("globals.terms.type"), before.Type, after.Type)
	changes.Secret(app.i18n.T("globals.terms.description"), before.Description, after.Description)
	changes.Bool(app.i18n.T("globals.terms.enabled"), before.Enabled, after.Enabled)
	changes.List(app.i18n.Tc("globals.terms.event", 2), before.Events, after.Events)
	conditions := app.i18n.Tc("globals.terms.condition", 2)
	actions := app.i18n.Tc("globals.terms.action", 2)
	// List compares membership, so grouping, case sensitivity and action order need separate checks.
	n := changes.Len()
	changes.List(conditions, beforeConditions, afterConditions)
	if changes.Len() == n {
		changes.SecretChanged(conditions, !reflect.DeepEqual(beforeMatch, afterMatch))
	}
	n = changes.Len()
	changes.List(actions, beforeActions, afterActions)
	if changes.Len() == n {
		changes.SecretChanged(actions, !slices.Equal(beforeActions, afterActions))
	}
	if changes.Empty() {
		return
	}
	app.activityLog.Record(almodels.AutomationRuleUpdated, activityActor(r), almodels.TargetAutomationRule, after.ID, "activityLog.automationRuleUpdated",
		"name", after.Name,
		"id", fmt.Sprintf("#%d", after.ID),
		"changes", changes.String())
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

// describeRules separates the displayed values from grouping and case sensitivity that the lists omit.
func describeRules(raw json.RawMessage) (conditions, actions []string, matching []amodels.Rule) {
	if err := json.Unmarshal(raw, &matching); err != nil {
		return nil, nil, nil
	}
	for i, rule := range matching {
		matching[i].Actions = nil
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
	return conditions, actions, matching
}
