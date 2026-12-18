package pullrequest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	giteasdk "gitea.dev/sdk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/pkg/core/reports"
)

func TestCreateActionExistingPullRequestAutoMerge(t *testing.T) {
	testData := []struct {
		name          string
		requestStatus int
	}{
		{
			name:          "Reviewer request succeeds",
			requestStatus: http.StatusCreated,
		},
		{
			name:          "Reviewer request fails",
			requestStatus: http.StatusForbidden,
		},
	}

	for _, tt := range testData {
		t.Run(tt.name, func(t *testing.T) {
			fake := cleanServer{
				headRepoID: testRepoID,
				listedSha:  []string{"abc"},
				branchSha:  "abc",
			}

			var calls []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/v1/version":
					_, _ = w.Write([]byte(`{"version":"1.24.0"}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/v1/settings/api":
					_, _ = w.Write([]byte(`{"max_response_items":50}`))
				case r.Method == http.MethodGet && r.URL.Path == fmt.Sprintf("/api/v1/repos/updatecli/updatecli/pulls/%d/reviews", testPRIndex):
					w.Header().Set("X-Total-Count", "0")
					_, _ = w.Write([]byte(`[]`))
				case r.Method == http.MethodPost && r.URL.Path == fmt.Sprintf("/api/v1/repos/updatecli/updatecli/pulls/%d/requested_reviewers", testPRIndex):
					calls = append(calls, "reviewers")
					w.WriteHeader(tt.requestStatus)
				case r.Method == http.MethodPost && r.URL.Path == fmt.Sprintf("/api/v1/repos/updatecli/updatecli/pulls/%d/merge", testPRIndex):
					calls = append(calls, "merge")
					w.WriteHeader(http.StatusOK)
				default:
					if r.Method == http.MethodPatch {
						calls = append(calls, r.Method)
					}
					fake.handler(w, r)
				}
			}))
			defer server.Close()

			client, err := giteasdk.NewClient(server.URL)
			require.NoError(t, err)

			g := Gitea{
				spec: Spec{
					Merge:       MergeSpec{Strategy: MergeStrategyAuto},
					MergeMethod: "squash",
					Reviewers:   []string{"alice"},
				},
				client:       client,
				Owner:        "updatecli",
				Repository:   "updatecli",
				SourceBranch: "updatecli",
				TargetBranch: "main",
			}

			report := reports.Action{Title: "title"}

			err = g.CreateAction(t.Context(), &report, false)
			if tt.requestStatus == http.StatusCreated {
				require.NoError(t, err)
				assert.Equal(t, []string{http.MethodPatch, "reviewers", "merge"}, calls)
			} else {
				require.ErrorContains(t, err, "requesting reviewers")
				assert.Equal(t, []string{http.MethodPatch, "reviewers"}, calls)
			}
			assert.Equal(t, "https://gitea.example.com/updatecli/updatecli/pulls/42", report.Link)
		})
	}
}

func TestEnableAutoMergeDeleteBranch(t *testing.T) {
	testData := []struct {
		name                 string
		deleteBranch         bool
		expectedDeleteBranch bool
	}{
		{
			name:         "Delete branch disabled by default",
			deleteBranch: false,
		},
		{
			name:                 "Delete branch enabled",
			deleteBranch:         true,
			expectedDeleteBranch: true,
		},
	}

	for _, tt := range testData {
		t.Run(tt.name, func(t *testing.T) {
			fake := cleanServer{
				headRepoID: testRepoID,
				listedSha:  []string{"abc"},
				branchSha:  "abc",
			}

			var mergeBody string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/v1/version":
					_, _ = w.Write([]byte(`{"version":"1.24.0"}`))
				case r.Method == http.MethodPost && r.URL.Path == fmt.Sprintf("/api/v1/repos/updatecli/updatecli/pulls/%d/merge", testPRIndex):
					body, _ := io.ReadAll(r.Body)
					mergeBody = string(body)
					w.WriteHeader(http.StatusOK)
				default:
					fake.handler(w, r)
				}
			}))
			defer server.Close()

			client, err := giteasdk.NewClient(server.URL)
			require.NoError(t, err)

			g := Gitea{
				spec: Spec{
					Merge: MergeSpec{
						Strategy:     MergeStrategyAuto,
						DeleteBranch: tt.deleteBranch,
					},
					MergeMethod: "squash",
				},
				client:       client,
				Owner:        "updatecli",
				Repository:   "updatecli",
				SourceBranch: "updatecli",
				TargetBranch: "main",
			}

			report := reports.Action{Title: "title"}
			require.NoError(t, g.CreateAction(t.Context(), &report, false))

			var payload map[string]any
			require.NoError(t, json.Unmarshal([]byte(mergeBody), &payload))
			assert.Equal(t, tt.expectedDeleteBranch, payload["delete_branch_after_merge"] == true)
			if !tt.expectedDeleteBranch {
				_, exists := payload["delete_branch_after_merge"]
				assert.False(t, exists)
			}
		})
	}
}

func TestEnableAutoMergeSkipsDrafts(t *testing.T) {
	g := Gitea{spec: Spec{Merge: MergeSpec{Strategy: MergeStrategyAuto}, MergeMethod: "squash"}}
	for _, pr := range []giteasdk.PullRequest{
		{Title: "WIP: update app"},
		{Title: "[wip] update app"},
		{Title: "Custom: update app", Draft: true},
	} {
		require.NoError(t, g.enableAutoMerge(t.Context(), &pr), pr.Title)
	}
}
