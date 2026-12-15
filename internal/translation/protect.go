package translation

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	// Order matters: fenced code blocks and HTML pre/code before inline code, URLs, and mentions.
	fencedCodeRe = regexp.MustCompile("(?s)```[\\s\\S]*?```")
	htmlPreRe    = regexp.MustCompile(`(?is)<pre\b[^>]*>.*?</pre>`)
	htmlCodeRe   = regexp.MustCompile(`(?is)<code\b[^>]*>.*?</code>`)
	inlineCodeRe = regexp.MustCompile("`[^`\\n]+`")
	urlRe        = regexp.MustCompile(`https?://[^\s<>"'\)]+`)
	mentionRe    = regexp.MustCompile(`(?:^|\s)(@[A-Za-z0-9_.-]+)`)
)

// protectTokens replaces code blocks, inline code, URLs, and @mentions with indexed
// placeholders so translation providers do not alter or translate them.
func protectTokens(text string) (string, map[string]string) {
	tokens := make(map[string]string)
	counter := 0

	replace := func(match string) string {
		key := fmt.Sprintf("[[LD_TOK_%d]]", counter)
		counter++
		tokens[key] = match
		return key
	}

	out := fencedCodeRe.ReplaceAllStringFunc(text, replace)
	out = htmlPreRe.ReplaceAllStringFunc(out, replace)
	out = htmlCodeRe.ReplaceAllStringFunc(out, replace)
	out = inlineCodeRe.ReplaceAllStringFunc(out, replace)
	out = urlRe.ReplaceAllStringFunc(out, replace)

	out = mentionRe.ReplaceAllStringFunc(out, func(m string) string {
		idx := strings.IndexByte(m, '@')
		if idx < 0 {
			return m
		}
		prefix := m[:idx]
		mention := m[idx:]
		return prefix + replace(mention)
	})

	return out, tokens
}

// restoreTokens puts the original protected tokens back into the translated string.
func restoreTokens(text string, tokens map[string]string) string {
	if len(tokens) == 0 {
		return text
	}
	out := text
	for k, v := range tokens {
		out = strings.ReplaceAll(out, k, v)
	}
	return out
}
