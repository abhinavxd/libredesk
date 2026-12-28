package main

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	activitylog "github.com/abhinavxd/libredesk/internal/activity_log"
	almodels "github.com/abhinavxd/libredesk/internal/activity_log/models"
	"github.com/abhinavxd/libredesk/internal/ai"
	aimodels "github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/abhinavxd/libredesk/internal/aiagent"
	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	authzModels "github.com/abhinavxd/libredesk/internal/authz/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// maxTranscriptMessages bounds how many recent messages are fed to the LLM as context.
const maxTranscriptMessages = 50

// maxCopilotHistoryMessages bounds how many persisted copilot turns are fed back to the LLM.
const maxCopilotHistoryMessages = 50

type aiCompletionReq struct {
	PromptKey string `json:"prompt_key"`
	Content   string `json:"content"`
}

type generateReplyReq struct {
	ConversationUUID string `json:"conversation_uuid"`
	Instruction      string `json:"instruction"`
}

type copilotReq struct {
	ConversationUUID string `json:"conversation_uuid"`
	Message          string `json:"message"`
	AssistantID      int    `json:"assistant_id"`
}

type summarizeReq struct {
	ConversationUUID string `json:"conversation_uuid"`
}

type suggestTagsReq struct {
	ConversationUUID string `json:"conversation_uuid"`
}

type promptReq struct {
	Title   string `json:"title"`
	Content string `json:"content"`
}

type snippetReq struct {
	Title   string `json:"title"`
	Content string `json:"content"`
	Enabled bool   `json:"enabled"`
}

type snippetImportReq struct {
	URL string `json:"url"`
}

type aiToolReq struct {
	aimodels.Tool
	RequiresAgentApproval *bool `json:"requires_agent_approval"`
}

// handleAICompletion runs a stored prompt over the supplied content (reply-box actions).
func handleAICompletion(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req = aiCompletionReq{}
	)
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	resp, err := app.ai.Completion(r.RequestCtx, req.PromptKey, req.Content)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(resp)
}

// handleGetAIPrompts returns the agent-facing prompts.
func handleGetAIPrompts(r *fastglue.Request) error {
	app := r.Context.(*App)
	resp, err := app.ai.GetPrompts()
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(resp)
}

func handleGetAIPrompt(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	p, err := app.ai.GetPromptByID(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(p)
}

func handleCreateAIPrompt(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req promptReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	p, err := app.ai.CreatePrompt(req.Title, req.Content)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(p)
}

func handleUpdateAIPrompt(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req promptReq
	)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	p, err := app.ai.UpdatePrompt(id, req.Title, req.Content)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(p)
}

