package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestLanguageFiles checks every translation against en-US: no keys en-US lacks, no placeholders
// it does not have (they would show as "{name}" or be left empty) and no "|" where en-US has
// none, since vue-i18n reads "|" as plural forms.
func TestLanguageFiles(t *testing.T) {
	read := func(path string) map[string]string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]string
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return m
	}
	placeholder := regexp.MustCompile(`\{(\w+)\}`)
	names := func(s string) map[string]bool {
		out := map[string]bool{}
		for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
			out[m[1]] = true
		}
		return out
	}

	en := read("../i18n/en-US.json")
	files, err := filepath.Glob("../i18n/*.json")
	if err != nil || len(files) < 2 {
		t.Fatalf("language files: %v %v", files, err)
	}
	for _, f := range files {
		lang := strings.TrimSuffix(filepath.Base(f), ".json")
		for key, val := range read(f) {
			ref, ok := en[key]
			if !ok {
				t.Errorf("%s: %q is not in en-US", lang, key)
				continue
			}
			want := names(ref)
			for name := range names(val) {
				if !want[name] {
					t.Errorf("%s: %q uses {%s}, which en-US does not pass: %q", lang, key, name, val)
				}
			}
			if !strings.Contains(ref, "|") && strings.Contains(val, "|") {
				t.Errorf("%s: %q has a \"|\" that vue-i18n would read as plural forms: %q", lang, key, val)
			}
		}
	}
}
