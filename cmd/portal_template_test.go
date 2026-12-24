package main

import (
	"bytes"
	"html/template"
	"strings"
	"testing"

	pfmodels "github.com/abhinavxd/libredesk/internal/portalform/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestPortalTicketMessageNavigation(t *testing.T) {
	for _, tc := range []struct {
		name       string
		page       int
		totalPages int
		older      bool
		newer      bool
	}{
		{"single page", 1, 1, false, false},
		{"latest page", 1, 3, true, false},
		{"middle page", 2, 3, true, true},
		{"oldest page", 3, 3, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := template.Must(template.New("test").Funcs(template.FuncMap{
				"LucideIcon": func(string) template.HTML { return "" },
			}).Parse(`{{define "portal-header"}}{{end}}{{define "portal-footer"}}{{end}}{{define "portal-status-badge"}}{{end}}{{define "hc-arrow-icon"}}{{end}}`))
			tmpl = template.Must(tmpl.ParseFiles("../static/public/web-templates/portal/ticket.html"))
			var out bytes.Buffer
			err := tmpl.ExecuteTemplate(&out, "portal-ticket", map[string]any{
				"L": testutil.NewI18n(t),
				"Data": map[string]any{
					"ReferenceNumber": 42,
					"Page":            tc.page, "TotalPages": tc.totalPages,
					"PrevPage": tc.page - 1, "NextPage": tc.page + 1,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), ">Older messages</a>") != tc.older {
				t.Fatal("incorrect older messages navigation")
			}
			if strings.Contains(out.String(), ">Newer messages</a>") != tc.newer {
				t.Fatal("incorrect newer messages navigation")
			}
		})
	}
}

func TestPortalTicketResolveAndReplyNotes(t *testing.T) {
	const reopen, replyTime = "Send a reply to reopen it.", "We reply within 1 day <b>"
	for _, tc := range []struct {
		name                                string
		data                                map[string]any
		wantButton, wantReopen, wantMessage bool
	}{
		{"waiting on the team", map[string]any{"ReplyTime": replyTime}, true, false, true},
		{"no message set", map[string]any{"ReplyTime": ""}, true, false, false},
		{"resolved", map[string]any{"Resolved": true, "ReplyTime": ""}, false, true, false},
		{"closed chat that refuses replies", map[string]any{"Resolved": true, "ReplyBlocked": true}, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := template.Must(template.New("test").Funcs(template.FuncMap{
				"LucideIcon": func(string) template.HTML { return "" },
			}).Parse(`{{define "portal-header"}}{{end}}{{define "portal-footer"}}{{end}}{{define "portal-status-badge"}}{{end}}`))
			tmpl = template.Must(tmpl.ParseFiles("../static/public/web-templates/portal/ticket.html"))
			data := map[string]any{"ReferenceNumber": "42", "Page": 1, "TotalPages": 1, "CSRF": "token"}
			for key, value := range tc.data {
				data[key] = value
			}
			var out bytes.Buffer
			if err := tmpl.ExecuteTemplate(&out, "portal-ticket", map[string]any{"L": testutil.NewI18n(t), "Data": data}); err != nil {
				t.Fatal(err)
			}
			html := out.String()
			if strings.Contains(html, `action="/portal/tickets/42/resolve"`) != tc.wantButton {
				t.Fatal("incorrect resolve button")
			}
			if strings.Contains(html, reopen) != tc.wantReopen {
				t.Fatal("incorrect reopen note")
			}
			if strings.Contains(html, "We reply within 1 day &lt;b&gt;") != tc.wantMessage {
				t.Fatal("incorrect or unescaped reply time message")
			}
		})
	}
}

func TestPortalTicketSearchKeepsFilters(t *testing.T) {
	render := func(t *testing.T, data map[string]any) string {
		t.Helper()
		tmpl := template.Must(template.New("test").Funcs(template.FuncMap{
			"LucideIcon": func(string) template.HTML { return "" },
		}).Parse(`{{define "portal-header"}}{{end}}{{define "portal-footer"}}{{end}}{{define "portal-status-badge"}}{{end}}{{define "hc-arrow-icon"}}{{end}}`))
		tmpl = template.Must(tmpl.ParseFiles("../static/public/web-templates/portal/tickets.html"))
		var out bytes.Buffer
		if err := tmpl.ExecuteTemplate(&out, "portal-tickets", map[string]any{"L": testutil.NewI18n(t), "Data": data}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	html := render(t, map[string]any{
		"Tickets": []portalTicketRow{{ReferenceNumber: "42"}}, "StatusFilter": "open", "Query": `a&b "c"`,
		"Page": 2, "TotalPages": 3, "PrevPage": 1, "NextPage": 3,
	})
	for _, want := range []string{
		`href="/portal?q=a%26b%20%22c%22"`,
		`href="/portal?status=resolved&amp;q=a%26b%20%22c%22"`,
		`href="/portal?status=open&amp;q=a%26b%20%22c%22&amp;page=1"`,
		`href="/portal?status=open&amp;q=a%26b%20%22c%22&amp;page=3"`,
		`<input type="hidden" name="status" value="open" />`,
		`value="a&amp;b &#34;c&#34;"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %s", want)
		}
	}
	if html := render(t, map[string]any{"StatusFilter": "", "Query": "zzz", "TotalPages": 0}); !strings.Contains(html, `role="search"`) || !strings.Contains(html, "No results found") {
		t.Error("a search without results lost the search box or the empty message")
	}
	if html := render(t, map[string]any{"StatusFilter": "", "Query": "", "TotalPages": 0}); strings.Contains(html, `role="search"`) {
		t.Error("search shown to a contact without tickets")
	}
}

func TestPortalNumericFieldAllowsDecimals(t *testing.T) {
	tmpl := template.Must(template.New("test").Funcs(template.FuncMap{
		"AssetVer":   func() string { return "test" },
		"LucideIcon": func(string) template.HTML { return "" },
	}).Parse(`{{define "portal-header"}}{{end}}{{define "portal-footer"}}{{end}}{{define "hc-arrow-icon"}}{{end}}`))
	tmpl = template.Must(tmpl.ParseFiles("../static/public/web-templates/portal/new-ticket.html"))
	var out bytes.Buffer
	err := tmpl.ExecuteTemplate(&out, "portal-new-ticket", map[string]any{
		"L": testutil.NewI18n(t),
		"Data": map[string]any{
			"FormFields": []portalFieldView{{Field: pfmodels.Field{Key: "amount", Type: "number", Label: "Amount", Required: true}, Value: "12.50"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `type="number" name="field_amount" step="any" required`) || !strings.Contains(out.String(), `value="12.50"`) {
		t.Fatal("numeric field must preserve and accept decimal answers")
	}
}
