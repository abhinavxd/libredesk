// Package stringutil provides string utility functions.
package stringutil

import (
	"crypto/rand"
	"fmt"
	"net/mail"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/inbucket/html2text"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
	"golang.org/x/text/unicode/norm"
)

const (
	PasswordDummy = "•"
)

var (
	regexpUnsafeFileChars = regexp.MustCompile(`[\x00-\x1f\x7f\x{80}-\x{9f}]+`)
	regexpSpaces          = regexp.MustCompile(`[\s]+`)
	uuidV4Regex           = regexp.MustCompile(`[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-4[a-fA-F0-9]{3}-[89abAB][a-fA-F0-9]{3}-[a-fA-F0-9]{12}`)
	regexpRefNumber       = regexp.MustCompile(`#(\d+)`)
	regexpSlugChars       = regexp.MustCompile(`[^a-z0-9\-_]+`)
	regexpHyphens         = regexp.MustCompile(`-+`)
	regexpConvUUID        = regexp.MustCompile(`(?i)\+conv-[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[a-f0-9]{4}-[a-f0-9]{12}@`)

	// Italy, San Marino, Côte d'Ivoire and Congo keep the leading 0 in international numbers.
	trunkZeroKeptDialCodes = map[string]bool{"39": true, "378": true, "225": true, "242": true}

	// markdownRenderer escapes raw HTML in the input and writes images as their alt text. Single newlines render as <br>.
	markdownRenderer = goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithRendererOptions(html.WithHardWraps(), renderer.WithNodeRenderers(util.Prioritized(imageAltRenderer{}, 100 /** priority **/))),
	)
)

// imageAltRenderer writes only the alt text of an image, because loading an image URL written by a model can send customer data to another server.
type imageAltRenderer struct{}

func (imageAltRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindImage, func(util.BufWriter, []byte, ast.Node, bool) (ast.WalkStatus, error) {
		return ast.WalkContinue, nil
	})
}

// NormalizeWhatsAppPhone strips formatting to the bare digit string Meta uses as the wa_id.
func NormalizeWhatsAppPhone(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// WhatsAppPhoneForDialCode returns the Meta wa_id digits and whether an explicit international number matches the selected country.
func WhatsAppPhoneForDialCode(phone, dialCode string) (string, bool) {
	trimmed := strings.TrimSpace(phone)
	digits := NormalizeWhatsAppPhone(trimmed)
	isInternational := strings.HasPrefix(trimmed, "+") || strings.HasPrefix(digits, "00")
	digits = strings.TrimPrefix(digits, "00")
	if dialCode == "" {
		return "", false
	}
	if digits == "" {
		return "", true
	}
	national := digits
	if isInternational {
		if !strings.HasPrefix(digits, dialCode) {
			return "", false
		}
		national = strings.TrimPrefix(digits, dialCode)
	}
	if !trunkZeroKeptDialCodes[dialCode] {
		national = strings.TrimPrefix(national, "0")
	}
	if national == "" {
		return "", true
	}
	return dialCode + national, true
}

// SanitizeUTF8 removes NUL bytes and replaces invalid UTF-8 byte sequences with the Unicode replacement character.
func SanitizeUTF8(s string) string {
	if s == "" {
		return s
	}
	s = strings.ReplaceAll(s, "\x00", "")
	return strings.ToValidUTF8(s, "�")
}

func TruncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}

func TruncateRunes(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(s) <= limit {
		return s
	}
	for i := range s {
		if limit == 0 {
			prefix := s[:i]
			if !utf8.ValidString(prefix) {
				return string([]rune(prefix))
			}
			// Avoid retaining the original string's backing storage.
			return strings.Clone(prefix)
		}
		limit--
	}
	return s
}

// GenerateSlug generates a URL-friendly slug from a title; a script with no ASCII form falls back to a random slug.
func GenerateSlug(title string) string {
	slug := strings.ToLower(strings.TrimSpace(foldAccents(title)))
	slug = regexpSpaces.ReplaceAllString(slug, "-")
	slug = regexpSlugChars.ReplaceAllString(slug, "")
	slug = regexpHyphens.ReplaceAllString(slug, "-")
	slug = strings.Trim(slug, "-")

	if slug == "" {
		randomSlug, err := RandomAlphanumeric(12)
		if err != nil {
			slug = "untitled"
		} else {
			slug = strings.ToLower(randomSlug)
		}
	}

	return slug
}

// HTML2Text converts HTML to plain text, dropping link URLs.
func HTML2Text(html string) string {
	return htmlToText(html, html2text.Options{TextOnly: true}, true /* stripBold */)
}

