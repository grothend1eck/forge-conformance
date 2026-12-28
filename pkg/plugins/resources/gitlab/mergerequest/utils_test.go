package mergerequest

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/acceptance/forge"
	gitlab "gitlab.com/gitlab-org/api/client-go"
)

func FuzzDraftTitle(f *testing.F) {
	forge.FuzzDraftTitle(f, []string{"Draft:", "[Draft]", "(Draft)"}, draftTitlePrefixes.Title)
}

func TestRetryMerge(t *testing.T) {
	for status, want := range map[int]bool{
		200: false, 403: false, 405: true, 409: false, 422: true,
		429: true, 500: true, 503: true,
	} {
		retry, err := retryMerge(t.Context(), &http.Response{StatusCode: status}, nil)
		require.NoError(t, err)
		require.Equal(t, want, retry, "HTTP %d", status)
	}
}

func TestSourceBranchMissing(t *testing.T) {
	const missing = `{"message":{"source_branch":["does not exist"]}}`
	for _, tt := range []struct {
		status int
		body   string
		want   bool
	}{
		{400, missing, true},
		{400, `{"message":{"target_branch":["does not exist"]}}`, false},
		{400, `{"message":{"source_branch":["does not exist"],"title":["is empty"]}}`, false},
		{400, `{"message":"invalid branch"}`, false},
		{500, missing, false},
	} {
		err := &gitlab.ErrorResponse{Response: &http.Response{StatusCode: tt.status}, Body: []byte(tt.body)}
		require.Equal(t, tt.want, sourceBranchMissing(err), "%d %s", tt.status, tt.body)
	}
	require.False(t, sourceBranchMissing(context.DeadlineExceeded))
}
