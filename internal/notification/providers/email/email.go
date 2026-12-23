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

// Email implements the MessageSender interface for sending emails.
type Email struct {
	settings settingStore
	mu       sync.Mutex
	cfg      smodels.EmailNotification
	pool     *smtppool.Pool
}

// New initializes a new Email sender.
func New(settings settingStore) *Email {
	return &Email{settings: settings}
}

// Send sends a notification message via email.
func (e *Email) Send(msg notifier.Message) error {
	pool, from, err := e.smtpPool()
	if err != nil {
		return err
	}
	return pool.Send(e.prepareEmail(from, msg.Subject, msg.Content, msg.RecipientEmails, msg))
}

// Name returns the name of the provider.
func (e *Email) Name() string {
	return notifier.ProviderEmail
}

// smtpPool returns the SMTP pool and from address for the saved settings. A new pool is made only when the settings changed.
func (e *Email) smtpPool() (*smtppool.Pool, string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	cfg, err := e.settings.GetEmailNotification()
	if err != nil {
		return nil, "", err
	}
	if e.pool != nil && cfg == e.cfg {
		return e.pool, cfg.EmailAddress, nil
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
		return nil, "", err
	}
	if e.pool != nil {
		// Close can wait for an email that is still being sent.
		go e.pool.Close()
	}
	e.pool, e.cfg = pools[0], cfg
	return e.pool, cfg.EmailAddress, nil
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
