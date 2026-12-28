package changelog

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/updatecli/updatecli/pkg/plugins/utils/version"
)

func FuzzReleaseRange(f *testing.F) {
	f.Attr("capability", "forge/release-notes")
	f.Add([]byte{9, 10, 8, 11}, byte(8), byte(10))
	f.Add([]byte{1, 0, 1}, byte(0), byte(2))
	f.Add([]byte{}, byte(9), byte(10))
	f.Add([]byte{1, 3}, byte(2), byte(2))
	f.Add([]byte{9}, byte(10), byte(8))
	f.Fuzz(func(t *testing.T, history []byte, from, to byte) {
		// Both endpoints exist. The remaining releases can arrive in any order.
		tag := func(v byte) string { return fmt.Sprintf("v1.%d.0", v) }
		tags := []string{tag(from), "nightly"}
		if from != to {
			tags = append(tags, tag(to))
		}
		var seen [256]bool
		seen[from], seen[to] = true, true
		for _, v := range history {
			if !seen[v] {
				tags = append(tags, tag(v))
				seen[v] = true
			}
		}
		var want []string
		if from >= to {
			want = []string{tag(from)}
		}
		for v := to; v > from; v-- {
			if seen[v] {
				want = append(want, tag(v))
			}
		}
		got := SelectReleases(tags, func(s string) string { return s }, version.Filter{Kind: "semver"}, tag(from), tag(to))
		assert.Equal(t, want, got)
	})
}

// TestSelectReleasesDefaultKind covers the detection of semantic versions when
// no version filter is set, on tags listed in publication order.
func TestSelectReleasesDefaultKind(t *testing.T) {
	tests := []struct {
		name      string
		published []string
		from      string
		to        string
		want      []string
	}{
		{
			name:      "partial versions are compared as semver",
			published: []string{"v1.9", "v1.10", "v1.8"},
			from:      "v1.8",
			to:        "v1.10",
			want:      []string{"v1.10", "v1.9"},
		},
		{
			name:      "major only versions are compared as semver",
			published: []string{"v2", "v3", "v1"},
			from:      "v1",
			to:        "v3",
			want:      []string{"v3", "v2"},
		},
		{
			name:      "partial versions without v prefix",
			published: []string{"1.9", "1.10", "1.8"},
			from:      "1.8",
			to:        "1.10",
			want:      []string{"1.10", "1.9"},
		},
		{
			name:      "full versions are compared as semver",
			published: []string{"v1.9.0", "v1.10.0", "v1.8.0"},
			from:      "v1.8.0",
			to:        "v1.10.0",
			want:      []string{"v1.10.0", "v1.9.0"},
		},
		{
			// Lenient semver parsing would read these as 2026.0.0 with a pre-release.
			name:      "date tags keep the publication order",
			published: []string{"2026-03-01", "2026-01-15", "2026-02-01", "2026-01-01"},
			from:      "2026-01-01",
			to:        "2026-03-01",
			want:      []string{"2026-03-01", "2026-01-15", "2026-02-01"},
		},
		{
			name:      "other tags keep the publication order",
			published: []string{"release-c", "release-a", "release-b"},
			from:      "release-b",
			to:        "release-c",
			want:      []string{"release-c", "release-a"},
		},
	}

	for _, tt := range tests {
		for _, kind := range []string{"", version.LATESTVERSIONKIND} {
			t.Run(tt.name+"/"+kind, func(t *testing.T) {
				got := SelectReleases(tt.published, func(s string) string { return s }, version.Filter{Kind: kind}, tt.from, tt.to)
				assert.Equal(t, tt.want, got)
			})
		}
	}
}

func TestLooksLikeSemver(t *testing.T) {
	for _, v := range []string{"1", "v1", "1.2", "v1.2", "1.2.3", "v1.2.3", "v1.2.3-rc.1", "1.2.3+build"} {
		assert.True(t, looksLikeSemver(v), v)
	}
	for _, v := range []string{"", "2026-01-02", "release-1.2.3", "v1.2.3.4", "1.2-rc1", "latest"} {
		assert.False(t, looksLikeSemver(v), v)
	}
}
