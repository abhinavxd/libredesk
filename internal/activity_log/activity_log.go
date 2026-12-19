// Package activity manages activity logs for all users.
package activitylog

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/abhinavxd/libredesk/internal/activity_log/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/zerodha/logf"
)

// maxChangeValueLen caps each value written into a change list, so long reply or note bodies stay readable.
const maxChangeValueLen = 100

var (
	//go:embed queries.sql
	efs embed.FS

	// activityLogFields are the columns the list can filter and sort on.
	activityLogFields = dbutil.AllowedFields{
		"activity_logs": {"activity_type", "actor_id", "ip", "created_at"},
	}
)

type Manager struct {
	q    queries
	lo   *logf.Logger
	i18n *i18n.I18n
	db   *sqlx.DB
}

// Opts contains options for initializing the Manager.
type Opts struct {
	DB   *sqlx.DB
	Lo   *logf.Logger
	I18n *i18n.I18n
}

// queries contains prepared SQL queries.
type queries struct {
	GetAllActivities string     `query:"get-all-activities"`
	CountActivities  string     `query:"count-activities"`
	InsertActivity   *sqlx.Stmt `query:"insert-activity"`
}

// Actor is the agent who made a change, with the client IP the request came from.
type Actor struct {
	ID    int
	Email string
	IP    string
}

// Changes collects one readable part per changed field for an update entry. Secret values are never written.
type Changes struct {
	i18n  *i18n.I18n
	parts []string
}

// New creates and returns a new instance of the Manager.
func New(opts Opts) (*Manager, error) {
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, opts.DB, efs); err != nil {
		return nil, err
	}
	return &Manager{
		q:    q,
		lo:   opts.Lo,
		i18n: opts.I18n,
		db:   opts.DB,
	}, nil
}