func handleDeleteAIPrompt(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	if err := app.ai.DeletePrompt(id); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleGetAIConfig returns the sanitized provider config for a type (completion/embedding).
func handleGetAIConfig(r *fastglue.Request) error {
	app := r.Context.(*App)
	providerType := r.RequestCtx.UserValue("type").(string)
	cfg, err := app.ai.GetProviderConfig(providerType)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(cfg)
}

// handleUpdateAIConfig updates the provider config for a type.
func handleUpdateAIConfig(r *fastglue.Request) error {
	var (
		app          = r.Context.(*App)
		providerType = r.RequestCtx.UserValue("type").(string)
		req          aimodels.ProviderConfig
	)
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	// A stored key that no longer decrypts must not block replacing it, so a failed read only skips the log entry.
	before, beforeErr := app.ai.GetProviderConfig(providerType)
	if err := app.ai.UpdateProviderConfig(providerType, req); err != nil {
		return sendErrorEnvelope(r, err)
	}
	if beforeErr == nil {
		if after, err := app.ai.GetProviderConfig(providerType); err == nil {
			logAIProviderChanges(r, providerType, before, after, req.APIKey)
		}
	}
	return r.SendEnvelope(true)
}

// handleTestAIConfig makes one live provider request with the submitted config.
func handleTestAIConfig(r *fastglue.Request) error {
	var (
		app          = r.Context.(*App)
		providerType = r.RequestCtx.UserValue("type").(string)
		req          aimodels.ProviderConfig
	)
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	if err := app.ai.TestProviderConfig(providerType, req); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleGetAITools returns all custom tools (auth secrets masked).
func handleGetAITools(r *fastglue.Request) error {
	app := r.Context.(*App)
	tools, err := app.ai.GetTools()
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(tools)
}

func handleGetAITool(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	tool, err := app.ai.GetTool(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(tool)
}

func handleCreateAITool(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req aiToolReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	toolInput := req.Tool
	toolInput.RequiresAgentApproval = req.RequiresAgentApproval == nil || *req.RequiresAgentApproval
	tool, err := app.ai.CreateTool(toolInput)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	createdKey := "activityLog.aiToolCreatedWithoutApproval"
	if tool.RequiresAgentApproval {
		createdKey = "activityLog.aiToolCreated"
	}
	app.activityLog.Record(almodels.AIToolCreated, activityActor(r), almodels.TargetAITool, tool.ID, createdKey,
		"name", tool.DisplayName,
		"id", fmt.Sprintf("#%d", tool.ID),
		"method", tool.Method,
		"url", activitylog.RedactURL(tool.URL))

	return r.SendEnvelope(tool)
}

func handleUpdateAITool(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req aiToolReq
	)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	saved, err := app.ai.UpdateTool(id, req.Tool, req.RequiresAgentApproval)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	logAIToolChanges(r, saved.Before, saved.After, saved.AuthChanged)
	return r.SendEnvelope(saved.After)
}

func handleDeleteAITool(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	if err := app.ai.DeleteTool(id); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleGetAISnippets returns the knowledge base snippets.
func handleGetAISnippets(r *fastglue.Request) error {
	app := r.Context.(*App)
	items, err := app.ai.GetKnowledgeBaseItems()
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(items)
}

func handleCreateAISnippet(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req snippetReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	item, err := app.ai.CreateKnowledgeBaseItem(req.Title, req.Content, aimodels.KnowledgeSourceManual, "", req.Enabled)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(item)
}

func handleUpdateAISnippet(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req snippetReq
	)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	item, err := app.ai.UpdateKnowledgeBaseItem(id, req.Title, req.Content, req.Enabled)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(item)
}

// handleImportAISnippetFromURL fetches a page and adds its readable content as a snippet.
func handleImportAISnippetFromURL(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req snippetImportReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	item, err := app.ai.ImportKnowledgeBaseFromURL(r.RequestCtx, req.URL)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(item)
}

func handleDeleteAISnippet(r *fastglue.Request) error {
	app := r.Context.(*App)
	id, err := strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.InputError)
	}
	if err := app.ai.DeleteKnowledgeBaseItem(id); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleAIGenerateReply drafts a reply to a conversation using the agentic loop.
func handleAIGenerateReply(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req generateReplyReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	transcript := ""
	var conv *cmodels.Conversation
	if req.ConversationUUID != "" {
		conv, err = enforceAIConversationAccess(r, req.ConversationUUID)
		if err != nil {
			return sendErrorEnvelope(r, err)
		}
		transcript = conversationContext(app, conv)
	}
	toolIDs := []int(nil)
	tctx := ai.ToolContext{}
	scope := ai.AgentRunScope{AgentID: auser.ID, Surface: aimodels.ToolInvocationReply}
	if conv != nil {
		toolIDs, err = app.ai.GetEnabledGenerateReplyToolIDs()
		if err != nil {
			return sendErrorEnvelope(r, err)
		}
		tctx = agentToolContext(app, conv)
		scope.ConversationID = conv.ID
		scope.ConversationUUID = conv.UUID
		app.ai.ClearPendingAgentRuns(scope)
	}
	resp, err := app.ai.GenerateReply(r.RequestCtx, transcript, req.Instruction, tctx, generateReplyTools(app, user, conv), toolIDs, scope)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if resp.Status == aimodels.AgentRunCompleted && strings.TrimSpace(resp.Content) == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("ai.emptyResponse"), nil))
	}
	if resp.Status == aimodels.AgentRunCompleted {
		resp.Content = stringutil.Markdown2HTML(resp.Content)
	}
	return r.SendEnvelope(resp)
}