// Markdown2HTML converts markdown to HTML, falling back to the input on error.
func Markdown2HTML(md string) string {
	var b strings.Builder
	if err := markdownRenderer.Convert([]byte(md), &b); err != nil {
		return md
	}
	return b.String()
}

// SanitizeFilename removes control characters and path separators, preserving Unicode.
func SanitizeFilename(fName string) string {
	name := strings.TrimSpace(SanitizeUTF8(fName))
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = regexpSpaces.ReplaceAllString(name, "-")
	name = regexpUnsafeFileChars.ReplaceAllString(name, "")
	if name == "" || name == "." || name == ".." || name == "/" {
		return "attachment"
	}
	return name
}

// RandomAlphanumeric generates a random alphanumeric string of length n.
func RandomAlphanumeric(n int) (string, error) {
	const dictionary = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

	bytes := make([]byte, n)

	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}

	for k, v := range bytes {
		bytes[k] = dictionary[v%byte(len(dictionary))]
	}

	return string(bytes), nil
}

// RandomNumeric generates a random numeric string of length n.
func RandomNumeric(n int) (string, error) {
	const dictionary = "0123456789"

	bytes := make([]byte, n)

	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}

	for k, v := range bytes {
		bytes[k] = dictionary[v%byte(len(dictionary))]
	}

	return string(bytes), nil
}

// RemoveEmpty removes empty strings from a slice of strings.
func RemoveEmpty(s []string) []string {
	var r []string
	for _, str := range s {
		if str != "" {
			r = append(r, str)
		}
	}
	return r
}

// NormalizeMessageID strips surrounding whitespace and the optional angle brackets from an RFC 5322 Message-ID, and rejects values containing line breaks (which would produce malformed In-Reply-To/References headers). source_id is stored unbracketed; BuildEmailThreadingHeaders re-adds the brackets when composing them.
func NormalizeMessageID(id string) string {
	id = strings.Trim(strings.TrimSpace(id), "<>")
	if strings.ContainsAny(id, "\r\n") {
		return ""
	}
	return id
}

// GenerateEmailMessageID generates an RFC-compliant Message-ID for an email without angle brackets.
func GenerateEmailMessageID(uuid string, fromAddress string) (string, error) {
	if uuid == "" {
		return "", fmt.Errorf("uuid cannot be empty")
	}

	// Parse from address
	addr, err := mail.ParseAddress(fromAddress)
	if err != nil {
		return "", fmt.Errorf("invalid from address: %w", err)
	}

	// Extract domain with validation
	parts := strings.Split(addr.Address, "@")
	if len(parts) != 2 || parts[1] == "" {
		return "", fmt.Errorf("invalid domain in from address")
	}
	domain := parts[1]

	// Random component
	randomStr, err := RandomAlphanumeric(11)
	if err != nil {
		return "", fmt.Errorf("failed to generate random string: %w", err)
	}

	return fmt.Sprintf("%s-%d-%s@%s",
		uuid,
		time.Now().UnixNano(),
		randomStr,
		domain,
	), nil
}

// RemoveItemByValue removes all instances of a value from a slice of strings.
func RemoveItemByValue(slice []string, value string) []string {
	result := []string{}
	for _, v := range slice {
		if v != value {
			result = append(result, v)
		}
	}
	return result
}

// FormatDuration formats a duration as a string.
func FormatDuration(d time.Duration, includeSeconds bool) string {
	d = d.Round(time.Second)
	h := int64(d.Hours())
	d -= time.Duration(h) * time.Hour
	m := int64(d.Minutes())
	d -= time.Duration(m) * time.Minute
	s := int64(d.Seconds())

	var parts []string
	if h > 0 {
		parts = append(parts, fmt.Sprintf("%d hours", h))
	}
	if m >= 0 {
		parts = append(parts, fmt.Sprintf("%d minutes", m))
	}
	if s > 0 && includeSeconds {
		parts = append(parts, fmt.Sprintf("%d seconds", s))
	}
	return strings.Join(parts, " ")
}

// ValidEmail returns true if it's a valid email else return false.
func ValidEmail(email string) bool {
	addr, err := mail.ParseAddress(email)
	if err != nil {
		return false
	}
	return addr.Name == "" && addr.Address == email
}

// ExtractEmail extracts the email address from a string.
// E.g. "Name <john@example.com>" -> "john@example.com", "john@example.com" -> "john@example.com".
func ExtractEmail(s string) (string, error) {
	addr, err := mail.ParseAddress(s)
	if err != nil {
		return "", err
	}
	return addr.Address, nil
}

