package aiagent

import (
	"slices"
	"testing"

	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/inbox"
	notifier "github.com/abhinavxd/libredesk/internal/notification"
	"github.com/abhinavxd/libredesk/internal/setting"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
)

type verificationMailer struct {
	recipients []string
}

func (m *verificationMailer) Name() string { return notifier.ProviderEmail }

func (m *verificationMailer) Send(msg notifier.Message) error {
	m.recipients = append(m.recipients, msg.RecipientEmails...)
	return nil
}

func TestSendEmailVerificationUsesCurrentEmail(t *testing.T) {
	db := testutil.NewDB(t, "verification_email")
	m, _ := newOTPTestManager(t)
	t.Cleanup(func() { m.redis.Close() })
	m.i18n = testutil.NewI18n(t)
	var err error
	m.user, err = user.New(m.i18n, user.Opts{DB: db, Lo: m.lo})
	if err != nil {
		t.Fatal(err)
	}
	m.setting, err = setting.New(setting.Opts{DB: db, Lo: m.lo})
	if err != nil {
		t.Fatal(err)
	}
	mailer := &verificationMailer{}
	m.notifier = notifier.NewService(map[string]notifier.Notifier{mailer.Name(): mailer}, 0 /** concurrency **/, 0 /** capacity **/, m.lo)

	conv := cmodels.Conversation{UUID: "chat", InboxChannel: inbox.ChannelLiveChat}
	if err := db.QueryRow(`INSERT INTO users (type, first_name, email) VALUES ('visitor', 'Sam', 'old@example.com') RETURNING id, email`).Scan(&conv.ContactID, &conv.Contact.Email); err != nil {
		t.Fatal(err)
	}
	tool := sendEmailVerificationTool{m: m, conv: &conv}
	current := "new@example.com"
	if err := m.user.UpdateVisitorEmail(conv.ContactID, current); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(t.Context(), "{}"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(mailer.recipients, []string{current}) || conv.Contact.Email.String != current {
		t.Fatalf("sent to %v, assistant has %q, want %q", mailer.recipients, conv.Contact.Email.String, current)
	}
}
