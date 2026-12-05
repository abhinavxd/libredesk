package aiagent

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/aiagent/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/version"
	"github.com/jmoiron/sqlx"
)

const (
	// botEventIncoming is sent for each customer message an external bot should answer.
	botEventIncoming = "message.incoming"
	// maxBotResponse caps what is read from a bot's webhook response.
	maxBotResponse = 64 << 10
	// maxBotReply caps the reply a bot can post in one go.
	maxBotReply = 20000
	// botHistoryMessages is how many recent public messages a bot receives for context.
	botHistoryMessages = 20
	defaultBotTimeout  = 15 * time.Second
)

// botRetryDelays are the waits between attempts to reach a bot. Replaced in tests.
var botRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second}

type botPayload struct {
	Event        string          `json:"event"`
	Bot          botRef          `json:"bot"`
	Conversation botConversation `json:"conversation"`
	Contact      botContact      `json:"contact"`
	Message      botMessage      `json:"message"`
	Messages     []botMessage    `json:"messages"`
}

type botRef struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type botConversation struct {
	UUID             string          `json:"uuid"`
	ReferenceNumber  string          `json:"reference_number"`
	InboxID          int             `json:"inbox_id"`
	Channel          string          `json:"channel"`
	Status           string          `json:"status"`
	Subject          string          `json:"subject"`
	CustomAttributes json.RawMessage `json:"custom_attributes,omitempty"`
}

type botContact struct {
	ID               int             `json:"id"`
	FirstName        string          `json:"first_name"`
	LastName         string          `json:"last_name"`
	Email            string          `json:"email"`
	PhoneNumber      string          `json:"phone_number"`
	ExternalUserID   string          `json:"external_user_id"`
	CustomAttributes json.RawMessage `json:"custom_attributes,omitempty"`
}

type botMessage struct {
	UUID        string          `json:"uuid"`
	CreatedAt   time.Time       `json:"created_at"`
	Sender      string          `json:"sender"`
	Text        string          `json:"text"`
	Attachments []botAttachment `json:"attachments"`
}

type botAttachment struct {
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
	URL         string `json:"url"`
}

// errBotGone is returned when a bot acts on a conversation it no longer has.
var errBotGone = errors.New("conversation is not assigned to this bot")

// runWebhookBot sends the customer's latest message to an external bot and applies what it
// answers. A bot that cannot be reached hands the conversation to a human, so the customer is
// never left waiting on it.
func (m *Manager) runWebhookBot(ctx context.Context, conv cmodels.Conversation, assistant models.Assistant, msgs []cmodels.Message, inbound *cmodels.Message) {
	secret, _, err := m.webhookCredentials(assistant.ID)
	if err != nil {
		m.handoff(conv, assistant, m.i18n.T("ai.agent.handoffError"))
		return
	}
	body, err := json.Marshal(m.botPayload(conv, assistant, msgs, inbound))
	if err != nil {
		m.lo.Error("error encoding bot payload", "conversation_uuid", conv.UUID, "error", err)
		m.handoff(conv, assistant, m.i18n.T("ai.agent.handoffError"))
		return
	}

	stopTyping := m.keepTyping(conv.UUID)
	resp, err := m.callBot(ctx, assistant, secret, inbound.UUID, body)
	stopTyping()
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		m.lo.Error("external bot unreachable, handing off", "assistant_id", assistant.ID, "conversation_uuid", conv.UUID, "error", err)
		m.handoff(conv, assistant, m.i18n.T("ai.agent.botUnreachable"))
		return
	}
	if len(bytes.TrimSpace(resp)) == 0 {
		// The bot will answer later through the API.
		return
	}
	var action models.BotAction
	if err := json.Unmarshal(resp, &action); err != nil {
		m.lo.Warn("external bot sent an invalid response, ignoring it", "assistant_id", assistant.ID, "conversation_uuid", conv.UUID, "error", err)
		return
	}
	if err := m.applyBotAction(conv, assistant, action); err != nil {
		m.lo.Warn("error applying external bot response", "assistant_id", assistant.ID, "conversation_uuid", conv.UUID, "error", err)
	}
}

// callBot posts to the bot, retrying network errors and server errors, and returns the body of
// its successful response.
func (m *Manager) callBot(ctx context.Context, assistant models.Assistant, secret, deliveryID string, body []byte) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt <= len(botRetryDelays); attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(botRetryDelays[attempt-1]):
			}
		}
		resp, retry, err := m.postToBot(ctx, assistant.WebhookURL, secret, deliveryID, attempt+1, body)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if !retry {
			break
		}
	}
	return nil, lastErr
}