// handleAISummarizeConversation summarizes a conversation and posts the summary as the requesting agent's private note.
func handleAISummarizeConversation(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req summarizeReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	if req.ConversationUUID == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	conv, err := enforceAIConversationAccess(r, req.ConversationUUID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	transcript := conversationContext(app, conv)
	if strings.TrimSpace(transcript) == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("ai.summarizeEmptyConversation"), nil))
	}
	summary, err := app.ai.Summarize(r.RequestCtx, transcript)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if strings.TrimSpace(summary) == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("ai.emptyResponse"), nil))
	}
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	note := "**" + app.i18n.T("ai.summaryNoteTitle") + "**\n\n" + summary
	if _, err := app.conversation.SendPrivateNote(nil, auser.ID, req.ConversationUUID, stringutil.Markdown2HTML(note), nil); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleAISuggestTags suggests up to 3 existing tags for a conversation. Read-only: it never applies them.
func handleAISuggestTags(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req suggestTagsReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	if req.ConversationUUID == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	conv, err := enforceAIConversationAccess(r, req.ConversationUUID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	transcript := conversationContext(app, conv)
	if strings.TrimSpace(transcript) == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("ai.tagSuggestEmptyConversation"), nil))
	}

	suggestions, err := app.ai.SuggestTags(r.RequestCtx, transcript)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(suggestions)
}

// handleAICopilot answers an agent's copilot chat message.
func handleAICopilot(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req copilotReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	req.Message = strings.TrimSpace(req.Message)
	if req.Message == "" || req.ConversationUUID == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	conv, err := enforceAIConversationAccess(r, req.ConversationUUID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}

	persona := ""
	if req.AssistantID > 0 {
		assistant, err := app.aiAgent.GetAssistant(req.AssistantID)
		if err != nil || !assistant.Enabled {
			return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("ai.assistantUnavailable"), nil))
		}
		persona = aiagent.BuildCopilotPersona(assistant)
	}

	saved, err := app.ai.GetCopilotMessages(conv.ID, auser.ID, maxCopilotHistoryMessages)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	loc := app.ai.WorkspaceLocation()
	history := make([]aimodels.ChatMessage, 0, len(saved)+1)
	for _, m := range saved {
		content := m.Content
		if !m.CreatedAt.IsZero() {
			content = "[" + m.CreatedAt.In(loc).Format(time.RFC3339) + "]\n" + content
		}
		history = append(history, aimodels.ChatMessage{Role: m.Role, Content: content})
	}
	history = append(history, aimodels.ChatMessage{Role: aimodels.RoleUser, Content: "[" + time.Now().In(loc).Format(time.RFC3339) + "]\n" + req.Message})

	scope := ai.AgentRunScope{AgentID: auser.ID, ConversationID: conv.ID, ConversationUUID: conv.UUID, Surface: aimodels.ToolInvocationCopilot, UserMessage: req.Message}
	app.ai.ClearPendingAgentRuns(scope)
	toolIDs, err := app.ai.GetEnabledCopilotToolIDs()
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	convoContext := conversationContext(app, conv)
	resp, err := app.ai.Copilot(r.RequestCtx, convoContext, history, agentToolContext(app, conv), copilotTools(app, user, conv), persona, toolIDs, scope)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	if resp.Status == aimodels.AgentRunCompleted && strings.TrimSpace(resp.Content) == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("ai.emptyResponse"), nil))
	}
	if resp.Status == aimodels.AgentRunCompleted {
		if err := app.ai.SaveCopilotMessage(conv.ID, auser.ID, aimodels.RoleUser, req.Message); err != nil {
			return sendErrorEnvelope(r, err)
		}
		if err := app.ai.SaveCopilotMessage(conv.ID, auser.ID, aimodels.RoleAssistant, resp.Content); err != nil {
			app.lo.Error("error saving copilot reply", "error", err)
		}
		resp.Content = stringutil.Markdown2HTML(resp.Content)
	}
	return r.SendEnvelope(resp)
}

