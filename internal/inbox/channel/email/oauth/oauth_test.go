package oauth

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestMicrosoftAuthorizationRequestsProfile(t *testing.T) {
	raw, err := BuildAuthorizationURL(ProviderMicrosoft, "client", "https://desk.example.com/callback", "state", "common")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	scopes := strings.Fields(u.Query().Get("scope"))
	if !slices.Contains(scopes, "profile") {
		t.Fatalf("missing profile scope for preferred_username in %v", scopes)
	}
}
