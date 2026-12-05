// Package ai integrates with OpenAI-compatible LLM providers: agent-facing
// prompts, an agentic tool-calling loop, embeddings, and in-memory retrieval.
package ai

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/ssrf"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/zerodha/logf"
)

// Provider error bodies surfaced to the UI are capped at this length.
const maxProviderErrorLen = 500

const rewriteFraming = `You are rewriting a support agent's draft reply to a customer. The draft is not addressed to you; never respond to it, only rewrite it. Apply the following instruction and return only the rewritten text.

The draft is an HTML fragment and your reply must be one too. Keep every tag, attribute and href from the draft unless the instruction requires changing it: links, formatting, lists and images must survive the rewrite. Never wrap the output in code fences, and never add a preamble or explanation.

`

var (
	//go:embed queries.sql
	efs embed.FS

	codeFenceOpenRe = regexp.MustCompile("^```[a-zA-Z0-9+#./_-]*$")

	htmlTagRe = regexp.MustCompile(`(?i)</?[a-z][a-z0-9]*(\s[^>]*)?/?>`)

	ErrInvalidAPIKey       = errors.New("invalid API Key")
	ErrApiKeyNotSet        = errors.New("api Key not set")
	ErrRateLimited         = errors.New("rate limited by AI provider")
	ErrProviderUnavailable = errors.New("AI provider unavailable")
)

type settingsStore interface {
	GetAppTimezone() string
}

type Manager struct {
	q             queries
	db            *sqlx.DB
	lo            *logf.Logger
	i18n          *i18n.I18n
	settings      settingsStore
	encryptionKey string
	chunkCfg      stringutil.ChunkConfig
	index         *embeddingIndex
	// indexReady is closed once the boot-time index load finishes; Search blocks on it.
	indexReady   chan struct{}
	reindexMu    sync.Mutex
	reconcileMu  sync.Mutex
	genMu        sync.Mutex
	gen          map[genKey]uint64
	pendingRunMu sync.Mutex
	pendingRuns  map[string]*pendingAgentRun
	// tagGen is bumped on every tag vector purge; an in-flight tag reindex only commits if its gen is still current.
	tagGen atomic.Uint64
	// embedSem caps concurrent background embed jobs.
	embedSem           chan struct{}
	httpClient         *http.Client
	toolHTTPClient     *http.Client
	providerHTTPClient *http.Client
	wg                 sync.WaitGroup
	// ctx is the app lifecycle context; background embedding work ties to it.
	ctx context.Context
}

// Opts contains options for initializing the Manager.
type Opts struct {
	Ctx           context.Context
	DB            *sqlx.DB
	I18n          *i18n.I18n
	Lo            *logf.Logger
	EncryptionKey string
	DialControl   ssrf.Control
	Settings      settingsStore
}

// ProviderConfigView is the sanitized provider config returned to admins, with the API key dummy-masked.
type ProviderConfigView struct {
	models.ProviderConfig
	HasAPIKey bool `json:"has_api_key"`
}

