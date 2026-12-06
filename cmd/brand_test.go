package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/brand"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/knadh/stuffbin"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

func TestServeBrandFontsCSS(t *testing.T) {
	ctx := &fasthttp.RequestCtx{}
	if err := serveBrandFontsCSS(&fastglue.Request{RequestCtx: ctx}); err != nil {
		t.Fatal(err)
	}
	if got := string(ctx.Response.Header.ContentType()); got != "text/css; charset=utf-8" {
		t.Errorf("content type = %q", got)
	}
	if string(ctx.Response.Body()) != brand.Current().CSS() {
		t.Errorf("body is not the brand's fonts.css")
	}
}

// The web and email templates take the font from brand.json through the template functions.
func TestTemplatesUseBrandFont(t *testing.T) {
	fs, err := stuffbin.NewLocalFS("/",
		"../static/public/web-templates:static/public/web-templates",
		"../static/email-templates:static/email-templates",
	)
	if err != nil {
		t.Fatal(err)
	}
	funcs := getTmplFuncs(&constants{}, testutil.NewI18n(t), fs)
	font := brand.Current()

	web, err := parseWebTemplates(funcs, fs)
	if err != nil {
		t.Fatal(err)
	}
	preload := `<link rel="preload" href="` + font.PreloadURL() + `" as="font" type="` + font.PreloadType() + `" crossorigin />`
	for _, name := range []string{"csat-widget", "header", "hc-head"} {
		tpl := web.Lookup(name)
		if tpl == nil {
			t.Fatalf("no web template %q", name)
		}
		// Without page data a template can stop part way; the preload is in the head, before that.
		var out bytes.Buffer
		_ = tpl.Execute(&out, map[string]any{})
		if !strings.Contains(out.String(), preload) {
			t.Errorf("%s lacks %s", name, preload)
		}
	}
	for _, file := range []string{"csat-widget.html", "index.html", "help/shared/head.html"} {
		b, err := fs.Read("/static/public/web-templates/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "Geist") || !strings.Contains(string(b), "BrandFontPreload") {
			t.Errorf("%s does not take the font from brand.json", file)
		}
	}

	emails, err := stuffbin.ParseTemplatesGlob(funcs, fs, "/static/email-templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := emails.ExecuteTemplate(&out, "header", nil); err != nil {
		t.Fatal(err)
	}
	if want := "font-family: " + font.Family + ", -apple-system"; strings.Count(out.String(), want) != 2 {
		t.Errorf("email header has %d times %q", strings.Count(out.String(), want), want)
	}
}