func (m *Manager) postToBot(ctx context.Context, target, secret, deliveryID string, attempt int, body []byte) ([]byte, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Libredesk-Bot/"+version.Version)
	req.Header.Set("X-Libredesk-Event", botEventIncoming)
	req.Header.Set("X-Libredesk-Delivery-Id", deliveryID)
	req.Header.Set("X-Libredesk-Delivery-Attempt", fmt.Sprint(attempt))
	req.Header.Set("X-Libredesk-Signature", signBotPayload(body, secret))
	resp, err := m.botClient.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, maxBotResponse+1))
	if err != nil {
		return nil, true, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retry := resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return nil, retry, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if len(out) > maxBotResponse {
		return nil, false, fmt.Errorf("response larger than %d bytes", maxBotResponse)
	}
	return out, false, nil
}

// signBotPayload signs a payload the same way webhooks are signed.
func signBotPayload(body []byte, secret string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write(body)
	return "sha256=" + hex.EncodeToString(h.Sum(nil))
}

func (m *Manager) botPayload(conv cmodels.Conversation, assistant models.Assistant, msgs []cmodels.Message, inbound *cmodels.Message) botPayload {
	p := botPayload{
		Event: botEventIncoming,
		Bot:   botRef{ID: assistant.ID, Name: assistant.Name},
		Conversation: botConversation{
			UUID:             conv.UUID,
			ReferenceNumber:  conv.ReferenceNumber,
			InboxID:          conv.InboxID,
			Channel:          conv.InboxChannel,
			Status:           conv.Status.String,
			Subject:          conv.Subject.String,
			CustomAttributes: conv.CustomAttributes,
		},
		Contact: botContact{
			ID:               conv.Contact.ID,
			FirstName:        conv.Contact.FirstName,
			LastName:         conv.Contact.LastName,
			Email:            conv.Contact.Email.String,
			PhoneNumber:      conv.Contact.PhoneNumber.String,
			ExternalUserID:   conv.Contact.ExternalUserID.String,
			CustomAttributes: conv.Contact.CustomAttributes,
		},
		Message:  m.botMessage(*inbound, conv.ContactID),
		Messages: []botMessage{},
	}
	start := max(len(msgs)-botHistoryMessages, 0)
	for _, msg := range msgs[start:] {
		if msg.Private || msg.Type == cmodels.MessageActivity {
			continue
		}
		p.Messages = append(p.Messages, m.botMessage(msg, conv.ContactID))
	}
	return p
}

func (m *Manager) botMessage(msg cmodels.Message, contactID int) botMessage {
	sender := "agent"
	switch {
	case msg.SenderID == contactID:
		sender = "contact"
	case msg.SenderType == cmodels.SenderTypeContact:
		sender = "participant"
	case isAIReply(msg):
		sender = "bot"
	}
	out := botMessage{UUID: msg.UUID, CreatedAt: msg.CreatedAt, Sender: sender, Text: m.messageText(msg), Attachments: []botAttachment{}}
	for _, a := range msg.Attachments {
		out.Attachments = append(out.Attachments, botAttachment{Name: a.Name, ContentType: a.ContentType, Size: a.Size, URL: a.URL})
	}
	return out
}

// applyBotAction posts a bot's reply and then hands the conversation off or resolves it, if
// asked. It does nothing once the conversation has left the bot.
func (m *Manager) applyBotAction(conv cmodels.Conversation, assistant models.Assistant, action models.BotAction) error {
	action.Reply = strings.TrimSpace(action.Reply)
	action.Action = strings.TrimSpace(action.Action)
	if action.Action != "" && action.Action != models.BotActionHandoff && action.Action != models.BotActionResolve {
		return envelope.NewError(envelope.InputError, m.i18n.T("ai.agent.botInvalidAction"), nil)
	}
	if len(action.Reply) > maxBotReply {
		return envelope.NewError(envelope.InputError, m.i18n.T("ai.agent.botReplyTooLong"), nil)
	}
	fresh, err := m.convo.GetConversation(conv.ID, "", "")
	if err != nil {
		return err
	}
	if !fresh.AssignedUserID.Valid || int(fresh.AssignedUserID.Int) != assistant.UserID {
		return errBotGone
	}
	if action.Reply != "" {
		if err := m.postReply(fresh, assistant, action.Reply, nil); err != nil {
			return err
		}
	}
	switch action.Action {
	case models.BotActionHandoff:
		m.handoff(fresh, assistant, action.Reason)
	case models.BotActionResolve:
		m.resolve(fresh, assistant)
	}
	return nil
}

