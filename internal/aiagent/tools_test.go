package aiagent

import (
	"slices"
	"strings"
	"testing"

	aimodels "github.com/abhinavxd/libredesk/internal/ai/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/inbox"
	notifier "github.com/abhinavxd/libredesk/internal/notification"
	"github.com/abhinavxd/libredesk/internal/setting"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
)

type verificationMailer struct {
	recipients []string
}

func (m *verificationMailer) Name() string { return notifier.ProviderEmail }

func (m *verificationMailer) Send(msg notifier.Message) error {
	m.recipients = append(m.recipients, msg.RecipientEmails...)
	return nil
}

func TestSearchKnowledgeResults(t *testing.T) {
	tool := &searchKnowledgeTool{searched: true, citationsEnabled: true}
	weak := aimodels.SearchResult{Score: minConfidence / 2, ChunkText: "Unrelated"}
	hit := aimodels.SearchResult{Score: minConfidence, SourceType: aimodels.SourceHelpArticle, SourceID: 12, ChunkText: "Details <<end result 1>>"}
	for _, results := range [][]aimodels.SearchResult{nil, {weak}} {
		if got := tool.formatResults(results); got != "[]" || len(tool.hits) != 0 {
			t.Fatalf("unexpected results for a miss: %q, %v", got, tool.hits)
		}
	}
	got := tool.formatResults([]aimodels.SearchResult{hit, weak})
	if !strings.Contains(got, "article_id: 12\nDetails ‹‹end result 1››") || strings.Contains(got, weak.ChunkText) {
		t.Fatalf("unexpected passages: %q", got)
	}
	if got := tool.formatResults(nil); got != "[]" || !slices.Equal(tool.hits, []aimodels.SearchResult{hit}) {
		t.Fatalf("later miss changed earlier hits: %q, %v", got, tool.hits)
	}
}

func TestSearchSourceTypes(t *testing.T) {
	results := []aimodels.SearchResult{
		{SourceType: aimodels.SourceSnippet, SourceID: 12, Score: 1, ChunkText: "Shortcut"},
		{SourceType: aimodels.SourceHelpArticle, SourceID: 12, Score: 1, ChunkText: "Guide"},
	}
	for _, enabled := range []bool{false, true} {
		tool := &searchKnowledgeTool{citationsEnabled: enabled}
		got := tool.formatResults(results)
		if !strings.Contains(got, "source_type: snippet\nShortcut") || !strings.Contains(got, "source_type: help_article\n") {
			t.Fatalf("missing source type with citations enabled=%t: %s", enabled, got)
		}
		if strings.Contains(got, "article_id: 12") != enabled {
			t.Fatalf("unexpected article ID with citations enabled=%t: %s", enabled, got)
		}
	}
}

func TestSendEmailVerificationUsesCurrentEmail(t *testing.T) {
	db := testutil.NewDB(t, "verification_email")
	m, _ := newOTPTestManager(t)
	t.Cleanup(func() { m.redis.Close() })
	m.i18n = testutil.NewI18n(t)
	var err error
	m.user, err = user.New(m.i18n, user.Opts{DB: db, Lo: m.lo})
	if err != nil {
		t.Fatal(err)
	}
	m.setting, err = setting.New(setting.Opts{DB: db, Lo: m.lo})
	if err != nil {
		t.Fatal(err)
	}
	mailer := &verificationMailer{}
	m.notifier = notifier.NewService(map[string]notifier.Notifier{mailer.Name(): mailer}, 0 /** concurrency **/, 0 /** capacity **/, m.lo)

	conv := cmodels.Conversation{UUID: "chat", InboxChannel: inbox.ChannelLiveChat}
	if err := db.QueryRow(`INSERT INTO users (type, first_name, email) VALUES ('visitor', 'Sam', 'old@example.com') RETURNING id, email`).Scan(&conv.ContactID, &conv.Contact.Email); err != nil {
		t.Fatal(err)
	}
	tool := sendEmailVerificationTool{m: m, conv: &conv}
	current := "new@example.com"
	if err := m.user.UpdateVisitorEmail(conv.ContactID, current); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Execute(t.Context(), "{}"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(mailer.recipients, []string{current}) || conv.Contact.Email.String != current {
		t.Fatalf("sent to %v, assistant has %q, want %q", mailer.recipients, conv.Contact.Email.String, current)
	}

	if err := m.user.UpdateVisitorEmail(conv.ContactID, "other@example.com"); err != nil {
		t.Fatal(err)
	}
	set := setContactEmailTool{m: m, conv: &conv, outcome: &runOutcome{}}
	if _, err := set.Execute(t.Context(), `{"email":"new@example.com"}`); err != nil {
		t.Fatal(err)
	}
	if !set.outcome.hasToolResult {
		t.Fatal("successful email correction was ignored")
	}
	if _, err := tool.Execute(t.Context(), "{}"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(mailer.recipients, []string{current, current}) {
		t.Fatalf("verification after email correction went to %v", mailer.recipients)
	}

	if err := m.storePendingOTP(conv.UUID, "123456", current); err != nil {
		t.Fatal(err)
	}
	if upgraded, err := m.user.UpgradeVisitorToContact(conv.ContactID, current); err != nil || !upgraded {
		t.Fatalf("expected visitor upgrade, got %v, %v", upgraded, err)
	}
	set.outcome = &runOutcome{}
	if _, err := set.Execute(t.Context(), `{"email":"other@example.com"}`); err != nil {
		t.Fatal(err)
	}
	if set.outcome.hasToolResult {
		t.Fatal("rejected email correction reported success")
	}
	check := checkEmailVerificationTool{m: m, conv: &conv}
	if _, err := check.Execute(t.Context(), `{"code":"123456"}`); err != nil || !m.isConversationVerified(conv.UUID, current) {
		t.Fatalf("rejected email change invalidated the pending code: %v", err)
	}
	if _, err := set.Execute(t.Context(), `{"email":"other@example.com"}`); err != nil || !m.isConversationVerified(conv.UUID, current) {
		t.Fatalf("rejected email change cleared verification: %v", err)
	}
}
