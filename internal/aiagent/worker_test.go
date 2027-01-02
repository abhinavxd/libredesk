package aiagent

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/ai"
	aimodels "github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/abhinavxd/libredesk/internal/aiagent/models"
	"github.com/abhinavxd/libredesk/internal/attachment"
	"github.com/abhinavxd/libredesk/internal/automation"
	"github.com/abhinavxd/libredesk/internal/conversation"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/media"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/abhinavxd/libredesk/internal/team"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/stretchr/testify/require"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

type handoffWebhooks struct {
	sent   int
	onNote func()
}

func (*handoffWebhooks) HasSubscribers(wmodels.WebhookEvent) bool { return true }

func (h *handoffWebhooks) TriggerEvent(event wmodels.WebhookEvent, _ any) {
	if event == wmodels.EventAIHandedOff {
		h.sent++
	}
	if event == wmodels.EventMessageCreated && h.onNote != nil {
		h.onNote()
	}
}

func (*handoffWebhooks) TriggerWebhook(int, wmodels.WebhookEvent, any) {}

func TestSplitReply(t *testing.T) {
	const question = "Did that help?\n[[suggestions]] [\"Yes\",\"No\"]"
	const confirm = "\n[[confirm]]\n" + question
	const partial = "You can attach files.[[cite:12]] I'm unsure about spreadsheets."
	match := &searchKnowledgeTool{
		searched: true, citationsEnabled: true,
		hits: []aimodels.SearchResult{{SourceType: aimodels.SourceHelpArticle, SourceID: 12}},
	}
	miss := &searchKnowledgeTool{searched: true}
	noSearch := &searchKnowledgeTool{}
	action := runOutcome{calledTools: []calledTool{{name: "cancel_order"}}, hasToolResult: true}
	tests := []struct {
		name    string
		answer  string
		search  *searchKnowledgeTool
		outcome runOutcome
		body    string
		confirm string
		ids     []int
	}{
		{"complete", "Yes.[[cite:12]]" + confirm, match, runOutcome{}, "Yes.[[cite:12]]", question, []int{12}},
		{"partial with citation", "[[partial]]\n" + partial + confirm, match, runOutcome{}, partial, "", []int{12}},
		{"partial without question", "[[partial]]\nUnsure.", miss, runOutcome{}, "Unsure.", "", nil},
		{"no matches", "Unsure." + confirm, miss, runOutcome{}, "Unsure.", "", nil},
		{"action after miss", "Cancelled." + confirm, miss, action, "Cancelled.", question, nil},
		{"transcript after miss", "You asked about billing." + confirm, miss, runOutcome{hasToolResult: true}, "You asked about billing.", question, nil},
		{"request failed after miss", "Could not cancel." + confirm, miss, runOutcome{calledTools: action.calledTools}, "Could not cancel.", "", nil},
		{"request failed without search", "Could not cancel." + confirm, noSearch, runOutcome{calledTools: action.calledTools}, "Could not cancel.", "", nil},
		{"request succeeded without search", "Cancelled." + confirm, noSearch, action, "Cancelled.", question, nil},
		{"failed action", "[[partial]] Could not cancel." + confirm, miss, action, "Could not cancel.", "", nil},
		{"discarded citation", "[[partial]] Unsure." + confirm + "[[cite:12]]", match, runOutcome{}, "Unsure.", "", nil},
		{"question citation", "Yes.\n[[confirm]] Did that help?[[cite:12]]", match, runOutcome{}, "Yes.", "Did that help?", nil},
		{"legacy citation", "Yes.\n[[sources]] [12]" + confirm, match, runOutcome{}, "Yes.", question, []int{12}},
		{"sources before clarification", "[[sources]] [12]\n[[confirm]]\nWhich plan are you using?", match, runOutcome{}, "Which plan are you using?", "", []int{12}},
		{"inline citation before clarification", "[[cite:12]]\n[[confirm]]\nWhich plan?", match, runOutcome{}, "Which plan?", "", nil},
		{"sources before bare confirmation", "[[sources]] [12]" + confirm, miss, runOutcome{}, "", "", nil},
		{"image without description", "![](https://example.com/a.png)", noSearch, runOutcome{}, "", "", nil},
		{"image with description", "![Chart](https://example.com/a.png)" + confirm, noSearch, runOutcome{}, "![Chart](https://example.com/a.png)", question, nil},
		{"code only", "```\nmake\n```" + confirm, noSearch, runOutcome{}, "```\nmake\n```", question, nil},
		{"bold image without description", "# **![](https://example.com/a.png)**", noSearch, runOutcome{}, "", "", nil},
		{"image and a zero width space", "![](https://example.com/a.png)&#8203;", noSearch, runOutcome{}, "", "", nil},
		{"no search needed", "Done." + confirm, noSearch, runOutcome{}, "Done.", question, nil},
		{"handoff", "Transferring." + confirm, match, runOutcome{handedOff: true}, "Transferring.", "", nil},
		{"resolved", "Thanks." + confirm, match, runOutcome{resolved: true}, "Thanks.", "", nil},
		{"partial trailing sources", "[[partial]] Unsure." + confirm + "\n[[sources]] [12]", match, runOutcome{}, "Unsure.", "", []int{12}},
		{"trailing sources", "Yes." + confirm + "\n[[sources]] [12]", match, runOutcome{}, "Yes.", question, []int{12}},
		{"repeated sources", "Yes.[[cite:12]]" + confirm + "\n[[sources]] [12]", match, runOutcome{}, "Yes.[[cite:12]]", question, []int{12}},
		{"leading clarification", "[[confirm]] Which plan?\n[[suggestions]] [\"A\",\"B\"]", miss, runOutcome{}, "Which plan?\n[[suggestions]] [\"A\",\"B\"]", "", nil},
		{"repeated marker", "[[partial]] A. [[confirm]]B." + confirm, match, runOutcome{}, "A. B.", "", nil},
		{"trailing marker", "A." + confirm + "\n[[confirm]]", match, runOutcome{}, "A.", question, nil},
		{"missing answer", confirm, match, runOutcome{}, "", "", nil},
		{"leading marker", "[[confirm]]\nYou can export.[[cite:12]]", match, runOutcome{}, "You can export.[[cite:12]]", "", []int{12}},
		{"leading marker and question", "[[confirm]]\nYou can export.\n" + confirmationExample, match, runOutcome{}, "You can export.", confirmationExample, nil},
		{"bare question with citation", "[[confirm]]\nDid that help?[[cite:12]]", match, runOutcome{}, "", "", nil},
		{"citation before unmarked question", "[[cite:12]]\n" + question, match, runOutcome{}, "", "", nil},
		{"citations without an answer", "[[partial]]\n[[cite:12]] [[cite:12]]", match, runOutcome{}, "", "", nil},
		{"citation and buttons only", "[[cite:12]]\n[[suggestions]] [\"Yes\",\"No\"]", match, runOutcome{}, "", "", nil},
		{"buttons before confirmation", "[[suggestions]] [\"Yes\",\"No\"]" + confirm, match, runOutcome{}, "", "", nil},
		{"buttons before clarification", "[[cite:12]]\n[[suggestions]] []\n[[confirm]]\nWhich plan?", match, runOutcome{}, "Which plan?", "", nil},
		{"cited answer before unmarked question", "Done.[[cite:12]]\n" + question, match, runOutcome{}, "Done.[[cite:12]]", question, []int{12}},
		{"unmarked cited question", "Done.\nDid that answer your question?[[cite:12]]", match, runOutcome{}, "Done.", confirmationExample, nil},
		{"partial cited question", "[[partial]] Unsure.\nDid that answer your question?[[cite:12]]", match, runOutcome{}, "Unsure.", "", nil},
		{"clarification", "[[partial]]\nWhich?\n[[suggestions]] [\"A\",\"B\"]" + confirm, match, runOutcome{}, "Which?\n[[suggestions]] [\"A\",\"B\"]", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, followUp, ids := splitReply(tt.answer, tt.search, &tt.outcome)
			if body != tt.body || followUp != tt.confirm || !reflect.DeepEqual(ids, tt.ids) {
				t.Fatalf("got %q, %q, %v, want %q, %q, %v", body, followUp, ids, tt.body, tt.confirm, tt.ids)
			}
		})
	}
}

