package models

import "testing"

func TestSLABreachEvent(t *testing.T) {
	for metric, want := range map[string]string{
		"first_response": EventConversationSLABreachedFirstResponse,
		"next_response":  EventConversationSLABreachedNextResponse,
		"resolution":     EventConversationSLABreachedResolution,
		"other":          "",
	} {
		if got := SLABreachEvent(metric); got != want {
			t.Errorf("%s: %q, want %q", metric, got, want)
		}
	}
}
