package conversation

import "testing"

func TestNormalizeSilencedEmail(t *testing.T) {
	cases := map[string]string{
		"  User@Example.COM \t": "user@example.com",
		"alerts@shop.io":        "alerts@shop.io",
		"":                      "",
	}
	for in, want := range cases {
		if got := NormalizeSilencedEmail(in); got != want {
			t.Fatalf("NormalizeSilencedEmail(%q) = %q, want %q", in, got, want)
		}
	}
}