func TestUnmarkedConfirmation(t *testing.T) {
	const withButtons = "Did that answer your question?\n[[suggestions]] [\"Yes\",\"No\"]"
	for _, tt := range []struct {
		answer, body, confirm string
	}{
		{"Done.\n\n" + withButtons, "Done.", withButtons},
		{"Done.\r\n Did that resolve your question? ", "Done.", "Did that resolve your question?"},
		{"Done.\nDID THAT ANSWER YOUR QUESTIONS?", "Done.", "DID THAT ANSWER YOUR QUESTIONS?"},
		{"[[partial]] Unsure.\n" + withButtons, "Unsure.", ""},
		{"Did that answer your question?", "", ""},
		{"One.\nDid that answer your question?\nTwo.", "One.\nDid that answer your question?\nTwo.", ""},
		{"One. Did that answer your question?", "One. Did that answer your question?", ""},
		{"Which account?\n[[suggestions]] [\"A\",\"B\"]", "Which account?\n[[suggestions]] [\"A\",\"B\"]", ""},
		{"Fertig.\n[[confirm]]\nHat das geholfen?", "Fertig.", "Hat das geholfen?"},
	} {
		body, confirm, _ := splitReply(tt.answer, &searchKnowledgeTool{}, &runOutcome{})
		if body != tt.body || confirm != tt.confirm {
			t.Errorf("splitReply(%q) = %q, %q, want %q, %q", tt.answer, body, confirm, tt.body, tt.confirm)
		}
	}
}