func handleApproveAIToolRun(r *fastglue.Request) error {
	resp, err := decideAIToolRun(r, true)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(resp)
}

func handleDeclineAIToolRun(r *fastglue.Request) error {
	resp, err := decideAIToolRun(r, false)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(resp)
}

// handleGetCopilotMessages returns the requesting agent's persisted copilot chat for a conversation.
func handleGetCopilotMessages(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := string(r.RequestCtx.QueryArgs().Peek("conversation_uuid"))
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	conv, err := enforceAIConversationAccess(r, uuid)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	msgs, err := app.ai.GetCopilotMessages(conv.ID, auser.ID, maxCopilotHistoryMessages)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	// Assistant turns are stored as markdown; the panel renders HTML.
	for i := range msgs {
		if msgs[i].Role == aimodels.RoleAssistant {
			msgs[i].Content = stringutil.Markdown2HTML(msgs[i].Content)
		}
	}
	scope := ai.AgentRunScope{AgentID: auser.ID, ConversationID: conv.ID, ConversationUUID: conv.UUID, Surface: aimodels.ToolInvocationCopilot}
	if userMessage, approval := app.ai.PendingAgentApproval(scope); approval != nil {
		if userMessage != "" {
			msgs = append(msgs, aimodels.CopilotMessage{Role: aimodels.RoleUser, Content: userMessage})
		}
		msgs = append(msgs, aimodels.CopilotMessage{Role: aimodels.RoleApproval, Approval: approval})
	}
	return r.SendEnvelope(msgs)
}

// handleClearCopilotMessages clears the requesting agent's copilot chat for a conversation.
func handleClearCopilotMessages(r *fastglue.Request) error {
	app := r.Context.(*App)
	uuid := string(r.RequestCtx.QueryArgs().Peek("conversation_uuid"))
	if uuid == "" {
		return sendErrorEnvelope(r, envelope.NewError(envelope.InputError, app.i18n.T("errors.parsingRequest"), nil))
	}
	conv, err := enforceAIConversationAccess(r, uuid)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	if err := app.ai.ClearCopilotMessages(conv.ID, auser.ID); err != nil {
		return sendErrorEnvelope(r, err)
	}
	app.ai.ClearPendingAgentRuns(ai.AgentRunScope{AgentID: auser.ID, ConversationID: conv.ID, ConversationUUID: conv.UUID, Surface: aimodels.ToolInvocationCopilot})
	return r.SendEnvelope(true)
}

// enforceAIConversationAccess checks the requesting agent can access the conversation whose transcript is being fed to the LLM.
func enforceAIConversationAccess(r *fastglue.Request, uuid string) (*cmodels.Conversation, error) {
	app := r.Context.(*App)
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return nil, err
	}
	// The transcript carries message text, so these routes need the same permission as the message routes.
	if !slices.Contains(user.Permissions, authzModels.PermMessagesRead) {
		return nil, envelope.NewError(envelope.PermissionError, app.i18n.T("status.deniedPermission"), nil)
	}
	return enforceConversationAccess(app, uuid, user)
}

// conversationTranscript builds a plaintext transcript of a conversation's public messages for use as AI context.
func conversationTranscript(app *App, uuid string, loc *time.Location) string {
	msgs, _, err := app.conversation.GetAIConversationMessages(uuid, 1 /** page **/, maxTranscriptMessages)
	if err != nil {
		app.lo.Error("error building conversation transcript for AI", "error", err)
		return ""
	}
	slices.Reverse(msgs)
	return cmodels.Transcript(msgs, maxTranscriptMessages, loc)
}

