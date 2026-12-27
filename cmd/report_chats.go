package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	aimodels "github.com/abhinavxd/libredesk/internal/ai/models"
	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	rmodels "github.com/abhinavxd/libredesk/internal/report/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/zerodha/fastglue"
)

const (
	maxReportQuestion      = 4000
	maxReportChatHistory   = 20
	reportAnswerTimeout    = 6 * time.Minute
	maxReportPageTitleSize = 200
)

type reportQuestionReq struct {
	Message string `json:"message"`
	// Page and Filters describe the report the question was asked from.
	Page    string          `json:"page"`
	Filters rmodels.Filters `json:"filters"`
}

// handleGetReportChats returns the agent's chats about reports and whether a provider is set up to answer.
func handleGetReportChats(r *fastglue.Request) error {
	app := r.Context.(*App)
	user, err := reportReader(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	chats, err := app.report.Chats(r.RequestCtx, user.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(map[string]any{"enabled": app.ai.CompletionConfigured(), "results": chats})
}

// handleGetReportChat returns a chat with its messages and the progress of an answer being written.
func handleGetReportChat(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id <= 0 {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	user, err := reportReader(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	chat, err := app.report.Chat(r.RequestCtx, id, user.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(renderReportChat(chat))
}

// handleCreateReportChat starts a chat with a question and returns it while the answer is written.
func handleCreateReportChat(r *fastglue.Request) error {
	return askReports(r, 0 /** chatID **/)
}

// handleAskReportChat asks a follow-up question.
func handleAskReportChat(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id <= 0 {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	return askReports(r, id)
}

func handleDeleteReportChat(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(amodels.User)
	)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil || id <= 0 {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	if err := app.report.DeleteChat(r.RequestCtx, id, auser.ID); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// askReports saves a question and answers it in the background, since reading conversations can outlast a request.
func askReports(r *fastglue.Request, chatID int) error {
	var (
		app = r.Context.(*App)
		req reportQuestionReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	req.Message = strings.TrimSpace(req.Message)
	if req.Message == "" || utf8.RuneCountInString(req.Message) > maxReportQuestion || utf8.RuneCountInString(req.Page) > maxReportPageTitleSize {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	user, err := reportReader(r)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if !app.ai.CompletionConfigured() {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("ai.apiKeyNotSet"), nil))
	}
	chat, err := app.report.StartAnswer(r.RequestCtx, chatID, user.ID, req.Message)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	ask := &reportAsk{app: app, user: user, chatID: chat.ID, references: map[string]string{}}
	go func() {
		ctx, cancel := context.WithTimeout(app.ctx, reportAnswerTimeout)
		defer cancel()
		message, err := ask.answer(ctx, chat.Messages, req)
		if err != nil {
			app.lo.Error("error answering report question", "chat_id", chat.ID, "error", err)
			app.report.FailAnswer(chat.ID, err)
			return
		}
		app.report.FinishAnswer(ctx, chat.ID, message)
	}()
	return r.SendEnvelope(renderReportChat(chat))
}

// answer runs the AI on a chat whose last message is the question.
func (a *reportAsk) answer(ctx context.Context, messages []rmodels.ChatMessage, req reportQuestionReq) (rmodels.ChatMessage, error) {
	details, err := a.details(ctx, req)
	if err != nil {
		return rmodels.ChatMessage{}, err
	}
	loc := a.app.ai.WorkspaceLocation()
	history := make([]aimodels.ChatMessage, 0, maxReportChatHistory)
	for _, message := range messages[max(0, len(messages)-maxReportChatHistory):] {
		history = append(history, aimodels.ChatMessage{Role: message.Role, Content: fmt.Sprintf("[%s]\n%s", message.CreatedAt.In(loc).Format(time.RFC3339), message.Content)})
	}
	content, err := a.app.ai.AnswerReportQuestion(ctx, details, history, a.tools())
	if err != nil {
		return rmodels.ChatMessage{}, err
	}
	if strings.TrimSpace(content) == "" {
		return rmodels.ChatMessage{}, envelope.NewError(envelope.GeneralError, a.app.i18n.T("ai.emptyResponse"), nil)
	}
	return rmodels.ChatMessage{Content: a.linkReferences(content), Cards: a.cards, Sources: a.sources}, nil
}

// renderReportChat turns the answers from markdown into HTML.
func renderReportChat(chat rmodels.Chat) rmodels.Chat {
	// The AI may still be reading the original messages.
	chat.Messages = slices.Clone(chat.Messages)
	for i := range chat.Messages {
		if chat.Messages[i].Role == rmodels.RoleAssistant {
			chat.Messages[i].Content = stringutil.Markdown2HTML(chat.Messages[i].Content)
		}
	}
	return chat
}
