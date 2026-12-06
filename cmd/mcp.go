package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	authzModels "github.com/abhinavxd/libredesk/internal/authz/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// The MCP endpoint lets an AI assistant work with libredesk through the Model Context Protocol:
// JSON-RPC 2.0 over streamable HTTP, answered with one JSON response per request (no SSE stream,
// no sessions). It only accepts API keys, and every tool runs with the key owner's permissions.

const (
	mcpLatestProtocol = "2025-06-18"
	// mcpMaxBody bounds a request; tool arguments are small.
	mcpMaxBody = 256 << 10

	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
	rpcInternalError  = -32603
)

var mcpProtocols = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// mcpTool is one tool: its description for the assistant and the code that runs it.
type mcpTool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
	// Permission the key owner needs. Empty means any agent.
	permission string
	run        func(app *App, user umodels.User, args json.RawMessage) (any, error)
}

type mcpToolResult struct {
	Content           []map[string]string `json:"content"`
	StructuredContent any                 `json:"structuredContent,omitempty"`
	IsError           bool                `json:"isError,omitempty"`
}

func mcpEnabled() bool { return ko.Bool("mcp.enabled") }

func mcpSchema(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func mcpString(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}
func mcpInt(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

// mcpTools lists the tools in the order the assistant sees them.
func mcpTools() []mcpTool {
	readOnly := map[string]any{"readOnlyHint": true, "openWorldHint": false}
	sends := map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": true}
	return []mcpTool{
		{
			Name:        "list_inboxes",
			Title:       "List inboxes",
			Description: "Lists the inboxes (email, WhatsApp, live chat) with their ID, name, channel and whether they are enabled.",
			InputSchema: mcpSchema(nil, map[string]any{}),
			Annotations: readOnly,
			run:         mcpListInboxes,
		},
		{
			Name:        "search_conversations",
			Title:       "Search conversations",
			Description: "Finds conversations the key owner can see by reference number or contact email. Returns UUIDs to use with get_conversation. To find a conversation by what was said, use search_messages.",
			InputSchema: mcpSchema([]string{"query"}, map[string]any{
				"query": mcpString("Text to search for, at least 3 characters."),
				"limit": mcpInt("Most results to return, 1 to 50. Defaults to 20."),
			}),
			Annotations: readOnly,
			permission:  authzModels.PermConversationsRead,
			run:         mcpSearchConversations,
		},
		{
			Name:        "search_messages",
			Title:       "Search messages",
			Description: "Finds messages containing a text in the conversations the key owner can see, with their conversation UUID.",
			InputSchema: mcpSchema([]string{"query"}, map[string]any{
				"query": mcpString("Text to search for, at least 3 characters."),
				"limit": mcpInt("Most results to return, 1 to 30. Defaults to 20."),
			}),
			Annotations: readOnly,
			permission:  authzModels.PermMessagesRead,
			run:         mcpSearchMessages,
		},
		{
			Name:        "get_conversation",
			Title:       "Read a conversation",
			Description: "Returns a conversation's status, contact, inbox and assignee, and its latest messages, oldest first. Private notes are marked private.",
			InputSchema: mcpSchema([]string{"uuid"}, map[string]any{
				"uuid":  mcpString("The conversation UUID."),
				"limit": mcpInt("How many of the latest messages to return, 1 to 100. Defaults to 20."),
			}),
			Annotations: readOnly,
			permission:  authzModels.PermMessagesRead,
			run:         mcpGetConversation,
		},
		{
			Name:        "send_reply",
			Title:       "Reply to the contact",
			Description: "Sends a reply to the contact of a conversation, through its channel. The contact receives it.",
			InputSchema: mcpSchema([]string{"uuid", "message"}, map[string]any{
				"uuid":    mcpString("The conversation UUID."),
				"message": mcpString("The reply text."),
			}),
			Annotations: sends,
			permission:  authzModels.PermMessagesWrite,
			run:         mcpSendReply,
		},
		{
			Name:        "add_private_note",
			Title:       "Add a private note",
			Description: "Adds a note to a conversation that only agents see. The contact does not receive it.",
			InputSchema: mcpSchema([]string{"uuid", "message"}, map[string]any{
				"uuid":    mcpString("The conversation UUID."),
				"message": mcpString("The note text."),
			}),
			Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": false},
			permission:  authzModels.PermMessagesWritePrivate,
			run:         mcpAddPrivateNote,
		},
		{
			Name:  "send_whatsapp_message",
			Title: "Send a WhatsApp message",
			Description: "Sends a WhatsApp message to a phone number or contact from a WhatsApp inbox, in the contact's open conversation or a new one. " +
				"Free text only reaches contacts who wrote in the last 24 hours; otherwise send an approved template by its ID.",
			InputSchema: mcpSchema([]string{"inbox_id"}, map[string]any{
				"inbox_id":                  mcpInt("A WhatsApp inbox ID, from list_inboxes."),
				"phone_number":              mcpString("The phone number, with or without the country code. Not needed with contact_id."),
				"phone_number_country_code": mcpString("The two-letter country of the number, such as ES or MX."),
				"contact_id":                mcpInt("An existing contact ID, instead of a phone number."),
				"first_name":                mcpString("The contact's name, used when the number is new."),
				"message":                   mcpString("Free text to send."),
				"whatsapp_template_id":      mcpInt("An approved template ID, instead of free text."),
				"whatsapp_template_params": map[string]any{
					"type": "object", "description": "Template values by placeholder, such as {\"1\": \"Ana\"}.",
					"additionalProperties": map[string]any{"type": "string"},
				},
			}),
			Annotations: sends,
			permission:  authzModels.PermMessagesWrite,
			run:         mcpSendWhatsApp,
		},
	}
}

// handleMCP answers one JSON-RPC message from an MCP client.
func handleMCP(r *fastglue.Request) error {
	app := r.Context.(*App)
	if !mcpEnabled() {
		r.RequestCtx.SetStatusCode(fasthttp.StatusNotFound)
		return nil
	}
	if !r.RequestCtx.IsPost() {
		// No server-initiated stream is offered.
		r.RequestCtx.Response.Header.Set("Allow", "POST")
		r.RequestCtx.SetStatusCode(fasthttp.StatusMethodNotAllowed)
		return nil
	}
	if r.RequestCtx.UserValue("auth_method") != authMethodAPIKey {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, app.i18n.T("api.mcp.error.apiKeyRequired"), nil, envelope.PermissionError)
	}
	// A browser page must not drive the endpoint (DNS rebinding); MCP clients send no Origin.
	if origin := string(r.RequestCtx.Request.Header.Peek("Origin")); origin != "" {
		root, _ := app.setting.GetAppRootURL()
		if !strings.EqualFold(strings.TrimRight(origin, "/"), urlOrigin(root)) {
			return r.SendErrorEnvelope(fasthttp.StatusForbidden, app.i18n.T("status.deniedPermission"), nil, envelope.PermissionError)
		}
	}

	body := bytes.TrimSpace(r.RequestCtx.PostBody())
	if len(body) > mcpMaxBody {
		return mcpReply(r, nil, nil, &rpcError{Code: rpcInvalidRequest, Message: "request too large"})
	}
	if len(body) > 0 && body[0] == '[' {
		return mcpReply(r, nil, nil, &rpcError{Code: rpcInvalidRequest, Message: "batches are not supported"})
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return mcpReply(r, nil, nil, &rpcError{Code: rpcParseError, Message: "invalid JSON"})
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return mcpReply(r, req.ID, nil, &rpcError{Code: rpcInvalidRequest, Message: "not a JSON-RPC 2.0 request"})
	}
	// Notifications and responses from the client need no answer.
	if len(req.ID) == 0 || string(req.ID) == "null" {
		r.RequestCtx.SetStatusCode(fasthttp.StatusAccepted)
		return nil
	}

	auser := r.RequestCtx.UserValue("user").(amodels.User)
	user, err := app.user.GetAgentCachedOrLoad(auser.ID)
	if err != nil {
		return mcpReply(r, req.ID, nil, &rpcError{Code: rpcInternalError, Message: "could not load the key owner"})
	}
	result, rerr := mcpDispatch(app, user, req)
	return mcpReply(r, req.ID, result, rerr)
}

func mcpDispatch(app *App, user umodels.User, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		protocol := mcpLatestProtocol
		if slices.Contains(mcpProtocols, p.ProtocolVersion) {
			protocol = p.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": protocol,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "libredesk", "title": "Libredesk", "version": versionString},
			"instructions":    "Tools to read and answer libredesk support conversations. Search or list first, then read a conversation before replying. Replies and WhatsApp messages reach real customers.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		tools := []mcpTool{}
		for _, t := range mcpTools() {
			if t.permission == "" || slices.Contains(user.Permissions, t.permission) {
				tools = append(tools, t)
			}
		}
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{Code: rpcInvalidParams, Message: "invalid params"}
		}
		i := slices.IndexFunc(mcpTools(), func(t mcpTool) bool { return t.Name == p.Name })
		if i < 0 {
			return nil, &rpcError{Code: rpcInvalidParams, Message: "unknown tool: " + p.Name}
		}
		tool := mcpTools()[i]
		if tool.permission != "" && !slices.Contains(user.Permissions, tool.permission) {
			return mcpToolError(app.i18n.T("status.deniedPermission")), nil
		}
		if len(p.Arguments) == 0 || string(p.Arguments) == "null" {
			p.Arguments = json.RawMessage(`{}`)
		}
		out, err := tool.run(app, user, p.Arguments)
		if err != nil {
			return mcpToolError(mcpErrorText(app, err)), nil
		}
		text, _ := json.Marshal(out)
		return mcpToolResult{Content: []map[string]string{{"type": "text", "text": string(text)}}, StructuredContent: out}, nil
	}
	return nil, &rpcError{Code: rpcMethodNotFound, Message: "method not found: " + req.Method}
}

