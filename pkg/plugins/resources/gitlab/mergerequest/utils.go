package mergerequest

import (
	"context"
	"fmt"

	"github.com/updatecli/updatecli/pkg/core/log"
	"github.com/updatecli/updatecli/pkg/core/result"
	gitlab "gitlab.com/gitlab-org/api/client-go"
)

func (g *Gitlab) findExistingMR(ctx context.Context) (*gitlab.BasicMergeRequest, error) {
	opts := &gitlab.ListProjectMergeRequestsOptions{
		SourceBranch: &g.SourceBranch,
		TargetBranch: &g.TargetBranch,
		State:        new(stateOpened),
	}
	requests := gitlab.Scan2(func(page gitlab.PaginationOptionFunc) ([]*gitlab.BasicMergeRequest, *gitlab.Response, error) {
		return g.client.MergeRequests.ListProjectMergeRequests(g.getPID(), opts, gitlab.WithContext(ctx), page)
	})
	for mr, err := range requests {
		if err != nil {
			return nil, fmt.Errorf("list GitLab merge requests: %w", err)
		}
		// A contributor's fork can have the same branch name as our working branch.
		if mr.SourceProjectID != mr.TargetProjectID {
			continue
		}
		if mr.SourceBranch == g.SourceBranch && mr.TargetBranch == g.TargetBranch && mr.State == stateOpened {
			log.Infof("%s GitLab merge request detected at:\n\t%s", result.SUCCESS, mr.WebURL)
			return mr, nil
		}
	}
	return nil, nil
}

func (g *Gitlab) checkRemoteBranches(ctx context.Context) error {
	for _, name := range []string{g.SourceBranch, g.TargetBranch} {
		_, _, err := g.client.Branches.GetBranch(g.getPID(), name, gitlab.WithContext(ctx))
		if err != nil {
			return fmt.Errorf("get GitLab branch %q in %s: %w", name, g.getPID(), err)
		}
	}
	return nil
}

// inheritFromScm retrieve missing GitLab settings from the GitLab scm object.
func (g *Gitlab) inheritFromScm() {

	if g.scm != nil {
		_, g.SourceBranch, g.TargetBranch = g.scm.GetBranches()
		g.Owner = g.scm.Spec.Owner
		g.Repository = g.scm.Spec.Repository
	}

	if len(g.spec.SourceBranch) > 0 {
		g.SourceBranch = g.spec.SourceBranch
	}

	if len(g.spec.TargetBranch) > 0 {
		g.TargetBranch = g.spec.TargetBranch
	}

	if len(g.spec.Owner) > 0 {
		g.Owner = g.spec.Owner
	}

	if len(g.spec.Repository) > 0 {
		g.Repository = g.spec.Repository
	}
}
