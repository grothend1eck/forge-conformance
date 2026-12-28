package mergerequest

import (
	"context"

	"github.com/updatecli/updatecli/pkg/core/reports"
)

// CheckActionExist verifies if an existing GitLab merge request is already opened.
func (g *Gitlab) CheckActionExist(ctx context.Context, report *reports.Action) error {
	ctx, cancel := context.WithTimeout(ctx, gitlabRequestTimeout)
	defer cancel()

	mr, err := g.findExistingMR(ctx)
	if err != nil || mr == nil {
		return err
	}

	report.Title = mr.Title
	report.Link = mr.WebURL
	report.Description = mr.Description
	return nil
}
