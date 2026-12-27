package email

import (
	"net/textproto"
	"strings"
	"sync"

	"github.com/abhinavxd/libredesk/internal/attachment"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/email"
	"github.com/abhinavxd/libredesk/internal/inbox/models"
	notifier "github.com/abhinavxd/libredesk/internal/notification"
	smodels "github.com/abhinavxd/libredesk/internal/setting/models"
	"github.com/knadh/smtppool/v2"
)

type settingStore interface {
	GetEmailNotification() (smodels.EmailNotification, error)
}

// smtpServer is an SMTP pool with the settings it was made from and the sends still using it.
type smtpServer struct {
	cfg   smodels.EmailNotification
	pool  *smtppool.Pool
	sends sync.WaitGroup
}

// Email implements the MessageSender interface for sending emails.
type Email struct {
	settings settingStore
	mu       sync.Mutex
	server   *smtpServer
}

// New initializes a new Email sender.
func New(settings settingStore) *Email {
	return &Email{settings: settings}
}

// Send sends a notification message via email.
func (e *Email) Send(msg notifier.Message) error {
	server, err := e.acquireServer()
	if err != nil {
		return err
	}
	defer server.sends.Done()
	return server.pool.Send(e.prepareEmail(server.cfg.EmailAddress, msg.Subject, msg.Content, msg.RecipientEmails, msg))
}

// Name returns the name of the provider.
func (e *Email) Name() string {
	return notifier.ProviderEmail
}

// acquireServer returns the SMTP server for the saved settings, replacing it when they changed. The caller must call sends.Done after sending.
func (e *Email) acquireServer() (*smtpServer, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	cfg, err := e.settings.GetEmailNotification()
	if err != nil {
		return nil, err
	}
	if e.server != nil && cfg == e.server.cfg {
		e.server.sends.Add(1)
		return e.server, nil
	}

	pools, err := email.NewSmtpPool([]models.SMTPConfig{{
		Username:          cfg.Username,
		Password:          cfg.Password,
		AuthProtocol:      cfg.AuthProtocol,
		TLSType:           cfg.TLSType,
		TLSSkipVerify:     cfg.TLSSkipVerify,
		Host:              cfg.Host,
		Port:              cfg.Port,
		HelloHostname:     cfg.HelloHostname,
		MaxConns:          cfg.MaxConns,
		MaxMessageRetries: cfg.MaxMsgRetries,
		IdleTimeout:       cfg.IdleTimeout,
		PoolWaitTimeout:   cfg.WaitTimeout,
	}}, "" /** xoauth2Token **/, false /** useXOAUTH2 **/)
	if err != nil {
		return nil, err
	}
	if old := e.server; old != nil {
		// Emails still using the old server must finish first, because closing its pool fails them.
		go func() {
			old.sends.Wait()
			old.pool.Close()
		}()
	}
	e.server = &smtpServer{cfg: cfg, pool: pools[0]}
	e.server.sends.Add(1)
	return e.server, nil
}

// prepareEmail prepares the email message with attachments and headers.
func (e *Email) prepareEmail(from, subject, content string, recipients []string, msg notifier.Message) smtppool.Email {
	var files []smtppool.Attachment
	if len(msg.Attachments) > 0 {
		files = e.prepareAttachments(msg.Attachments)
	}

	em := smtppool.Email{
		From:        from,
		To:          recipients,
		Subject:     strings.Join(strings.Fields(subject), " "),
		Attachments: files,
		Headers:     textproto.MIMEHeader{},
	}

	// Set content based on provided type
	switch msg.ContentType {
	case "plain":
		em.Text = []byte(content)
	default:
		em.HTML = []byte(content)
		if len(msg.AltContent) > 0 {
			em.Text = []byte(msg.AltContent)
		}
	}

	// Set any additional headers
	for headerKey, headerValue := range msg.Headers {
		em.Headers[headerKey] = headerValue
	}

	return em
}

// prepareAttachments prepares email attachments.
func (e *Email) prepareAttachments(attachments []attachment.Attachment) []smtppool.Attachment {
	files := make([]smtppool.Attachment, len(attachments))
	for i, f := range attachments {
		files[i] = smtppool.Attachment{
			Filename: f.Name,
			Header:   f.Header,
			Content:  append([]byte(nil), f.Content...),
		}
	}
	return files
}