func mcpToolError(msg string) mcpToolResult {
	return mcpToolResult{Content: []map[string]string{{"type": "text", "text": msg}}, IsError: true}
}

// mcpErrorText shows the assistant the message an agent would see; other errors stay in the log.
func mcpErrorText(app *App, err error) string {
	var ee envelope.Error
	if errors.As(err, &ee) {
		return ee.Message
	}
	app.lo.Error("error running mcp tool", "error", err)
	return app.i18n.T("globals.messages.somethingWentWrong")
}

func mcpReply(r *fastglue.Request, id json.RawMessage, result any, rerr *rpcError) error {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	resp := rpcResponse{JSONRPC: "2.0", ID: id, Result: result, Error: rerr}
	if rerr == nil && result == nil {
		resp.Result = map[string]any{}
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	r.RequestCtx.SetContentType("application/json")
	r.RequestCtx.SetStatusCode(fasthttp.StatusOK)
	r.RequestCtx.SetBody(b)
	return nil
}

// mcpArgs decodes tool arguments, refusing unknown fields so a typo is reported, not ignored.
func mcpArgs(app *App, raw json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return envelope.NewError(envelope.InputError, fmt.Sprintf("%s: %v", app.i18n.T("errors.parsingRequest"), err), nil)
	}
	return nil
}

