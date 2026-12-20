// Package template manages templates including creation, retrieval and rendering.
package template

import (
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/abhinavxd/libredesk/internal/template/models"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/zerodha/logf"
)

var (
	//go:embed queries.sql
	efs                   embed.FS
	ErrTemplateNotFound   = errors.New("template not found")
	TypeEmailOutgoing     = "email_outgoing"
	TypeEmailNotification = "email_notification"
)

// Manager handles template-related operations.
type Manager struct {
	mutex            sync.RWMutex
	tpls             *template.Template
	notificationTpls *template.Template
	webTpls          *template.Template
	funcMap          template.FuncMap
	location         *time.Location
	q                queries
	lo               *logf.Logger
	i18n             *i18n.I18n
}

// queries contains prepared SQL queries.
type queries struct {
	InsertTemplate     *sqlx.Stmt `query:"insert"`
	UpdateTemplate     *sqlx.Stmt `query:"update"`
	DeleteTemplate     *sqlx.Stmt `query:"delete"`
	GetDefaultTemplate *sqlx.Stmt `query:"get-default"`
	GetAllTemplates    *sqlx.Stmt `query:"get-all"`
	GetTemplate        *sqlx.Stmt `query:"get-template"`
	GetByName          *sqlx.Stmt `query:"get-by-name"`
	IsBuiltIn          *sqlx.Stmt `query:"is-builtin"`
}

// New creates and returns a new instance of the Manager.
func New(lo *logf.Logger, db *sqlx.DB, webTpls *template.Template, tpls *template.Template, funcMap template.FuncMap, i18n *i18n.I18n, timezone string) (*Manager, error) {
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		return nil, err
	}
	m := &Manager{q: q, lo: lo, i18n: i18n}
	if err := m.Reload(webTpls, tpls, funcMap, timezone); err != nil {
		return nil, err
	}
	return m, nil
}

