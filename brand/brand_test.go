package brand

import (
	"os"
	"strings"
	"testing"
)

func TestDefaultFont(t *testing.T) {
	f := Current()
	if f.Family != "Geist" {
		t.Fatalf("family = %q", f.Family)
	}
	if got := f.PreloadURL(); got != "/static/public/static/fonts/Geist-Variable.woff2" {
		t.Fatalf("preload = %q", got)
	}
	if got := f.PreloadType(); got != "font/woff2" {
		t.Fatalf("preload type = %q", got)
	}
	css := f.CSS()
	for _, want := range []string{
		`--font-brand: Geist;`,
		"font-family: 'Geist';\n  font-style: normal;\n  font-weight: 100 900;\n  font-display: swap;\n  src: url('/static/public/static/fonts/Geist-Variable.woff2') format('woff2');",
		"font-style: italic;\n  font-weight: 100 900;\n  font-display: swap;\n  src: url('/static/public/static/fonts/Geist-Italic-Variable.woff2') format('woff2');",
		"textarea {\n  font-family: inherit;\n}",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("fonts.css lacks %q:\n%s", want, css)
		}
	}
}

// Every font file brand.json names must be in static/public/static/fonts, or the page falls back
// to the system font without any error.
func TestFontFilesExist(t *testing.T) {
	for _, file := range Current().Files {
		if _, err := os.Stat("../static/public/static/fonts/" + file.File); err != nil {
			t.Errorf("font file of brand.json: %v", err)
		}
	}
}

func TestParse(t *testing.T) {
	f, err := Parse([]byte(`{"font":{"family":"Open Sans","files":[{"file":"OpenSans-Italic.ttf","weight":"400","style":"italic"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if f.PreloadURL() != FontsDir+"OpenSans-Italic.ttf" || f.PreloadType() != "font/ttf" {
		t.Fatalf("preload = %q %q", f.PreloadURL(), f.PreloadType())
	}
	if !strings.Contains(f.CSS(), "format('truetype')") || !strings.Contains(f.CSS(), `--font-brand: Open Sans;`) {
		t.Fatalf("css:\n%s", f.CSS())
	}

	// A system font needs no files: no preload and no @font-face.
	f, err = Parse([]byte(`{"font":{"family":"system-ui"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if f.PreloadURL() != "" || strings.Contains(f.CSS(), "@font-face") || !strings.Contains(f.CSS(), "--font-brand: system-ui;") {
		t.Fatalf("system font: preload %q, css:\n%s", f.PreloadURL(), f.CSS())
	}

	for name, body := range map[string]string{
		"not json":        `{`,
		"no family":       `{"font":{}}`,
		"quote in family": `{"font":{"family":"Geist\"; } body { x"}}`,
		"digit word":      `{"font":{"family":"Source Sans 3"}}`,
		"css keyword":     `{"font":{"family":"inherit"}}`,
		"path in file":    `{"font":{"family":"X","files":[{"file":"../x.woff2","weight":"400","style":"normal"}]}}`,
		"other extension": `{"font":{"family":"X","files":[{"file":"x.svg","weight":"400","style":"normal"}]}}`,
		"bad weight":      `{"font":{"family":"X","files":[{"file":"x.woff2","weight":"bold","style":"normal"}]}}`,
		"bad style":       `{"font":{"family":"X","files":[{"file":"x.woff2","weight":"400","style":"oblique"}]}}`,
	} {
		if _, err := Parse([]byte(body)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