type queries struct {
	GetProviderByType            *sqlx.Stmt `query:"get-provider-by-type"`
	UpdateProviderConfig         *sqlx.Stmt `query:"update-provider-config"`
	GetPrompt                    *sqlx.Stmt `query:"get-prompt"`
	GetPrompts                   *sqlx.Stmt `query:"get-prompts"`
	GetPromptByID                *sqlx.Stmt `query:"get-prompt-by-id"`
	InsertPrompt                 *sqlx.Stmt `query:"insert-prompt"`
	UpdatePrompt                 *sqlx.Stmt `query:"update-prompt"`
	DeletePrompt                 *sqlx.Stmt `query:"delete-prompt"`
	GetKnowledgeBaseItems        *sqlx.Stmt `query:"get-knowledge-base-items"`
	GetKnowledgeBaseItem         *sqlx.Stmt `query:"get-knowledge-base-item"`
	KnowledgeBaseItemExists      *sqlx.Stmt `query:"knowledge-base-item-exists"`
	InsertKnowledgeBaseItem      *sqlx.Stmt `query:"insert-knowledge-base-item"`
	UpdateKnowledgeBaseItem      *sqlx.Stmt `query:"update-knowledge-base-item"`
	DeleteKnowledgeBaseItem      *sqlx.Stmt `query:"delete-knowledge-base-item"`
	SetKnowledgeBaseFingerprint  *sqlx.Stmt `query:"set-knowledge-base-embedded-fingerprint"`
	GetEmbeddableHelpArticles    *sqlx.Stmt `query:"get-embeddable-help-articles"`
	GetEmbeddableHelpArticle     *sqlx.Stmt `query:"get-embeddable-help-article"`
	HelpArticleExists            *sqlx.Stmt `query:"help-article-exists"`
	SetHelpArticleFingerprint    *sqlx.Stmt `query:"set-help-article-embedded-fingerprint"`
	DeleteOrphanArticleVectors   *sqlx.Stmt `query:"delete-orphan-help-article-embeddings"`
	InsertEmbedding              *sqlx.Stmt `query:"insert-embedding"`
	DeleteEmbeddingsBySource     *sqlx.Stmt `query:"delete-embeddings-by-source"`
	DeleteEmbeddingsBySourceIDs  *sqlx.Stmt `query:"delete-embeddings-by-source-ids"`
	DeleteEmbeddingsBySourceType *sqlx.Stmt `query:"delete-embeddings-by-source-type"`
	GetAllEmbeddings             *sqlx.Stmt `query:"get-all-embeddings"`
	GetTags                      *sqlx.Stmt `query:"get-tags"`
	GetTools                     *sqlx.Stmt `query:"get-tools"`
	GetTool                      *sqlx.Stmt `query:"get-tool"`
	GetEnabledToolsByIDs         *sqlx.Stmt `query:"get-enabled-tools-by-ids"`
	GetEnabledCopilotToolIDs     *sqlx.Stmt `query:"get-enabled-copilot-tool-ids"`
	GetEnabledGenerateToolIDs    *sqlx.Stmt `query:"get-enabled-generate-reply-tool-ids"`
	GetToolAuth                  *sqlx.Stmt `query:"get-tool-auth"`
	InsertTool                   *sqlx.Stmt `query:"insert-tool"`
	UpdateTool                   *sqlx.Stmt `query:"update-tool"`
	DeleteTool                   *sqlx.Stmt `query:"delete-tool"`
	GetCopilotMessages           *sqlx.Stmt `query:"get-copilot-messages"`
	InsertCopilotMessage         *sqlx.Stmt `query:"insert-copilot-message"`
	DeleteCopilotMessages        *sqlx.Stmt `query:"delete-copilot-messages"`
}

// New creates and returns a new instance of the Manager.
func New(opts Opts) (*Manager, error) {
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, opts.DB, efs); err != nil {
		return nil, err
	}
	transport := ssrf.NewTransport(opts.DialControl, 5*time.Second)
	m := &Manager{
		q:             q,
		ctx:           opts.Ctx,
		db:            opts.DB,
		lo:            opts.Lo,
		i18n:          opts.I18n,
		settings:      opts.Settings,
		encryptionKey: opts.EncryptionKey,
		chunkCfg:      stringutil.DefaultChunkConfig(),
		index:         newEmbeddingIndex(),
		indexReady:    make(chan struct{}),
		gen:           make(map[genKey]uint64),
		pendingRuns:   make(map[string]*pendingAgentRun),
		embedSem:      make(chan struct{}, maxConcurrentEmbeds),
		httpClient: &http.Client{
			Timeout:   20 * time.Second,
			Transport: transport,
		},
		toolHTTPClient: &http.Client{
			Timeout:   20 * time.Second,
			Transport: transport,
			// Following a redirect would forward custom auth and contact identity headers to another host.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		providerHTTPClient: &http.Client{
			Timeout:   60 * time.Second,
			Transport: transport,
		},
	}
	m.chunkCfg.TokenizerFunc = newTokenCounter(opts.Lo)
	go func() {
		defer close(m.indexReady)
		if err := m.loadIndex(); err != nil {
			m.lo.Error("error loading embeddings index at boot", "error", err)
		}
	}()
	return m, nil
}

// Completion runs the DB-stored prompt (by key) over the user content.
func (m *Manager) Completion(ctx context.Context, k string, prompt string) (string, error) {
	systemPrompt, err := m.getPrompt(k)
	if err != nil {
		return "", err
	}

	client, err := m.getProviderClient(models.ProviderTypeCompletion)
	if err != nil {
		return "", err
	}

	response, err := client.SendPrompt(ctx, models.PromptPayload{SystemPrompt: rewriteFraming + systemPrompt, UserPrompt: prompt})
	if err != nil {
		return "", m.providerError(err)
	}
	return ensureHTMLFragment(stripCodeFence(response)), nil
}

// CompletionRaw runs an ad-hoc system+user prompt (no DB-stored prompt) and returns the text.
func (m *Manager) CompletionRaw(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	client, err := m.getProviderClient(models.ProviderTypeCompletion)
	if err != nil {
		return "", err
	}
	response, err := client.SendPrompt(ctx, models.PromptPayload{SystemPrompt: systemPrompt, UserPrompt: userPrompt})
	if err != nil {
		return "", m.providerError(err)
	}
	return response, nil
}

