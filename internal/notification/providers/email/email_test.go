package email

import (
	"bytes"
	"testing"

	notifier "github.com/abhinavxd/libredesk/internal/notification"
	smodels "github.com/abhinavxd/libredesk/internal/setting/models"
	"github.com/jhillyerd/enmime/v2"
	"github.com/stretchr/testify/require"
)

type settingStub struct{ cfg smodels.EmailNotification }

func (s *settingStub) GetEmailNotification() (smodels.EmailNotification, error) { return s.cfg, nil }

func TestSMTPPoolFollowsSavedSettings(t *testing.T) {
	settings := &settingStub{cfg: smodels.EmailNotification{Host: "old.example.com", Port: 587, MaxConns: 2, EmailAddress: "old@example.com"}}
	sender := New(settings)

	first, from, err := sender.smtpPool()
	require.NoError(t, err)
	require.Equal(t, "old@example.com", from)

	same, _, err := sender.smtpPool()
	require.NoError(t, err)
	require.Same(t, first, same, "unchanged settings must keep the open connections")

	settings.cfg.Host = "new.example.com"
	settings.cfg.EmailAddress = "new@example.com"
	changed, from, err := sender.smtpPool()
	require.NoError(t, err)
	require.NotSame(t, first, changed)
	require.Equal(t, "new@example.com", from)

	settings.cfg.AuthProtocol = "unknown"
	_, _, err = sender.smtpPool()
	require.Error(t, err)

	settings.cfg.AuthProtocol = "none"
	_, _, err = sender.smtpPool()
	require.NoError(t, err, "fixing bad settings must work without a restart")
}

func TestEmailSubjectWhitespace(t *testing.T) {
	sender := &Email{}
	for _, tt := range []struct {
		name, subject, want string
	}{
		{"line breaks", "New reply\n\nPlease help", "New reply Please help"},
		{"CRLF", "New reply\r\nPlease help", "New reply Please help"},
		{"CR", "New reply\rPlease help", "New reply Please help"},
		{"whitespace", " \tNew\t  reply\n", "New reply"},
		{"Unicode", "日本語\nCafé\u2028🙂", "日本語 Café 🙂"},
		{"single line", "New reply #127", "New reply #127"},
		{"empty", "", ""},
		{"blank", "\r\n\t ", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			email := sender.prepareEmail("support@example.com", tt.subject, "Hello\n\nthere\n", []string{"agent@example.com"}, notifier.Message{ContentType: "plain"})
			require.Equal(t, "Hello\n\nthere\n", string(email.Text))
			raw, err := email.Bytes()
			require.NoError(t, err)
			message, err := enmime.ReadEnvelope(bytes.NewReader(raw))
			require.NoError(t, err)
			require.Equal(t, tt.want, message.GetHeader("Subject"))
			require.Equal(t, "Hello\r\n\r\nthere\r\n", message.Text)
		})
	}
}
