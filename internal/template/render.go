package template

import (
	"bytes"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"html/template"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	texttemplate "text/template"
	"text/template/parse"
	"time"

	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/valyala/fasthttp"
)

const (
	// Built-in templates names stored in the database.
	TmplConversationAssigned  = "Conversation assigned"
	TmplSLABreachWarning      = "SLA breach warning"
	TmplSLABreached           = "SLA breached"
	TmplMentioned             = "Mentioned in conversation"
	TmplCSATRequest           = "CSAT request"
	TmplNewReply              = "New reply from contact"
	TmplNewReplyParticipating = "New reply on participating conversation"
	TmplConversationReopened  = "Conversation reopened"

	// Built-in templates fetched from memory stored in `static` directory.
	TmplResetPassword = "reset-password"
	TmplWelcome       = "welcome"

	// Template names for rendering.
	TmplBase    = "base"
	TmplContent = "content"
)

// Whole objects in existing customer emails must keep their original fields.
var legacyFields = map[string][]string{
	"Contact":      {"FirstName", "LastName", "FullName", "Email"},
	"Recipient":    {"FirstName", "LastName", "FullName", "Email"},
	"Conversation": {"ReferenceNumber", "Subject", "Priority", "UUID"},
	"Inbox":        {"Name", "Channel"},
}

var attributeNumbers = json.WithUnmarshalers(json.UnmarshalFromFunc(decodeAttributeNumber))

type attributeFloat float64

// Both time.Time and template timestamps can be compared through their UTC instant.
type instant interface {
	UTC() time.Time
}

// An empty string stays false in template conditions and supports Format on missing dates.
type emptyTime string

// Time gives templates a readable default while retaining time.Time methods for custom layouts.
type Time struct {
	time.Time
}

func (n attributeFloat) String() string {
	return strconv.FormatFloat(float64(n), 'f', -1, 64)
}

func (emptyTime) Format(string) string { return "" }

func (t Time) String() string {
	return t.Format("02 Jan 2006, 3:04 PM MST")
}

func (t Time) Before(u instant) bool       { return t.Time.Before(u.UTC()) }
func (t Time) After(u instant) bool        { return t.Time.After(u.UTC()) }
func (t Time) Equal(u instant) bool        { return t.Time.Equal(u.UTC()) }
func (t Time) Compare(u instant) int       { return t.Time.Compare(u.UTC()) }
func (t Time) Sub(u instant) time.Duration { return t.Time.Sub(u.UTC()) }

// RenderString escapes interpolated values in staff HTML and preserves the original content on error.
func (m *Manager) RenderString(data any, content string) string {
	rendered, _ := renderString(data, content, m.funcMap)
	return rendered
}

// RenderStoredTemplate fetches a template by name and renders its body with the provided data
// without wrapping it in the base email template.
func (m *Manager) RenderStoredTemplate(name string, data any) (string, error) {
	tmpl, err := m.getByName(name)
	if err != nil {
		return "", err
	}
	rendered, err := renderString(data, tmpl.Body, m.funcMap)
	if err != nil {
		m.lo.Warn("saved template interpolation failed, using original content", "template", name, "error", err)
	}
	return rendered, nil
}

// RenderEmailWithTemplate places content verbatim inside the default outgoing email template.
func (m *Manager) RenderEmailWithTemplate(data any, content string) (string, error) {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	defaultTmpl, err := m.getDefaultOutgoingEmailTemplate()
	if err != nil && !errors.Is(err, ErrTemplateNotFound) {
		m.lo.Error("error fetching default outgoing email template", "error", err)
	}

	if defaultTmpl.Body == "" {
		return content, nil
	}

	baseTemplate, err := template.New(TmplBase).Funcs(m.funcMap).Parse(defaultTmpl.Body)
	if err != nil {
		return "", fmt.Errorf("parsing base template: %w", err)
	}

	// Only a placeholder in HTML text preserves the complete comment for substitution.
	markerID := rand.Text()
	marker := "<!--reply-" + markerID + "-->"
	baseTemplate.Funcs(template.FuncMap{
		"_libredeskReplyMarker": func() template.HTML { return template.HTML(marker) },
	})
	template.Must(baseTemplate.New(TmplContent).Parse(`{{_libredeskReplyMarker}}`))

	var rendered strings.Builder
	if err := baseTemplate.ExecuteTemplate(&rendered, TmplBase, customerTemplateData(baseTemplate, data)); err != nil {
		return "", fmt.Errorf("executing base template: %w", err)
	}

	// Reject missing placeholders and any escaped copies that would expose the marker.
	body := strings.ReplaceAll(rendered.String(), marker, content)
	if body == rendered.String() || strings.Contains(body, markerID) {
		return "", fmt.Errorf("outgoing template did not render the reply")
	}
	return body, nil
}

