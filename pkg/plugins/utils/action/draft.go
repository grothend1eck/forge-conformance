package action

import "strings"

// DraftPrefixes lists the title markers recognized by a forge.
type DraftPrefixes []string

// Match keeps the spelling used by the author.
func (prefixes DraftPrefixes) Match(title string) string {
	for _, prefix := range prefixes {
		if len(title) >= len(prefix) && strings.EqualFold(title[:len(prefix)], prefix) {
			return title[:len(prefix)]
		}
	}
	return ""
}

// Title updates an existing request without marking a draft ready.
func (prefixes DraftPrefixes) Title(current, requested string, draft bool) string {
	prefix := prefixes.Match(current)
	if prefix == "" {
		if draft {
			// Only the server knows which marker keeps this a draft.
			return current
		}
		return requested
	}
	if requested == "" {
		return current
	}
	if marker := prefixes.Match(requested); marker != "" {
		return prefix + requested[len(marker):]
	}
	return prefix + " " + requested
}