func TestSplitSuggestions(t *testing.T) {
	body, suggestions := splitSuggestions("Which plan?\n[[suggestions]] [\"Basic\",\"Pro\",\"Enterprise\",\"Extra\"]")
	if body != "Which plan?" {
		t.Fatalf("unexpected body: %q", body)
	}
	want := []string{"Basic", "Pro", "Enterprise"}
	if !reflect.DeepEqual(suggestions, want) {
		t.Fatalf("unexpected suggestions: %#v", suggestions)
	}
}

func TestSplitSuggestionsRejectsInvalidPayload(t *testing.T) {
	body, suggestions := splitSuggestions("Tell me more\n[[suggestions]] not-json")
	if body != "Tell me more" || suggestions != nil {
		t.Fatalf("unexpected result: %q %#v", body, suggestions)
	}
}

func TestSplitArticleSources(t *testing.T) {
	hits := []aimodels.SearchResult{
		{SourceID: 12, SourceType: aimodels.SourceHelpArticle},
		{SourceID: 34, SourceType: aimodels.SourceHelpArticle},
		{SourceID: 34, SourceType: aimodels.SourceHelpArticle},
		{SourceID: 56, SourceType: aimodels.SourceSnippet},
	}
	tests := []struct {
		name    string
		answer  string
		enabled bool
		body    string
		ids     []int
	}{
		{"inline claims", "Use JWT.[[cite:12]] Log out.[[cite:34]]", true, "Use JWT.[[cite:12]] Log out.[[cite:34]]", []int{12, 34}},
		{"repeated inline article", "Use JWT.[[cite:34]] More JWT.[[cite:34]]", true, "Use JWT.[[cite:34]] More JWT.[[cite:34]]", []int{34}},
		{"invalid inline articles", "Answer.[[cite:999]][[cite:56]][[cite:0]][[cite:-1]][[cite:no]]", true, "Answer.", nil},
		{"inline disabled", "Answer.[[cite:12]]", false, "Answer.", nil},
		{"mixed citation styles", "Answer.[[cite:34]]\n[[sources]] [12,34]", true, "Answer.[[cite:34]]", []int{34, 12}},
		{"used articles", "Answer.\n[[sources]] [34,12]", true, "Answer.", []int{34, 12}},
		{"duplicates and unknown IDs", "Answer.\n[[sources]] [12,12,0,-1,999,56,34]", true, "Answer.", []int{12, 34}},
		{"multiple searches and lines", "Answer.\n[[sources]] [12]\n[[sources]] [12,34]", true, "Answer.", []int{12, 34}},
		{"disabled", "Answer.\n[[sources]] [12]", false, "Answer.", nil},
		{"invalid payload", "Answer.\n[[sources]] [12,", true, "Answer.", nil},
		{"noninteger IDs", "Answer.\n[[sources]] [12,1.5]", true, "Answer.", nil},
		{"empty list", "Answer.\n[[sources]] []", true, "Answer.", nil},
		{"null", "Answer.\n[[sources]] null", true, "Answer.", nil},
		{"no marker", "Hello!", true, "Hello!", nil},
		{"inline marker", "Answer. [[sources]] [12]", true, "Answer.", []int{12}},
		{"next line array", "Answer.\n[[sources]]\n[12,34]", true, "Answer.", []int{12, 34}},
		{"multiline array", "Answer.\n[[sources]] [\n12,\n34\n]\nFollowup.", true, "Answer.\nFollowup.", []int{12, 34}},
		{"same line confirmation", "Answer.\n[[sources]] [12] [[confirm]] Did that help?", true, "Answer.\n[[confirm]] Did that help?", []int{12}},
		{"same line suggestions", "Answer.\n[[sources]] [12] [[suggestions]] [\"Yes\",\"No\"]", true, "Answer.\n[[suggestions]] [\"Yes\",\"No\"]", []int{12}},
		{"invalid array with confirmation", "Answer.\n[[sources]] [12, [[confirm]] Did that help?", true, "Answer.\n[[confirm]] Did that help?", nil},
		{"invalid payload with suggestions", "Answer.\n[[sources]] garbage [[suggestions]] [\"Yes\",\"No\"]", true, "Answer.\n[[suggestions]] [\"Yes\",\"No\"]", nil},
		{"noninteger multiline array", "Answer.\n[[sources]]\n[12,1.5]\n[[confirm]] Did that help?", true, "Answer.\n[[confirm]] Did that help?", nil},
		{"multiple markers on one line", "Answer.\n[[sources]] [12] [[sources]] [12,34] [[confirm]] Did that help?", true, "Answer.\n[[confirm]] Did that help?", []int{12, 34}},
		{"disabled multiline", "Answer.\n[[sources]]\n[12,34] [[confirm]] Did that help?", false, "Answer.\n[[confirm]] Did that help?", nil},
		{"with confirmation", "Answer.\n[[sources]] [12]\n[[confirm]]\nDid that help?\n[[suggestions]] [\"Yes\",\"No\"]", true, "Answer.\n[[confirm]]\nDid that help?\n[[suggestions]] [\"Yes\",\"No\"]", []int{12}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			answer, legacyIDs := splitLegacySources(tt.answer)
			body, ids := filterArticleCitations(answer, legacyIDs, hits, tt.enabled)
			if body != tt.body || !reflect.DeepEqual(ids, tt.ids) {
				t.Fatalf("got %q, %v, want %q, %v", body, ids, tt.body, tt.ids)
			}
		})
	}
}

