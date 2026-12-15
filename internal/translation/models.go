package translation

// Supported translation providers.
const (
	ProviderNone           = "none"
	ProviderLLM            = "llm"
	ProviderDeepL          = "deepl"
	ProviderGoogle         = "google"
	ProviderLibreTranslate = "libretranslate"
)

// TranslateRequest describes a single message translation request.
type TranslateRequest struct {
	MessageUUID string `json:"message_uuid,omitempty"`
	Text        string `json:"text"`
	ContentType string `json:"content_type,omitempty"` // "text" or "html"
	TargetLang  string `json:"target_lang"`
	SourceLang  string `json:"source_lang,omitempty"` // optional, auto-detect if empty
}

// TranslateResult contains the translated text and metadata, or falls back to original on error.
type TranslateResult struct {
	MessageUUID      string `json:"message_uuid,omitempty"`
	TranslatedText   string `json:"translated_text"`
	DetectedLang     string `json:"detected_language,omitempty"`
	DetectedLangName string `json:"detected_language_name,omitempty"`
	TargetLang       string `json:"target_language"`
	Translated       bool   `json:"translated"`
	Cached           bool   `json:"cached,omitempty"`
	Provider         string `json:"provider,omitempty"`
}

// Config holds translation provider settings.
type Config struct {
	Enabled         bool   `json:"enabled"`
	Provider        string `json:"provider"`
	APIKey          string `json:"api_key"`
	Endpoint        string `json:"endpoint"`
	Model           string `json:"model"`
	CacheTTLSeconds int    `json:"cache_ttl_seconds,omitempty"`
}
