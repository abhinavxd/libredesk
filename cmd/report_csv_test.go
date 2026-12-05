package main

import "testing"

func TestCSVSafe(t *testing.T) {
	cases := map[string]string{
		"Soporte":        "Soporte",
		"=HYPERLINK(1)":  "'=HYPERLINK(1)",
		"+34 600":        "'+34 600",
		"-5":             "'-5",
		"@SUM(A1)":       "'@SUM(A1)",
		"\tcmd":          "'\tcmd",
		"":               "",
		"Ventas = norte": "Ventas = norte",
	}
	for in, want := range cases {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}
