package report

import (
	"context"
	"slices"
	"strings"

	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/report/models"
)

const maxChatTitle = 80

// answer is the state of the last question in a chat since the app started.
type answer struct {
	running bool
	steps   models.Sources
	err     string
}

// Chats returns a person's chats about reports, newest first.
func (m *Manager) Chats(ctx context.Context, userID int) ([]models.Chat, error) {
	chats := []models.Chat{}
	if err := m.db.SelectContext(ctx, &chats, m.q.GetReportChats, userID, 0 /** id **/); err != nil {
		return nil, m.queryError(err, "error fetching report chats")
	}
	return chats, nil
}

// Chat returns one of a person's chats with its messages and the progress of an answer being written.
func (m *Manager) Chat(ctx context.Context, id, userID int) (models.Chat, error) {
	// The progress is read first, so an answer that finishes meanwhile is either still running or already among the messages.
	m.answersMu.Lock()
	var progress answer
	if current := m.answers[id]; current != nil {
		progress = answer{running: current.running, steps: slices.Clone(current.steps), err: current.err}
	}
	m.answersMu.Unlock()

	var chats []models.Chat
	if err := m.db.SelectContext(ctx, &chats, m.q.GetReportChats, userID, id); err != nil {
		return models.Chat{}, m.queryError(err, "error fetching report chat")
	}
	if len(chats) == 0 {
		return models.Chat{}, envelope.NewError(envelope.NotFoundError, m.i18n.T("report.chatNotFound"), nil)
	}
	chat := chats[0]
	if err := m.db.SelectContext(ctx, &chat.Messages, m.q.GetReportChatMessages, id); err != nil {
		return chat, m.queryError(err, "error fetching report chat messages")
	}
	chat.Running, chat.Steps, chat.Error = progress.running, progress.steps, progress.err
	return chat, nil
}

// StartAnswer saves a question, in a new chat when chatID is 0, and returns the chat waiting for its answer.
func (m *Manager) StartAnswer(ctx context.Context, chatID, userID int, question string) (models.Chat, error) {
	if chatID == 0 {
		title := []rune(strings.Join(strings.Fields(question), " "))
		if len(title) > maxChatTitle {
			title = append(title[:maxChatTitle], []rune("...")...)
		}
		if err := m.db.GetContext(ctx, &chatID, m.q.InsertReportChat, userID, string(title)); err != nil {
			return models.Chat{}, m.queryError(err, "error inserting report chat")
		}
	}
	chat, err := m.Chat(ctx, chatID, userID)
	if err != nil {
		return chat, err
	}

	m.answersMu.Lock()
	if current := m.answers[chatID]; current != nil && current.running {
		m.answersMu.Unlock()
		return chat, envelope.NewError(envelope.ConflictError, m.i18n.T("report.answerRunning"), nil)
	}
	m.answers[chatID] = &answer{running: true}
	m.answersMu.Unlock()

	// Asking again after a failure repeats the question that has no answer yet.
	if last := len(chat.Messages) - 1; last < 0 || chat.Messages[last].Role != models.RoleUser || chat.Messages[last].Content != question {
		if err := m.saveChatMessage(ctx, chatID, models.ChatMessage{Role: models.RoleUser, Content: question}); err != nil {
			m.FailAnswer(chatID, err)
			return chat, err
		}
	}
	if chat, err = m.Chat(ctx, chatID, userID); err != nil {
		m.FailAnswer(chatID, err)
	}
	return chat, err
}

// AddStep shows what the AI is looking up for an answer.
func (m *Manager) AddStep(chatID int, step models.Source) {
	m.answersMu.Lock()
	defer m.answersMu.Unlock()
	if current := m.answers[chatID]; current != nil {
		current.steps = append(current.steps, step)
	}
}

func (m *Manager) FinishAnswer(ctx context.Context, chatID int, message models.ChatMessage) {
	message.Role = models.RoleAssistant
	if err := m.saveChatMessage(ctx, chatID, message); err != nil {
		m.FailAnswer(chatID, err)
		return
	}
	m.answersMu.Lock()
	defer m.answersMu.Unlock()
	delete(m.answers, chatID)
}

// FailAnswer ends an answer with the error shown in its place, unless its chat was deleted meanwhile.
func (m *Manager) FailAnswer(chatID int, err error) {
	m.answersMu.Lock()
	defer m.answersMu.Unlock()
	if m.answers[chatID] != nil {
		m.answers[chatID] = &answer{err: err.Error()}
	}
}

func (m *Manager) DeleteChat(ctx context.Context, id, userID int) error {
	result, err := m.db.ExecContext(ctx, m.q.DeleteReportChat, id, userID)
	if err != nil {
		return m.queryError(err, "error deleting report chat")
	}
	// Nothing is deleted when the chat is someone else's.
	if deleted, err := result.RowsAffected(); err == nil && deleted > 0 {
		m.answersMu.Lock()
		defer m.answersMu.Unlock()
		delete(m.answers, id)
	}
	return nil
}

func (m *Manager) saveChatMessage(ctx context.Context, chatID int, message models.ChatMessage) error {
	if _, err := m.db.ExecContext(ctx, m.q.InsertReportChatMessage, chatID, message.Role, message.Content, message.Cards, message.Sources); err != nil {
		return m.queryError(err, "error inserting report chat message")
	}
	return nil
}
