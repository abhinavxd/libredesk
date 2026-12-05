package audience

import (
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// maxKeywordMessage is the longest message still read as a keyword: "STOP" or "baja, gracias"
// are, a whole paragraph that mentions stop is not.
const maxKeywordMessage = 40

// normalizeKeyword folds case and accents and drops punctuation and surrounding spaces, so
// "¡Baja!" matches "BAJA".
func normalizeKeyword(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	folded, _, err := transform.String(t, s)
	if err != nil {
		folded = s
	}
	var b strings.Builder
	space := false
	for _, r := range strings.ToUpper(folded) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		default:
			space = true
		}
	}
	return b.String()
}

// keywordSet is a normalized list of keywords.
type keywordSet map[string]struct{}

func newKeywordSet(words []string) keywordSet {
	set := keywordSet{}
	for _, w := range words {
		if n := normalizeKeyword(w); n != "" {
			set[n] = struct{}{}
		}
	}
	return set
}

// MatchKeyword returns the consent a message asks for when the whole message is one of the
// opt-out or opt-in keywords, and "" otherwise. Opt-out wins when a word is in both lists.
func MatchKeyword(text string, optOut, optIn []string) string {
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > maxKeywordMessage {
		return ""
	}
	n := normalizeKeyword(text)
	if n == "" {
		return ""
	}
	if _, ok := newKeywordSet(optOut)[n]; ok {
		return "revoked"
	}
	if _, ok := newKeywordSet(optIn)[n]; ok {
		return "granted"
	}
	return ""
}

// CleanKeywords trims, drops empty and duplicate keywords and keeps at most 50.
func CleanKeywords(words []string) []string {
	out := make([]string, 0, len(words))
	seen := map[string]bool{}
	for _, w := range words {
		w = strings.TrimSpace(w)
		n := normalizeKeyword(w)
		if n == "" || seen[n] || len(w) > 50 {
			continue
		}
		seen[n] = true
		out = append(out, w)
		if len(out) == 50 {
			break
		}
	}
	return out
}