func mcpLimit(v, def, max int) int {
	if v < 1 {
		return def
	}
	return min(v, max)
}

type mcpInbox struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Channel string `json:"channel"`
	Enabled bool   `json:"enabled"`
}

func mcpListInboxes(app *App, _ umodels.User, _ json.RawMessage) (any, error) {
	inboxes, err := app.inbox.GetAll()
	if err != nil {
		return nil, err
	}
	out := make([]mcpInbox, 0, len(inboxes))
	for _, ib := range inboxes {
		out = append(out, mcpInbox{ID: ib.ID, Name: ib.Name, Channel: ib.Channel, Enabled: ib.Enabled})
	}
	return map[string]any{"inboxes": out}, nil
}

func mcpSearchConversations(app *App, user umodels.User, raw json.RawMessage) (any, error) {
	var a struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := mcpArgs(app, raw, &a); err != nil {
		return nil, err
	}
	a.Query = strings.TrimSpace(a.Query)
	if len(a.Query) < minSearchQueryLength {
		return nil, envelope.NewError(envelope.InputError, app.i18n.Ts("search.minQueryLength", "length", fmt.Sprintf("%d", minSearchQueryLength)), nil)
	}
	scope, err := readScope(app, user.ID)
	if err != nil {
		return nil, err
	}
	results, err := app.search.ConversationFirstPage(a.Query, scope, mcpLimit(a.Limit, 20, 50))
	if err != nil {
		return nil, err
	}
	return map[string]any{"conversations": results}, nil
}

