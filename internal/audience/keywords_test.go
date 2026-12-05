package audience

import "testing"

func TestMatchKeyword(t *testing.T) {
	out, in := []string{"STOP", "Baja", "darse de baja"}, []string{"START", "alta"}
	cases := map[string]string{
		"stop":                      "revoked",
		"  STOP!! ":                 "revoked",
		"¡Bája!":                    "revoked",
		"darse  de   BAJA.":         "revoked",
		"Alta":                      "granted",
		"start":                     "granted",
		"please stop":               "",
		"stop sending me messages ": "",
		"":                          "",
		"!!!":                       "",
		"Quiero saber si puedo darme de baja del servicio de facturación": "",
	}
	for text, want := range cases {
		if got := MatchKeyword(text, out, in); got != want {
			t.Errorf("MatchKeyword(%q) = %q, want %q", text, got, want)
		}
	}
	if got := MatchKeyword("stop", []string{"stop"}, []string{"stop"}); got != "revoked" {
		t.Errorf("opt-out must win, got %q", got)
	}
}

func TestCleanKeywords(t *testing.T) {
	got := CleanKeywords([]string{" STOP ", "stop", "", "!!", "Baja"})
	if len(got) != 2 || got[0] != "STOP" || got[1] != "Baja" {
		t.Errorf("CleanKeywords = %q", got)
	}
}
