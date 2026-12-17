package stringutil

import (
	"slices"
	"strings"
)

// DedupAndExcludePlusVariants returns a deduplicated []string excluding empty
// values and every address that matches one of the excluded addresses, either
// exactly or as a plus-addressed variant of it.
func DedupAndExcludePlusVariants(list []string, excludeAddresses ...string) []string {
	exclude := make(map[string]struct{}, len(excludeAddresses))
	for _, addr := range excludeAddresses {
		if addr != "" {
			exclude[strings.ToLower(addr)] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(list))
	cleaned := make([]string, 0, len(list))
	for _, s := range list {
		if s == "" {
			continue
		}
		if _, skip := exclude[strings.ToLower(RemoveConvPlusAddress(s))]; skip {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			cleaned = append(cleaned, s)
		}
	}
	return cleaned
}

// ExtractAddress removes and returns the first entry of the list that matches
// the given address, comparing case-insensitively after stripping plus
// addressing. rest holds the remaining entries in order; ok is false when no
// entry matches.
func ExtractAddress(list []string, address string) (found string, rest []string, ok bool) {
	for i, entry := range list {
		if strings.EqualFold(RemoveConvPlusAddress(entry), RemoveConvPlusAddress(address)) {
			rest = append(append([]string{}, list[:i]...), list[i+1:]...)
			return entry, rest, true
		}
	}
	return "", list, false
}

// ComputeRecipients computes new recipients using last message's recipients and direction.
func ComputeRecipients(
	from, to, cc, bcc []string,
	contactEmail, inboxEmail, inboxReplyTo string,
	lastMessageIncoming bool,
) (finalTo, finalCC, finalBCC []string) {
	if lastMessageIncoming {
		if len(from) > 0 {
			finalTo = from
		} else if contactEmail != "" {
			finalTo = []string{contactEmail}
		}
	} else {
		if len(to) > 0 {
			finalTo = to
		} else if contactEmail != "" {
			finalTo = []string{contactEmail}
		}
	}

	finalCC = append([]string{}, cc...)

	if lastMessageIncoming {
		if len(to) > 0 {
			finalCC = append(finalCC, to...)
		}
		if contactEmail != "" && !slices.Contains(finalTo, contactEmail) && !slices.Contains(finalCC, contactEmail) {
			finalCC = append(finalCC, contactEmail)
		}
	} else if contactEmail != "" && !slices.Contains(finalTo, contactEmail) && !slices.Contains(finalCC, contactEmail) {
		// The last outgoing message may have gone to someone else entirely; automated
		// replies and CSAT surveys must still reach the conversation contact.
		finalTo = append(finalTo, contactEmail)
	}

	finalTo = DedupAndExcludePlusVariants(finalTo, inboxEmail, inboxReplyTo)
	finalCC = DedupAndExcludePlusVariants(finalCC, inboxEmail, inboxReplyTo)
	// BCC is one-time only, user is supposed to add it manually.
	finalBCC = []string{}

	return
}