// BotAct applies an action an external bot sent through the API, authenticated by its token.
func (m *Manager) BotAct(token, conversationUUID string, action models.BotAction) error {
	assistant, err := m.botByToken(token)
	if err != nil {
		return err
	}
	conv, err := m.convo.GetConversation(0, conversationUUID, "")
	if err != nil {
		return err
	}
	if err := m.applyBotAction(conv, assistant, action); err != nil {
		if errors.Is(err, errBotGone) {
			return envelope.NewError(envelope.ConflictError, m.i18n.T("ai.agent.botNotAssigned"), nil)
		}
		return err
	}
	return nil
}

func (m *Manager) botByToken(token string) (models.Assistant, error) {
	denied := envelope.NewError(envelope.UnauthorizedError, m.i18n.T("auth.invalidOrExpiredSession"), nil)
	if token == "" {
		return models.Assistant{}, denied
	}
	var id int
	if err := m.q.GetAssistantIDByBotToken.Get(&id, hashBotToken(token)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.Assistant{}, denied
		}
		m.lo.Error("error looking up bot token", "error", err)
		return models.Assistant{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	a, err := m.getAssistantRow(id)
	if err != nil {
		return a, err
	}
	if !a.Enabled {
		return a, denied
	}
	return a, nil
}

// webhookCredentials returns an external bot's signing secret and API token.
func (m *Manager) webhookCredentials(assistantID int) (string, string, error) {
	var row struct {
		Secret string `db:"secret"`
		Token  string `db:"token"`
	}
	if err := m.q.GetAssistantWebhookCredentials.Get(&row, assistantID); err != nil {
		m.lo.Error("error fetching bot credentials", "assistant_id", assistantID, "error", err)
		return "", "", err
	}
	secret, err := crypto.Decrypt(row.Secret, m.encryptionKey)
	if err != nil {
		m.lo.Error("error decrypting bot secret", "assistant_id", assistantID, "error", err)
		return "", "", err
	}
	token, err := crypto.Decrypt(row.Token, m.encryptionKey)
	if err != nil {
		m.lo.Error("error decrypting bot token", "assistant_id", assistantID, "error", err)
		return "", "", err
	}
	return secret, token, nil
}

// saveWebhook stores an external bot's URL, creating its secret and token the first time, and
// removes the webhook from an assistant that is no longer a bot.
func (m *Manager) saveWebhook(tx *sqlx.Tx, id int, a models.Assistant, isBot bool) error {
	if a.Kind != models.KindWebhook {
		_, err := tx.Stmtx(m.q.DeleteAssistantWebhook).Exec(id)
		return err
	}
	var secret, token, tokenHash any
	if a.WebhookSecret != "" || !isBot {
		s := a.WebhookSecret
		if s == "" {
			s = randomToken("whsec_")
		}
		enc, err := crypto.Encrypt(s, m.encryptionKey)
		if err != nil {
			return err
		}
		secret = enc
	}
	if a.RegenerateToken || !isBot {
		t := randomToken("ldbot_")
		enc, err := crypto.Encrypt(t, m.encryptionKey)
		if err != nil {
			return err
		}
		token, tokenHash = enc, hashBotToken(t)
	}
	stmt := m.q.UpdateAssistantWebhook
	if !isBot {
		stmt = m.q.InsertAssistantWebhook
	}
	_, err := tx.Stmtx(stmt).Exec(id, a.WebhookURL, secret, token, tokenHash)
	return err
}

// validateWebhook checks an external bot's settings.
func (m *Manager) validateWebhook(a *models.Assistant) error {
	if a.Kind == "" {
		a.Kind = models.KindLLM
	}
	switch a.Kind {
	case models.KindLLM:
		a.WebhookURL, a.WebhookSecret = "", ""
		return nil
	case models.KindWebhook:
	default:
		return envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.badRequest"), nil)
	}
	a.WebhookURL = strings.TrimSpace(a.WebhookURL)
	a.WebhookSecret = strings.TrimSpace(a.WebhookSecret)
	u, err := url.Parse(a.WebhookURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(a.WebhookURL) > 2048 {
		return envelope.NewError(envelope.InputError, m.i18n.T("ai.agent.botInvalidURL"), nil)
	}
	if len(a.WebhookSecret) > 256 {
		return envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.badRequest"), nil)
	}
	return nil
}

func randomToken(prefix string) string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b)
}

func hashBotToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