func mcpSearchMessages(app *App, user umodels.User, raw json.RawMessage) (any, error) {
	var a struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := mcpArgs(app, raw, &a); err != nil {
		return nil, err
	}
	a.Query = strings.TrimSpace(a.Query)
	if len(a.Query) < minSearchQueryLength {
		return nil, envelope.NewError(envelope.InputError, app.i18n.Ts("search.minQueryLength", "length", fmt.Sprintf("%d", minSearchQueryLength)), nil)
	}
	scope, err := readScope(app, user.ID)
	if err != nil {
		return nil, err
	}
	results, err := app.search.MessageFirstPage(a.Query, scope, mcpLimit(a.Limit, 20, maxMessageSearchLimit))
	if err != nil {
		return nil, err
	}
	return map[string]any{"messages": results}, nil
}

type mcpMessage struct {
	UUID       string    `json:"uuid"`
	CreatedAt  time.Time `json:"created_at"`
	Type       string    `json:"type"`
	SenderType string    `json:"sender_type"`
	Private    bool      `json:"private"`
	Status     string    `json:"status"`
	Text       string    `json:"text"`
	Files      []string  `json:"files,omitempty"`
}

type mcpConversation struct {
	UUID            string       `json:"uuid"`
	ReferenceNumber string       `json:"reference_number"`
	Subject         string       `json:"subject,omitempty"`
	Status          string       `json:"status"`
	Priority        string       `json:"priority,omitempty"`
	InboxID         int          `json:"inbox_id"`
	InboxName       string       `json:"inbox_name"`
	Channel         string       `json:"channel"`
	ContactID       int          `json:"contact_id"`
	ContactName     string       `json:"contact_name"`
	ContactEmail    string       `json:"contact_email,omitempty"`
	ContactPhone    string       `json:"contact_phone,omitempty"`
	AssignedUserID  int          `json:"assigned_user_id,omitempty"`
	AssignedTeamID  int          `json:"assigned_team_id,omitempty"`
	CreatedAt       time.Time    `json:"created_at"`
	Messages        []mcpMessage `json:"messages"`
}

func mcpGetConversation(app *App, user umodels.User, raw json.RawMessage) (any, error) {
	var a struct {
		UUID  string `json:"uuid"`
		Limit int    `json:"limit"`
	}
	if err := mcpArgs(app, raw, &a); err != nil {
		return nil, err
	}
	conv, err := enforceConversationAccess(app, strings.TrimSpace(a.UUID), user)
	if err != nil {
		return nil, err
	}
	msgs, _, err := app.conversation.GetConversationMessages(conv.UUID, 1, mcpLimit(a.Limit, 20, 100), nil, nil)
	if err != nil {
		return nil, err
	}
	out := mcpConversation{
		UUID:            conv.UUID,
		ReferenceNumber: conv.ReferenceNumber,
		Subject:         conv.Subject.String,
		Status:          conv.Status.String,
		Priority:        conv.Priority.String,
		InboxID:         conv.InboxID,
		InboxName:       conv.InboxName,
		Channel:         conv.InboxChannel,
		ContactID:       conv.ContactID,
		ContactName:     strings.TrimSpace(conv.Contact.FirstName + " " + conv.Contact.LastName),
		ContactEmail:    conv.Contact.Email.String,
		ContactPhone:    conv.Contact.PhoneNumber.String,
		AssignedUserID:  conv.AssignedUserID.Int,
		AssignedTeamID:  conv.AssignedTeamID.Int,
		CreatedAt:       conv.CreatedAt,
		Messages:        make([]mcpMessage, 0, len(msgs)),
	}
	// Messages come newest first; the assistant reads a conversation in order.
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		mm := mcpMessage{
			UUID: m.UUID, CreatedAt: m.CreatedAt, Type: m.Type, SenderType: m.SenderType,
			Private: m.Private, Status: m.Status, Text: mcpMessageText(m),
		}
		for _, att := range m.Attachments {
			mm.Files = append(mm.Files, att.Name)
		}
		out.Messages = append(out.Messages, mm)
	}
	return out, nil
}