func TestArticleCitationPrompt(t *testing.T) {
	if strings.Contains(buildSystemPrompt(models.Assistant{}), "[[cite:") {
		t.Fatal("disabled assistant requests article references")
	}
	if !strings.Contains(buildSystemPrompt(models.Assistant{CitationsEnabled: true}), "[[cite:") {
		t.Fatal("enabled assistant does not request article references")
	}
}

func TestArticleCitationHTML(t *testing.T) {
	text := "Use **JWT**.[[cite:12]]\nDéconnectez-vous.[[cite:34]][[cite:999]]"
	content := articleCitationHTML(text, []int{12, 34})
	want := "<p>Use <strong>JWT</strong>.<!--ld-cite:12--><br>\nDéconnectez-vous.<!--ld-cite:34--></p>\n"
	if content != want {
		t.Fatalf("got %q, want %q", content, want)
	}
	plain := stringutil.HTML2Text(content)
	if strings.Contains(plain, "cite") || !strings.Contains(plain, "Déconnectez-vous.") {
		t.Fatalf("citation markers changed stored plain text: %q", plain)
	}
	if got := articleCitationHTML("Answer.[[cite:12]]", nil /* articleIDs */); got != "<p>Answer.</p>\n" {
		t.Fatalf("uncited reply retained a marker: %q", got)
	}
	link := articleCitationHTML(`[Article](https://example.com "[[cite:12]]")`, []int{12})
	if strings.Contains(link, "ld-cite") || strings.Contains(link, "[[cite:") {
		t.Fatalf("citation inserted inside an HTML attribute: %q", link)
	}
	if got := numberedCitationText("JWT.[[cite:12]] Logout.[[cite:34]][[cite:999]]", []int{12, 34}); got != "JWT.(1) Logout.(2)" {
		t.Fatalf("unexpected preview: %q", got)
	}
}