// GetEmbeddings returns the embedding vector for text using the embedding provider.
func (m *Manager) GetEmbeddings(ctx context.Context, text string) ([]float32, error) {
	client, err := m.getProviderClient(models.ProviderTypeEmbedding)
	if err != nil {
		return nil, err
	}
	vec, err := client.GetEmbeddings(ctx, text)
	if err != nil {
		return nil, m.providerError(err)
	}
	return vec, nil
}

// GetEmbeddingsBatch returns embedding vectors for all texts in a single provider request.
func (m *Manager) GetEmbeddingsBatch(ctx context.Context, texts []string) ([][]float32, error) {
	client, err := m.getProviderClient(models.ProviderTypeEmbedding)
	if err != nil {
		return nil, err
	}
	vecs, err := client.GetEmbeddingsBatch(ctx, texts)
	if err != nil {
		return nil, m.providerError(err)
	}
	return vecs, nil
}

// GetPrompts returns the list of agent-facing prompts.
func (m *Manager) GetPrompts() ([]models.Prompt, error) {
	prompts := make([]models.Prompt, 0)
	if err := m.q.GetPrompts.Select(&prompts); err != nil {
		m.lo.Error("error fetching prompts", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return prompts, nil
}

// GetPromptByID returns a prompt with its content for the admin editor.
func (m *Manager) GetPromptByID(id int) (models.Prompt, error) {
	var p models.Prompt
	if err := m.q.GetPromptByID.Get(&p, id); err != nil {
		if err == sql.ErrNoRows {
			return p, envelope.NewError(envelope.NotFoundError, m.i18n.T("globals.messages.notFound"), nil)
		}
		m.lo.Error("error fetching prompt", "error", err)
		return p, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return p, nil
}

// CreatePrompt stores a new editor prompt; the key is derived from the title and never changes.
func (m *Manager) CreatePrompt(title, content string) (models.Prompt, error) {
	var p models.Prompt
	if err := m.validatePrompt(title, content); err != nil {
		return p, err
	}
	key := strings.ReplaceAll(stringutil.GenerateSlug(title), "-", "_")
	if err := m.q.InsertPrompt.Get(&p, key, strings.TrimSpace(title), strings.TrimSpace(content)); err != nil {
		if dbutil.IsUniqueViolationError(err) {
			return p, envelope.NewError(envelope.ConflictError, m.i18n.T("globals.messages.errorAlreadyExists"), nil)
		}
		m.lo.Error("error creating prompt", "error", err)
		return p, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return p, nil
}

func (m *Manager) UpdatePrompt(id int, title, content string) (models.Prompt, error) {
	var p models.Prompt
	if err := m.validatePrompt(title, content); err != nil {
		return p, err
	}
	if err := m.q.UpdatePrompt.Get(&p, id, strings.TrimSpace(title), strings.TrimSpace(content)); err != nil {
		if err == sql.ErrNoRows {
			return p, envelope.NewError(envelope.NotFoundError, m.i18n.T("globals.messages.notFound"), nil)
		}
		m.lo.Error("error updating prompt", "error", err)
		return p, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return p, nil
}

func (m *Manager) DeletePrompt(id int) error {
	if _, err := m.q.DeletePrompt.Exec(id); err != nil {
		m.lo.Error("error deleting prompt", "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// GetProviderConfig returns the sanitized config for a provider type (no API key).
func (m *Manager) GetProviderConfig(providerType string) (ProviderConfigView, error) {
	cfg, err := m.getProviderConfig(providerType)
	if err != nil {
		return ProviderConfigView{}, err
	}
	view := ProviderConfigView{ProviderConfig: cfg, HasAPIKey: cfg.APIKey != ""}
	if cfg.APIKey != "" {
		view.APIKey = strings.Repeat(stringutil.PasswordDummy, 10)
	}
	return view, nil
}

// VisionEnabled reports whether the completion model is marked as accepting image input.
func (m *Manager) VisionEnabled() bool {
	cfg, err := m.getRawProviderConfig(models.ProviderTypeCompletion)
	if err != nil {
		return false
	}
	return cfg.Vision
}

// UpdateProviderConfig updates a provider type's config; a masked api_key keeps the stored key, a blank one clears it.
func (m *Manager) UpdateProviderConfig(providerType string, in models.ProviderConfig) error {
	if providerType != models.ProviderTypeCompletion && providerType != models.ProviderTypeEmbedding {
		m.lo.Warn("invalid provider type", "providerType", providerType)
		return envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	provider, err := m.providerFor(providerType, in.Provider)
	if err != nil {
		return err
	}

	existing, err := m.getRawProviderConfig(providerType)
	if err != nil {
		return err
	}

	apiKey := ""
	switch {
	case strings.Contains(in.APIKey, stringutil.PasswordDummy):
		apiKey = existing.APIKey
	case in.APIKey == "":
	case crypto.IsEncrypted(in.APIKey):
		// crypto.Encrypt would store this user-supplied value as-is and Decrypt would then fail on every call.
		return envelope.NewError(envelope.InputError, m.i18n.T("admin.ai.reservedSecretPrefix"), nil)
	default:
		enc, eerr := crypto.Encrypt(in.APIKey, m.encryptionKey)
		if eerr != nil {
			m.lo.Error("error encrypting API key", "error", eerr)
			return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		apiKey = enc
	}

	cfg := in
	cfg.Provider = provider
	cfg.APIKey = apiKey
	if provider == models.ProviderDeepSeek {
		cfg.Vision = false
		cfg.ReasoningEffort = ""
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		m.lo.Error("error marshaling provider config", "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if _, err := m.q.UpdateProviderConfig.Exec(providerType, b); err != nil {
		m.lo.Error("error updating provider config", "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// A changed embedding model, dimension count, or backend URL produces vectors incomparable to the stored ones.
	if providerType == models.ProviderTypeEmbedding && (existing.Model != cfg.Model || existing.Dimensions != cfg.Dimensions || existing.BaseURL != cfg.BaseURL) {
		m.lo.Info("embedding provider changed, reindexing knowledge base", "old_model", existing.Model, "new_model", cfg.Model, "old_base_url", existing.BaseURL, "new_base_url", cfg.BaseURL)
		m.purgeTagEmbeddings()
		m.ReindexAll()
	}
	return nil
}

// TestProviderConfig makes one live provider request with the given config; a masked api_key uses the stored key, matching what an update of the same form would store.
func (m *Manager) TestProviderConfig(providerType string, in models.ProviderConfig) error {
	if providerType != models.ProviderTypeCompletion && providerType != models.ProviderTypeEmbedding {
		return envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	provider, err := m.providerFor(providerType, in.Provider)
	if err != nil {
		return err
	}
	cfg := in
	cfg.Provider = provider
	if strings.Contains(cfg.APIKey, stringutil.PasswordDummy) {
		stored, err := m.getProviderConfig(providerType)
		if err != nil {
			return err
		}
		cfg.APIKey = stored.APIKey
	}
	client := NewOpenAIClient(cfg, m.lo, m.providerHTTPClient, m.WorkspaceLocation())

	if providerType == models.ProviderTypeCompletion {
		if _, err := client.SendPrompt(context.Background(), models.PromptPayload{SystemPrompt: "You are a connection test.", UserPrompt: "Reply with OK."}); err != nil {
			return m.testProviderError(err)
		}
		return nil
	}

	vec, err := client.GetEmbeddings(context.Background(), "connection test")
	if err != nil {
		return m.testProviderError(err)
	}
	if cfg.Dimensions > 0 && len(vec) != cfg.Dimensions {
		return envelope.NewError(envelope.InputError, m.i18n.Ts("ai.testDimensionsMismatch",
			"configured", strconv.Itoa(cfg.Dimensions), "returned", strconv.Itoa(len(vec))), nil)
	}
	return nil
}

// providerFor validates the provider chosen for a provider type. Anything but DeepSeek is
// treated as an OpenAI-compatible API.
func (m *Manager) providerFor(providerType, provider string) (string, error) {
	if provider != models.ProviderDeepSeek {
		return models.ProviderOpenAI, nil
	}
	if providerType == models.ProviderTypeEmbedding {
		return "", envelope.NewError(envelope.InputError, m.i18n.T("admin.ai.deepseekNoEmbeddings"), nil)
	}
	return models.ProviderDeepSeek, nil
}

// WorkspaceLocation returns UTC when the workspace timezone is unset or invalid.
func (m *Manager) WorkspaceLocation() *time.Location {
	if m.settings == nil {
		return time.UTC
	}
	loc, err := time.LoadLocation(m.settings.GetAppTimezone())
	if err != nil {
		return time.UTC
	}
	return loc
}

func (m *Manager) validatePrompt(title, content string) error {
	if strings.TrimSpace(title) == "" {
		return envelope.NewError(envelope.InputError, m.i18n.Ts("globals.messages.empty", "name", m.i18n.T("globals.terms.title")), nil)
	}
	if strings.TrimSpace(content) == "" {
		return envelope.NewError(envelope.InputError, m.i18n.Ts("globals.messages.empty", "name", m.i18n.T("globals.terms.content")), nil)
	}
	return nil
}

func (m *Manager) getPrompt(k string) (string, error) {
	var p models.Prompt
	if err := m.q.GetPrompt.Get(&p, k); err != nil {
		if err == sql.ErrNoRows {
			return "", envelope.NewError(envelope.InputError, m.i18n.T("validation.notFoundTemplate"), nil)
		}
		m.lo.Error("error fetching prompt", "error", err)
		return "", envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return p.Content, nil
}

// getRawProviderConfig returns the stored config with the API key still encrypted.
func (m *Manager) getRawProviderConfig(providerType string) (models.ProviderConfig, error) {
	var p models.Provider
	if err := m.q.GetProviderByType.Get(&p, providerType); err != nil {
		m.lo.Error("error fetching provider", "error", err, "type", providerType)
		return models.ProviderConfig{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	var cfg models.ProviderConfig
	if len(p.Config) > 0 {
		if err := json.Unmarshal(p.Config, &cfg); err != nil {
			m.lo.Error("error parsing provider config", "error", err)
			return models.ProviderConfig{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	}
	return cfg, nil
}

func (m *Manager) getProviderConfig(providerType string) (models.ProviderConfig, error) {
	cfg, err := m.getRawProviderConfig(providerType)
	if err != nil {
		return cfg, err
	}
	if cfg.APIKey != "" {
		decrypted, err := crypto.Decrypt(cfg.APIKey, m.encryptionKey)
		if err != nil {
			m.lo.Error("error decrypting API key", "error", err)
			return models.ProviderConfig{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		cfg.APIKey = decrypted
	}
	return cfg, nil
}

func (m *Manager) getProviderClient(providerType string) (ProviderClient, error) {
	cfg, err := m.getProviderConfig(providerType)
	if err != nil {
		return nil, err
	}
	return NewOpenAIClient(cfg, m.lo, m.providerHTTPClient, m.WorkspaceLocation()), nil
}

func (m *Manager) providerError(err error) error {
	if errors.Is(err, context.Canceled) {
		return envelope.NewError(envelope.GeneralError, m.i18n.T("ai.providerUnavailable"), nil)
	}
	if errors.Is(err, ErrInvalidAPIKey) {
		m.lo.Error("invalid provider API key")
		return envelope.NewError(envelope.InputError, m.i18n.T("ai.invalidAPIKey"), nil)
	}
	if errors.Is(err, ErrApiKeyNotSet) {
		return envelope.NewError(envelope.InputError, m.i18n.T("ai.apiKeyNotSet"), nil)
	}
	if errors.Is(err, ErrRateLimited) {
		m.lo.Error("rate limited by AI provider", "error", err)
		return envelope.NewError(envelope.RateLimitError, m.i18n.T("ai.rateLimited"), nil)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		m.lo.Error("AI provider request timed out", "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("ai.providerTimeout"), nil)
	}
	if errors.Is(err, ErrProviderUnavailable) {
		m.lo.Error("AI provider unavailable", "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("ai.providerUnavailable"), nil)
	}
	m.lo.Error("error from AI provider", "error", err)
	return envelope.NewError(envelope.GeneralError, capProviderErrorMessage(err), nil)
}

// testProviderError surfaces the provider's own error message so the admin can act on it.
func (m *Manager) testProviderError(err error) error {
	if errors.Is(err, ErrApiKeyNotSet) {
		return envelope.NewError(envelope.InputError, m.i18n.T("ai.apiKeyNotSet"), nil)
	}
	return envelope.NewError(envelope.InputError, capProviderErrorMessage(err), nil)
}

func capProviderErrorMessage(err error) string {
	msg := err.Error()
	if len(msg) > maxProviderErrorLen {
		msg = trimToRuneBoundary(msg, maxProviderErrorLen) + "…"
	}
	return msg
}

// ensureHTMLFragment converts a plain-text response to HTML, which models return despite being told to answer in HTML.
func ensureHTMLFragment(s string) string {
	if htmlTagRe.MatchString(s) {
		return s
	}
	return strings.ReplaceAll(html.EscapeString(s), "\n", "<br>")
}

// stripCodeFence unwraps a whole-response ```lang fence, which models add around HTML output despite being told not to.
func stripCodeFence(s string) string {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "```") || !strings.HasSuffix(t, "```") || strings.Count(t, "```") != 2 {
		return s
	}
	open, body, found := strings.Cut(strings.TrimSuffix(t, "```"), "\n")
	if !found || !codeFenceOpenRe.MatchString(strings.TrimSpace(open)) {
		return s
	}
	return strings.TrimSpace(body)
}
