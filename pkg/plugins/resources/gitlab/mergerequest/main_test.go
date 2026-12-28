package mergerequest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gitlabclient "github.com/updatecli/updatecli/pkg/plugins/resources/gitlab/client"
	gitlabscm "github.com/updatecli/updatecli/pkg/plugins/scms/gitlab"
)

func TestNew(t *testing.T) {
	testData := []struct {
		name                       string
		spec                       Spec
		scm                        *gitlabscm.Gitlab
		expectedGitlabOwner        string
		expectedGitlabRepository   string
		expectedGitlabSourceBranch string
		expectedGitlabTargetBranch string
		wantErr                    bool
		wantErrMessage             string
	}{
		{
			name: "Test basic scenario",
			spec: Spec{
				Owner:        "updatecli",
				Repository:   "updatecli",
				SourceBranch: "workingBranch",
				TargetBranch: "main",
			},
			scm: &gitlabscm.Gitlab{
				Spec: gitlabscm.Spec{
					Spec: gitlabclient.Spec{
						URL:      "gitlab.com",
						Token:    "xxx",
						Username: "tes",
					},
				},
			},
			expectedGitlabOwner:        "updatecli",
			expectedGitlabRepository:   "updatecli",
			expectedGitlabSourceBranch: "workingBranch",
			expectedGitlabTargetBranch: "main",
		},
		{
			name: "Test parameter inheritance 1",
			spec: Spec{
				Owner:        "updatecli",
				Repository:   "updatecli",
				SourceBranch: "workingBranch",
				TargetBranch: "main",
			},
			scm: &gitlabscm.Gitlab{
				Spec: gitlabscm.Spec{
					Spec: gitlabclient.Spec{
						URL: "gitlab.com",
					},
					Repository: "updatecli-test",
					Branch:     "v2",
					Owner:      "tartempion",
				},
			},
			expectedGitlabOwner:        "updatecli",
			expectedGitlabRepository:   "updatecli",
			expectedGitlabSourceBranch: "workingBranch",
			expectedGitlabTargetBranch: "main",
		},
		{
			name: "Test parameter inheritance 2",
			spec: Spec{},
			scm: &gitlabscm.Gitlab{
				Spec: gitlabscm.Spec{
					Spec: gitlabclient.Spec{
						URL: "gitlab.com",
					},
					Repository: "updatecli-test",
					Branch:     "v2",
					Owner:      "tartempion",
				},
			},
			expectedGitlabOwner:        "tartempion",
			expectedGitlabRepository:   "updatecli-test",
			expectedGitlabSourceBranch: "v2",
			expectedGitlabTargetBranch: "v2",
		},
	}

	for _, tt := range testData {

		t.Run(tt.name, func(t *testing.T) {

			g, gotErr := New(tt.spec, tt.scm)

			if tt.wantErr {
				require.Error(t, gotErr)
			} else {
				require.NoError(t, gotErr)
			}

			assert.Equal(t, g.Owner, tt.expectedGitlabOwner)
			assert.Equal(t, g.Repository, tt.expectedGitlabRepository)
			assert.Equal(t, g.SourceBranch, tt.expectedGitlabSourceBranch)
			assert.Equal(t, g.TargetBranch, tt.expectedGitlabTargetBranch)
		})

	}

}

func TestUsesWorkingBranch(t *testing.T) {
	scm := &gitlabscm.Gitlab{Spec: gitlabscm.Spec{
		Spec:  gitlabclient.Spec{URL: "gitlab.example.com/team"},
		Owner: "owner", Repository: "app", Branch: "bump", Directory: t.TempDir(),
	}}
	for _, tt := range []struct {
		spec map[string]any
		want bool
	}{
		{map[string]any{}, true},
		{map[string]any{"targetbranch": "stable"}, true},
		{map[string]any{"url": "https://gitlab.example.com/team/api/v4/"}, true},
		{map[string]any{"url": "https://gitlab.example.com/other"}, false},
		{map[string]any{"owner": "fork"}, false},
		{map[string]any{"repository": "other"}, false},
		{map[string]any{"sourcebranch": "other"}, false},
	} {
		g, err := New(tt.spec, scm)
		require.NoError(t, err)
		assert.Equal(t, tt.want, g.usesWorkingBranch(), "%+v", tt.spec)
	}
}
