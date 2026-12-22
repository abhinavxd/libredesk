package contextlink

import (
	"encoding/json"
	"testing"

	authmodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/context_link/models"
	convmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
)

func TestGenerateURL(t *testing.T) {
	conv := &convmodels.Conversation{
		UUID: "ticket",
		Contact: convmodels.ConversationContact{
			ID:               42,
			CustomAttributes: json.RawMessage(`{"account_id":"A&B + 1","contact_id":0,"active":false}`),
		},
		CustomAttributes: json.RawMessage(`{"account_id":9007199254740993,"active":null}`),
	}

	for _, tt := range []struct {
		name     string
		template string
		want     string
	}{
		{
			name:     "same key on both records",
			template: "?a={{contact.custom_attributes.account_id}}&b={{conversation.custom_attributes.account_id}}&c={{contact.custom_attributes.account_id}}",
			want:     "?a=A%26B+%2B+1&b=9007199254740993&c=A%26B+%2B+1",
		},
		{
			name:     "standard fields and zero values",
			template: "?id={{contact_id}}&custom={{contact.custom_attributes.contact_id}}&active={{contact.custom_attributes.active}}&uuid={{conversation_uuid}}",
			want:     "?id=42&custom=0&active=false&uuid=ticket",
		},
		{
			name:     "missing and unqualified keys stay unchanged",
			template: "?a={{account_id}}&b={{conversation.custom_attributes.contact_id}}&c={{conversation.custom_attributes.active}}",
			want:     "?a={{account_id}}&b={{conversation.custom_attributes.contact_id}}&c={{conversation.custom_attributes.active}}",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var m Manager
			got, err := m.GenerateURL(models.ContextLink{URLTemplate: tt.template}, conv, authmodels.User{})
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}