func TestPreviousReplyFirst(t *testing.T) {
	customer := func(id int) cmodels.Message {
		return cmodels.Message{ID: id, Type: cmodels.MessageIncoming, SenderType: cmodels.SenderTypeContact}
	}
	human := func(id int) cmodels.Message {
		return cmodels.Message{ID: id, Type: cmodels.MessageOutgoing, SenderType: cmodels.SenderTypeAgent}
	}
	reply := func(id int) cmodels.Message {
		msg := human(id)
		msg.Meta = json.RawMessage(`{"ai_assistant_id":7}`)
		return msg
	}
	tests := []struct {
		name     string
		msgs     []cmodels.Message
		prevSeen int
		want     []int
		respond  bool
	}{
		{"messages sent while replying", []cmodels.Message{customer(1), customer(2), customer(3), reply(4)}, 1, []int{1, 4, 2, 3}, true},
		{"split reply", []cmodels.Message{customer(1), customer(2), reply(3), reply(4)}, 1, []int{1, 3, 4, 2}, true},
		{"human answered meanwhile", []cmodels.Message{customer(1), customer(2), human(3), reply(4)}, 1, []int{1, 4, 2, 3}, false},
		{"no new message", []cmodels.Message{customer(1), reply(2)}, 1, []int{1, 2}, false},
		{"no reply posted", []cmodels.Message{customer(1), customer(2)}, 1, []int{1, 2}, true},
		{"older replies untouched", []cmodels.Message{customer(1), reply(2), customer(3), customer(4), reply(5)}, 3, []int{1, 2, 3, 5, 4}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msgs := previousReplyFirst(tt.msgs, tt.prevSeen)
			var got []int
			for _, m := range msgs {
				got = append(got, m.ID)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			if respond := lastIsInboundContact(msgs); respond != tt.respond {
				t.Fatalf("respond = %v, want %v", respond, tt.respond)
			}
		})
	}
}