func (m *Manager) RenderStoredEmailTemplate(name string, data any) (string, string, error) {
	tmpl, err := m.getByName(name)
	if err != nil {
		if err == ErrTemplateNotFound {
			return "", "", fmt.Errorf("template %s not found", name)
		}
		return "", "", err
	}

	executeSubjectTemplate := func(subject string) (string, error) {
		var sb strings.Builder
		subjectTmpl, err := texttemplate.New("subject").Funcs(m.funcMap).Parse(subject)
		if err != nil {
			return "", fmt.Errorf("parsing subject template: %w", err)
		}
		if err := subjectTmpl.Execute(&sb, data); err != nil {
			return "", fmt.Errorf("executing subject template: %w", err)
		}
		// text/template prints this marker for missing and null attributes.
		return strings.ReplaceAll(sb.String(), "<no value>", ""), nil
	}

	content, err := m.RenderNotificationEmail(tmpl.Body, data)
	if err != nil {
		return "", "", err
	}

	subject, err := executeSubjectTemplate(tmpl.Subject.String)
	if err != nil {
		return "", "", err
	}

	return content, subject, nil
}

// RenderInMemoryTemplate executes an in-memory template with data and returns the rendered content.
// This is for system emails like reset password and welcome email etc.
func (m *Manager) RenderInMemoryTemplate(name string, data interface{}) (string, error) {
	m.mutex.RLock()
	defer m.mutex.RUnlock()
	var buf bytes.Buffer
	if err := m.tpls.ExecuteTemplate(&buf, name, data); err != nil {
		return "", fmt.Errorf("executing in-memory template %q: %w", name, err)
	}
	return buf.String(), nil
}

// RenderWebPage renders a template to the http.ResponseWriter with data.
func (m *Manager) RenderWebPage(ctx *fasthttp.RequestCtx, tmplFile string, data map[string]interface{}) error {
	m.mutex.RLock()
	defer m.mutex.RUnlock()
	ctx.SetContentType("text/html; charset=utf-8")
	ctx.SetStatusCode(fasthttp.StatusOK)
	// Add no-cache headers
	ctx.Response.Header.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	ctx.Response.Header.Set("Pragma", "no-cache")
	ctx.Response.Header.Set("Expires", "0")
	return m.webTpls.ExecuteTemplate(ctx, tmplFile, data)
}

func (m *Manager) RenderNotificationEmail(content string, data any) (string, error) {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	if m.notificationTpls == nil {
		return "", fmt.Errorf("notification templates are not loaded")
	}
	tmpl, err := m.notificationTpls.Clone()
	if err != nil {
		return "", fmt.Errorf("cloning notification templates: %w", err)
	}
	tmpl.Funcs(m.funcMap)
	if _, err := tmpl.New(TmplContent).Parse(content); err != nil {
		return "", fmt.Errorf("parsing notification content: %w", err)
	}
	tmpl = template.Must(tmpl.New(TmplBase).Parse(`{{ template "header" . }}{{ template "content" . }}{{ template "footer" . }}`))
	var rendered strings.Builder
	if err := tmpl.ExecuteTemplate(&rendered, TmplBase, data); err != nil {
		return "", fmt.Errorf("rendering notification email: %w", err)
	}
	return rendered.String(), nil
}

