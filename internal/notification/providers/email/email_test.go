package email

import (
	"bytes"
	"errors"
	"net"
	"testing"
	"time"

	notifier "github.com/abhinavxd/libredesk/internal/notification"
	smodels "github.com/abhinavxd/libredesk/internal/setting/models"
	"github.com/jhillyerd/enmime/v2"
	"github.com/knadh/smtppool/v2"
	"github.com/stretchr/testify/require"
)

type settingStub struct{ cfg smodels.EmailNotification }

func (s *settingStub) GetEmailNotification() (smodels.EmailNotification, error) { return s.cfg, nil }

func TestServerFollowsSavedSettings(t *testing.T) {
	settings := &settingStub{cfg: smodels.EmailNotification{Host: "old.example.com", Port: 587, MaxConns: 2, EmailAddress: "old@example.com"}}
	sender := New(settings)

	first, err := sender.acquireServer()
	require.NoError(t, err)
	require.Equal(t, "old@example.com", first.cfg.EmailAddress)

	same, err := sender.acquireServer()
	require.NoError(t, err)
	require.Same(t, first, same, "unchanged settings must keep the open connections")

	settings.cfg.Host = "new.example.com"
	settings.cfg.EmailAddress = "new@example.com"
	changed, err := sender.acquireServer()
	require.NoError(t, err)
	require.NotSame(t, first, changed)
	require.Equal(t, "new@example.com", changed.cfg.EmailAddress)

	settings.cfg.AuthProtocol = "unknown"
	_, err = sender.acquireServer()
	require.Error(t, err)

	settings.cfg.AuthProtocol = "none"
	_, err = sender.acquireServer()
	require.NoError(t, err, "fixing bad settings must work without a restart")
}

func TestOldServerStaysOpenUntilItsSendsFinish(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	// With nothing listening, an open pool fails to connect and a closed pool returns ErrPoolClosed.
	require.NoError(t, listener.Close())

	settings := &settingStub{cfg: smodels.EmailNotification{Host: "127.0.0.1", Port: port, TLSType: "none", MaxConns: 1, EmailAddress: "old@example.com"}}
	sender := New(settings)
	old, err := sender.acquireServer()
	require.NoError(t, err)

	settings.cfg.EmailAddress = "new@example.com"
	_, err = sender.acquireServer()
	require.NoError(t, err)

	send := func() error {
		return old.pool.Send(sender.prepareEmail("old@example.com", "Hello", "Hello", []string{"agent@example.com"}, notifier.Message{ContentType: "plain"}))
	}
	require.Never(t, func() bool { return errors.Is(send(), smtppool.ErrPoolClosed) }, 200*time.Millisecond, 20*time.Millisecond)

	old.sends.Done()
	require.Eventually(t, func() bool { return errors.Is(send(), smtppool.ErrPoolClosed) }, 5*time.Second, 20*time.Millisecond)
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
