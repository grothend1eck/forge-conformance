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

func TestIsRemoteBranchExist(t *testing.T) {

	testdata := []struct {
		name           string
		spec           Spec
		expectedResult bool
	}{
		{
			name: "Existing branch",
			spec: Spec{
				Owner:        "olblak",
				Repository:   "updatecli",
				SourceBranch: "main",
				TargetBranch: "main",
			},
			expectedResult: true,
		},
		{
			name: "Existing branch",
			spec: Spec{
				Owner:        "olblak",
				Repository:   "updatecli",
				SourceBranch: "donotexist",
				TargetBranch: "donotexist",
			},
			expectedResult: false,
		},
	}

	for _, td := range testdata {
		t.Run(td.name, func(t *testing.T) {
			gitlab, err := New(td.spec, nil)
			if err != nil {
				t.Fatalf("failed to create Gitlab instance: %v", err)
			}

			gotResult, err := gitlab.remoteBranchesExist(t.Context())
			require.NoError(t, err)

			require.Equal(t, td.expectedResult, gotResult)

		})
	}
}
func TestFindExistingMR_Table(t *testing.T) {
	testdata := []struct {
		name string
		spec Spec
	}{
		{
			name: "NoMergeRequest",
			spec: Spec{
				Owner:        "olblak",
				Repository:   "updatecli",
				SourceBranch: "donotexist",
				TargetBranch: "donotexist",
			},
		},
		{
			name: "NoOpenedMergeRequestBetweenMainBranches",
			spec: Spec{
				Owner:        "olblak",
				Repository:   "updatecli",
				SourceBranch: "main",
				TargetBranch: "main",
			},
		},
	}

	for _, td := range testdata {
		tc := td
		t.Run(tc.name, func(t *testing.T) {
			gitlab, err := New(tc.spec, nil)
			if err != nil {
				t.Fatalf("failed to create Gitlab instance: %v", err)
			}

			mr, err := gitlab.findExistingMR(t.Context())
			require.NoError(t, err)
			require.Nil(t, mr)
		})
	}
}
