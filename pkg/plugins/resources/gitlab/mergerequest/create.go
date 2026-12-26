package mergerequest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/updatecli/updatecli/pkg/core/log"
	"github.com/updatecli/updatecli/pkg/core/reports"

	"github.com/updatecli/updatecli/pkg/plugins/resources/gitlab/client"
	utils "github.com/updatecli/updatecli/pkg/plugins/utils/action"
	"github.com/updatecli/updatecli/pkg/plugins/utils/gitgeneric"
	gitlab "gitlab.com/gitlab-org/api/client-go"
)

const gitlabRequestTimeout = 60 * time.Second

var draftTitlePrefixes = utils.DraftPrefixes{"Draft:", "[Draft]", "(Draft)"}

// CreateAction opens a Merge Request on the GitLab server
func (g *Gitlab) CreateAction(ctx context.Context, report *reports.Action, resetDescription bool) error {

	ctx, cancel := context.WithTimeout(ctx, gitlabRequestTimeout)
	defer cancel()

	labelOptions := gitlab.LabelOptions(g.spec.Labels)

	title := report.Title

	if len(g.spec.Title) > 0 {
		title = g.spec.Title
	}

	existingMR, err := g.findExistingMR(ctx)
	if err != nil {
		return fmt.Errorf("find existing GitLab merge request: %w", err)
	}

	body := g.spec.Body
	if body == "" {
		actions := report.ToActionsString()
		var previous string
		if existingMR != nil && !resetDescription {
			previous = existingMR.Description
			actions = reports.MergeFromString(previous, actions)
		}
		body, err = utils.GeneratePullRequestBody("", actions, utils.IsReportTruncated(previous))
		if err != nil {
			return fmt.Errorf("generate GitLab body: %w", err)
		}
	}

	if existingMR != nil {
		log.Debugln("GitLab mergerequest already exist, updating it")

		title = draftTitlePrefixes.Title(existingMR.Title, title, existingMR.Draft)
		opts := &gitlab.UpdateMergeRequestOptions{
			Description:        &body,
			Title:              &title,
			Squash:             g.spec.Squash,
			RemoveSourceBranch: g.spec.RemoveSourceBranch,
			AllowCollaboration: g.spec.AllowCollaboration,
		}
		if len(labelOptions) > 0 {
			opts.AddLabels = &labelOptions
		}
		if g.spec.Assignees != nil {
			opts.AssigneeIDs = &g.spec.Assignees
		}
		if g.spec.Reviewers != nil {
			opts.ReviewerIDs = &g.spec.Reviewers
		}

		updated, _, err := g.client.MergeRequests.UpdateMergeRequest(
			g.getPID(),
			existingMR.IID,
			opts,
			gitlab.WithContext(ctx),
		)

		if err != nil {
			log.Warningf("something went wrong updating gitlab merge request %s/%d: %s",
				g.getPID(), existingMR.IID, err.Error())
			return fmt.Errorf("update GitLab merge request: %s", err.Error())
		}

		report.Title = updated.Title
		report.Link = updated.WebURL
		report.Description = updated.Description
		return g.enableAutoMerge(ctx, updated)
	}

	ok, err := g.remoteBranchesExist(ctx)
	if err != nil {
		return fmt.Errorf("check remote branches: %w", err)
	}
	if !ok {
		return fmt.Errorf("cannot open a merge request: remote branch %q or %q does not exist", g.SourceBranch, g.TargetBranch)
	}

	opts := &gitlab.CreateMergeRequestOptions{
		Title:              &title,
		Description:        &body,
		SourceBranch:       &g.SourceBranch,
		TargetBranch:       &g.TargetBranch,
		AssigneeIDs:        &g.spec.Assignees,
		ReviewerIDs:        &g.spec.Reviewers,
		Squash:             g.spec.Squash,
		RemoveSourceBranch: g.spec.RemoveSourceBranch,
		Labels:             &labelOptions,
		AllowCollaboration: g.spec.AllowCollaboration,
	}

	log.Debugf("Title:\t%q\nBody:\t%v\nSource branch:\t%q\nTarget branch:\t%q\n",
		title,
		body,
		g.SourceBranch,
		g.TargetBranch)

	mr, err := g.createMergeRequest(ctx, opts)
	if err != nil {
		return fmt.Errorf("create GitLab merge request: %w", err)
	}

	report.Link = mr.WebURL
	report.Title = mr.Title
	report.Description = mr.Description

	log.Infof("GitLab mergerequest successfully opened on %q", mr.WebURL)
	return g.enableAutoMerge(ctx, mr)
}

// GitLab may list a newly pushed branch before the merge request validator
// sees it. Only retry an explicit rejection, never an ambiguous write.
func (g *Gitlab) createMergeRequest(ctx context.Context, opts *gitlab.CreateMergeRequestOptions) (*gitlab.MergeRequest, error) {
	for delay := 200 * time.Millisecond; ; delay *= 2 {
		mr, _, err := g.client.MergeRequests.CreateMergeRequest(g.getPID(), opts, gitlab.WithContext(ctx))
		if err == nil || delay > time.Second || !sourceBranchMissing(err) {
			return mr, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

func sourceBranchMissing(err error) bool {
	response, ok := errors.AsType[*gitlab.ErrorResponse](err)
	if !ok || !response.HasStatusCode(http.StatusBadRequest) {
		return false
	}
	var body struct{ Message map[string][]string }
	return json.Unmarshal(response.Body, &body) == nil && len(body.Message) == 1 &&
		slices.Equal(body.Message["source_branch"], []string{"does not exist"})
}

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
	if !g.spec.AutoMerge || mr.Draft {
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
		if mr.Draft || mr.State != "opened" {
			return nil
		}
	}

	opts := &gitlab.AcceptMergeRequestOptions{
		SHA:                       &head,
		AutoMerge:                 &g.spec.AutoMerge,
		MergeWhenPipelineSucceeds: &g.spec.AutoMerge, // Older GitLab versions.
		MergeCommitMessage:        g.spec.MergeCommitMessage,
		SquashCommitMessage:       g.spec.SquashCommitMessage,
		Squash:                    g.spec.Squash,
		ShouldRemoveSourceBranch:  g.spec.RemoveSourceBranch,
	}
	// GitLab can refuse a merge while it computes mergeability.
	_, _, err = g.client.MergeRequests.AcceptMergeRequest(g.getPID(), mr.IID, opts, gitlab.WithContext(ctx),
		gitlab.WithRequestRetry(func(ctx context.Context, resp *http.Response, err error) (bool, error) {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			if err != nil {
				return false, err
			}
			return resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusUnprocessableEntity, nil
		}))
	if err != nil {
		return fmt.Errorf("set auto-merge on GitLab merge request: %w", err)
	}
	return nil
}
