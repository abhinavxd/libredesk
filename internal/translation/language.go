package translation

import "strings"

var languageNames = map[string]string{
	"ar": "Arabic",
	"bn": "Bengali",
	"bg": "Bulgarian",
	"ca": "Catalan",
	"cs": "Czech",
	"da": "Danish",
	"de": "German",
	"el": "Greek",
	"en": "English",
	"es": "Spanish",
	"et": "Estonian",
	"fa": "Persian",
	"fi": "Finnish",
	"fr": "French",
	"he": "Hebrew",
	"hi": "Hindi",
	"hr": "Croatian",
	"hu": "Hungarian",
	"id": "Indonesian",
	"it": "Italian",
	"ja": "Japanese",
	"ko": "Korean",
	"lt": "Lithuanian",
	"lv": "Latvian",
	"ms": "Malay",
	"nb": "Norwegian",
	"nl": "Dutch",
	"no": "Norwegian",
	"pl": "Polish",
	"pt": "Portuguese",
	"ro": "Romanian",
	"ru": "Russian",
	"sk": "Slovak",
	"sl": "Slovenian",
	"sr": "Serbian",
	"sv": "Swedish",
	"ta": "Tamil",
	"te": "Telugu",
	"th": "Thai",
	"tr": "Turkish",
	"uk": "Ukrainian",
	"ur": "Urdu",
	"vi": "Vietnamese",
	"zh": "Chinese",
}

// NormalizeLang normalizes a BCP-47 / ISO language tag (e.g., "en-US" -> "en").
func NormalizeLang(code string) string {
	code = strings.TrimSpace(strings.ToLower(code))
	if code == "" || code == "auto" {
		return ""
	}
	code = strings.ReplaceAll(code, "_", "-")
	if idx := strings.IndexByte(code, '-'); idx > 0 {
		code = code[:idx]
	}
	return code
}

// LanguageName returns a human-readable English name for an ISO 639-1 language code.
func LanguageName(code string) string {
	norm := NormalizeLang(code)
	if norm == "" {
		return ""
	}
	if name, ok := languageNames[norm]; ok {
		return name
	}
	return strings.ToUpper(norm)
}
