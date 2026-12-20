package main

import (
	"encoding/base64"
	"testing"

	"github.com/abhinavxd/libredesk/internal/inbox/channel/email/oauth"
	"golang.org/x/oauth2"
)

func TestMicrosoftIdentity(t *testing.T) {
	tests := []struct {
		name, claims, wantEmail, wantUsername string
	}{
		{"separate login", `{"email":"desk@example.com","upn":"login@example.com"}`, "desk@example.com", "login@example.com"},
		{"preferred login", `{"email":"desk@example.com","preferred_username":"login@example.com"}`, "desk@example.com", "login@example.com"},
		{"legacy mailbox", `{"preferred_username":"desk@example.com","upn":"login@example.com"}`, "desk@example.com", "login@example.com"},
		{"missing login", `{"email":"desk@example.com"}`, "desk@example.com", ""},
		{"explicit matching login", `{"email":"desk@example.com","upn":"desk@example.com"}`, "desk@example.com", "desk@example.com"},
		{"upn only", `{"upn":"login@example.com"}`, "login@example.com", "login@example.com"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			payload := base64.RawURLEncoding.EncodeToString([]byte(tc.claims))
			token := (&oauth2.Token{}).WithExtra(map[string]any{"id_token": "header." + payload + ".signature"})
			email, username, err := getUserIdentityFromProvider(t.Context(), string(oauth.ProviderMicrosoft), token)
			if err != nil {
				t.Fatal(err)
			}
			if email != tc.wantEmail || username != tc.wantUsername {
				t.Fatalf("got mailbox %q and username %q, want %q and %q", email, username, tc.wantEmail, tc.wantUsername)
			}
		})
	}
}
