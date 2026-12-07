package migrations

import (
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestV2_10_0_RC3_13(t *testing.T) {
	db := testutil.NewDB(t, "migration_v2_10_0_rc3_13")

	// A fresh install already has the template, with the same text as the upgrade.
	var body, subject string
	if err := db.QueryRow(`SELECT body, subject FROM templates WHERE name = 'New message on unassigned conversation' AND is_builtin`).Scan(&body, &subject); err != nil {
		t.Fatal(err)
	}
	if body != unassignedMessageTemplateBody || subject != unassignedMessageTemplateSubject {
		t.Fatal("schema.sql differs from the migration")
	}

	// An upgraded install has neither the template nor the notification type.
	db.MustExec(`DELETE FROM templates WHERE name = 'New message on unassigned conversation'`)
	for range 2 {
		tx := db.MustBegin()
		if err := V2_10_0_RC3_13(tx, nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.Get(&count, `SELECT COUNT(*) FROM templates WHERE name = 'New message on unassigned conversation' AND is_builtin AND type = 'email_notification'`); err != nil || count != 1 {
		t.Fatalf("templates = %d err=%v", count, err)
	}
	if err := db.Get(&count, `SELECT COUNT(*) FROM unnest(enum_range(NULL::user_notification_type)) v WHERE v::text = 'unassigned_message'`); err != nil || count != 1 {
		t.Fatalf("enum value count = %d err=%v", count, err)
	}
}

func TestUnassignedMessageTemplateInSpanish(t *testing.T) {
	es := loadLang(t, "es-ES")
	out := render(t, es, unassignedMessageTemplateBody, true) + "\n" + render(t, es, unassignedMessageTemplateSubject, false)
	for _, s := range []string{"Hola, Ana:", "Ana Ruiz ha escrito en una conversación que todavía no tiene agente:", "Nuevo mensaje en la conversación sin asignar #42", "/inboxes/unassigned/conversation/"} {
		if !strings.Contains(out, s) {
			t.Errorf("template lacks %q:\n%s", s, out)
		}
	}
	if strings.Contains(out, "email.") {
		t.Errorf("template has an untranslated key:\n%s", out)
	}
}
