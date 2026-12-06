package migrations

import (
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"text/template"

	htmltemplate "html/template"

	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/knadh/go-i18n"
)

// englishTemplates are the built-in notification templates as Libredesk shipped them before
// they were translated: name -> body and subject.
func englishTemplates(t *testing.T) map[string]struct{ Body, Subject string } {
	t.Helper()
	b, err := os.ReadFile("testdata/notification-templates-en.json")
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]struct{ Body, Subject string }
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != len(localizedTemplates) {
		t.Fatalf("%d English templates, %d localized", len(out), len(localizedTemplates))
	}
	return out
}

func loadLang(t *testing.T, lang string) *i18n.I18n {
	t.Helper()
	b, err := os.ReadFile("../../i18n/en-US.json")
	if err != nil {
		t.Fatal(err)
	}
	i, err := i18n.New(b)
	if err != nil {
		t.Fatal(err)
	}
	if lang != "en-US" {
		if b, err = os.ReadFile("../../i18n/" + lang + ".json"); err != nil {
			t.Fatal(err)
		}
		if err := i.Load(b); err != nil {
			t.Fatal(err)
		}
	}
	return i
}

// render executes a template the way the app does: notification bodies as HTML templates, the
// CSAT body and the subjects as text templates.
func render(t *testing.T, lang *i18n.I18n, text string, html bool) string {
	t.Helper()
	funcs := map[string]any{
		"L":        func() any { return lang },
		"RootURL":  func() string { return "https://desk.example.com" },
		"SiteName": func() string { return "" },
	}
	var tmpl interface {
		Execute(w io.Writer, data any) error
	}
	var err error
	if html {
		tmpl, err = htmltemplate.New("").Funcs(funcs).Parse(text)
	} else {
		tmpl, err = template.New("").Funcs(funcs).Parse(text)
	}
	if err != nil {
		t.Fatal(err)
	}
	person := map[string]any{"FirstName": "Ana", "FullName": "Ana Ruiz"}
	data := map[string]any{
		"Recipient":    person,
		"Author":       person,
		"MentionedBy":  person,
		"Conversation": map[string]any{"ReferenceNumber": "42", "Subject": "Factura", "UUID": "c-uuid"},
		"Message":      map[string]any{"Content": "Hola", "UUID": "m-uuid"},
		"SLA":          map[string]any{"Metric": "First response", "DueIn": "10 minutes", "OverdueBy": "5 minutes"},
		"CSATLink":     "https://desk.example.com/csat/x",
	}
	var sb strings.Builder
	if err := tmpl.Execute(&sb, data); err != nil {
		t.Fatal(err)
	}
	return sb.String()
}

var spaces = regexp.MustCompile(`\s+`)

func squash(s string) string {
	return strings.ToLower(spaces.ReplaceAllString(strings.TrimSpace(s), " "))
}

// In English the translated templates must send what the English ones sent.
func TestLocalizedTemplatesMatchEnglish(t *testing.T) {
	english, en := englishTemplates(t), loadLang(t, "en-US")
	for _, tpl := range localizedTemplates {
		old := english[tpl.name]
		if !strings.Contains(strings.Join(tpl.oldBodies, " "), textHash(old.Body)) {
			t.Errorf("%s: the English body is not among the known bodies", tpl.name)
		}
		if old.Subject != tpl.oldSubject {
			t.Errorf("%s: old subject %q, want %q", tpl.name, tpl.oldSubject, old.Subject)
		}
		// The English bodies differ only in white space around the lines.
		if got, want := squash(render(t, en, tpl.body, tpl.name != "CSAT request")), squash(render(t, en, old.Body, tpl.name != "CSAT request")); strings.ReplaceAll(got, "> <", "><") != strings.ReplaceAll(want, "> <", "><") {
			t.Errorf("%s body:\n got %s\nwant %s", tpl.name, got, want)
		}
		if got, want := render(t, en, tpl.subject, false), render(t, en, old.Subject, false); got != want {
			t.Errorf("%s subject: got %q, want %q", tpl.name, got, want)
		}
	}
}

