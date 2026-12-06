// Package brand reads brand.json, the one file that sets the product's colour and font.
// The frontend build reads the colours (frontend/brand-theme.cjs); the backend reads the font
// to serve fonts.css and to fill the font in the web and email templates.
package brand

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
)

//go:embed brand.json
var raw []byte

// FontsDir is the URL folder the font files are served from (static/public/static/fonts).
const FontsDir = "/static/public/static/fonts/"

// FontFile is one font file and the weights and style it covers.
type FontFile struct {
	File   string `json:"file"`
	Weight string `json:"weight"`
	Style  string `json:"style"`
}

// Font is the product's font. With no files, the family must be installed on the device, like system-ui.
// The family is written without quotes wherever it is used.
type Font struct {
	Family string     `json:"family"`
	Files  []FontFile `json:"files"`
}

type config struct {
	Font Font `json:"font"`
}

var (
	// A family name is written without quotes in CSS, so each word must be a CSS identifier.
	// Quoted, "system-ui" would name a font called system-ui instead of the system font.
	reFamily = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*( [A-Za-z][A-Za-z0-9_-]*)*$`)
	reFile   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.(woff2|woff|ttf|otf)$`)
	reWeight = regexp.MustCompile(`^[1-9]00( [1-9]00)?$`)

	cssWideKeywords = map[string]bool{"inherit": true, "initial": true, "unset": true, "revert": true, "revert-layer": true, "default": true}

	formats = map[string]string{"woff2": "woff2", "woff": "woff", "ttf": "truetype", "otf": "opentype"}
	mimes   = map[string]string{"woff2": "font/woff2", "woff": "font/woff", "ttf": "font/ttf", "otf": "font/otf"}
)

var current = mustParse(raw)

// Parse reads and checks a brand.json. Only the font is read here.
func Parse(b []byte) (Font, error) {
	var c config
	if err := json.Unmarshal(b, &c); err != nil {
		return Font{}, fmt.Errorf("brand.json: %w", err)
	}
	f := c.Font
	if len(f.Family) > 64 || !reFamily.MatchString(f.Family) || cssWideKeywords[strings.ToLower(f.Family)] {
		return Font{}, fmt.Errorf("brand.json: font.family %q: words of letters, digits, '-' or '_' that start with a letter", f.Family)
	}
	for i, file := range f.Files {
		if !reFile.MatchString(file.File) {
			return Font{}, fmt.Errorf("brand.json: font.files[%d].file %q: a file name in static/public/static/fonts ending in .woff2, .woff, .ttf or .otf", i, file.File)
		}
		if !reWeight.MatchString(file.Weight) {
			return Font{}, fmt.Errorf("brand.json: font.files[%d].weight %q: one weight like \"400\" or a range like \"100 900\"", i, file.Weight)
		}
		if file.Style != "normal" && file.Style != "italic" {
			return Font{}, fmt.Errorf("brand.json: font.files[%d].style %q: \"normal\" or \"italic\"", i, file.Style)
		}
	}
	return f, nil
}

func mustParse(b []byte) Font {
	f, err := Parse(b)
	if err != nil {
		panic(err)
	}
	return f
}

// Current returns the font of the embedded brand.json.
func Current() Font {
	return current
}

func ext(file string) string {
	return strings.TrimPrefix(path.Ext(file), ".")
}

// PreloadURL is the URL of the file worth preloading (the upright one), or "" with no files.
func (f Font) PreloadURL() string {
	for _, file := range f.Files {
		if file.Style == "normal" {
			return FontsDir + file.File
		}
	}
	if len(f.Files) > 0 {
		return FontsDir + f.Files[0].File
	}
	return ""
}

// PreloadType is the MIME type of PreloadURL.
func (f Font) PreloadType() string {
	return mimes[ext(f.PreloadURL())]
}

// CSS is the fonts.css served to every page: the --font-brand variable, the @font-face rules and
// the form-control fix.
func (f Font) CSS() string {
	var b strings.Builder
	b.WriteString("/* Generated from brand/brand.json. */\n")
	fmt.Fprintf(&b, ":root {\n  --font-brand: %s;\n}\n", f.Family)
	for _, file := range f.Files {
		fmt.Fprintf(&b, "\n@font-face {\n  font-family: '%s';\n  font-style: %s;\n  font-weight: %s;\n  font-display: swap;\n  src: url('%s') format('%s');\n}\n",
			f.Family, file.Style, file.Weight, FontsDir+file.File, formats[ext(file.File)])
	}
	b.WriteString("\n/* Form controls default to the browser UI font, not the page font. */\nbutton,\ninput,\noptgroup,\nselect,\ntextarea {\n  font-family: inherit;\n}\n")
	return b.String()
}