func mcpMessageText(m cmodels.Message) string {
	if t := strings.TrimSpace(m.TextContent); t != "" {
		return t
	}
	return strings.TrimSpace(m.Content)
}

// mcpWritableConversation checks access to a conversation and that its inbox can send.
func mcpWritableConversation(app *App, user umodels.User, uuid string) (*cmodels.Conversation, error) {
	conv, err := enforceConversationAccess(app, strings.TrimSpace(uuid), user)
	if err != nil {
		return nil, err
	}
	inbox, err := app.inbox.GetDBRecord(conv.InboxID)
	if err != nil {
		return nil, err
	}
	if !inbox.Enabled {
		return nil, envelope.NewError(envelope.InputError, app.i18n.T("status.disabledInbox"), nil)
	}
	return conv, nil
}

type mcpMessageArgs struct {
	UUID    string `json:"uuid"`
	Message string `json:"message"`
}

func (a mcpMessageArgs) validate(app *App) error {
	if strings.TrimSpace(a.Message) == "" {
		return envelope.NewError(envelope.InputError, app.i18n.Ts("globals.messages.required", "name", "`message`"), nil)
	}
	return nil
}

type mcpSentMessage struct {
	UUID             string     `json:"uuid"`
	ConversationUUID string     `json:"conversation_uuid"`
	Status           string     `json:"status"`
	ScheduledAt      *time.Time `json:"scheduled_at,omitempty"`
}

func mcpSendReply(app *App, user umodels.User, raw json.RawMessage) (any, error) {
	var a mcpMessageArgs
	if err := mcpArgs(app, raw, &a); err != nil {
		return nil, err
	}
	if err := a.validate(app); err != nil {
		return nil, err
	}
	conv, err := mcpWritableConversation(app, user, a.UUID)
	if err != nil {
		return nil, err
	}
	content := app.conversation.RenderStaffTemplate(conv.UUID, user.ID, mcpTextToHTML(a.Message, conv.InboxChannel))
	msg, err := app.conversation.QueueReply(nil, conv.InboxID, user.ID, conv.ContactID, conv.UUID, content, nil, nil, nil, "", map[string]any{"sent_via_mcp": true})
	if err != nil {
		return nil, err
	}
	return mcpSentMessage{UUID: msg.UUID, ConversationUUID: conv.UUID, Status: msg.Status}, nil
}

func mcpAddPrivateNote(app *App, user umodels.User, raw json.RawMessage) (any, error) {
	var a mcpMessageArgs
	if err := mcpArgs(app, raw, &a); err != nil {
		return nil, err
	}
	if err := a.validate(app); err != nil {
		return nil, err
	}
	conv, err := enforceConversationAccess(app, strings.TrimSpace(a.UUID), user)
	if err != nil {
		return nil, err
	}
	msg, err := app.conversation.SendPrivateNote(nil, user.ID, conv.UUID, mcpTextToHTML(a.Message, "email"), nil)
	if err != nil {
		return nil, err
	}
	return mcpSentMessage{UUID: msg.UUID, ConversationUUID: conv.UUID, Status: msg.Status}, nil
}

func mcpSendWhatsApp(app *App, user umodels.User, raw json.RawMessage) (any, error) {
	var req whatsAppSendRequest
	if err := mcpArgs(app, raw, &req); err != nil {
		return nil, err
	}
	resp, err := whatsAppSend(app, user, req)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"conversation_uuid":    resp.ConversationUUID,
		"conversation_created": resp.ConversationCreated,
		"contact_id":           resp.ContactID,
		"message":              mcpSentMessage{UUID: resp.Message.UUID, ConversationUUID: resp.ConversationUUID, Status: resp.Message.Status, ScheduledAt: resp.Message.ScheduledAt},
	}, nil
}

// mcpTextToHTML turns the plain text an assistant writes into the HTML the editor would send.
// WhatsApp takes the text as written.
func mcpTextToHTML(text, channel string) string {
	text = strings.TrimSpace(text)
	if channel == "whatsapp" {
		return text
	}
	var b strings.Builder
	for _, para := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		lines := strings.Split(para, "\n")
		for i := range lines {
			lines[i] = htmlEscaper.Replace(lines[i])
		}
		b.WriteString("<p>" + strings.Join(lines, "<br>") + "</p>")
	}
	return b.String()
}

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")
