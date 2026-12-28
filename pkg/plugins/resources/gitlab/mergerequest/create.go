package mergerequest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/updatecli/updatecli/pkg/core/log"
	"github.com/updatecli/updatecli/pkg/core/reports"
	utils "github.com/updatecli/updatecli/pkg/plugins/utils/action"
	gitlab "gitlab.com/gitlab-org/api/client-go"
)

const gitlabRequestTimeout = 60 * time.Second

var draftTitlePrefixes = utils.DraftPrefixes{"Draft:", "[Draft]", "(Draft)"}

// CreateAction opens or updates the merge request for the working branch.
func (g *Gitlab) CreateAction(ctx context.Context, report *reports.Action, resetDescription bool) error {
	ctx, cancel := context.WithTimeout(ctx, gitlabRequestTimeout)
	defer cancel()

	existing, err := g.findExistingMR(ctx)
	if err != nil {
		return err
	}

	body := g.spec.Body
	if body == "" {
		actions := report.ToActionsString()
		var previous string
		if existing != nil && !resetDescription {
			previous = existing.Description
			actions = reports.MergeFromString(previous, actions)
		}
		body, err = utils.GeneratePullRequestBody("", actions, utils.IsReportTruncated(previous))
		if err != nil {
			return fmt.Errorf("generate GitLab body: %w", err)
		}
	}

	title := cmp.Or(g.spec.Title, report.Title)
	var mr *gitlab.MergeRequest
	if existing == nil {
		mr, err = g.createMergeRequest(ctx, title, body)
	} else {
		mr, err = g.updateMergeRequest(ctx, existing, title, body)
	}
	if err != nil {
		return err
	}

	report.Link = mr.WebURL
	report.Title = mr.Title
	report.Description = mr.Description
	return g.enableAutoMerge(ctx, mr)
}

func (g *Gitlab) updateMergeRequest(ctx context.Context, existing *gitlab.BasicMergeRequest, title, body string) (*gitlab.MergeRequest, error) {
	title = draftTitlePrefixes.Title(existing.Title, title, existing.Draft)
	opts := &gitlab.UpdateMergeRequestOptions{
		Title:              &title,
		Description:        &body,
		Squash:             g.spec.Squash,
		RemoveSourceBranch: g.spec.RemoveSourceBranch,
		AllowCollaboration: g.spec.AllowCollaboration,
	}
	opts.Labels = new(gitlab.LabelOptions(g.spec.Labels))
	if g.spec.Assignees != nil {
		opts.AssigneeIDs = &g.spec.Assignees
	}
	if g.spec.Reviewers != nil {
		opts.ReviewerIDs = &g.spec.Reviewers
	}

	mr, _, err := g.client.MergeRequests.UpdateMergeRequest(g.getPID(), existing.IID, opts, gitlab.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("update GitLab merge request !%d: %w", existing.IID, err)
	}
	return mr, nil
}

func (g *Gitlab) createMergeRequest(ctx context.Context, title, body string) (*gitlab.MergeRequest, error) {
	if err := g.checkRemoteBranches(ctx); err != nil {
		return nil, err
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
		Labels:             new(gitlab.LabelOptions(g.spec.Labels)),
		AllowCollaboration: g.spec.AllowCollaboration,
	}

	// GitLab can list a newly pushed branch before the merge request validator
	// sees it. Retry only an explicit rejection, never an ambiguous write.
	for delay := 200 * time.Millisecond; ; delay *= 2 {
		mr, _, err := g.client.MergeRequests.CreateMergeRequest(g.getPID(), opts, gitlab.WithContext(ctx))
		if err == nil {
			log.Infof("GitLab merge request opened at %s", mr.WebURL)
			return mr, nil
		}
		if delay > time.Second || !sourceBranchMissing(err) {
			return nil, fmt.Errorf("create GitLab merge request: %w", err)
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
