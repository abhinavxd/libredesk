package translation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/zerodha/logf"
)

const (
	defaultProviderTimeout = 5 * time.Second
	defaultCacheTTL        = 7 * 24 * time.Hour
)

// ConfigLoader loads the current translation configuration.
type ConfigLoader interface {
	GetTranslationConfig() (Config, error)
}

// Opts configures a translation Manager.
type Opts struct {
	Redis        *redis.Client
	AI           PromptSender
	ConfigLoader ConfigLoader
	Lo           *logf.Logger
	HTTPClient   *http.Client
}

// Manager handles message language detection, translation, token preservation, and caching.
type Manager struct {
	redis        *redis.Client
	ai           PromptSender
	configLoader ConfigLoader
	lo           *logf.Logger
	httpClient   *http.Client
}

// New creates a new translation Manager.
func New(opts Opts) *Manager {
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultProviderTimeout}
	}
	return &Manager{
		redis:        opts.Redis,
		ai:           opts.AI,
		configLoader: opts.ConfigLoader,
		lo:           opts.Lo,
		httpClient:   client,
	}
}

// Translate translates a single request, caching results in Redis and falling back
// to the original text on any error or when source and target languages match.
func (m *Manager) Translate(ctx context.Context, req TranslateRequest) TranslateResult {
	targetLang := NormalizeLang(req.TargetLang)
	fallback := TranslateResult{
		MessageUUID:    req.MessageUUID,
		TranslatedText: req.Text,
		TargetLang:     targetLang,
		Translated:     false,
	}

	if strings.TrimSpace(req.Text) == "" || targetLang == "" {
		return fallback
	}

	cfg, err := m.configLoader.GetTranslationConfig()
	if err != nil {
		if m.lo != nil {
			m.lo.Warn("failed to load translation config", "error", err)
		}
		return fallback
	}
	if !cfg.Enabled || cfg.Provider == "" || cfg.Provider == ProviderNone {
		return fallback
	}

	contentType := strings.ToLower(strings.TrimSpace(req.ContentType))
	if contentType != "html" {
		contentType = "text"
	}

	cacheKey := buildCacheKey(cfg.Provider, targetLang, contentType, req.Text)
	if cached, ok := m.getCached(ctx, cacheKey); ok {
		cached.MessageUUID = req.MessageUUID
		cached.Cached = true
		return cached
	}

	protected, tokens := protectTokens(req.Text)
	if strings.TrimSpace(protected) == "" {
		return fallback
	}

	callCtx, cancel := context.WithTimeout(ctx, defaultProviderTimeout)
	defer cancel()

	var resp providerResp
	switch cfg.Provider {
	case ProviderLLM:
		resp, err = translateWithLLM(callCtx, m.httpClient, m.ai, cfg, protected, contentType, targetLang)
	case ProviderDeepL:
		resp, err = translateWithDeepL(callCtx, m.httpClient, cfg, protected, contentType, targetLang)
	case ProviderGoogle:
		resp, err = translateWithGoogle(callCtx, m.httpClient, cfg, protected, contentType, targetLang)
	case ProviderLibreTranslate:
		resp, err = translateWithLibreTranslate(callCtx, m.httpClient, cfg, protected, contentType, targetLang)
	default:
		return fallback
	}

	if err != nil {
		if m.lo != nil {
			m.lo.Warn("translation failed, falling back to original", "provider", cfg.Provider, "error", err)
		}
		return fallback
	}

	restored := restoreTokens(resp.TranslatedText, tokens)
	if strings.TrimSpace(restored) == "" {
		return fallback
	}

	detected := NormalizeLang(resp.DetectedLang)
	// If the message is already in the recipient's target language, don't mark as translated.
	if detected != "" && detected == targetLang {
		res := TranslateResult{
			MessageUUID:      req.MessageUUID,
			TranslatedText:   req.Text,
			DetectedLang:     detected,
			DetectedLangName: LanguageName(detected),
			TargetLang:       targetLang,
			Translated:       false,
			Provider:         cfg.Provider,
		}
		m.setCached(ctx, cacheKey, res, cfg.CacheTTLSeconds)
		return res
	}

	res := TranslateResult{
		MessageUUID:      req.MessageUUID,
		TranslatedText:   restored,
		DetectedLang:     detected,
		DetectedLangName: LanguageName(detected),
		TargetLang:       targetLang,
		Translated:       true,
		Provider:         cfg.Provider,
	}
	m.setCached(ctx, cacheKey, res, cfg.CacheTTLSeconds)
	return res
}

func buildCacheKey(provider, targetLang, contentType, text string) string {
	sum := sha256.Sum256([]byte(contentType + ":" + text))
	return fmt.Sprintf("ld:tr:%s:%s:%s", provider, targetLang, hex.EncodeToString(sum[:]))
}

func (m *Manager) getCached(ctx context.Context, key string) (TranslateResult, bool) {
	if m.redis == nil {
		return TranslateResult{}, false
	}
	val, err := m.redis.Get(ctx, key).Result()
	if err != nil {
		return TranslateResult{}, false
	}
	var res TranslateResult
	if err := json.Unmarshal([]byte(val), &res); err != nil {
		return TranslateResult{}, false
	}
	return res, true
}

func (m *Manager) setCached(ctx context.Context, key string, res TranslateResult, ttlSeconds int) {
	if m.redis == nil {
		return
	}
	ttl := defaultCacheTTL
	if ttlSeconds > 0 {
		ttl = time.Duration(ttlSeconds) * time.Second
	}
	b, err := json.Marshal(res)
	if err != nil {
		return
	}
	_ = m.redis.Set(ctx, key, b, ttl).Err()
}