func TestBuildHistoryPreservesCustomerMessages(t *testing.T) {
	db := testutil.NewDB(t, "aiagent_worker_history")
	lo := logf.New(logf.Opts{})
	aiManager, err := ai.New(ai.Opts{Ctx: t.Context(), DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(aiManager.Close)
	m := &Manager{ai: aiManager, lo: &lo}
	const contactID = 7
	const emptyMessage = "[The customer sent a message with no readable text.]"
	previous := []cmodels.Message{
		{ID: 1, SenderID: contactID, SenderType: cmodels.SenderTypeContact, Type: cmodels.MessageIncoming, TextContent: "Where is my order?"},
		{ID: 2, SenderType: cmodels.SenderTypeAgent, Type: cmodels.MessageOutgoing, TextContent: "Can you share your order number?"},
	}
	previous[0].CreatedAt = time.Date(2026, time.November, 2, 0, 15, 0, 0, time.UTC)
	previous[1].CreatedAt = previous[0].CreatedAt.Add(time.Hour)
	tests := []struct {
		name        string
		content     string
		contentType string
		attachments attachment.Attachments
		want        string
	}{
		{name: "blank", want: emptyMessage},
		{name: "whitespace", content: " \n\t ", want: emptyMessage},
		{name: "external image", content: `<img src="https://example.com/screenshot.png">`, contentType: cmodels.ContentTypeHTML, want: "[Image]"},
		{name: "empty HTML", content: "<p><br></p>", contentType: cmodels.ContentTypeHTML, want: emptyMessage},
		{name: "plain text", content: "Order 123", want: "Order 123"},
		{name: "HTML text", content: "<p>Order 123</p>", contentType: cmodels.ContentTypeHTML, want: "Order 123"},
		{name: "quoted reply", content: "> Order 123", want: "> Order 123"},
		{
			name:        "image without vision",
			attachments: attachment.Attachments{{Name: "screenshot.png", ContentType: "image/png", UUID: "image"}},
			want:        `[The customer attached an image "screenshot.png" that you cannot view. Ask them to describe it if it matters.]`,
		},
		{
			name:        "PDF attachment",
			attachments: attachment.Attachments{{Name: "invoice.pdf", ContentType: "application/pdf"}},
			want:        `[The customer attached a file "invoice.pdf" (application/pdf) that cannot be read here. Ask them to share the relevant details as text if it matters.]`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			latest := cmodels.Message{
				ID: 3, SenderID: contactID, SenderType: cmodels.SenderTypeContact, Type: cmodels.MessageIncoming,
				Content: tt.content, TextContent: tt.content, ContentType: tt.contentType, Attachments: tt.attachments,
				CreatedAt: previous[0].CreatedAt.Add(2 * time.Hour),
			}
			if tt.contentType == cmodels.ContentTypeHTML {
				latest.TextContent = stringutil.HTML2Text(tt.content)
			}
			history := m.buildHistory(append(previous, latest), contactID)
			want := []aimodels.ChatMessage{
				{Role: aimodels.RoleUser, Content: previous[0].TextContent},
				{Role: aimodels.RoleAssistant, Content: previous[1].TextContent},
				{Role: aimodels.RoleUser, Content: tt.want},
			}
			if !reflect.DeepEqual(history, want) {
				t.Fatalf("got %#v, want %#v", history, want)
			}
		})
	}
	t.Run("subject without body", func(t *testing.T) {
		history := m.buildHistory([]cmodels.Message{{SenderType: cmodels.SenderTypeContact, SenderID: contactID, Type: cmodels.MessageIncoming}}, contactID)
		conv := cmodels.Conversation{Subject: null.StringFrom("How do I reset my password?")}
		block := customerContextBlock(conv, nil /** contactLines **/, time.UTC)
		history = append([]aimodels.ChatMessage{{Role: aimodels.RoleUser, Content: block}}, history...)
		if len(history) != 2 || !strings.Contains(history[0].Content, conv.Subject.String) || history[1].Content != emptyMessage {
			t.Fatalf("subject or customer message missing: %#v", history)
		}
	})
	t.Run("consecutive blank messages", func(t *testing.T) {
		blank := cmodels.Message{SenderType: cmodels.SenderTypeContact, SenderID: contactID, Type: cmodels.MessageIncoming}
		history := m.buildHistory([]cmodels.Message{previous[0], blank, blank}, contactID)
		want := []aimodels.ChatMessage{
			{Role: aimodels.RoleUser, Content: previous[0].TextContent},
			{Role: aimodels.RoleUser, Content: emptyMessage},
			{Role: aimodels.RoleUser, Content: emptyMessage},
		}
		if !reflect.DeepEqual(history, want) {
			t.Fatalf("got %#v, want %#v", history, want)
		}
	})
	t.Run("empty assistant message", func(t *testing.T) {
		history := m.buildHistory([]cmodels.Message{{SenderType: cmodels.SenderTypeAgent, Type: cmodels.MessageOutgoing, CreatedAt: previous[0].CreatedAt}}, contactID)
		if len(history) != 0 {
			t.Fatalf("empty assistant message kept: %#v", history)
		}
	})
	t.Run("empty history", func(t *testing.T) {
		if history := m.buildHistory(nil /** msgs **/, contactID); len(history) != 0 {
			t.Fatalf("unexpected history: %#v", history)
		}
	})
}

func TestFailedRunReasonNamesCalledTools(t *testing.T) {
	m := &Manager{i18n: testutil.NewI18n(t)}
	const base = "The AI assistant could not respond."

	if got := m.failedRunReason(&runOutcome{}, base); got != base {
		t.Fatalf("no tools called: got %q, want the reason unchanged", got)
	}

	outcome := &runOutcome{}
	outcome.toolCalled("issue_refund", "Issue refund")
	outcome.toolCalled("issue_refund", "Issue refund")
	outcome.toolCalled("issue_refund_eu", "Issue refund")
	outcome.toolCalled("cancel_order", "Cancel <b>order</b>")
	got := m.failedRunReason(outcome, base)
	if !strings.HasPrefix(got, base) || !strings.Contains(got, ": Issue refund, Issue refund, Cancel <b>order</b>.") {
		t.Fatalf("got %q, want the plain reason followed by each called tool once per key", got)
	}
}

func TestDisabledAssistantHandsOff(t *testing.T) {
	db := testutil.NewDB(t, "aiagent_disabled_handoff")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	lang := testutil.NewI18n(t)
	users, err := user.New(lang, user.Opts{DB: db, Lo: &lo})
	require.NoError(t, err)
	teams, err := team.New(team.Opts{DB: db, Lo: &lo, I18n: lang})
	require.NoError(t, err)
	files, err := media.New(media.Opts{DB: db, Lo: &lo, I18n: lang})
	require.NoError(t, err)
	inboxes, err := inbox.New(&lo, db, lang, "0123456789abcdef0123456789abcdef")
	require.NoError(t, err)
	rules, err := automation.New(automation.Opts{DB: db, Lo: &lo, I18n: lang})
	require.NoError(t, err)
	webhooks := &handoffWebhooks{}
	convo, err := conversation.New(
		ws.NewHub(&lo, users), lang, nil /** slaStore **/, nil, /** statusStore **/
		nil /** priorityStore **/, inboxes, users, teams, files, nil, /** settingsStore **/
		nil /** csatStore **/, rules, nil /** template **/, webhooks, nil, /** dispatcher **/
		conversation.Opts{DB: db, Lo: &lo},
	)
	require.NoError(t, err)

	insert := func(query string, args ...any) int {
		t.Helper()
		var id int
		require.NoError(t, db.Get(&id, query, args...))
		return id
	}
	contactID := insert(`INSERT INTO users (type, first_name, last_name) VALUES ('contact', 'Customer', '') RETURNING id`)
	inboxID := insert(`INSERT INTO inboxes (name, channel) VALUES ('Chat', 'livechat') RETURNING id`)
	newTeam := `INSERT INTO teams (name, conversation_assignment_type) VALUES ($1, 'Manual') RETURNING id`
	fallbackTeam, otherTeam := insert(newTeam, "Fallback"), insert(newTeam, "Other")
	newAssistant := func(enabled bool, fallbackTeamID null.Int) int {
		userID := insert(`INSERT INTO users (type, first_name, last_name) VALUES ('ai_assistant', 'Nova', '') RETURNING id`)
		db.MustExec(`INSERT INTO ai_assistants (user_id, enabled, fallback_team_id) VALUES ($1, $2, $3)`, userID, enabled, fallbackTeamID)
		return userID
	}
	withFallback := newAssistant(false, null.IntFrom(fallbackTeam))
	withoutFallback := newAssistant(false, null.Int{})
	enabled := newAssistant(true, null.IntFrom(fallbackTeam))

	newConversation := func(category string, assistant int, teamID null.Int) int {
		return insert(`INSERT INTO conversations (contact_id, inbox_id, status_id, assigned_user_id, assigned_team_id)
			VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE category = $3::conversation_status_category LIMIT 1), $4, $5) RETURNING id`,
			contactID, inboxID, category, assistant, teamID)
	}

	m, err := New(Opts{DB: db, Lo: &lo, I18n: lang, QueueSize: 1, MaxHistoryMessages: 10},
		nil /** aiManager **/, convo, inboxes, files, nil /** settingManager **/, users, nil, /** attributes **/
		nil /** notifierService **/, nil /** rdb **/)
	require.NoError(t, err)

	for _, tt := range []struct {
		name, category string
		assistant      int
		team, wantTeam null.Int
		handsOff       bool
	}{
		{"moves to the fallback team", "open", withFallback, null.IntFrom(otherTeam), null.IntFrom(fallbackTeam), true},
		{"already in the fallback team", "open", withFallback, null.IntFrom(fallbackTeam), null.IntFrom(fallbackTeam), true},
		{"keeps its team without a fallback", "open", withoutFallback, null.IntFrom(otherTeam), null.IntFrom(otherTeam), true},
		{"has no team or fallback", "open", withoutFallback, null.Int{}, null.Int{}, true},
		{"snoozed conversation stays", "waiting", withFallback, null.IntFrom(otherTeam), null.IntFrom(otherTeam), false},
		{"resolved conversation stays", "resolved", withFallback, null.IntFrom(otherTeam), null.IntFrom(otherTeam), false},
		{"enabled assistant stays", "open", enabled, null.IntFrom(otherTeam), null.IntFrom(otherTeam), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			webhooks.sent = 0
			convID := newConversation(tt.category, tt.assistant, tt.team)

			m.HandleConversationEvent(convID, tt.assistant)
			require.Len(t, m.queue, 1)
			m.handle(t.Context(), <-m.queue)

			wantUser, wantCount := null.IntFrom(tt.assistant), 0
			if tt.handsOff {
				wantUser, wantCount = null.Int{}, 1
			}
			conv, err := convo.GetConversation(convID, "" /** uuid **/, "" /** refNum **/)
			require.NoError(t, err)
			require.Equal(t, wantUser, conv.AssignedUserID)
			require.Equal(t, tt.wantTeam, conv.AssignedTeamID)
			require.Equal(t, wantCount, insert(`SELECT COUNT(*) FROM conversation_messages WHERE conversation_id = $1 AND type = 'outgoing'
				AND private AND sender_id = $2 AND content = $3`, convID, tt.assistant, lang.T("ai.agent.handoffDisabled")))
			require.Equal(t, 0, insert(`SELECT COUNT(*) FROM conversation_messages WHERE conversation_id = $1 AND NOT private`, convID))
			require.Equal(t, wantCount, insert(`SELECT COUNT(*) FROM ai_agent_events WHERE conversation_id = $1 AND type = 'handoff'`, convID))
			require.Equal(t, wantCount, webhooks.sent)
		})
	}

	t.Run("agent who takes over during the handoff keeps it", func(t *testing.T) {
		agentID := insert(`INSERT INTO users (type, first_name, last_name) VALUES ('agent', 'Bob', '') RETURNING id`)
		for _, assistant := range []int{withFallback, withoutFallback} {
			webhooks.sent = 0
			convID := newConversation("open", assistant, null.IntFrom(otherTeam))
			webhooks.onNote = func() {
				db.MustExec(`UPDATE conversations SET assigned_user_id = $1 WHERE id = $2`, agentID, convID)
			}

			m.handle(t.Context(), convID)

			conv, err := convo.GetConversation(convID, "" /** uuid **/, "" /** refNum **/)
			require.NoError(t, err)
			require.Equal(t, null.IntFrom(agentID), conv.AssignedUserID)
			require.Equal(t, null.IntFrom(otherTeam), conv.AssignedTeamID)
			require.Equal(t, 0, webhooks.sent)
		}
	})
}