func TestLocalizedTemplatesInSpanish(t *testing.T) {
	es := loadLang(t, "es-ES")
	//nolint:misspell // Spanish text.
	want := map[string][]string{
		"Conversation assigned":                   {"Hola, Ana:", "Se te ha asignado una conversación nueva:", "Número de referencia: 42", "Asunto: Factura", ">Ver conversación</a>", "Saludos,<br>", "Libredesk"},
		"New reply from contact":                  {"Ana Ruiz ha respondido en una conversación asignada a ti:", "Nueva respuesta en la conversación #42"},
		"New reply on participating conversation": {"Ana Ruiz ha respondido en una conversación en la que participas:"},
		"Conversation reopened":                   {"Ana Ruiz ha respondido y ha reabierto una conversación asignada a ti:", "Conversación #42 reabierta"},
		"SLA breach warning":                      {"Detalles:", "- Vence en: 10 minutes", "Alerta de SLA: la conversación 42 se acerca al plazo de First response"},
		"SLA breached":                            {"- Vencido hace: 5 minutes", "Urgente: SLA incumplido en la conversación 42 (First response)"},
		"Mentioned in conversation":               {"Ana Ruiz te ha mencionado en una nota privada de la conversación #42.", "Ana Ruiz te ha mencionado en la conversación #42"},
		"CSAT request":                            {`Tu conversación <strong style="color: #111827;">#42</strong> se ha resuelto.`, "¿Cómo valorarías tu experiencia?", ">Malo</span>", ">Excepcional</span>"},
	}
	for _, tpl := range localizedTemplates {
		out := render(t, es, tpl.body, tpl.name != "CSAT request") + "\n" + render(t, es, tpl.subject, false)
		for _, s := range want[tpl.name] {
			if !strings.Contains(out, s) {
				t.Errorf("%s lacks %q:\n%s", tpl.name, s, out)
			}
		}
		for _, s := range []string{"Hi ", "Best regards", "View Conversation", "Reference number", "replied", "email."} {
			if strings.Contains(out, s) {
				t.Errorf("%s still has %q:\n%s", tpl.name, s, out)
			}
		}
	}
}

func TestV2_10_0_RC3_12(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_12")
	english := englishTemplates(t)

	// A fresh install already has the translated templates.
	for _, tpl := range localizedTemplates {
		var body, subject string
		if err := db.QueryRow(`SELECT body, COALESCE(subject, '') FROM templates WHERE name = $1 AND is_builtin`, tpl.name).Scan(&body, &subject); err != nil {
			t.Fatal(tpl.name, err)
		}
		if body != tpl.body || subject != tpl.subject {
			t.Errorf("%s: schema.sql differs from the migration", tpl.name)
		}
	}

	// An upgraded install: untouched English templates, one body and one subject an admin changed.
	for name, tpl := range english {
		db.MustExec(`UPDATE templates SET body = $1, subject = $2 WHERE name = $3`, tpl.Body, tpl.Subject, name)
	}
	db.MustExec(`UPDATE templates SET body = '<p>Our own text</p>' WHERE name = 'New reply from contact'`)
	db.MustExec(`UPDATE templates SET subject = 'Our own subject' WHERE name = 'Mentioned in conversation'`)
	// Changes only in white space still count as the shipped text.
	db.MustExec(`UPDATE templates SET body = replace(body, '    ', '  ') WHERE name = 'Conversation reopened'`)

	for range 2 {
		tx := db.MustBegin()
		if err := V2_10_0_RC3_12(tx, nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}

	for _, tpl := range localizedTemplates {
		var body, subject string
		if err := db.QueryRow(`SELECT body, COALESCE(subject, '') FROM templates WHERE name = $1`, tpl.name).Scan(&body, &subject); err != nil {
			t.Fatal(err)
		}
		wantBody, wantSubject := tpl.body, tpl.subject
		switch tpl.name {
		case "New reply from contact":
			wantBody = "<p>Our own text</p>"
		case "Mentioned in conversation":
			wantSubject = "Our own subject"
		}
		if body != wantBody || subject != wantSubject {
			t.Errorf("%s: body %q, subject %q", tpl.name, body, subject)
		}
	}
}
