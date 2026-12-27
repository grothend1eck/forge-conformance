package release

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/updatecli/updatecli/pkg/core/log"
	"github.com/updatecli/updatecli/pkg/core/pipeline/scm"
	"github.com/updatecli/updatecli/pkg/core/result"
	"github.com/updatecli/updatecli/pkg/plugins/utils/pathresolver"
	gitlab "gitlab.com/gitlab-org/api/client-go"
)

// Target ensure that a specific release exist on GitLab, otherwise creates it
func (g Gitlab) Target(ctx context.Context, source string, scm scm.ScmHandler, pathResolver pathresolver.Resolver, dryRun bool, resultTarget *result.Target) error {
	if len(g.spec.Tag) == 0 {
		g.spec.Tag = source
	}

	resultTarget.NewInformation = g.spec.Tag

	if len(g.spec.Title) == 0 {
		g.spec.Title = g.spec.Tag
	}

	if len(g.spec.Commitish) == 0 {
		log.Warningf("No commitish provided, fallback to branch %q\n", "main")
		g.spec.Commitish = "main"
	}

	lookup, cancelLookup := context.WithTimeout(ctx, 30*time.Second)
	defer cancelLookup()

	_, _, err := g.client.Releases.GetRelease(g.getPID(), g.spec.Tag, gitlab.WithContext(lookup))
	if err == nil {
		resultTarget.Result = result.SUCCESS
		resultTarget.Information = g.spec.Tag
		resultTarget.Description = fmt.Sprintf("GitLab release tag %q already exists", g.spec.Tag)
		return nil
	}
	if !errors.Is(err, gitlab.ErrNotFound) {
		return err
	}

	// GitLab also returns 404 for projects we cannot read.
	opts := &gitlab.ListReleasesOptions{ListOptions: gitlab.ListOptions{PerPage: 1}}
	if _, _, err := g.client.Releases.ListReleases(g.getPID(), opts, gitlab.WithContext(lookup)); err != nil {
		return err
	}

	resultTarget.Result = result.ATTENTION
	resultTarget.Changed = true

	if dryRun {
		resultTarget.Description = fmt.Sprintf("GitLab release tag %q doesn't exist, we need to create it", g.spec.Tag)
		return nil
	}

	if len(g.spec.Token) == 0 {
		return fmt.Errorf("wrong configuration, missing parameter %q", "token")
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	desc := g.spec.Description + "\n" + updatecliCredits

	createOpt := &gitlab.CreateReleaseOptions{
		Name:        &g.spec.Title,
		Description: &desc,
		TagName:     &g.spec.Tag,
		Ref:         &g.spec.Commitish,
	}

	release, resp, err := g.client.Releases.CreateRelease(
		g.getPID(),
		createOpt,
		gitlab.WithContext(ctx),
	)

	if err != nil {
		return err
	}

	if resp.StatusCode >= 400 {
		log.Debugf("RC: %q\nBody:\n%s", resp.Status, resp.Body)
		return fmt.Errorf("error from GitLab api: %v", resp.Status)
	}

	resultTarget.Description = fmt.Sprintf("GitLab Release %q successfully opened on %q", release.Name, release.Links.EditURL)

	return nil
}
