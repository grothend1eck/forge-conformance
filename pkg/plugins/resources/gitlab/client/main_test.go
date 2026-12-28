package client

import (
	"testing"

	"github.com/stretchr/testify/require"
	gitlab "gitlab.com/gitlab-org/api/client-go"
)

func TestDefaultURL(t *testing.T) {
	for _, url := range []string{"", "gitlab.com"} {
		c, err := New(Spec{URL: url})
		require.NoError(t, err)
		require.Equal(t, "https://gitlab.com/api/v4/", (*gitlab.Client)(c).BaseURL().String())
	}
}
