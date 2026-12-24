package template

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/template/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/valyala/fasthttp"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

var notificationSeedPattern = regexp.MustCompile(`(?s)VALUES\s*\(\s*'email_notification'::template_type,\s*'((?:''|[^'])*)'\s*,\s*false,\s*'([^']+)'`)

func TestDefaultTemplateConflict(t *testing.T) {
	db := testutil.NewDB(t, "default_template_conflict")
	lo := logf.New(logf.Opts{})
	m, err := New(&lo, db, nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, testutil.NewI18n(t), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.Create(models.Template{Name: "First", Type: TypeEmailOutgoing, IsDefault: true, Body: `{{ template "content" . }}`})
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.Create(models.Template{Name: "Second", Type: TypeEmailOutgoing, Body: `{{ template "content" . }}`})
	if err != nil {
		t.Fatal(err)
	}
	second.IsDefault = true
	for _, save := range []func() (models.Template, error){
		func() (models.Template, error) { return m.Create(second) },
		func() (models.Template, error) { return m.Update(second.ID, second) },
	} {
		_, err := save()
		var conflict envelope.Error
		if !errors.As(err, &conflict) || conflict.ErrorType != envelope.ConflictError {
			t.Fatalf("expected an actionable conflict, got %v", err)
		}
		current, err := m.getDefaultOutgoingEmailTemplate()
		if err != nil || current.ID != first.ID {
			t.Fatalf("default changed after rejected save: %+v, %v", current, err)
		}
	}
	first.IsDefault = false
	if _, err := m.Update(first.ID, first); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Update(second.ID, second); err != nil {
		t.Fatal(err)
	}
	current, err := m.getDefaultOutgoingEmailTemplate()
	if err != nil || current.ID != second.ID {
		t.Fatalf("default did not switch: %+v, %v", current, err)
	}
}

func TestUpdateDefaultTemplateType(t *testing.T) {
	db := testutil.NewDB(t, "default_template_type")
	lo := logf.New(logf.Opts{})
	m, err := New(&lo, db, nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, testutil.NewI18n(t), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := m.Create(models.Template{Name: "Layout", Type: TypeEmailOutgoing, Body: `{{ template "content" . }}`})
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{TypeEmailNotification, "", "invalid", TypeEmailOutgoing} {
		candidate := saved
		candidate.Type = typ
		candidate.IsDefault = true
		updated, err := m.Update(saved.ID, candidate)
		if err != nil || updated.Type != TypeEmailOutgoing || !updated.IsDefault {
			t.Fatalf("default type %q was not normalized: %+v, %v", typ, updated, err)
		}
		stored, err := m.Get(saved.ID)
		if err != nil || stored.Type != TypeEmailOutgoing || !stored.IsDefault {
			t.Fatalf("incorrect persisted default: %+v, %v", stored, err)
		}
		candidate.Body = "<p>No reply placeholder</p>"
		if _, err := m.Update(saved.ID, candidate); err == nil {
			t.Fatalf("accepted default type %q without a reply", typ)
		}
	}
	saved.Type = TypeEmailNotification
	saved.Body = "<p>Notification</p>"
	updated, err := m.Update(saved.ID, saved)
	if err != nil || updated.Type != TypeEmailNotification || updated.IsDefault {
		t.Fatalf("changed nondefault notification type: %+v, %v", updated, err)
	}
}

func TestValidateOutgoingTemplate(t *testing.T) {
	m := &Manager{i18n: testutil.NewI18n(t)}
	for _, tc := range []struct {
		name string
		body string
		ok   bool
	}{
		{"empty", "", false},
		{"missing", "<p>Header</p>", false},
		{"single", `{{ template "content" . }}`, true},
		{"duplicate", `{{ template "content" . }}{{ template "content" . }}`, true},
		{"triple", `{{ template "content" . }}{{ template "content" . }}{{ template "content" . }}`, true},
		{"trimmed duplicate", `{{- template "content" . -}}<p>Footer</p>{{- template "content" . -}}`, true},
		{"comment only", `{{/* template "content" . */}}`, false},
		{"comment and single", `{{/* template "content" . */}}{{ template "content" . }}`, true},
		{"malformed", `{{ template "content" .`, false},
		{"unfinished HTML context", `<a href="{{ .Contact.Email }}{{ template "content" . }}`, false},
		{"different branch contexts", `{{ if .Show }}<a href="{{ else }}<p>{{ end }}{{ template "content" . }}`, false},
		{"complete conditional URLs", `{{ if .Contact.Email }}<a href="mailto:{{ .Contact.Email }}">Contact</a>{{ else }}<a href="https://example.com/">Contact</a>{{ end }}{{ template "content" . }}`, true},
		{"wrong name", `{{ template "contents" . }}`, false},
		{"literal template text", `{{ printf "%s" "{{ template \"content\" . }}" }}`, false},
		{"nested wrappers", `{{ define "inner" }}{{ template "content" . }}{{ end }}{{ define "outer" }}{{ template "inner" . }}{{ end }}{{ template "outer" . }}`, true},
		{"nested duplicate", `{{ define "inner" }}{{ template "content" . }}{{ end }}{{ define "outer" }}{{ template "inner" . }}{{ template "inner" . }}{{ end }}{{ template "outer" . }}`, true},
		{"unused duplicate", `{{ define "unused" }}{{ template "content" . }}{{ template "content" . }}{{ end }}{{ template "content" . }}`, true},
		{"duplicate alternatives", `{{ if .Show }}{{ template "content" . }}{{ template "content" . }}{{ else }}{{ template "content" . }}{{ template "content" . }}{{ end }}`, true},
		{"nested alternatives", `{{ if .Show }}{{ with .Author }}{{ template "content" . }}{{ else }}{{ template "content" . }}{{ end }}{{ else }}{{ template "content" . }}{{ end }}`, true},
		{"dynamic conditional", `{{ template "content" . }}{{ if .Show }}{{ template "content" . }}{{ end }}`, true},
		{"alternatives", `{{ if .Show }}{{ template "content" . }}{{ else }}{{ template "content" . }}{{ end }}`, true},
		{"with alternatives", `{{ with .Author }}{{ template "content" . }}{{ else }}{{ template "content" . }}{{ end }}`, true},
		{"duplicate with alternatives", `{{ template "content" . }}{{ with .Author }}{{ template "content" . }}{{ else }}{{ template "content" . }}{{ end }}`, true},
		{"unused definition", `{{ define "unused" }}{{ template "content" . }}{{ end }}{{ template "content" . }}`, true},
		{"wrapper named check", `{{ define "check" }}{{ template "content" . }}{{ end }}{{ template "check" . }}`, true},
		{"single wrapper", `{{ define "wrapper" }}{{ template "content" . }}{{ end }}{{ template "wrapper" . }}`, true},
		{"repeated wrapper", `{{ define "wrapper" }}{{ template "content" . }}{{ end }}{{ template "wrapper" . }}{{ template "wrapper" . }}`, true},
		{"previous messages", `{{ template "content" . }}{{ range .PreviousMessages }}{{ .Content }}{{ end }}`, true},
		{"dynamic loop", `{{ range . }}{{ template "content" . }}{{ end }}`, true},
		{"recursive definition", `{{ define "wrapper" }}{{ template "wrapper" . }}{{ end }}{{ template "wrapper" . }}{{ template "content" . }}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := m.validateOutgoingTemplate(models.Template{Type: TypeEmailOutgoing, Body: tc.body})
			if (err == nil) != tc.ok {
				t.Fatalf("validation error = %v, want valid = %v", err, tc.ok)
			}
		})
	}
}

func TestValidateOutgoingTemplateDoesNotExecuteFunctions(t *testing.T) {
	m := &Manager{i18n: testutil.NewI18n(t), funcMap: template.FuncMap{
		"mustNotRun": func() string {
			t.Fatal("validation executed a template function")
			return ""
		},
	}}
	err := m.validateOutgoingTemplate(models.Template{Type: TypeEmailOutgoing, Body: `{{ mustNotRun }}{{ template "content" . }}`})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRenderString(t *testing.T) {
	m := &Manager{}
	conv := cmodels.Conversation{
		Contact: cmodels.ConversationContact{FirstName: "<i>Sam</i>", LastName: `O'Neil "Jr" & Co`},
		Subject: null.StringFrom("Café & 日本語 {{ .Author.FirstName }}"),
	}
	data := m.BuildConversationData(conv, umodels.User{}, umodels.User{FirstName: "Alex"})
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{
			"editor formatting and customer markup",
			`<p>Hello <strong>{{ .Contact.FirstName }}</strong></p>`,
			`<p>Hello <strong>&lt;i&gt;Sam&lt;/i&gt;</strong></p>`,
		},
		{
			"subject with literal template syntax",
			`<p>Regarding {{ .Conversation.Subject }}</p>`,
			`<p>Regarding Café &amp; 日本語 {{ .Author.FirstName }}</p>`,
		},
		{
			"quoted attribute and formatted link",
			`<a href="https://example.com/help" title="{{ .Contact.LastName }}"><em>Help</em></a>`,
			`<a href="https://example.com/help" title="O&#39;Neil &#34;Jr&#34; &amp; Co"><em>Help</em></a>`,
		},
		{
			"same value in URL and link text",
			`<a href="/search?q={{ .Contact.FirstName }}">{{ .Contact.FirstName }}</a>`,
			`<a href="/search?q=%3ci%3eSam%3c%2fi%3e">&lt;i&gt;Sam&lt;/i&gt;</a>`,
		},
		{
			"missing email uses fallback",
			`{{ if .Contact.Email }}{{ .Contact.Email }}{{ else }}Hello {{ .Author.FirstName }}{{ end }}`,
			"Hello Alex",
		},
		{
			"editor entities remain intact",
			`<p>A &amp; B<br>{{ .Contact.FirstName }}</p>`,
			`<p>A &amp; B<br>&lt;i&gt;Sam&lt;/i&gt;</p>`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := m.RenderString(data, tc.body); got != tc.want {
				t.Fatalf("reply = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("preserve original on parse or execution error", func(t *testing.T) {
		for _, body := range []string{`<p>{{ .Contact.FirstName</p>`, `{{ .Contact.FirstName }} {{ index .Contact.FirstName 1000 }}`} {
			if got := m.RenderString(data, body); got != body {
				t.Fatalf("reply = %q, want original %q", got, body)
			}
		}
	})
}

func TestStoredEmailSubjectAndBody(t *testing.T) {
	db := testutil.NewDB(t, "stored_email_subject_body")
	lo := logf.New(logf.Opts{})
	layout := template.Must(template.New("base").Parse(`{{ define "header" }}<html>{{ end }}{{ define "footer" }}</html>{{ end }}`))
	m, err := New(&lo, db, nil /** webTpls **/, layout, nil /** funcMap **/, testutil.NewI18n(t), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := m.Create(models.Template{
		Name: "Subject and body", Type: TypeEmailNotification,
		Subject: null.StringFrom(`Re: {{ .Conversation.Subject }} [{{ index .Contact.CustomAttributes "missing" }}{{ .Contact.CustomAttributes.empty }}{{ .Contact.CustomAttributes.plan }}]`),
		Body:    "<p>{{ .Conversation.Subject }}</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	conv := cmodels.Conversation{
		Subject: null.StringFrom("A & <b>B</b>"),
		Contact: cmodels.ConversationContact{CustomAttributes: json.RawMessage(`{"empty":null,"plan":"Pro"}`)},
	}
	data := m.BuildConversationData(conv, umodels.User{}, umodels.User{})
	body, subject, err := m.RenderStoredEmailTemplate(saved.Name, data)
	if err != nil {
		t.Fatal(err)
	}
	if subject != "Re: A & <b>B</b> [Pro]" || body != "<html><p>A &amp; &lt;b&gt;B&lt;/b&gt;</p></html>" {
		t.Fatalf("unexpected subject %q or body %q", subject, body)
	}
}

func TestDefaultOutgoingEmail(t *testing.T) {
	db := testutil.NewDB(t, "default_outgoing_email")
	lo := logf.New(logf.Opts{})
	m, err := New(&lo, db, nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, testutil.NewI18n(t), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	defaults, err := os.ReadFile("../../frontend/apps/main/src/features/admin/templates/defaults.js")
	if err != nil {
		t.Fatal(err)
	}
	_, source, ok := strings.Cut(string(defaults), "DEFAULT_OUTGOING_TEMPLATE_BODY = `")
	layout, _, closed := strings.Cut(source, "`")
	if !ok || !closed {
		t.Fatal("missing outgoing layout in the admin template defaults")
	}
	if _, err := m.Create(models.Template{Name: "Default", Body: layout, Type: TypeEmailOutgoing, IsDefault: true}); err != nil {
		t.Fatal(err)
	}
	conv := cmodels.Conversation{ReferenceNumber: "42", Contact: cmodels.ConversationContact{FirstName: "A & B"}}
	recipient := umodels.User{FirstName: conv.Contact.FirstName}
	t.Run("formatted reply and signature", func(t *testing.T) {
		data := m.BuildConversationData(conv, recipient, umodels.User{FirstName: "Alex"})
		const reply = `<p><strong>Thanks</strong> <a href="https://example.com/help">Help</a></p>`
		got, err := m.RenderEmailWithTemplate(data, m.RenderString(data, reply))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Hi A &amp; B,", reply, "Best regards,", "Alex"} {
			if strings.Count(got, want) != 1 {
				t.Errorf("expected %q once in %s", want, got)
			}
		}
	})
	t.Run("automated survey keeps all rating links without an agent signature", func(t *testing.T) {
		data := m.BuildConversationData(conv, recipient, umodels.User{Email: null.StringFrom(umodels.SystemUserEmail)})
		const link = "https://example.com/survey/42"
		data["CSATLink"] = link
		survey, err := m.RenderStoredTemplate(TmplCSATRequest, data)
		if err != nil {
			t.Fatal(err)
		}
		got, err := m.RenderEmailWithTemplate(data, survey)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(got, "Hi A &amp; B,") != 1 || strings.Contains(got, "Best regards,") || !strings.Contains(got, "#42") {
			t.Fatalf("unexpected survey greeting, signature or conversation reference: %s", got)
		}
		for rating := 1; rating <= 5; rating++ {
			want := fmt.Sprintf(`href="%s?rating=%d"`, link, rating)
			if strings.Count(got, want) != 1 {
				t.Errorf("expected one rating link %q", want)
			}
		}
	})
}

func TestStoredSurveyLink(t *testing.T) {
	db := testutil.NewDB(t, "stored_survey_link")
	lo := logf.New(logf.Opts{})
	m, err := New(&lo, db, nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, testutil.NewI18n(t), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := m.Create(models.Template{
		Name: "Survey link", Type: TypeEmailNotification,
		Body: `<a href="{{ .CSATLink }}?rating=5">Rate {{ .Recipient.FirstName }}</a>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		link string
		want string
	}{
		{"survey URL", "https://example.com/survey/42", "https://example.com/survey/42?rating=5"},
		{"unsupported scheme", "custom:survey", "#ZgotmplZ?rating=5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := m.BuildConversationData(cmodels.Conversation{}, umodels.User{FirstName: "A & B"}, umodels.User{})
			data["CSATLink"] = tc.link
			got, err := m.RenderStoredTemplate(saved.Name, data)
			want := `<a href="` + tc.want + `">Rate A &amp; B</a>`
			if err != nil || got != want {
				t.Fatalf("survey = %q, want %q, error = %v", got, want, err)
			}
		})
	}
}

func TestStoredTemplateErrors(t *testing.T) {
	db := testutil.NewDB(t, "stored_template_errors")
	lo := logf.New(logf.Opts{})
	layout := template.Must(template.New("base").Parse(`{{ define "header" }}<html>{{ end }}{{ define "footer" }}</html>{{ end }}`))
	m, err := New(&lo, db, nil /** webTpls **/, layout, nil /** funcMap **/, testutil.NewI18n(t), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	data := map[string]any{"Name": "Alex"}
	t.Run("missing template", func(t *testing.T) {
		if got, err := m.RenderStoredTemplate("missing", data); !errors.Is(err, ErrTemplateNotFound) || got != "" {
			t.Fatalf("missing template returned %q, %v", got, err)
		}
		body, subject, err := m.RenderStoredEmailTemplate("missing", data)
		if err == nil || !strings.Contains(err.Error(), "missing") || body != "" || subject != "" {
			t.Fatalf("missing email returned %q, %q, %v", body, subject, err)
		}
	})
	for _, tc := range []struct {
		name    string
		body    string
		subject string
		wantErr string
	}{
		{"broken body", "Hello {{", "Notice", "parsing notification content"},
		{"broken subject", "Hello", "Notice {{", "parsing subject template"},
		{"invalid subject field", "Hello", "Notice {{ .Name.Unknown }}", "executing subject template"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved, err := m.Create(models.Template{
				Name: tc.name, Type: TypeEmailNotification, Body: tc.body, Subject: null.StringFrom(tc.subject),
			})
			if err != nil {
				t.Fatal(err)
			}
			body, subject, err := m.RenderStoredEmailTemplate(saved.Name, data)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) || body != "" || subject != "" {
				t.Fatalf("expected %q without partial output, got %q, %q, %v", tc.wantErr, body, subject, err)
			}
		})
	}
	t.Run("standalone body preserves original on error", func(t *testing.T) {
		const original = "Hello {{ .Name.Unknown }}"
		saved, err := m.Create(models.Template{Name: "Standalone", Type: TypeEmailNotification, Body: original})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.RenderStoredTemplate(saved.Name, data); err != nil || got != original {
			t.Fatalf("standalone body = %q, %v", got, err)
		}
	})
	t.Run("database unavailable", func(t *testing.T) {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		body, subject, err := m.RenderStoredEmailTemplate("missing", data)
		if err == nil || !strings.Contains(err.Error(), "fetching template") || body != "" || subject != "" {
			t.Fatalf("lookup failure returned %q, %q, %v", body, subject, err)
		}
		const reply = "<p>Support reply</p>"
		if got, err := m.RenderEmailWithTemplate(data, reply); err != nil || got != reply {
			t.Fatalf("layout lookup failure lost the reply: %q, %v", got, err)
		}
	})
}

func TestRenderWebPage(t *testing.T) {
	m := &Manager{webTpls: template.Must(template.New("page").Parse("<p>{{ .Name }}</p>"))}
	var ctx fasthttp.RequestCtx
	data := map[string]any{"Name": "<i>Sam</i>"}
	if err := m.RenderWebPage(&ctx, "page", data); err != nil {
		t.Fatal(err)
	}
	if got := string(ctx.Response.Body()); got != "<p>&lt;i&gt;Sam&lt;/i&gt;</p>" {
		t.Fatalf("unexpected page %q", got)
	}
	if ctx.Response.StatusCode() != fasthttp.StatusOK || string(ctx.Response.Header.ContentType()) != "text/html; charset=utf-8" {
		t.Fatalf("expected HTML response, got %s", ctx.Response.Header.String())
	}
	for key, want := range map[string]string{
		"Cache-Control": "no-store, no-cache, must-revalidate, max-age=0",
		"Pragma":        "no-cache",
		"Expires":       "0",
	} {
		if got := string(ctx.Response.Header.Peek(key)); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestEmailTemplateAvailability(t *testing.T) {
	m := &Manager{}
	data := map[string]any{"Name": "Alex"}
	if got, err := m.RenderNotificationEmail("Hello", data); err == nil || got != "" {
		t.Fatalf("unloaded templates returned %q, %v", got, err)
	}
	m = emailTemplateManager(t)
	if got, err := m.RenderInMemoryTemplate("missing", data); err == nil || got != "" {
		t.Fatalf("missing system template returned %q, %v", got, err)
	}
	// Go refuses to clone a template after its first execution.
	if err := m.notificationTpls.ExecuteTemplate(io.Discard, "header", data); err != nil {
		t.Fatal(err)
	}
	if got, err := m.RenderNotificationEmail("Hello", data); err == nil || !strings.Contains(err.Error(), "cloning") || got != "" {
		t.Fatalf("expected clone failure, got %q, %v", got, err)
	}
}

func TestOutgoingTemplatePreservesReply(t *testing.T) {
	db := testutil.NewDB(t, "outgoing_template_content")
	lo := logf.New(logf.Opts{})
	m, err := New(&lo, db, nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, testutil.NewI18n(t), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("no default layout", func(t *testing.T) {
		const reply = "<p>Hi <strong>Sam</strong></p>"
		if got, err := m.RenderEmailWithTemplate(nil /** data **/, reply); err != nil || got != reply {
			t.Fatalf("reply without a layout = %q, %v", got, err)
		}
	})
	valid := models.Template{Name: "Customer layout", Type: TypeEmailOutgoing, IsDefault: true, Body: `<header>Support</header>{{ template "content" . }}<footer>Thank you</footer>`}
	saved, err := m.Create(valid)
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		"",
		"<p>Support header</p>",
		`{{/* template "content" . */}}`,
		`{{ template "content" .`,
		`{{ if .Contact.Email }}<a href="mailto:{{ else }}<a href="https://example.com/?q={{ end }}{{ .Contact.Email }}">Contact</a>{{ template "content" . }}`,
		`{{ if .Recipient.FirstName }}<a href="{{ else }}<a title="{{ end }}x">Link</a>{{ template "content" . }}`,
	} {
		t.Run("reject "+body, func(t *testing.T) {
			candidate := valid
			candidate.Body = body
			candidate.IsDefault = false
			if _, err := m.Create(candidate); err == nil {
				t.Fatal("created an invalid outgoing template")
			}
			if _, err := m.Update(saved.ID, candidate); err == nil {
				t.Fatal("updated to an invalid outgoing template")
			}
			stored, err := m.Get(saved.ID)
			if err != nil || stored.Body != valid.Body || !stored.IsDefault {
				t.Fatalf("rejected edit changed the saved template: %+v, %v", stored, err)
			}
			var count int
			if err := db.Get(&count, `SELECT COUNT(*) FROM templates WHERE type = $1`, TypeEmailOutgoing); err != nil || count != 1 {
				t.Fatalf("rejected create changed template count: %d, %v", count, err)
			}
		})
	}
	stored, err := m.Get(saved.ID)
	if err != nil || stored.Body != valid.Body {
		t.Fatalf("rejected edit changed template: %+v, %v", stored, err)
	}
	for _, body := range []string{
		`{{ template "content" . }}{{ template "content" . }}`,
		`{{ define "wrapper" }}{{ template "content" . }}{{ end }}{{ template "wrapper" . }}{{ template "wrapper" . }}`,
		`{{ range . }}{{ template "content" . }}{{ end }}`,
	} {
		candidate := valid
		candidate.Body = body
		candidate.IsDefault = false
		if _, err := m.Create(candidate); err != nil {
			t.Fatalf("could not create repeated reply template: %v", err)
		}
		candidate.IsDefault = true
		if _, err := m.Update(saved.ID, candidate); err != nil {
			t.Fatalf("could not update repeated reply template: %v", err)
		}
	}
	const conditional = `{{ if .Show }}<p>Hello</p>{{ template "content" . }}{{ else }}{{ template "content" . }}{{ end }}`
	if _, err := m.Update(saved.ID, models.Template{Name: valid.Name, Type: valid.Type, IsDefault: true, Body: conditional}); err != nil {
		t.Fatalf("rejected a conditional layout that renders the reply once: %v", err)
	}
	for _, tc := range []struct {
		body  string
		data  any
		count int
	}{
		{valid.Body, nil, 1},
		{`{{template "content" .}}`, nil, 1},
		{`{{- template "content" . -}}`, nil, 1},
		{`{{ define "wrapper" }}{{ template "content" . }}{{ end }}{{ template "wrapper" . }}`, nil, 1},
		{`{{ if .Show }}{{ template "content" . }}{{ end }}`, map[string]any{"Show": true}, 1},
		{`{{ if .Show }}{{ template "content" . }}{{ end }}`, map[string]any{"Show": false}, 0},
		{conditional, map[string]any{"Show": true}, 1},
		{conditional, map[string]any{"Show": false}, 1},
		{`{{ template "content" . }}{{ template "content" . }}`, nil, 2},
		{`{{ range . }}{{ template "content" . }}{{ end }}`, []string{}, 0},
		{`{{ range . }}{{ template "content" . }}{{ end }}`, []string{"first", "second"}, 2},
		{`{{ define "wrapper" }}{{ template "content" . }}{{ end }}{{ template "wrapper" . }}{{ template "wrapper" . }}`, nil, 2},
		{`<p>Previously saved layout without a reply</p>`, nil, 0},
		{`<header>{{`, nil, 0},
		{`{{ template "content" . }}{{ .Name.Unknown }}`, map[string]any{"Name": "Alex"}, 0},
	} {
		t.Run("render "+tc.body+fmt.Sprint(tc.data), func(t *testing.T) {
			if _, err := db.Exec(`UPDATE templates SET body = $1 WHERE id = $2`, tc.body, saved.ID); err != nil {
				t.Fatal(err)
			}
			const reply = "<p>Your receipt is ready. Café 日本語.</p>"
			got, err := m.RenderEmailWithTemplate(tc.data, reply)
			if tc.count > 0 {
				if err != nil || strings.Count(got, reply) != tc.count {
					t.Fatalf("unexpected rendered reply: %q, %v", got, err)
				}
			} else if err == nil || got != "" {
				t.Fatalf("unsafe outgoing content accepted: %q, %v", got, err)
			}
		})
	}

	t.Run("reject hidden or escaped reply placeholders", func(t *testing.T) {
		for _, layout := range []string{
			`<!--[if mso]>{{ template "content" . }}<![endif]--><footer>Yesterday</footer>`,
			`<span title="{{ template "content" . }}">Support</span>`,
			`<title>{{ template "content" . }}</title>`,
			`<title>{{ template "content" . }}</title><p>{{ template "content" . }}</p>`,
		} {
			db.MustExec(`UPDATE templates SET body = $1 WHERE id = $2`, layout, saved.ID)
			if got, err := m.RenderEmailWithTemplate(nil /** data **/, "Yes"); err == nil || got != "" {
				t.Errorf("layout %q returned %q, %v", layout, got, err)
			}
		}
	})

	if _, err := db.Exec(`UPDATE templates SET body = $1 WHERE id = $2`, valid.Body, saved.ID); err != nil {
		t.Fatal(err)
	}
	const contactText = `<p>Hi {{range(99999999999)}}A{{end}} {{ .Show }}</p>`
	got, err := m.RenderEmailWithTemplate(map[string]any{"Show": true}, contactText)
	if err != nil || !strings.Contains(got, contactText) {
		t.Fatalf("reply text was run as a template: %q, %v", got, err)
	}

	t.Run("escape customer fields once", func(t *testing.T) {
		const layout = `Hi {{ .Recipient.FirstName }} {{ template "content" . }}`
		db.MustExec(`UPDATE templates SET body = $1 WHERE id = $2`, layout, saved.ID)
		conv := cmodels.Conversation{Subject: null.StringFrom("A & <b>B</b>")}
		data := m.BuildConversationData(conv, umodels.User{FirstName: "<i>Sam</i>"}, umodels.User{})
		reply := m.RenderString(data, "<p>{{ .Conversation.Subject }}</p>")
		got, err := m.RenderEmailWithTemplate(data, reply)
		const want = "Hi &lt;i&gt;Sam&lt;/i&gt; <p>A &amp; &lt;b&gt;B&lt;/b&gt;</p>"
		if err != nil || got != want {
			t.Fatalf("outgoing email = %q, want %q, error = %v", got, want, err)
		}
	})
}

func TestOutgoingTemplateWholeObjects(t *testing.T) {
	db := testutil.NewDB(t, "outgoing_whole_objects")
	lo := logf.New(logf.Opts{})
	m, err := New(&lo, db, nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, testutil.NewI18n(t), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	conv := cmodels.Conversation{
		CustomAttributes: json.RawMessage(`{"plan":"internal"}`),
		Contact:          cmodels.ConversationContact{PhoneNumber: null.StringFrom("5551234"), CustomAttributes: json.RawMessage(`{"tier":"gold"}`)},
		AssigneeEmail:    null.StringFrom("agent@example.com"),
	}
	data := m.BuildConversationData(conv, umodels.User{} /** recipient **/, umodels.User{} /** author **/)
	data["Recipient"] = data["Contact"]
	const body = `{{ .Contact }}|{{ range .Recipient }}{{ . }}{{ end }}|{{ range .Conversation }}{{ . }}{{ end }}|{{ .Inbox }}|{{ template "content" . }}`
	if _, err := m.Create(models.Template{Name: "Objects", Type: TypeEmailOutgoing, IsDefault: true, Body: body}); err != nil {
		t.Fatal(err)
	}
	got, err := m.RenderEmailWithTemplate(data, "reply")
	if err != nil || got != "map[Email: FirstName: FullName: LastName:]|||map[Channel: Name:]|reply" {
		t.Fatalf("whole objects = %q, %v", got, err)
	}
	const explicit = `{{ with .Contact }}{{ .PhoneNumber }}{{ end }}|{{ index .Contact.CustomAttributes "tier" }}|{{ $.Conversation.CustomAttributes.plan }}|{{ .Conversation.Assignee.Email }}`
	if got := m.RenderString(data, explicit); got != "5551234|gold|internal|agent@example.com" {
		t.Fatalf("selected fields = %q", got)
	}
}

func TestOutgoingTemplateTimestamps(t *testing.T) {
	db := testutil.NewDB(t, "outgoing_template_timestamps")
	lo := logf.New(logf.Opts{})
	m, err := New(&lo, db, nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, testutil.NewI18n(t), "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	body := `{{ template "content" . }}{{ with .Conversation.NextSLADeadlineAt }}{{ . }}|{{ .Format "2006-01-02" }}{{ end }}|{{ .Conversation.ResolvedAt.Format "15:04" }}`
	if _, err := m.Create(models.Template{Name: "Deadlines", Type: TypeEmailOutgoing, IsDefault: true, Body: body}); err != nil {
		t.Fatal(err)
	}
	conversation := cmodels.Conversation{NextSLADeadlineAt: null.TimeFrom(time.Date(2026, time.December, 16, 20, 30, 0, 0, time.UTC))}
	check := func(want string) {
		t.Helper()
		data := m.BuildConversationData(conversation, umodels.User{} /** recipient **/, umodels.User{} /** author **/)
		got, err := m.RenderEmailWithTemplate(data, "Due: ")
		if err != nil || got != want {
			t.Fatalf("rendered %q, want %q, error %v", got, want, err)
		}
	}
	check("Due: 17 Dec 2026, 2:00 AM IST|2026-12-17|")
	if err := m.Reload(nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, "America/New_York"); err != nil {
		t.Fatal(err)
	}
	check("Due: 16 Dec 2026, 3:30 PM EST|2026-12-16|")
}

func TestOutgoingTemplateMissingAttributes(t *testing.T) {
	db := testutil.NewDB(t, "outgoing_template_attributes")
	lo := logf.New(logf.Opts{})
	m, err := New(&lo, db, nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, testutil.NewI18n(t), "UTC")
	if err != nil {
		t.Fatal(err)
	}
	body := `<p>{{ .Contact.CustomAttributes.missing }}|{{ .Conversation.CustomAttributes.missing }}|{{ .Contact.CustomAttributes.nested.missing }}|{{ .Contact.CustomAttributes.empty }}|{{ .Contact.CustomAttributes.enabled }}|{{ .Contact.CustomAttributes.count }}|{{ .Contact.FirstName }}</p>{{ template "content" . }}{{ range .PreviousMessages }}<p>{{ .SenderName }}|{{ .SenderEmail }}|{{ .Content }}</p>{{ end }}`
	if _, err := m.Create(models.Template{Name: "Optional attributes", Type: TypeEmailOutgoing, IsDefault: true, Body: body}); err != nil {
		t.Fatal(err)
	}
	data := m.BuildConversationData(cmodels.Conversation{Contact: cmodels.ConversationContact{
		FirstName:        "Customer <one> & two",
		CustomAttributes: json.RawMessage(`{"nested":{},"empty":null,"enabled":false,"count":0}`),
	}}, umodels.User{}, umodels.User{})
	data["PreviousMessages"] = []map[string]any{{
		"SenderName": "Agent & B", "SenderEmail": "a&b@example.com", "Content": template.HTML("Old &lt;text&gt;<br>Second"),
	}}
	reply := `<p>Original <b>reply</b> {{ .Author.FirstName }}</p>`
	got, err := m.RenderEmailWithTemplate(data, reply)
	if err != nil {
		t.Fatal(err)
	}
	want := `<p>||||false|0|Customer &lt;one&gt; &amp; two</p>` + reply + `<p>Agent &amp; B|a&amp;b@example.com|Old &lt;text&gt;<br>Second</p>`
	if got != want {
		t.Fatalf("rendered email = %q, want %q", got, want)
	}
}

func TestRenderNotificationEmailUsesSystemLayout(t *testing.T) {
	m := emailTemplateManager(t)
	var header strings.Builder
	if err := m.tpls.ExecuteTemplate(&header, "header", nil /** data **/); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Customer A", "Customer B"} {
		t.Run(name, func(t *testing.T) {
			data := map[string]any{
				"Author":  map[string]any{"FirstName": name, "FullName": name},
				"Message": map[string]any{"Content": `<script>alert("test")</script> {{ .Author.FirstName }}`},
			}
			got, err := m.RenderNotificationEmail(`<p>{{ .Author.FullName }} replied.</p><blockquote>{{ .Message.Content }}</blockquote>`, data)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(got, name+" replied.") {
				t.Fatal("notification lost the reply author")
			}
			if strings.Count(got, name) != 1 || strings.Contains(got, "Best regards") {
				t.Fatal("notification added a customer signature")
			}
			if strings.Contains(got, "<script>") || !strings.Contains(got, "{{ .Author.FirstName }}") {
				t.Fatal("message content was interpreted as HTML or template code")
			}
			if !strings.Contains(got, "<!doctype html>") || !strings.Contains(got, "</html>") || !strings.Contains(got, "support.example.com/images/logo.png") {
				t.Fatal("notification lost the system layout")
			}
		})
	}
}

func TestRenderNotificationEmailUsesCurrentFunctions(t *testing.T) {
	layout := template.Must(template.New("emails").Parse(`{{ define "header" }}<html><body>{{ end }}{{ define "footer" }}</body></html>{{ end }}`))
	m := &Manager{}
	for _, rootURL := range []string{"https://support.example.com", "https://updated.example.com"} {
		funcs := template.FuncMap{"RootURL": func() string { return rootURL }}
		if err := m.Reload(nil /** webTpls **/, layout, funcs, "UTC"); err != nil {
			t.Fatal(err)
		}
		got, err := m.RenderNotificationEmail(`<a href="{{ RootURL }}">View conversation</a>`, nil /** data **/)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got, `href="`+rootURL+`"`) {
			t.Fatal("notification did not use the current template functions")
		}
	}
}

func TestBuildConversationData(t *testing.T) {
	m := &Manager{}
	conversation := cmodels.Conversation{
		ReferenceNumber: "C-42",
		Subject:         null.StringFrom("Account <question>"),
		Priority:        null.StringFrom("High"),
		UUID:            "conversation-a",
		InboxName:       "Support",
		InboxChannel:    "email",
		Contact: cmodels.ConversationContact{
			FirstName: "Customer",
			LastName:  "A",
			Email:     null.StringFrom("customer@example.com"),
		},
	}
	customer := umodels.User{FirstName: "Customer", LastName: "A", Email: null.StringFrom("customer@example.com")}
	agent := umodels.User{FirstName: "Agent", LastName: "B", Email: null.StringFrom("agent@example.com")}
	content := template.Must(template.New("content").Option("missingkey=error").Parse(
		`{{ .Conversation.ReferenceNumber }}|{{ .Conversation.Subject }}|{{ .Conversation.Priority }}|{{ .Conversation.UUID }}|{{ .Inbox.Name }}|{{ .Inbox.Channel }}|{{ .Contact.FirstName }}|{{ .Contact.LastName }}|{{ .Contact.FullName }}|{{ .Contact.Email }}|{{ .Recipient.FirstName }}|{{ .Recipient.LastName }}|{{ .Recipient.FullName }}|{{ .Recipient.Email }}|{{ .Author.FirstName }}|{{ .Author.LastName }}|{{ .Author.FullName }}|{{ .Author.Email }}|{{ .IsAIComposed }}`))
	for _, tt := range []struct {
		name      string
		recipient umodels.User
		author    umodels.User
		want      string
	}{
		{
			name:      "customer reply",
			recipient: customer,
			author:    agent,
			want:      "Customer|A|Customer A|customer@example.com|Agent|B|Agent B|agent@example.com|false",
		},
		{
			name:      "incoming reply alert",
			recipient: agent,
			author:    customer,
			want:      "Agent|B|Agent B|agent@example.com|Customer|A|Customer A|customer@example.com|false",
		},
		{
			name:      "automatic alert",
			recipient: agent,
			want:      "Agent|B|Agent B|agent@example.com||| ||false",
		},
		{
			name:      "automated customer reply",
			recipient: customer,
			author:    umodels.User{FirstName: "System", Email: null.StringFrom(umodels.SystemUserEmail)},
			want:      "Customer|A|Customer A|customer@example.com|||||false",
		},
		{
			name:      "AI reply",
			recipient: customer,
			author:    umodels.User{FirstName: "Assistant", Type: umodels.UserTypeAIAssistant},
			want:      "Customer|A|Customer A|customer@example.com|Assistant||Assistant ||true",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := m.BuildConversationData(conversation, tt.recipient, tt.author)
			var rendered strings.Builder
			if err := content.Execute(&rendered, data); err != nil {
				t.Fatal(err)
			}
			want := "C-42|Account &lt;question&gt;|High|conversation-a|Support|email|Customer|A|Customer A|customer@example.com|" + tt.want
			if rendered.String() != want {
				t.Fatalf("rendered = %q, want %q", rendered.String(), want)
			}
		})
	}
}

func TestConversationTemplateValueFormatting(t *testing.T) {
	m := &Manager{}
	at := time.Date(2026, time.December, 7, 10, 30, 0, 123000000, time.FixedZone("IST", 19800))
	conversation := cmodels.Conversation{
		CreatedAt:        at,
		Contact:          cmodels.ConversationContact{CustomAttributes: json.RawMessage(`{"account-tier":"gold","order_id":1234567,"values":[-1234567,0,1.25,1234567.0,18446744073709551615]}`)},
		Tags:             null.JSONFrom([]byte(`["billing","日本語"]`)),
		CustomAttributes: json.RawMessage(`{"order.ref":"AB","order":{"id":9007199254740993},"paid":true,"items":["book","pen"]}`),
	}
	data := m.BuildConversationData(conversation, umodels.User{} /** recipient **/, umodels.User{} /** author **/)
	for _, tc := range []struct{ body, want string }{
		{`{{ range .Conversation.Tags }}{{ . }}|{{ end }}`, "billing|日本語|"},
		{`{{ if .Conversation.CustomAttributes.paid }}Paid{{ end }}|{{ .Conversation.CustomAttributes.order.id }}|{{ range .Conversation.CustomAttributes.items }}{{ . }}|{{ end }}`, "Paid|9007199254740993|book|pen|"},
		{`{{ index .Contact.CustomAttributes "account-tier" }}|{{ index .Conversation.CustomAttributes "order.ref" }}`, "gold|AB"},
		{`{{ .Contact.CustomAttributes.order_id }}|{{ range .Contact.CustomAttributes.values }}{{ if . }}{{ . }}{{ else }}zero{{ end }}|{{ end }}`, "1234567|-1234567|zero|1.25|1234567|18446744073709551615|"},
		{`{{ .Conversation.CreatedAt }}`, "07 Dec 2026, 5:00 AM UTC"},
		{`{{ .Conversation.CreatedAt.Format "15:04:05.000" }}`, "05:00:00.123"},
	} {
		if got := m.RenderString(data, tc.body); got != tc.want {
			t.Errorf("rendering %s: got %q, want %q", tc.body, got, tc.want)
		}
	}
}

func TestTemplateComparisons(t *testing.T) {
	m := &Manager{}
	if err := m.Reload(nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, "UTC"); err != nil {
		t.Fatal(err)
	}
	data := m.BuildConversationData(cmodels.Conversation{
		Priority: null.StringFrom("High"),
		Tags:     null.JSONFrom([]byte(`["billing","vip"]`)),
		Contact: cmodels.ConversationContact{CustomAttributes: json.RawMessage(
			`{"whole":5,"fraction":4.8,"zero":0,"negative":-2,"id":9007199254740993,"plan":"pro","paid":true,"empty":null,"list":["a"]}`)},
	}, umodels.User{} /** recipient **/, umodels.User{} /** author **/)
	const attr = ".Contact.CustomAttributes."
	for _, tc := range []struct{ condition, want string }{
		{"gt " + attr + "whole 4.5", "yes"},
		{"gt " + attr + "fraction 4.5", "yes"},
		{"gt " + attr + "fraction 4", "yes"},
		{"lt " + attr + "fraction 5", "yes"},
		{"lt " + attr + "negative 0.5", "yes"},
		{"ge " + attr + "whole 5.0", "yes"},
		{"le " + attr + "whole 4.9", "no"},
		{"eq " + attr + "whole 5.0", "yes"},
		{"eq " + attr + "fraction 4.8", "yes"},
		{"ne " + attr + "fraction 4", "yes"},
		{"lt " + attr + "fraction " + attr + "whole", "yes"},
		{"eq " + attr + "id 9007199254740993", "yes"},
		{"eq " + attr + "id 9007199254740992", "no"},
		{"gt " + attr + "id 9007199254740992.0", "yes"},
		{"eq " + attr + "zero 0", "yes"},
		{"gt " + attr + "missing 4.5", "no"},
		{"lt " + attr + "missing 4.5", "no"},
		{"le " + attr + "empty 4", "no"},
		{"eq " + attr + "missing 0", "no"},
		{"ne " + attr + "missing \"pro\"", "yes"},
		{"eq " + attr + "missing " + attr + "empty", "yes"},
		{"eq " + attr + "plan \"free\" \"pro\"", "yes"},
		{"lt " + attr + "plan \"z\"", "yes"},
		{"eq " + attr + "paid true", "yes"},
		{"eq .Conversation.Priority \"High\"", "yes"},
		{"eq .Conversation.ClosedAt \"\"", "yes"},
		{"eq .Conversation.CreatedAt .Conversation.CreatedAt", "yes"},
		{"gt (len .Conversation.Tags) 1", "yes"},
		{"4.5 | gt " + attr + "whole", "yes"},
	} {
		if got := m.RenderString(data, "{{ if "+tc.condition+" }}yes{{ else }}no{{ end }}"); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.condition, got, tc.want)
		}
	}
	for _, condition := range []string{
		"eq " + attr + "plan 5",
		"gt " + attr + "plan 5",
		"gt " + attr + "paid true",
		"eq " + attr + "list " + attr + "list",
		"eq " + attr + "plan",
	} {
		if got, err := renderString(data, "{{ if "+condition+" }}yes{{ end }}", m.funcMap); err == nil {
			t.Errorf("%s: accepted incompatible values and rendered %q", condition, got)
		}
	}
}

func TestEmptyConversationTemplateData(t *testing.T) {
	m := &Manager{}
	conversation := cmodels.Conversation{InboxChannel: "livechat", InboxMail: "Live chat"}
	data := m.BuildConversationData(conversation, umodels.User{} /** recipient **/, umodels.User{} /** author **/)
	body := `{{ with .Conversation.CustomAttributes.language }}unexpected{{ end }}{{ with .Contact.CustomAttributes.language }}unexpected{{ end }}` +
		`{{ range .Conversation.Tags }}unexpected{{ end }}{{ .Inbox.Email }}|{{ .Conversation.CreatedAt }}|{{ .Conversation.NextSLADeadlineAt }}` +
		`{{ with .Conversation.NextSLADeadlineAt }}unexpected{{ end }}{{ .Conversation.ClosedAt.Format "2006-01-02" }}`
	if got := m.RenderString(data, body); got != "||" {
		t.Fatalf("empty template data rendered %q", got)
	}
}

func TestDefaultNotificationTemplatesRenderForRecipient(t *testing.T) {
	schema, err := os.ReadFile("../../schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	bodies := make(map[string]string)
	for _, match := range notificationSeedPattern.FindAllStringSubmatch(string(schema), -1) {
		bodies[match[2]] = strings.ReplaceAll(match[1], "''", "'")
	}
	m := emailTemplateManager(t)
	conversation := cmodels.Conversation{
		UUID: "conversation-a", ReferenceNumber: "C-42", Subject: null.StringFrom("Account <question>"),
		InboxName: "Support", InboxChannel: "email",
		Contact: cmodels.ConversationContact{FirstName: "Customer", LastName: "A"},
	}
	recipient := umodels.User{FirstName: "Agent", LastName: "B"}
	for _, name := range []string{
		TmplConversationAssigned, TmplNewReply, TmplNewReplyParticipating, TmplConversationReopened,
		TmplMentioned, TmplSLABreachWarning, TmplSLABreached,
	} {
		t.Run(name, func(t *testing.T) {
			body, ok := bodies[name]
			if !ok {
				t.Fatalf("missing default template %q", name)
			}
			data := m.BuildConversationData(conversation, recipient, umodels.User{FirstName: "Customer", LastName: "A"})
			data["MentionedBy"] = data["Author"]
			data["Message"] = map[string]any{"UUID": "message-a", "Content": "Latest <reply>"}
			data["SLA"] = map[string]any{"Metric": "First response", "DueIn": "5 minutes", "OverdueBy": "2 minutes"}
			got, err := m.RenderNotificationEmail(body, data)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(got, "Hi Agent,") != 1 || strings.Contains(got, "Hi Customer,") {
				t.Fatalf("notification greeting used the wrong person: %s", got)
			}
			if !strings.Contains(got, "C-42") || !strings.Contains(got, "/conversation/conversation-a") {
				t.Fatal("notification lost its conversation reference or link")
			}
			if strings.Contains(body, ".Message.Content") && !strings.Contains(got, "Latest &lt;reply&gt;") {
				t.Fatal("notification lost or interpreted the reply content")
			}
		})
	}
}

func TestNotificationRenderingKeepsRecipientsAndSystemEmailsSeparate(t *testing.T) {
	m := emailTemplateManager(t)
	welcomeData := map[string]any{"Email": "agent@example.com", "ResetToken": "test-token"}
	welcome, err := m.RenderInMemoryTemplate(TmplWelcome, welcomeData)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("parallel notifications", func(t *testing.T) {
		for index := range 8 {
			t.Run(fmt.Sprintf("recipient %d", index), func(t *testing.T) {
				t.Parallel()
				recipient := fmt.Sprintf("Agent %d", index)
				body := fmt.Sprintf(`<p>Notice %d: {{ .Recipient }}</p>`, index)
				want := fmt.Sprintf("Notice %d: %s", index, recipient)
				for range 3 {
					got, err := m.RenderNotificationEmail(body, map[string]any{"Recipient": recipient})
					if err != nil {
						t.Fatal(err)
					}
					if !strings.Contains(got, want) || strings.Contains(got, "agent@example.com") || strings.Count(got, "Notice ") != 1 {
						t.Fatalf("notification contained another template or recipient: %s", got)
					}
				}
			})
		}
	})
	after, err := m.RenderInMemoryTemplate(TmplWelcome, welcomeData)
	if err != nil {
		t.Fatal(err)
	}
	if after != welcome || !strings.Contains(after, "test-token") {
		t.Fatal("notification rendering changed the welcome email")
	}
}

func TestBrokenNotificationTemplateDoesNotAffectLaterEmails(t *testing.T) {
	m := emailTemplateManager(t)
	data := map[string]any{"Recipient": map[string]any{"FirstName": "Agent"}}
	for _, body := range []string{"{{", "{{ .Recipient.FirstName.Unknown }}"} {
		t.Run(body, func(t *testing.T) {
			if _, err := m.RenderNotificationEmail(body, data); err == nil {
				t.Fatal("broken notification template rendered without an error")
			}
			got, err := m.RenderNotificationEmail("<p>Hi {{ .Recipient.FirstName }},</p>", data)
			if err != nil || !strings.Contains(got, "Hi Agent,") {
				t.Fatalf("valid notification failed after a broken template: %v", err)
			}
		})
	}
}

func emailTemplateManager(t *testing.T) *Manager {
	t.Helper()
	funcs := template.FuncMap{
		"RootURL":      func() string { return "https://support.example.com" },
		"SiteName":     func() string { return "Support" },
		"EmailLogoURL": func() string { return "" },
	}
	layout, err := template.New("emails").Option("missingkey=error").Funcs(funcs).ParseFiles(
		"../../static/email-templates/base.html", "../../static/email-templates/welcome.html", "../../static/email-templates/reset-password.html")
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{}
	if err := m.Reload(nil /** webTpls **/, layout, funcs, "UTC"); err != nil {
		t.Fatal(err)
	}
	return m
}
