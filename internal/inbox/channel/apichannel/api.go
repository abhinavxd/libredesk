// Package apichannel implements a generic API inbox: an external system posts its customers'
// messages through the API and receives the agents' replies on its webhook.
package apichannel

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/ssrf"
	"github.com/abhinavxd/libredesk/internal/version"
	"github.com/zerodha/logf"
)

// ChannelAPI is the channel name of API inboxes.
const ChannelAPI = "api"

const (
	sendTimeout = 30 * time.Second
	// EventMessageCreated is sent to the webhook for each reply from an agent.
	EventMessageCreated = "message.created"
)

// Config is the inbox config stored in the DB.
type Config struct {
	// WebhookURL receives the agents' replies. Without it, replies are only stored.
	WebhookURL string `json:"webhook_url"`
	// WebhookSecret signs what is sent to the webhook.
	WebhookSecret string `json:"webhook_secret"`
	// InboundToken authenticates the external system when it posts messages.
	InboundToken string `json:"inbound_token"`
}

// IdentityPrefix namespaces a contact's identifier by inbox, so two systems can use the same
// identifiers for different people.
func IdentityPrefix(inboxID int) string {
	return strconv.Itoa(inboxID) + ":"
}

// NewSecret returns a random secret with a prefix that tells what it is.
func NewSecret(prefix string) string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b)
}

// ValidateWebhookURL checks a webhook URL; an empty one is allowed.
func ValidateWebhookURL(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && len(raw) <= 2048
}

type Opts struct {
	ID          int
	Name        string
	Config      Config
	Lo          *logf.Logger
	DialControl ssrf.Control
}

// API is an API inbox.
type API struct {
	id     int
	name   string
	cfg    Config
	lo     *logf.Logger
	client *http.Client
}

func New(opts Opts) *API {
	return &API{
		id:   opts.ID,
		name: opts.Name,
		cfg:  opts.Config,
		lo:   opts.Lo,
		client: &http.Client{
			Timeout:       sendTimeout,
			Transport:     ssrf.NewTransport(opts.DialControl, 5*time.Second),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (a *API) Identifier() int          { return a.id }
func (a *API) Name() string             { return a.name }
func (a *API) FromAddress() string      { return "" }
func (a *API) FromNameTemplate() string { return "" }
func (a *API) ReplyToAddress() string   { return "" }
func (a *API) Channel() string          { return ChannelAPI }
func (a *API) Close() error             { return nil }

// Receive has nothing to poll: messages arrive through the API.
func (a *API) Receive(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// Payload is what the webhook receives for each reply.
type Payload struct {
	Event        string          `json:"event"`
	InboxID      int             `json:"inbox_id"`
	Conversation PayloadConv     `json:"conversation"`
	Contact      PayloadContact  `json:"contact"`
	Message      PayloadMessage  `json:"message"`
	Meta         json.RawMessage `json:"meta,omitempty"`
}

type PayloadConv struct {
	UUID string `json:"uuid"`
}

type PayloadContact struct {
	Identifier string `json:"identifier"`
}

type PayloadMessage struct {
	UUID        string              `json:"uuid"`
	CreatedAt   time.Time           `json:"created_at"`
	Content     string              `json:"content"`
	TextContent string              `json:"text_content"`
	Attachments []PayloadAttachment `json:"attachments"`
}

type PayloadAttachment struct {
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
	// Data is the file, base64 encoded.
	Data string `json:"data"`
}

// Send delivers an agent's reply to the webhook. Errors are retried by the caller.
func (a *API) Send(msg models.OutboundMessage) error {
	if a.cfg.WebhookURL == "" {
		return nil
	}
	if len(msg.To) == 0 || msg.To[0] == "" {
		return fmt.Errorf("api inbox %d: contact has no identifier", a.id)
	}
	p := Payload{
		Event:        EventMessageCreated,
		InboxID:      a.id,
		Conversation: PayloadConv{UUID: msg.ConversationUUID},
		Contact:      PayloadContact{Identifier: strings.TrimPrefix(msg.To[0], IdentityPrefix(a.id))},
		Message: PayloadMessage{
			UUID:        msg.UUID,
			CreatedAt:   msg.CreatedAt,
			Content:     msg.Content,
			TextContent: msg.TextContent,
			Attachments: []PayloadAttachment{},
		},
	}
	for _, att := range msg.Attachments {
		if len(att.Content) == 0 {
			continue
		}
		p.Message.Attachments = append(p.Message.Attachments, PayloadAttachment{
			Name:        att.Name,
			ContentType: att.ContentType,
			Size:        len(att.Content),
			Data:        base64.StdEncoding.EncodeToString(att.Content),
		})
	}
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, a.cfg.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Libredesk-API-Inbox/"+version.Version)
	req.Header.Set("X-Libredesk-Event", EventMessageCreated)
	req.Header.Set("X-Libredesk-Delivery-Id", msg.UUID)
	req.Header.Set("X-Libredesk-Signature", Sign(body, a.cfg.WebhookSecret))
	resp, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("api inbox %d: %w", a.id, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &WebhookError{InboxID: a.id, Status: resp.StatusCode, RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
	}
	return nil
}

// WebhookError is a reply from the webhook that is not a success.
type WebhookError struct {
	InboxID    int
	Status     int
	RetryAfter time.Duration
}

func (e *WebhookError) Error() string {
	return fmt.Sprintf("api inbox %d: webhook answered HTTP %d", e.InboxID, e.Status)
}

// Transient reports whether the delivery may succeed later: timeouts, rate limits and server errors.
func (e *WebhookError) Transient() bool {
	return e.Status == http.StatusRequestTimeout || e.Status == http.StatusTooManyRequests || e.Status >= 500
}

// RetryAfterDuration is the wait the webhook asked for, or zero.
func (e *WebhookError) RetryAfterDuration() time.Duration { return e.RetryAfter }

// retryAfter reads a Retry-After header given in seconds, capped at an hour.
func retryAfter(v string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		return 0
	}
	return min(time.Duration(n)*time.Second, time.Hour)
}

// Sign signs a payload the same way webhooks are signed.
func Sign(body []byte, secret string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write(body)
	return "sha256=" + hex.EncodeToString(h.Sum(nil))
}
