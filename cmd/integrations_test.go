package main

import (
	"encoding/json"
	"strings"
	"testing"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	authzModels "github.com/abhinavxd/libredesk/internal/authz/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

func TestValidateWhatsAppSendRequest(t *testing.T) {
	app := &App{i18n: testutil.NewI18n(t)}
	cases := []struct {
		name string
		req  whatsAppSendRequest
		ok   bool
	}{
		{"text to a number", whatsAppSendRequest{InboxID: 1, PhoneNumber: "600111222", PhoneNumberCountryCode: "es", Message: "hola"}, true},
		{"template to a contact", whatsAppSendRequest{InboxID: 1, ContactID: 7, WhatsAppTemplateID: 3}, true},
		{"file only", whatsAppSendRequest{InboxID: 1, ContactID: 7, Attachments: []int{4}}, true},
		{"no inbox", whatsAppSendRequest{ContactID: 7, Message: "hola"}, false},
		{"no recipient", whatsAppSendRequest{InboxID: 1, Message: "hola"}, false},
		{"no country", whatsAppSendRequest{InboxID: 1, PhoneNumber: "600111222", Message: "hola"}, false},
		{"nothing to send", whatsAppSendRequest{InboxID: 1, ContactID: 7, Message: "  "}, false},
		{"template with buttons", whatsAppSendRequest{InboxID: 1, ContactID: 7, WhatsAppTemplateID: 3, WhatsAppInteractive: map[string]any{"type": "button"}}, false},
	}
	for _, c := range cases {
		req := c.req
		err := validateWhatsAppSendRequest(app, &req)
		if (err == nil) != c.ok {
			t.Errorf("%s: got %v", c.name, err)
		}
	}
	req := whatsAppSendRequest{InboxID: 1, PhoneNumber: " 600 ", PhoneNumberCountryCode: " es ", Message: " hola "}
	_ = validateWhatsAppSendRequest(app, &req)
	if req.PhoneNumberCountryCode != "ES" || req.Message != "hola" || req.PhoneNumber != "600" {
		t.Errorf("not normalized: %+v", req)
	}
}

func TestWhatsAppDigits(t *testing.T) {
	if got := whatsAppDigits("+34 900-000 000"); got != "34900000000" {
		t.Fatalf("got %q", got)
	}
	if got := whatsAppDigits("n/a"); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestMCPTextToHTML(t *testing.T) {
	if got := mcpTextToHTML("Hola <b>\nadiós\n\nfin", "email"); got != "<p>Hola &lt;b&gt;<br>adiós</p><p>fin</p>" {
		t.Fatalf("email: %q", got)
	}
	if got := mcpTextToHTML(" *hola* <3 ", "whatsapp"); got != "*hola* <3" {
		t.Fatalf("whatsapp: %q", got)
	}
}

func mcpCall(t *testing.T, app *App, user umodels.User, method string, params any) (any, *rpcError) {
	t.Helper()
	raw, _ := json.Marshal(params)
	return mcpDispatch(app, user, rpcRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: method, Params: raw})
}

func TestMCPDispatch(t *testing.T) {
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	app := &App{i18n: testutil.NewI18n(t), lo: &lo}
	reader := umodels.User{ID: 1, Permissions: []string{authzModels.PermConversationsRead, authzModels.PermMessagesRead}}

	res, rerr := mcpCall(t, app, reader, "initialize", map[string]any{"protocolVersion": "2025-03-26"})
	if rerr != nil || res.(map[string]any)["protocolVersion"] != "2025-03-26" {
		t.Fatalf("initialize: %+v %+v", res, rerr)
	}
	res, _ = mcpCall(t, app, reader, "initialize", map[string]any{"protocolVersion": "1999-01-01"})
	if res.(map[string]any)["protocolVersion"] != mcpLatestProtocol {
		t.Fatalf("unknown protocol not answered with the latest: %+v", res)
	}

	res, _ = mcpCall(t, app, reader, "tools/list", nil)
	var names []string
	for _, tool := range res.(map[string]any)["tools"].([]mcpTool) {
		names = append(names, tool.Name)
	}
	if strings.Join(names, ",") != "list_inboxes,search_conversations,search_messages,get_conversation" {
		t.Fatalf("a reader sees %v", names)
	}
	all := umodels.User{ID: 1, Permissions: []string{
		authzModels.PermConversationsRead, authzModels.PermMessagesRead, authzModels.PermMessagesWrite, authzModels.PermMessagesWritePrivate,
	}}
	res, _ = mcpCall(t, app, all, "tools/list", nil)
	if n := len(res.(map[string]any)["tools"].([]mcpTool)); n != len(mcpTools()) {
		t.Fatalf("a full agent sees %d tools", n)
	}
	// The schemas are what clients validate arguments against.
	b, _ := json.Marshal(res)
	if !strings.Contains(string(b), `"inputSchema":{"additionalProperties":false,"properties":{"limit"`) {
		t.Fatalf("schema not serialized: %s", b)
	}

	if _, rerr := mcpCall(t, app, reader, "resources/list", nil); rerr == nil || rerr.Code != rpcMethodNotFound {
		t.Fatalf("unknown method: %+v", rerr)
	}
	if _, rerr := mcpCall(t, app, reader, "tools/call", map[string]any{"name": "drop_tables"}); rerr == nil || rerr.Code != rpcInvalidParams {
		t.Fatalf("unknown tool: %+v", rerr)
	}
	res, rerr = mcpCall(t, app, reader, "tools/call", map[string]any{"name": "send_reply", "arguments": map[string]any{"uuid": "x", "message": "hola"}})
	if rerr != nil || !res.(mcpToolResult).IsError {
		t.Fatalf("a reader could reply: %+v %+v", res, rerr)
	}
	res, _ = mcpCall(t, app, reader, "tools/call", map[string]any{"name": "search_conversations", "arguments": map[string]any{"query": "ab"}})
	if r := res.(mcpToolResult); !r.IsError || !strings.Contains(r.Content[0]["text"], "3") {
		t.Fatalf("short query: %+v", r)
	}
	res, _ = mcpCall(t, app, reader, "tools/call", map[string]any{"name": "search_conversations", "arguments": map[string]any{"query": "abc", "typo": 1}})
	if r := res.(mcpToolResult); !r.IsError || !strings.Contains(r.Content[0]["text"], "typo") {
		t.Fatalf("unknown argument: %+v", r)
	}
}

func TestHandleMCPTransport(t *testing.T) {
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	app := &App{i18n: testutil.NewI18n(t), lo: &lo}
	call := func(method, body string, apiKey bool) (int, string) {
		t.Helper()
		var ctx fasthttp.RequestCtx
		ctx.Request.Header.SetMethod(method)
		ctx.Request.SetBodyString(body)
		ctx.SetUserValue("user", amodels.User{ID: 1})
		if apiKey {
			ctx.SetUserValue("auth_method", authMethodAPIKey)
		}
		if err := handleMCP(&fastglue.Request{RequestCtx: &ctx, Context: app}); err != nil {
			t.Fatal(err)
		}
		return ctx.Response.StatusCode(), string(ctx.Response.Body())
	}

	prev := ko.Bool("mcp.enabled")
	t.Cleanup(func() { _ = ko.Set("mcp.enabled", prev) })

	_ = ko.Set("mcp.enabled", false)
	if code, _ := call("POST", `{}`, true); code != fasthttp.StatusNotFound {
		t.Fatalf("disabled: %d", code)
	}
	_ = ko.Set("mcp.enabled", true)
	if code, _ := call("GET", ``, true); code != fasthttp.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", code)
	}
	if code, _ := call("POST", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, false); code != fasthttp.StatusUnauthorized {
		t.Fatalf("session auth: %d", code)
	}
	if code, body := call("POST", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, true); code != fasthttp.StatusAccepted || body != "" {
		t.Fatalf("notification: %d %q", code, body)
	}
	if _, body := call("POST", `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, true); !strings.Contains(body, `"code":-32600`) {
		t.Fatalf("batch: %s", body)
	}
	if _, body := call("POST", `{nope`, true); !strings.Contains(body, `"code":-32700`) || !strings.Contains(body, `"id":null`) {
		t.Fatalf("bad JSON: %s", body)
	}
	if _, body := call("POST", `{"jsonrpc":"1.0","id":"a","method":"ping"}`, true); !strings.Contains(body, `"code":-32600`) || !strings.Contains(body, `"id":"a"`) {
		t.Fatalf("wrong version: %s", body)
	}
}