// Update updates a new template with the given name, and body.
func (m *Manager) Update(id int, t models.Template) (models.Template, error) {
	if t.IsDefault {
		t.Type = TypeEmailOutgoing
	}
	if err := m.validateOutgoingTemplate(t); err != nil {
		return models.Template{}, err
	}
	var result models.Template
	if err := m.q.UpdateTemplate.Get(&result, id, t.Name, t.Body, t.IsDefault, t.Subject, t.Type); err != nil {
		if dbutil.IsUniqueViolationError(err) && t.IsDefault {
			return models.Template{}, envelope.NewError(envelope.ConflictError, m.i18n.T("template.defaultTemplateAlreadyExists"), nil /** data **/)
		}
		m.lo.Error("error updating template", "error", err)
		return models.Template{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return result, nil
}

// Create creates a template.
func (m *Manager) Create(t models.Template) (models.Template, error) {
	if t.IsDefault {
		t.Type = TypeEmailOutgoing
	}
	if err := m.validateOutgoingTemplate(t); err != nil {
		return models.Template{}, err
	}
	var result models.Template
	if err := m.q.InsertTemplate.Get(&result, t.Name, t.Body, t.IsDefault, t.Subject, t.Type); err != nil {
		if dbutil.IsUniqueViolationError(err) && t.IsDefault {
			return models.Template{}, envelope.NewError(envelope.ConflictError, m.i18n.T("template.defaultTemplateAlreadyExists"), nil /** data **/)
		}
		m.lo.Error("error inserting template", "error", err)
		return models.Template{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return result, nil
}

// GetAll returns all templates by type.
func (m *Manager) GetAll(typ string) ([]models.Template, error) {
	var templates = make([]models.Template, 0)
	if err := m.q.GetAllTemplates.Select(&templates, typ); err != nil {
		m.lo.Error("error fetching templates", "error", err)
		return templates, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return templates, nil
}

// Get returns a template by id.
func (m *Manager) Get(id int) (models.Template, error) {
	var templates = models.Template{}
	if err := m.q.GetTemplate.Get(&templates, id); err != nil {
		if err == sql.ErrNoRows {
			return templates, envelope.NewError(envelope.NotFoundError, m.i18n.T("validation.notFoundTemplate"), nil)
		}
		m.lo.Error("error fetching template", "error", err)
		return templates, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return templates, nil
}

// Delete deletes a template by id.
func (m *Manager) Delete(id int) error {
	// Do not allow deletion of built-in templates.
	isBuiltIn, err := m.isBuiltIn(id)
	if err != nil {
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if isBuiltIn {
		return envelope.NewError(envelope.PermissionError, m.i18n.T("template.cannotDeleteBuiltInTemplate"), nil)
	}
	if _, err := m.q.DeleteTemplate.Exec(id); err != nil {
		m.lo.Error("error deleting template", "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// DefaultOutgoingEmailTemplateContains reports whether the default outgoing email template body contains s.
func (m *Manager) DefaultOutgoingEmailTemplateContains(s string) bool {
	t, err := m.getDefaultOutgoingEmailTemplate()
	if err != nil {
		return false
	}
	return strings.Contains(t.Body, s)
}

// isBuiltIn returns true if the template is built-in.
func (m *Manager) isBuiltIn(id int) (bool, error) {
	var isBuiltIn bool
	if err := m.q.IsBuiltIn.Get(&isBuiltIn, id); err != nil {
		m.lo.Error("error fetching template", "error", err)
		return false, fmt.Errorf("error fetching template(%d) by id: %w", id, err)
	}
	return isBuiltIn, nil
}

// getDefaultOutgoingEmailTemplate returns the default outgoing email template.
func (m *Manager) getDefaultOutgoingEmailTemplate() (models.Template, error) {
	var template models.Template
	if err := m.q.GetDefaultTemplate.Get(&template); err != nil {
		if err == sql.ErrNoRows {
			return template, ErrTemplateNotFound
		}
		m.lo.Error("error fetching default template", "error", err)
		return template, fmt.Errorf("error fetching default template: %w", err)
	}
	return template, nil
}

// getByName returns a template by name.
func (m *Manager) getByName(name string) (models.Template, error) {
	var template models.Template
	if err := m.q.GetByName.Get(&template, name); err != nil {
		if err == sql.ErrNoRows {
			return template, ErrTemplateNotFound
		}
		m.lo.Error("error fetching default template", "error", err)
		return template, fmt.Errorf("error fetching template(%s) by name: %w", name, err)
	}
	return template, nil
}

// Reload updates the templates, functions and workspace timezone together.
func (m *Manager) Reload(webTpls, tpls *template.Template, funcMap template.FuncMap, timezone string) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	var notificationTpls *template.Template
	if tpls != nil {
		var err error
		notificationTpls, err = tpls.Clone()
		if err != nil {
			return fmt.Errorf("cloning notification templates: %w", err)
		}
	}
	m.webTpls = webTpls
	m.tpls = tpls
	m.notificationTpls = notificationTpls
	m.funcMap = template.FuncMap{}
	maps.Copy(m.funcMap, comparisonFuncs)
	maps.Copy(m.funcMap, funcMap)
	m.location, _ = time.LoadLocation(stringutil.NormalizeTimezone(timezone))
	return nil
}

func (m *Manager) WorkspaceLocation() *time.Location {
	m.mutex.RLock()
	defer m.mutex.RUnlock()
	if m.location == nil {
		return time.UTC
	}
	return m.location
}

func (m *Manager) validateOutgoingTemplate(t models.Template) error {
	if t.Type != TypeEmailOutgoing && !t.IsDefault {
		return nil
	}
	m.mutex.RLock()
	defer m.mutex.RUnlock()
	if err := checkOutgoingTemplate(t.Body, m.funcMap); err != nil {
		return envelope.NewError(envelope.InputError, m.i18n.Ts("template.invalidOutgoingTemplate", "content", `{{ template "content" . }}`), nil /** data **/)
	}
	return nil
}
