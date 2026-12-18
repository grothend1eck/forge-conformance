// Package forge provides shared checks for forge plugins.
package forge

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// FuzzDraftTitle checks forges that mark drafts with a case-insensitive prefix.
// The server may also flag a draft whose prefix the plugin doesn't know.
func FuzzDraftTitle(f *testing.F, prefixes []string, edit func(current, requested string, draft bool) string) {
	require.NotEmpty(f, prefixes)
	f.Add("old", "new", false)
	f.Add("Draft: old", "new", true)
	var patterns []string
	for _, prefix := range prefixes {
		patterns = append(patterns, regexp.QuoteMeta(prefix))
		current := prefix + " old"
		f.Add(current, "new", false)
		f.Add(current, "new", true)
		f.Add(strings.ToLower(current), "new", true)
		f.Add(current, prefix+" custom title", true)
		f.Add(current, "", true)
	}

	marker := regexp.MustCompile(`(?i)^(` + strings.Join(patterns, "|") + `)`)
	f.Fuzz(func(t *testing.T, current, requested string, draft bool) {
		got := edit(current, requested, draft)
		prefix := marker.FindString(current)
		switch {
		case marker.MatchString(requested), !draft && prefix == "":
			require.Equal(t, requested, got)
		case prefix != "" && requested != "":
			require.Equal(t, prefix+" "+requested, got)
		default:
			require.Equal(t, current, got)
		}
		require.Equal(t, got, edit(got, requested, draft))
	})
}
