package mergerequest

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/updatecli/updatecli/pkg/plugins/resources/gitlab/client"
	"github.com/updatecli/updatecli/pkg/plugins/utils/gitgeneric"
	gitlab "gitlab.com/gitlab-org/api/client-go"
)

const stateOpened = "opened"

// An action may override the project or branch inherited from the SCM.
func (g *Gitlab) usesWorkingBranch() bool {
	if g.scm == nil || g.scm.GetDirectory() == "" || g.Owner != g.scm.Spec.Owner || g.Repository != g.scm.Spec.Repository {
		return false
	}
	instance := func(url string) string {
		return strings.TrimRight(client.InstanceURL(client.EnsureValidURL(url)), "/")
	}
	_, working, _ := g.scm.GetBranches()
	return g.SourceBranch == working && (g.spec.URL == "" || instance(g.spec.URL) == instance(g.scm.Spec.URL))
}

func (g *Gitlab) sourceCommit(ctx context.Context) (string, error) {
	if g.usesWorkingBranch() {
		return gitgeneric.GoGit{}.GetCommitHash(g.scm.GetDirectory(), g.SourceBranch)
	}

	branch, _, err := g.client.Branches.GetBranch(g.getPID(), g.SourceBranch, gitlab.WithContext(ctx))
	if err != nil {
		return "", err
	}
	if branch.Commit == nil || branch.Commit.ID == "" {
		return "", fmt.Errorf("no commit on branch %q", g.SourceBranch)
	}
	return branch.Commit.ID, nil
}

func (g *Gitlab) enableAutoMerge(ctx context.Context, mr *gitlab.MergeRequest) error {
	if !g.spec.AutoMerge || mr.Draft || mr.State != stateOpened {
		return nil
	}
	head, err := g.sourceCommit(ctx)
	if err != nil {
		return fmt.Errorf("get GitLab source commit: %w", err)
	}

	// GitLab refreshes the diff asynchronously. Enabling auto-merge on the
	// previous commit succeeds, then GitLab cancels it when it sees the push.
	delay := 200 * time.Millisecond
	for mr.SHA != head || mr.DiffRefs.HeadSha != head {
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for GitLab merge request !%d to reach %s: %w", mr.IID, head, ctx.Err())
		case <-time.After(delay):
		}
		delay = min(2*delay, time.Second)
		mr, _, err = g.client.MergeRequests.GetMergeRequest(g.getPID(), mr.IID, nil, gitlab.WithContext(ctx))
		if err != nil {
			return fmt.Errorf("refresh GitLab merge request: %w", err)
		}
		if mr.Draft || mr.State != stateOpened {
			return nil
		}
	}

	opts := &gitlab.AcceptMergeRequestOptions{
		SHA:                       &head,
		AutoMerge:                 &g.spec.AutoMerge,
		MergeWhenPipelineSucceeds: &g.spec.AutoMerge,
		MergeCommitMessage:        g.spec.MergeCommitMessage,
		SquashCommitMessage:       g.spec.SquashCommitMessage,
		Squash:                    g.spec.Squash,
		ShouldRemoveSourceBranch:  g.spec.RemoveSourceBranch,
	}
	_, _, err = g.client.MergeRequests.AcceptMergeRequest(g.getPID(), mr.IID, opts,
		gitlab.WithContext(ctx), gitlab.WithRequestRetry(retryMerge))
	if err != nil {
		return fmt.Errorf("set auto-merge on GitLab merge request !%d: %w", mr.IID, err)
	}
	return nil
}

// WithRequestRetry replaces the client's retry policy. Keep transient errors
// alongside the 405 and 422 GitLab can return while computing mergeability.
func retryMerge(ctx context.Context, resp *http.Response, err error) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		return false, err
	}
	switch resp.StatusCode {
	case http.StatusMethodNotAllowed, http.StatusUnprocessableEntity, http.StatusTooManyRequests:
		return true, nil
	}
	return resp.StatusCode >= http.StatusInternalServerError, nil
}