// BuildConversationData exposes display fields and decoded custom attributes to conversation templates.
func (m *Manager) BuildConversationData(conversation cmodels.Conversation, recipient, author umodels.User) map[string]any {
	loc := m.WorkspaceLocation()
	isAIComposed := author.Type == umodels.UserTypeAIAssistant
	authorData := personData(author)
	if author.IsSystemUser() {
		authorData = personData(umodels.User{})
		authorData["FullName"] = ""
	}
	var assignee umodels.UserCompact
	_ = json.Unmarshal(conversation.Assignee, &assignee)
	tags := []string{}
	if err := json.Unmarshal(conversation.Tags.JSON, &tags); err != nil || tags == nil {
		tags = []string{}
	}
	inboxEmail, inboxReplyTo := "", ""
	if conversation.InboxChannel == "email" {
		inboxEmail, inboxReplyTo = conversation.InboxMail, conversation.InboxReplyTo
	}
	return map[string]any{
		"Conversation": map[string]any{
			"ReferenceNumber":    conversation.ReferenceNumber,
			"Subject":            conversation.Subject.String,
			"Priority":           conversation.Priority.String,
			"UUID":               conversation.UUID,
			"Status":             conversation.Status.String,
			"Tags":               tags,
			"CustomAttributes":   templateAttributes(conversation.CustomAttributes),
			"CreatedAt":          templateTime(&conversation.CreatedAt, loc),
			"ClosedAt":           templateTime(conversation.ClosedAt.Ptr(), loc),
			"ResolvedAt":         templateTime(conversation.ResolvedAt.Ptr(), loc),
			"SLAPolicyName":      conversation.SlaPolicyName.String,
			"NextSLADeadlineAt":  templateTime(conversation.NextSLADeadlineAt.Ptr(), loc),
			"FirstResponseDueAt": templateTime(conversation.FirstResponseDueAt.Ptr(), loc),
			"ResolutionDueAt":    templateTime(conversation.ResolutionDueAt.Ptr(), loc),
			"NextResponseDueAt":  templateTime(conversation.NextResponseDueAt.Ptr(), loc),
		},
		"Inbox": map[string]any{
			"Name":    conversation.InboxName,
			"Channel": conversation.InboxChannel,
			"Email":   inboxEmail,
			"ReplyTo": inboxReplyTo,
		},
		"Contact": map[string]any{
			"FirstName":              conversation.Contact.FirstName,
			"LastName":               conversation.Contact.LastName,
			"FullName":               conversation.Contact.FullName(),
			"Email":                  conversation.Contact.Email.String,
			"PhoneNumber":            conversation.Contact.PhoneNumber.String,
			"PhoneNumberCountryCode": conversation.Contact.PhoneNumberCountryCode.String,
			"Country":                conversation.Contact.Country.String,
			"ExternalUserID":         conversation.Contact.ExternalUserID.String,
			"CustomAttributes":       templateAttributes(conversation.Contact.CustomAttributes),
		},
		"Assignee": map[string]any{
			"FirstName": assignee.FirstName,
			"LastName":  assignee.LastName,
			"FullName":  strings.TrimSpace(assignee.FirstName + " " + assignee.LastName),
			"Email":     conversation.AssigneeEmail.String,
		},
		"Team": map[string]any{
			"Name": conversation.AssignedTeamName.String,
		},
		"Recipient":    personData(recipient),
		"Author":       authorData,
		"IsAIComposed": isAIComposed,
	}
}

func personData(person umodels.User) map[string]any {
	return map[string]any{
		"FirstName": person.FirstName,
		"LastName":  person.LastName,
		"FullName":  person.FullName(),
		"Email":     person.Email.String,
	}
}

// templateAttributes decodes attribute objects and treats missing or invalid data as empty.
func templateAttributes(raw []byte) map[string]any {
	var attributes map[string]any
	if err := json.Unmarshal(raw, &attributes, attributeNumbers); err != nil || attributes == nil {
		return map[string]any{}
	}
	return attributes
}

// decodeAttributeNumber preserves integer IDs at any nesting depth and keeps zero false in template conditions.
func decodeAttributeNumber(dec *jsontext.Decoder, dst *any) error {
	if dec.PeekKind() != '0' {
		return errors.ErrUnsupported
	}
	token, err := dec.ReadToken()
	if err != nil {
		return err
	}
	if n, err := token.Int(); err == nil {
		*dst = n
	} else if errors.Is(err, strconv.ErrRange) {
		*dst = token.String()
	} else {
		n, err := token.Float()
		if err != nil {
			return err
		}
		*dst = attributeFloat(n)
	}
	return nil
}

// templateTime keeps dates in the workspace timezone and leaves missing dates blank.
func templateTime(value *time.Time, loc *time.Location) any {
	if value == nil || value.IsZero() {
		return emptyTime("")
	}
	return Time{Time: value.In(loc)}
}

