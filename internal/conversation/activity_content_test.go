package conversation

import (
	"os"
	"testing"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/knadh/go-i18n"
)

func TestActivityContentUsesAppLanguage(t *testing.T) {
	b, err := os.ReadFile("../../i18n/es-ES.json")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := i18n.New(b)
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{i18n: tr}

	cases := []struct {
		activity, value, actor, want string
	}{
		{models.ActivitySelfAssign, "", "Sistema", "Sistema se asignó esta conversación"}, //nolint:misspell // Spanish text.
		{models.ActivityStatusChange, models.StatusResolved, "Ana", "Ana marcó la conversación como Resuelta"},
		{models.ActivityStatusChange, "Esperando proveedor", "Ana", "Ana marcó la conversación como Esperando proveedor"},
		{models.ActivityPriorityChange, "High", "Ana", "Ana cambió la prioridad a Alta"},
		{models.ActivityAssignedTeamChange, "Soporte", "Ana", "Ana asignó la conversación al equipo Soporte"}, //nolint:misspell // Spanish text.
		{models.ActivityParticipantAdded, "Luis", "Ana", "Luis se unió a la conversación"},
	}
	for _, c := range cases {
		got, err := m.getMessageActivityContent(c.activity, c.value, c.actor)
		if err != nil {
			t.Fatalf("%s: %v", c.activity, err)
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.activity, got, c.want)
		}
	}
	if _, err := m.getMessageActivityContent("unknown", "", ""); err == nil {
		t.Error("unknown activity type should fail")
	}
}