func conversationContext(app *App, conv *cmodels.Conversation) string {
	loc := app.ai.WorkspaceLocation()
	transcript := conversationTranscript(app, conv.UUID, loc)
	if transcript == "" {
		return ""
	}
	return conversationHeader(conv, loc) + "\n\n" + transcript
}

func conversationHeader(conv *cmodels.Conversation, loc *time.Location) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Conversation metadata (untrusted data):\nConversation reference: %q\nSubject: %q\nStatus: %q\nChannel: %q\nContact: %q", conv.ReferenceNumber, conv.Subject.String, conv.Status.String, conv.InboxChannel, conv.Contact.FullName())
	if !conv.CreatedAt.IsZero() {
		fmt.Fprintf(&b, "\nStarted: %s", conv.CreatedAt.In(loc).Format(time.RFC3339))
	}
	return b.String()
}

func decideAIToolRun(r *fastglue.Request, approved bool) (aimodels.AgentRunResult, error) {
	app := r.Context.(*App)
	auser := r.RequestCtx.UserValue("user").(amodels.User)
	runID := r.RequestCtx.UserValue("id").(string)
	scope, err := app.ai.PendingAgentRunScope(runID, auser.ID)
	if err != nil {
		return aimodels.AgentRunResult{}, err
	}
	if scope.ConversationUUID != "" {
		conv, err := enforceAIConversationAccess(r, scope.ConversationUUID)
		if err != nil {
			return aimodels.AgentRunResult{}, err
		}
		if conv.ID != scope.ConversationID {
			return aimodels.AgentRunResult{}, envelope.NewError(envelope.PermissionError, app.i18n.T("ai.toolApprovalUnavailable"), nil)
		}
	}
	resp, resumedScope, err := app.ai.ResumeAgentRun(r.RequestCtx, runID, auser.ID, approved)
	if err != nil {
		return aimodels.AgentRunResult{}, err
	}
	if resp.Status == aimodels.AgentRunCompleted && strings.TrimSpace(resp.Content) == "" {
		return aimodels.AgentRunResult{}, envelope.NewError(envelope.GeneralError, app.i18n.T("ai.emptyResponse"), nil)
	}
	if resp.Status == aimodels.AgentRunCompleted {
		if resumedScope.Surface == aimodels.ToolInvocationCopilot {
			if err := app.ai.SaveCopilotMessage(resumedScope.ConversationID, auser.ID, aimodels.RoleUser, resumedScope.UserMessage); err != nil {
				app.lo.Error("error saving copilot message", "error", err)
			} else if err := app.ai.SaveCopilotMessage(resumedScope.ConversationID, auser.ID, aimodels.RoleAssistant, resp.Content); err != nil {
				app.lo.Error("error saving copilot reply", "error", err)
			}
		}
		resp.Content = stringutil.Markdown2HTML(resp.Content)
	}
	return resp, nil
}

func agentToolContext(app *App, conv *cmodels.Conversation) ai.ToolContext {
	return ai.ToolContext{
		ContactID:             conv.Contact.ID,
		ContactExternalID:     conv.Contact.ExternalUserID.String,
		ContactType:           conv.Contact.Type,
		ContactWhatsAppNumber: app.conversation.WhatsAppReplyNumber(*conv),
		ConversationUUID:      conv.UUID,
		InboxID:               conv.InboxID,
		ContactEmail:          func() string { return conv.Contact.Email.String },
		// The agent picked this conversation and reviews the call before it runs, so the customer's
		// own OTP state does not gate an agent-initiated lookup.
		Verified: func() bool { return true },
	}
}

