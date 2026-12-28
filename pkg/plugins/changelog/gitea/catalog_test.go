package gitea

import (
	"errors"
	"testing"

	"github.com/drone/go-scm/scm"
	"github.com/stretchr/testify/require"
)

func FuzzReleaseCache(f *testing.F) {
	f.Attr("capability", "forge/release-notes")
	f.Add("v2.0.0", "2.0.0", false)
	f.Add("v2.0.0", "v3.0.0", false)
	f.Add("v2.0.0", "v3.0.0", true)
	f.Add("3.0.0", "v3.0.0", false)
	f.Add("v3.0.0", "v3.0.0", false)
	f.Add("v2.0.0", "", false)
	f.Fuzz(func(t *testing.T, first, next string, failRefresh bool) {
		resetCatalog(t)
		calls := 0
		fetch := func() ([]*scm.Release, error) {
			calls++
			if failRefresh && calls > 1 {
				return nil, errors.New("refresh failed")
			}
			return []*scm.Release{{Tag: "v3.0.0", Draft: true}, {Tag: "v2.0.0"}}, nil
		}

		for range 3 {
			for _, tag := range []string{first, next} {
				got, err := publishedReleases("project", tag, fetch)
				require.NoError(t, err)
				require.Len(t, got, 1)
				require.Equal(t, "v2.0.0", got[0].Tag)
			}
		}

		// Only a new missing tag should refresh the list, once even on failure.
		want := 1
		if next != first && next != "" && next != "v2.0.0" && next != "2.0.0" {
			want++
		}
		require.Equal(t, want, calls, "release list fetches")
	})
}