// GetAll returns one page of activity logs and the total number matching the filters.
func (m *Manager) GetAll(order, orderBy, filtersJSON string, page, pageSize int, location string) ([]models.ActivityLog, int, error) {
	query, qArgs, err := m.makeQuery(page, pageSize, order, orderBy, filtersJSON, location)
	if err != nil {
		m.lo.Error("error creating activity log list query", "error", err)
		return nil, 0, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	countQuery, countArgs, err := dbutil.BuildFilterQuery(m.q.CountActivities, nil, filtersJSON, activityLogFields, nil, location)
	if err != nil {
		m.lo.Error("error creating activity log count query", "error", err)
		return nil, 0, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Keep the page and its count on the same snapshot while new activities arrive.
	tx, err := m.db.BeginTxx(context.Background(), &sql.TxOptions{
		Isolation: sql.LevelRepeatableRead,
		ReadOnly:  true,
	})
	if err != nil {
		m.lo.Error("error starting read-only transaction", "error", err)
		return nil, 0, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()

	// Execute query
	var activityLogs = make([]models.ActivityLog, 0)
	if err := tx.Select(&activityLogs, query, qArgs...); err != nil {
		m.lo.Error("error fetching activity logs", "error", err)
		return nil, 0, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	var total int
	if err := tx.Get(&total, countQuery, countArgs...); err != nil {
		m.lo.Error("error counting activity logs", "error", err)
		return nil, 0, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return activityLogs, total, nil
}

// Login records a login event for the given user.
func (al *Manager) Login(userID int, email, ip string) error {
	description := al.i18n.Ts("activityLog.agentLogin",
		"email", email,
		"userId", fmt.Sprintf("#%d", userID))
	return al.create(
		models.AgentLogin,
		description,
		userID,
		umodels.UserModel,
		userID,
		ip,
	)
}

// Logout records a logout event for the given user.
func (al *Manager) Logout(userID int, email, ip string) error {
	description := al.i18n.Ts("activityLog.agentLogout",
		"email", email,
		"userId", fmt.Sprintf("#%d", userID))
	return al.create(
		models.AgentLogout,
		description,
		userID,
		umodels.UserModel,
		userID,
		ip,
	)
}

// Away records an away event for the given user.
func (al *Manager) Away(actorID int, actorEmail, ip string, targetID int, targetEmail string) error {
	var description string
	if targetID != 0 && targetEmail != "" && (targetID != actorID || targetEmail != actorEmail) {
		description = al.i18n.Ts("activityLog.agentAway",
			"actorEmail", actorEmail,
			"actorId", fmt.Sprintf("#%d", actorID),
			"targetEmail", targetEmail,
			"targetId", fmt.Sprintf("#%d", targetID))
	} else {
		description = al.i18n.Ts("activityLog.agentAwaySelf",
			"actorEmail", actorEmail,
			"actorId", fmt.Sprintf("#%d", actorID))
	}
	return al.create(
		models.AgentAway, /* activity type*/
		description,
		actorID,           /*actor_id*/
		umodels.UserModel, /*target_model_type*/
		actorID,           /*target_model_id*/
		ip,
	)
}

// AwayReassigned records an away and reassigned event for the given user.
func (al *Manager) AwayReassigned(actorID int, actorEmail, ip string, targetID int, targetEmail string) error {
	var description string
	if targetID != 0 && targetEmail != "" && (targetID != actorID || targetEmail != actorEmail) {
		description = al.i18n.Ts("activityLog.agentAwayReassign",
			"actorEmail", actorEmail,
			"actorId", fmt.Sprintf("#%d", actorID),
			"targetEmail", targetEmail,
			"targetId", fmt.Sprintf("#%d", targetID))
	} else {
		description = al.i18n.Ts("activityLog.agentAwayReassignSelf",
			"actorEmail", actorEmail,
			"actorId", fmt.Sprintf("#%d", actorID))
	}
	return al.create(
		models.AgentAwayReassigned, /* activity type*/
		description,
		actorID,           /*actor_id*/
		umodels.UserModel, /*target_model_type*/
		actorID,           /*target_model_id*/
		ip,
	)
}

// Online records an online event for the given user.
func (al *Manager) Online(actorID int, actorEmail, ip string, targetID int, targetEmail string) error {
	var description string
	if targetID != 0 && targetEmail != "" && (targetID != actorID || targetEmail != actorEmail) {
		description = al.i18n.Ts("activityLog.agentOnline",
			"actorEmail", actorEmail,
			"actorId", fmt.Sprintf("#%d", actorID),
			"targetEmail", targetEmail,
			"targetId", fmt.Sprintf("#%d", targetID))
	} else {
		description = al.i18n.Ts("activityLog.agentOnlineSelf",
			"actorEmail", actorEmail,
			"actorId", fmt.Sprintf("#%d", actorID))
	}
	return al.create(
		models.AgentOnline, /* activity type*/
		description,
		actorID,           /*actor_id*/
		umodels.UserModel, /*target_model_type*/
		actorID,           /*target_model_id*/
		ip,
	)
}

// UserAvailability records a user availability event for the given user.
func (al *Manager) UserAvailability(actorID int, actorEmail, status, ip, targetEmail string, targetID int) error {
	switch status {
	case umodels.Online:
		if err := al.Online(actorID, actorEmail, ip, targetID, targetEmail); err != nil {
			return err
		}
	case umodels.AwayManual:
		if err := al.Away(actorID, actorEmail, ip, targetID, targetEmail); err != nil {
			return err
		}
	case umodels.AwayAndReassigning:
		if err := al.AwayReassigned(actorID, actorEmail, ip, targetID, targetEmail); err != nil {
			return err
		}
	}
	return nil
}

// PasswordSet records a password set event.
func (al *Manager) PasswordSet(actorID int, actorEmail, ip string, targetID int, targetEmail string) error {
	description := al.i18n.Ts("activityLog.agentPasswordSet",
		"actorEmail", actorEmail,
		"actorId", fmt.Sprintf("#%d", actorID),
		"targetEmail", targetEmail,
		"targetId", fmt.Sprintf("#%d", targetID))
	return al.create(
		models.AgentPasswordSet,
		description,
		actorID,
		umodels.UserModel,
		targetID,
		ip,
	)
}

// RolePermissionsChanged records a role permissions change event.
func (al *Manager) RolePermissionsChanged(actorID int, actorEmail, ip string, roleID int, roleName string, added, removed []string) error {
	var description string
	if len(removed) > 0 && len(added) > 0 {
		description = al.i18n.Ts("activityLog.rolePermissionsChanged",
			"actorEmail", actorEmail,
			"actorId", fmt.Sprintf("#%d", actorID),
			"removed", strings.Join(removed, ", "),
			"added", strings.Join(added, ", "),
			"roleName", roleName,
			"roleId", fmt.Sprintf("#%d", roleID))
	} else if len(removed) > 0 {
		description = al.i18n.Ts("activityLog.rolePermissionsRemoved",
			"actorEmail", actorEmail,
			"actorId", fmt.Sprintf("#%d", actorID),
			"permissions", strings.Join(removed, ", "),
			"roleName", roleName,
			"roleId", fmt.Sprintf("#%d", roleID))
	} else if len(added) > 0 {
		description = al.i18n.Ts("activityLog.rolePermissionsAdded",
			"actorEmail", actorEmail,
			"actorId", fmt.Sprintf("#%d", actorID),
			"permissions", strings.Join(added, ", "),
			"roleName", roleName,
			"roleId", fmt.Sprintf("#%d", roleID))
	} else {
		return nil // No changes
	}
	return al.create(
		models.AgentRolePermissionsChanged,
		description,
		actorID,
		"role",
		roleID,
		ip,
	)
}

// ContactDeleted records permanent deletion of a contact and their data.
func (al *Manager) ContactDeleted(actorID int, actorEmail, ip string, contactID int, contactEmail string) error {
	description := al.i18n.Ts("activityLog.contactDeleted",
		"actorEmail", actorEmail,
		"actorId", fmt.Sprintf("#%d", actorID),
		"contactEmail", contactEmail,
		"contactId", fmt.Sprintf("#%d", contactID))
	return al.create(
		models.ContactDeleted,
		description,
		actorID,
		umodels.UserModel,
		contactID,
		ip,
	)
}

// ContactDataExported records an export of a contact's stored data.
func (al *Manager) ContactDataExported(actorID int, actorEmail, ip string, contactID int, contactEmail string) error {
	description := al.i18n.Ts("activityLog.contactDataExported",
		"actorEmail", actorEmail,
		"actorId", fmt.Sprintf("#%d", actorID),
		"contactEmail", contactEmail,
		"contactId", fmt.Sprintf("#%d", contactID))
	return al.create(
		models.ContactDataExported,
		description,
		actorID,
		umodels.UserModel,
		contactID,
		ip,
	)
}

// Record writes an entry rendered from the i18n key with the actor's email and ID plus params, and logs a failed write without returning it.
func (m *Manager) Record(activityType string, actor Actor, targetModelType string, targetModelID int, key string, params ...string) {
	params = append([]string{"actorEmail", actor.Email, "actorId", fmt.Sprintf("#%d", actor.ID)}, params...)
	_ = m.create(activityType, formatActivity(m.i18n, key, params...), actor.ID, targetModelType, targetModelID, actor.IP)
}

// NewChanges returns an empty change list for an update entry.
func (m *Manager) NewChanges() *Changes {
	return &Changes{i18n: m.i18n}
}

// create creates a new activity log in DB.
func (m *Manager) create(activityType, activityDescription string, actorID int, targetModelType string, targetModelID int, ip string) error {
	if _, err := m.q.InsertActivity.Exec(activityType, activityDescription, actorID, targetModelType, targetModelID, ip); err != nil {
		m.lo.Error("error inserting activity log", "actor_id", actorID, "target_model", targetModelType, "target_id", targetModelID, "activity_type", activityType, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// makeQuery constructs the SQL query for fetching activity logs with filters and pagination.
func (m *Manager) makeQuery(page, pageSize int, order, orderBy, filtersJSON, location string) (string, []any, error) {
	var (
		baseQuery = m.q.GetAllActivities
		qArgs     []any
	)
	return dbutil.BuildPaginatedQuery(baseQuery, qArgs, dbutil.PaginationOptions{
		Order:    order,
		OrderBy:  orderBy,
		Page:     page,
		PageSize: pageSize,
		Location: location,
	}, filtersJSON, activityLogFields, nil)
}

// Value adds "field old -> new" when the values differ, writing None for an empty value.
func (c *Changes) Value(field, oldVal, newVal string) {
	if oldVal == newVal {
		return
	}
	c.parts = append(c.parts, formatActivity(c.i18n, "activityLog.change.value",
		"field", field,
		"old", c.display(oldVal),
		"new", c.display(newVal)))
}

// Int adds "field old -> new" when the numbers differ.
func (c *Changes) Int(field string, oldVal, newVal int) {
	c.Value(field, strconv.Itoa(oldVal), strconv.Itoa(newVal))
}

// URL adds the scheme and host of a changed URL. A change that keeps the same host is written as "field changed", since paths and queries can carry tokens.
func (c *Changes) URL(field, oldVal, newVal string) {
	if oldVal == newVal {
		return
	}
	oldHost, newHost := RedactURL(oldVal), RedactURL(newVal)
	if oldHost == newHost {
		c.SecretChanged(field, true)
		return
	}
	c.Value(field, oldHost, newHost)
}

// Bool adds "field turned on" or "field turned off" when the values differ.
func (c *Changes) Bool(field string, oldVal, newVal bool) {
	if oldVal == newVal {
		return
	}
	key := "activityLog.change.turnedOff"
	if newVal {
		key = "activityLog.change.turnedOn"
	}
	c.parts = append(c.parts, formatActivity(c.i18n, key, "field", field))
}

// Secret adds "field changed" when the values differ, without writing either value.
func (c *Changes) Secret(field, oldVal, newVal string) {
	c.SecretChanged(field, oldVal != newVal)
}

// SecretChanged adds "field changed" when changed is true, for secrets whose stored value can't be compared.
func (c *Changes) SecretChanged(field string, changed bool) {
	if !changed {
		return
	}
	c.parts = append(c.parts, formatActivity(c.i18n, "activityLog.change.secret", "field", field))
}

// List adds the items added to and removed from a list, ignoring order and duplicates.
func (c *Changes) List(field string, oldVals, newVals []string) {
	added := missingFrom(newVals, oldVals)
	removed := missingFrom(oldVals, newVals)
	switch {
	case len(added) > 0 && len(removed) > 0:
		c.parts = append(c.parts, formatActivity(c.i18n, "activityLog.change.addedRemoved",
			"field", field,
			"added", c.joinValues(added),
			"removed", c.joinValues(removed)))
	case len(added) > 0:
		c.parts = append(c.parts, formatActivity(c.i18n, "activityLog.change.added", "field", field, "values", c.joinValues(added)))
	case len(removed) > 0:
		c.parts = append(c.parts, formatActivity(c.i18n, "activityLog.change.removed", "field", field, "values", c.joinValues(removed)))
	}
}

// Len returns the number of changed fields recorded so far.
func (c *Changes) Len() int {
	return len(c.parts)
}

// Empty reports whether no field changed.
func (c *Changes) Empty() bool {
	return len(c.parts) == 0
}

// String joins the changed fields with semicolons, since list values already use commas.
func (c *Changes) String() string {
	return strings.Join(c.parts, "; ")
}

// display shortens a value for the change list and writes None for an empty one.
func (c *Changes) display(v string) string {
	if v == "" {
		return c.i18n.T("globals.terms.none")
	}
	return truncate(v)
}

// joinValues shortens each list item and joins them with commas.
func (c *Changes) joinValues(vals []string) string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, truncate(v))
	}
	return strings.Join(out, ", ")
}

// RedactURL returns only the scheme and host of a URL, dropping credentials, path and query, or "" when it can't be parsed.
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// missingFrom returns the unique items of vals that are not in other, in their original order.
func missingFrom(vals, other []string) []string {
	var out []string
	for _, v := range vals {
		if slices.Contains(other, v) || slices.Contains(out, v) {
			continue
		}
		out = append(out, v)
	}
	return out
}

// truncate cuts a value to maxChangeValueLen characters and marks the cut with "...".
func truncate(v string) string {
	r := []rune(v)
	if len(r) <= maxChangeValueLen {
		return v
	}
	return string(r[:maxChangeValueLen]) + "..."
}

// formatActivity fills the template once so braces in user values stay literal.
func formatActivity(i *i18n.I18n, key string, params ...string) string {
	pairs := make([]string, 0, len(params))
	for j := 0; j+1 < len(params); j += 2 {
		pairs = append(pairs, "{"+params[j]+"}", params[j+1])
	}
	return strings.NewReplacer(pairs...).Replace(i.T(key))
}
