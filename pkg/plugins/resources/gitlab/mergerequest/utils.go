package mergerequest

import (
	"context"
	"errors"
	"fmt"

	"github.com/updatecli/updatecli/pkg/core/log"
	"github.com/updatecli/updatecli/pkg/core/result"
	gitlabapi "gitlab.com/gitlab-org/api/client-go"
)

func (g *Gitlab) findExistingMR(ctx context.Context) (*gitlabapi.BasicMergeRequest, error) {
	const perPage = 30
	var page int64

	for {
		optsList := gitlabapi.ListProjectMergeRequestsOptions{
			SourceBranch: &g.SourceBranch,
			TargetBranch: &g.TargetBranch,
			State:        gitlabapi.Ptr("opened"),
			ListOptions: gitlabapi.ListOptions{
				Page:    page,
				PerPage: perPage,
			},
		}

		mergeRequests, resp, err := g.client.MergeRequests.ListProjectMergeRequests(
			g.getPID(),
			&optsList,
			gitlabapi.WithContext(ctx),
		)

		if err != nil {
			return nil, fmt.Errorf("list mrs failed with error %w", err)
		}

		page = resp.NextPage

		for _, mr := range mergeRequests {
			// A contributor's fork can have the same branch name as our working branch.
			if mr.SourceProjectID != mr.TargetProjectID {
				continue
			}
			if mr.SourceBranch == g.SourceBranch &&
				mr.TargetBranch == g.TargetBranch &&
				mr.State == "opened" {

				log.Infof("%s GitLab merge request detected at:\n\t%s",
					result.SUCCESS,
					mr.WebURL)

				return mr, nil
			}
		}
		if page == 0 {
			break
		}
	}

	return nil, nil
}

func (g *Gitlab) remoteBranchesExist(ctx context.Context) (bool, error) {
	for _, name := range []string{g.SourceBranch, g.TargetBranch} {
		_, _, err := g.client.Branches.GetBranch(g.getPID(), name, gitlabapi.WithContext(ctx))
		if errors.Is(err, gitlabapi.ErrNotFound) {
			log.Debugf("Branch %q not found on remote repository %s", name, g.getPID())
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("get branch %q: %w", name, err)
		}
	}
	return true, nil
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