// DedupAndExcludeString returns a deduplicated []string excluding empty and a specific value.
func DedupAndExcludeString(list []string, exclude string) []string {
	seen := make(map[string]struct{}, len(list))
	cleaned := make([]string, 0, len(list))
	for _, s := range list {
		if s == "" || s == exclude {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			cleaned = append(cleaned, s)
		}
	}
	return cleaned
}

// DedupAndExcludePlusVariants keeps valid addresses once, matching exclusions across case and conversation tags.
func DedupAndExcludePlusVariants(list []string, excludeAddresses ...string) []string {
	seen := make(map[string]struct{}, len(excludeAddresses))
	for _, value := range excludeAddresses {
		if address, err := ExtractEmail(value); err == nil {
			seen[recipientAddressKey(address)] = struct{}{}
		}
	}

	var cleaned []string
	for _, value := range list {
		address, err := ExtractEmail(value)
		if err != nil {
			continue
		}
		key := recipientAddressKey(address)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		cleaned = append(cleaned, address)
	}
	return cleaned
}

// ComputeRecipients uses the sender of incoming mail or the To of outgoing mail, carrying the remaining recipients in CC.
func ComputeRecipients(from, to, cc []string, contactEmail string, lastMessageIncoming bool, inboxAddresses ...string) (finalTo, finalCC []string) {
	finalTo = to
	finalCC = cc
	if lastMessageIncoming {
		finalTo = from
		finalCC = append(slices.Clone(cc), to...)
	}
	finalTo = DedupAndExcludePlusVariants(finalTo, inboxAddresses...)
	contact := DedupAndExcludePlusVariants([]string{contactEmail}, inboxAddresses...)
	if len(finalTo) == 0 {
		finalTo = contact
	}
	finalCC = DedupAndExcludePlusVariants(finalCC, append(slices.Clone(inboxAddresses), finalTo...)...)

	if len(contact) > 0 {
		key := recipientAddressKey(contact[0])
		matchesContact := func(address string) bool { return recipientAddressKey(address) == key }
		if !slices.ContainsFunc(finalTo, matchesContact) && !slices.ContainsFunc(finalCC, matchesContact) {
			if lastMessageIncoming {
				finalCC = append(finalCC, contact[0])
			} else {
				finalTo = append(finalTo, contact[0])
			}
		}
	}
	return finalTo, finalCC
}

// ExtractConvUUID extracts the conversation UUID from a plus-addressed email.
// e.g., support+conv-abc12345-1234-4123-1234-123456789abc@domain.com -> abc12345-1234-4123-1234-123456789abc
// Returns empty string if no valid UUIDv4 found.
func ExtractConvUUID(email string) string {
	match := regexpConvUUID.FindString(email)
	if match == "" {
		return ""
	}
	// match is "+conv-{uuid}@", extract just the UUID (skip "+conv-" prefix and "@" suffix)
	return match[6 : len(match)-1]
}

// RemoveConvPlusAddress strips the +conv-{uuid} tag, e.g. support+conv-{uuid}@domain.com -> support@domain.com.
func RemoveConvPlusAddress(email string) string {
	return regexpConvUUID.ReplaceAllString(email, "@")
}

// ExtractUUID finds and returns the first valid UUID v4 in the given text.
// Returns empty string if no valid UUID is found.
func ExtractUUID(text string) string {
	return uuidV4Regex.FindString(text)
}

// ExtractReferenceNumber extracts the last reference number from a subject line.
// For example, "RE: Test - #392" returns "392".
// If multiple numbers exist (e.g., "Order #123 - #392"), returns the last one ("392").
func ExtractReferenceNumber(subject string) string {
	matches := regexpRefNumber.FindAllStringSubmatch(subject, -1)
	if len(matches) > 0 {
		// Return the last match's captured group.
		lastMatch := matches[len(matches)-1]
		if len(lastMatch) >= 2 {
			return lastMatch[1]
		}
	}
	return ""
}

// SplitName splits a full name; the first word is the first name, the rest is the last name.
func SplitName(name string) (string, string) {
	fields := strings.Fields(name)
	if len(fields) == 0 {
		return "", ""
	}
	if len(fields) == 1 {
		return fields[0], ""
	}
	return fields[0], strings.Join(fields[1:], " ")
}

// CapitalizeFirst uppercases the first letter of s and leaves the rest unchanged.
func CapitalizeFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

func htmlToText(content string, opts html2text.Options, stripBold bool) string {
	doc, err := parseHTML(content)
	if err != nil {
		return ""
	}
	if stripBold {
		stripInlineBold(doc)
	}
	out, err := html2text.FromHTMLNode(doc, opts)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func foldAccents(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return norm.NFC.String(b.String())
}

func recipientAddressKey(address string) string {
	return strings.ToLower(RemoveConvPlusAddress(address))
}