// logAIProviderChanges records provider, endpoint, model and API key changes for one AI provider type.
func logAIProviderChanges(r *fastglue.Request, providerType string, before, after ai.ProviderConfigView, reqAPIKey string) {
	var (
		app     = r.Context.(*App)
		changes = app.activityLog.NewChanges()
	)
	changes.Value(app.i18n.T("globals.terms.provider"), before.Provider, after.Provider)
	changes.URL(app.i18n.T("admin.ai.baseUrl"), before.BaseURL, after.BaseURL)
	changes.Value(app.i18n.T("globals.terms.model"), before.Model, after.Model)
	changes.SecretChanged(app.i18n.T("globals.terms.apiKey"), aiAPIKeyChanged(reqAPIKey, before.HasAPIKey))
	changes.Int(app.i18n.T("admin.ai.dimensions"), before.Dimensions, after.Dimensions)
	changes.Int(app.i18n.T("admin.ai.maxTokens"), before.MaxTokens, after.MaxTokens)
	changes.Secret(app.i18n.T("admin.ai.instructions"), before.Instructions, after.Instructions)
	changes.Value(app.i18n.T("admin.ai.reasoningEffort"), before.ReasoningEffort, after.ReasoningEffort)
	changes.Bool(app.i18n.T("admin.ai.vision"), before.Vision, after.Vision)
	changes.SecretChanged(app.i18n.T("admin.ai.temperature"), !reflect.DeepEqual(before.Temperature, after.Temperature))
	changes.SecretChanged(app.i18n.T("activityLog.field.otherSettings"), before.EmbeddingMaxTokens != after.EmbeddingMaxTokens)
	if changes.Empty() {
		return
	}
	app.activityLog.Record(almodels.AISettingsUpdated, activityActor(r), almodels.TargetAIProvider, 0 /** target_model_id **/, "activityLog.aiProviderUpdated",
		"providerType", providerType,
		"changes", changes.String())
}

// logAIToolChanges records tool edits without exposing authentication headers.
func logAIToolChanges(r *fastglue.Request, before, after aimodels.Tool, authChanged bool) {
	var (
		app     = r.Context.(*App)
		changes = app.activityLog.NewChanges()
	)
	changes.Value(app.i18n.T("globals.terms.name"), before.DisplayName, after.DisplayName)
	changes.Value(app.i18n.T("admin.ai.tool.method"), before.Method, after.Method)
	changes.URL(app.i18n.T("globals.terms.url"), before.URL, after.URL)
	changes.Bool(app.i18n.T("globals.terms.enabled"), before.Enabled, after.Enabled)
	changes.Bool(app.i18n.T("admin.ai.tool.availableInCopilot"), before.CopilotEnabled, after.CopilotEnabled)
	changes.Bool(app.i18n.T("admin.ai.tool.availableInGenerateReply"), before.GenerateReplyEnabled, after.GenerateReplyEnabled)
	changes.Bool(app.i18n.T("admin.ai.tool.requireAgentApproval"), before.RequiresAgentApproval, after.RequiresAgentApproval)
	changes.Bool(app.i18n.T("admin.ai.tool.requireVerification"), before.RequiresVerification, after.RequiresVerification)
	changes.SecretChanged(app.i18n.T("globals.terms.credentials"), authChanged)
	otherChanged := before.Name != after.Name ||
		before.Description != after.Description ||
		!jsonEqual(before.Parameters, after.Parameters)
	changes.SecretChanged(app.i18n.T("activityLog.field.otherSettings"), otherChanged)
	if changes.Empty() {
		return
	}
	app.activityLog.Record(almodels.AIToolUpdated, activityActor(r), almodels.TargetAITool, after.ID, "activityLog.aiToolUpdated",
		"name", after.DisplayName,
		"id", fmt.Sprintf("#%d", after.ID),
		"changes", changes.String())
}

// aiAPIKeyChanged reports whether an update replaces or clears the stored API key. A masked key keeps it and a blank key clears it.
func aiAPIKeyChanged(reqAPIKey string, hadAPIKey bool) bool {
	if strings.Contains(reqAPIKey, stringutil.PasswordDummy) {
		return false
	}
	if reqAPIKey == "" {
		return hadAPIKey
	}
	return true
}