// checkOutgoingTemplate checks for a reply placeholder and valid HTML contexts without running the layout.
func checkOutgoingTemplate(body string, funcs template.FuncMap) error {
	tmpl, err := template.New(TmplBase).Funcs(funcs).Parse(body)
	if err != nil {
		return err
	}
	template.Must(tmpl.New(TmplContent).Parse(`{{ . }}`))
	count := 0
	for _, part := range tmpl.Templates() {
		count += countContentTemplates(part.Tree.Root)
	}
	if count == 0 {
		return fmt.Errorf("outgoing template contains no reply template")
	}

	// Go checks both branches for escaping errors even when the layout never executes.
	name := "check"
	for tmpl.Lookup(name) != nil {
		name += "_"
	}
	check := template.Must(tmpl.New(name).Parse(`{{ if false }}{{ template "base" . }}{{ end }}`))
	return check.Execute(io.Discard, nil /** data **/)
}

func countContentTemplates(node parse.Node) int {
	switch node := node.(type) {
	case *parse.TemplateNode:
		if node.Name == TmplContent {
			return 1
		}
	case *parse.ListNode:
		if node == nil {
			return 0
		}
		count := 0
		for _, child := range node.Nodes {
			count += countContentTemplates(child)
		}
		return count
	case *parse.IfNode:
		return countContentTemplates(node.List) + countContentTemplates(node.ElseList)
	case *parse.RangeNode:
		return countContentTemplates(node.List) + countContentTemplates(node.ElseList)
	case *parse.WithNode:
		return countContentTemplates(node.List) + countContentTemplates(node.ElseList)
	}
	return 0
}

// customerTemplateData adds only explicitly selected fields to the maps that older templates print or range over.
func customerTemplateData(t *template.Template, data any) any {
	root, ok := data.(map[string]any)
	if !ok || root["Conversation"] == nil {
		return data
	}
	fields := make(map[string]bool)
	for _, part := range t.Templates() {
		collectTemplateFields(part.Tree.Root, fields)
	}
	out := maps.Clone(root)
	for _, name := range []string{"Assignee", "Team"} {
		if !fields[name] {
			delete(out, name)
		}
	}
	for name, keep := range legacyFields {
		values, ok := root[name].(map[string]any)
		if !ok {
			continue
		}
		selected := make(map[string]any)
		for key, value := range values {
			if slices.Contains(keep, key) || fields[name+"."+key] || fields[key] {
				selected[key] = value
			}
		}
		out[name] = selected
	}
	return out
}

// collectTemplateFields reads selectors and literal index keys from template actions, ignoring comments and HTML.
func collectTemplateFields(node parse.Node, fields map[string]bool) {
	switch n := node.(type) {
	case *parse.ListNode:
		if n != nil {
			for _, child := range n.Nodes {
				collectTemplateFields(child, fields)
			}
		}
	case *parse.ActionNode:
		collectTemplateFields(n.Pipe, fields)
	case *parse.TemplateNode:
		collectTemplateFields(n.Pipe, fields)
	case *parse.IfNode:
		collectTemplateFields(&n.BranchNode, fields)
	case *parse.WithNode:
		collectTemplateFields(&n.BranchNode, fields)
	case *parse.RangeNode:
		collectTemplateFields(&n.BranchNode, fields)
	case *parse.BranchNode:
		collectTemplateFields(n.Pipe, fields)
		collectTemplateFields(n.List, fields)
		collectTemplateFields(n.ElseList, fields)
	case *parse.PipeNode:
		if n != nil {
			for _, cmd := range n.Cmds {
				for i, arg := range cmd.Args {
					if key, ok := arg.(*parse.StringNode); ok && i >= 2 && cmd.Args[0].String() == "index" {
						fields[key.Text] = true
					}
					collectTemplateFields(arg, fields)
				}
			}
		}
	case *parse.FieldNode:
		fields[n.Ident[0]] = true
		if len(n.Ident) > 1 {
			fields[n.Ident[0]+"."+n.Ident[1]] = true
		}
	case *parse.VariableNode:
		if len(n.Ident) > 1 {
			fields[n.Ident[1]] = true
			if len(n.Ident) > 2 {
				fields[n.Ident[1]+"."+n.Ident[2]] = true
			}
		}
	case *parse.ChainNode:
		collectTemplateFields(n.Node, fields)
		fields[n.Field[0]] = true
	}
}

// renderString renders HTML fragments without applying the outgoing email layout.
func renderString(data any, content string, funcs template.FuncMap) (string, error) {
	t, err := template.New("content").Funcs(funcs).Parse(content)
	if err != nil {
		return content, err
	}
	var buf strings.Builder
	if err := t.Execute(&buf, customerTemplateData(t, data)); err != nil {
		return content, err
	}
	return buf.String(), nil
}
