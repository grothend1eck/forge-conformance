//go:build acceptance

package forge_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-github/v69/github"
	"github.com/shurcooL/githubv4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/acceptance"
	"github.com/updatecli/updatecli/pkg/core/httpclient"
)

const (
	sandbox = "acceptance-github"
	check   = "acceptance/ci"
)

type githubSandbox struct {
	client       *github.Client
	owner, token string
	seed         github.Commit
	releaseSet   *lookup
	drafts       []int64
}

func githubInstance() acceptance.Implementation {
	var s githubSandbox
	repo := func(t *testing.T) repository { return s.newRepo(t) }
	protected := func(t *testing.T) protectedRepository { return s.protectedRepo(t) }
	labeled := func(t *testing.T) labelRepository { return s.newRepo(t) }
	people := func(t *testing.T) peopleRepository { return s.newRepo(t) }
	assignment := assignees.Untested("Set ACCEPTANCE_GITHUB_REVIEWER to a sandbox collaborator")
	review := reviewers.Untested("Set ACCEPTANCE_GITHUB_REVIEWER to a sandbox collaborator")
	if os.Getenv("ACCEPTANCE_GITHUB_REVIEWER") != "" {
		assignment, review = assignees.Bind(people), reviewers.Bind(people)
	}
	return acceptance.Implementation{
		Start: s.start,
		Capabilities: []acceptance.Binding{
			publication.Bind(repo),
			description.Bind(repo),
			draftTitle.Bind(func(t *testing.T) draftRepository { return s.newRepo(t) }),
			customDraftPrefix.NotApplicable("GitHub stores draft status separately"),
			autoMergeCreate.Bind(protected),
			autoMergeUpdate.Bind(protected),
			deleteAfterMerge.NotApplicable("Repository setting on GitHub"),
			draftAutoMerge.Bind(func(t *testing.T) draftMergeRepository { return s.protectedRepo(t) }),
			labels.Bind(labeled),
			createLabel.Bind(labeled),
			existingLabelsOnly.Bind(labeled),
			preserveLabels.Bind(labeled),
			assignment, review,
			cleanup.Bind(func(t *testing.T) cleanupRepository { return s.newRepo(t) }),
			ignoreForks.Untested("The sandbox App is restricted to one repository"),
			organizationLabels.NotApplicable("GitHub applies repository labels"),
			checkout.Bind(func(t *testing.T) project { return s.newRepo(t).project }),
			search.Bind(func(t *testing.T) searchFixture {
				r := s.newRepo(t)
				return searchFixture{r.project, "repo:" + r.owner + "/" + r.name, s.newRepo(t).branch}
			}),
			branches.Gap("No GitHub branch resource"),
			tags.Gap("No GitHub tag resource"),
			branchAge.Gap("No GitHub branch resource"),
			tagAge.Gap("No GitHub tag resource"),
			latestTag.Gap("No GitHub tag resource"),
			// The sandbox contains only drafts, so a published-only lookup must be empty.
			emptyReleases.Bind(func(t *testing.T) project { return s.released(t).project }),
			releases.Bind(s.released),
			releaseAge.Bind(s.released),
			releaseNotes.Bind(s.released),
			tagNotes.Gap("No GitHub tag resource"),
			publishRelease.Gap("githubrelease is a source and condition only"),
		},
	}
}

func (s *githubSandbox) start(t *testing.T) {
	t.Helper()
	owner := os.Getenv("ACCEPTANCE_GITHUB_OWNER")
	token := os.Getenv("ACCEPTANCE_GITHUB_TOKEN")
	require.NotEmpty(t, owner, "set ACCEPTANCE_GITHUB_OWNER")
	require.NotEmpty(t, token, "set ACCEPTANCE_GITHUB_TOKEN to an installation token")
	httpClient := httpclient.NewThrottledRetryClient(time.Second, 1)
	httpClient.Timeout = 15 * time.Second
	client := github.NewClient(httpClient).WithAuthToken(token)

	// Refuse personal tokens and tokens with access outside the sandbox.
	repos, _, err := client.Apps.ListRepos(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, 1, repos.GetTotalCount())
	require.Len(t, repos.Repositories, 1)
	repo := repos.Repositories[0]
	require.Equal(t, owner+"/"+sandbox, repo.GetFullName())
	require.False(t, strings.EqualFold(os.Getenv("GITHUB_REPOSITORY"), repo.GetFullName()), "refusing to test in the source repository")
	require.False(t, repo.GetFork())
	require.Equal(t, "main", repo.GetDefaultBranch())
	rules, _, err := client.Repositories.GetRulesForBranch(t.Context(), owner, sandbox, "main")
	require.NoError(t, err)
	require.NotEmpty(t, rules.Update, "lock main against updates")
	require.NotEmpty(t, rules.Deletion, "lock main against deletion")

	s.client, s.owner, s.token = client, owner, token
	before := s.branches(t)
	require.Len(t, before, 1, "remove leftover test branches before reusing the sandbox")
	require.NotEmpty(t, before["main"])
	tree, _, err := client.Git.CreateTree(t.Context(), owner, sandbox, "", []*github.TreeEntry{{
		Path: new("version.yaml"), Type: new("blob"), Mode: new("100644"), Content: new(versionFile("v1")),
	}})
	require.NoError(t, err)
	s.seed = github.Commit{Tree: tree, Parents: []*github.Commit{{SHA: new(before["main"])}}}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		for _, id := range s.drafts {
			_, err := client.Repositories.DeleteRelease(ctx, owner, sandbox, id)
			assert.NoError(t, err, "delete sandbox draft %d", id)
		}
		refs, _, err := client.Git.ListMatchingRefs(ctx, owner, sandbox, &github.ReferenceListOptions{Ref: "heads/"})
		require.NoError(t, err)
		require.Len(t, refs, 1)
		require.Equal(t, "refs/heads/main", refs[0].GetRef())
		require.Equal(t, before["main"], refs[0].GetObject().GetSHA())
	})
}

type githubRepo struct {
	project
	client *github.Client
}

func (s *githubSandbox) newRepo(t *testing.T) *githubRepo {
	t.Helper()
	ctx := t.Context()
	base := fmt.Sprintf("acc-%d-%.12s", time.Now().Unix(), strings.ToLower(rand.Text()))
	git := s.client.Git
	// Share the tree, but keep commit statuses isolated by giving each case its own SHA.
	seed := s.seed
	seed.Message = new("Seed " + base)
	commit, _, err := git.CreateCommit(ctx, s.owner, sandbox, &seed, nil)
	require.NoError(t, err)
	_, _, err = git.CreateRef(ctx, s.owner, sandbox, &github.Reference{
		Ref: new("refs/heads/" + base), Object: &github.GitObject{SHA: commit.SHA},
	})
	require.NoError(t, err)
	r := &githubRepo{
		project: project{kind: "github", url: "https://github.com", owner: s.owner, name: sandbox, branch: base, user: "x-access-token", token: s.token},
		client:  s.client,
	}
	t.Cleanup(func() { r.cleanup(t) })
	return r
}

func (s *githubSandbox) branches(t *testing.T) map[string]string {
	t.Helper()
	refs, _, err := s.client.Git.ListMatchingRefs(t.Context(), s.owner, sandbox, &github.ReferenceListOptions{Ref: "heads/"})
	require.NoError(t, err)
	branches := make(map[string]string)
	for _, ref := range refs {
		branches[strings.TrimPrefix(ref.GetRef(), "refs/heads/")] = ref.GetObject().GetSHA()
	}
	return branches
}

func (r *githubRepo) branches(t *testing.T) map[string]string {
	t.Helper()
	s := githubSandbox{client: r.client, owner: r.owner}
	return s.branches(t)
}

func (r *githubRepo) file(t *testing.T, ref string) string {
	t.Helper()
	file, _, _, err := r.client.Repositories.GetContents(t.Context(), r.owner, sandbox, "version.yaml",
		&github.RepositoryContentGetOptions{Ref: ref})
	require.NoError(t, err)
	require.NotNil(t, file)
	content, err := file.GetContent()
	require.NoError(t, err)
	return content
}

func (s *githubSandbox) released(t *testing.T) lookup {
	t.Helper()
	// GitHub cases run serially. All release lookups share one read-only data set.
	if s.releaseSet == nil {
		existing, _, err := s.client.Repositories.ListReleases(t.Context(), s.owner, sandbox, nil)
		require.NoError(t, err)
		require.Empty(t, existing, "the sandbox must not contain releases")
		p := project{kind: "github", url: "https://github.com", owner: s.owner, name: sandbox, branch: "main", user: "x-access-token", token: s.token}
		set := p.releaseLookup(t, s)
		s.releaseSet = &set
	}
	return *s.releaseSet
}

func (s *githubSandbox) createRelease(t *testing.T, tag string) {
	t.Helper()
	release, _, err := s.client.Repositories.CreateRelease(t.Context(), s.owner, sandbox, &github.RepositoryRelease{
		TagName: &tag, Name: &tag, Body: new("Changes in " + tag), Draft: new(true),
	})
	require.NoError(t, err)
	s.drafts = append(s.drafts, release.GetID())
	require.True(t, release.GetDraft())
}

func (r *githubRepo) requests(t *testing.T) []pullRequest {
	t.Helper()
	prs, _, err := r.client.PullRequests.List(t.Context(), r.owner, sandbox,
		&github.PullRequestListOptions{Base: r.branch, State: "all"})
	require.NoError(t, err)
	var requests []pullRequest
	for _, pr := range prs {
		require.Equal(t, r.owner+"/"+sandbox, pr.GetHead().GetRepo().GetFullName())
		requests = append(requests, pullRequest{
			number: int64(pr.GetNumber()), title: pr.GetTitle(), body: pr.GetBody(), base: pr.GetBase().GetRef(), head: pr.GetHead().GetRef(),
			sha: pr.GetHead().GetSHA(), open: pr.GetState() == "open", draft: pr.GetDraft(),
		})
	}
	return requests
}

func (r *githubRepo) request(t *testing.T, number int64) *github.PullRequest {
	t.Helper()
	pr, _, err := r.client.PullRequests.Get(t.Context(), r.owner, sandbox, int(number))
	require.NoError(t, err)
	return pr
}

func (r *githubRepo) initialDraft() update {
	return update{version: "v2", title: initialTitle, draft: true}
}

func (r *githubRepo) markDraft(t *testing.T, pr pullRequest) {
	t.Helper()
	input := githubv4.ConvertPullRequestToDraftInput{PullRequestID: r.request(t, pr.number).GetNodeID()}
	var mutation struct {
		ConvertPullRequestToDraft struct {
			PullRequest struct{ IsDraft bool }
		} `graphql:"convertPullRequestToDraft(input: $input)"`
	}
	err := githubv4.NewClient(r.client.Client()).Mutate(t.Context(), &mutation, input, nil)
	require.NoError(t, err)
	require.True(t, mutation.ConvertPullRequestToDraft.PullRequest.IsDraft)
}

func (r *githubRepo) mergeScheduled(t *testing.T, number int64) bool {
	t.Helper()
	return r.request(t, number).GetAutoMerge() != nil
}

func (r *githubRepo) existingLabel(t *testing.T, name string) {
	t.Helper()
	label, _, err := r.client.Issues.GetLabel(t.Context(), r.owner, sandbox, name)
	require.NoError(t, err)
	require.Equal(t, name, label.GetName())
}

func (r *githubRepo) requireLabelAbsent(t *testing.T, name string) {
	t.Helper()
	_, resp, err := r.client.Issues.GetLabel(t.Context(), r.owner, sandbox, name)
	require.Error(t, err)
	require.NotNil(t, resp)
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func (r *githubRepo) unusedLabel(t *testing.T) string {
	t.Helper()
	// The base branch is unique to this case, even when reusing the sandbox.
	name := r.branch
	r.requireLabelAbsent(t, name)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		label, resp, err := r.client.Issues.GetLabel(ctx, r.owner, sandbox, name)
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return
		}
		require.NoError(t, err)
		require.Equal(t, name, label.GetName())
		require.NotEmpty(t, label.GetNodeID())
		var mutation struct {
			DeleteLabel struct{ ClientMutationID *string } `graphql:"deleteLabel(input: $input)"`
		}
		input := githubv4.DeleteLabelInput{ID: label.GetNodeID()}
		require.NoError(t, githubv4.NewClient(r.client.Client()).Mutate(ctx, &mutation, input, nil))
	})
	return name
}

func (r *githubRepo) labels(t *testing.T, number int64) []string {
	var names []string
	for _, label := range r.request(t, number).Labels {
		names = append(names, label.GetName())
	}
	return names
}

func (r *githubRepo) addLabel(t *testing.T, number int64, name string) {
	t.Helper()
	r.existingLabel(t, name)
	_, _, err := r.client.Issues.AddLabelsToIssue(t.Context(), r.owner, sandbox, int(number), []string{name})
	require.NoError(t, err)
}

func (r *githubRepo) participant() string { return os.Getenv("ACCEPTANCE_GITHUB_REVIEWER") }

func (r *githubRepo) revertChange(t *testing.T, pr pullRequest) {
	t.Helper()
	file, _, _, err := r.client.Repositories.GetContents(t.Context(), r.owner, sandbox, "version.yaml",
		&github.RepositoryContentGetOptions{Ref: pr.head})
	require.NoError(t, err)
	revert, _, err := r.client.Repositories.UpdateFile(t.Context(), r.owner, sandbox, "version.yaml",
		&github.RepositoryContentFileOptions{Branch: &pr.head, SHA: file.SHA, Content: []byte(versionFile("v1")), Message: new("Revert version")})
	require.NoError(t, err)
	require.NotEmpty(t, revert.GetSHA())

	// GitHub updates the PR diff asynchronously after the push.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		current, _, err := r.client.PullRequests.Get(t.Context(), r.owner, sandbox, int(pr.number))
		require.NoError(c, err)
		require.Equal(c, revert.GetSHA(), current.GetHead().GetSHA())
		require.NotNil(c, current.ChangedFiles)
		require.Zero(c, current.GetChangedFiles())
	}, 20*time.Second, time.Second)
}

func githubLogins(users []*github.User) []string {
	var names []string
	for _, user := range users {
		names = append(names, user.GetLogin())
	}
	return names
}

func (r *githubRepo) assignees(t *testing.T, number int64) []string {
	return githubLogins(r.request(t, number).Assignees)
}

func (r *githubRepo) reviewers(t *testing.T, number int64) []string {
	return githubLogins(r.request(t, number).RequestedReviewers)
}

func (s *githubSandbox) protectedRepo(t *testing.T) *githubRepo {
	t.Helper()
	r := s.newRepo(t)
	rules, _, err := r.client.Repositories.GetRulesForBranch(t.Context(), r.owner, sandbox, r.branch)
	require.NoError(t, err)
	for _, rule := range rules.RequiredStatusChecks {
		for _, status := range rule.Parameters.RequiredStatusChecks {
			if status.Context == check {
				return r
			}
		}
	}
	t.Fatalf("%s must require %s", r.branch, check)
	return nil
}

func (r *githubRepo) requireCIAbsent(t *testing.T, sha string) {
	t.Helper()
	statuses, _, err := r.client.Repositories.ListStatuses(t.Context(), r.owner, sandbox, sha, nil)
	require.NoError(t, err)
	for _, status := range statuses {
		require.NotEqual(t, check, status.GetContext())
	}
}

func (r *githubRepo) passCheck(t *testing.T, sha string) {
	t.Helper()
	status, _, err := r.client.Repositories.CreateStatus(t.Context(), r.owner, sandbox, sha,
		&github.RepoStatus{Context: new(check), State: new("success")})
	require.NoError(t, err)
	require.Equal(t, check, status.GetContext())
	require.Equal(t, "success", status.GetState())
}

func (r *githubRepo) waitMerged(t *testing.T, number int64) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		pr, _, err := r.client.PullRequests.Get(t.Context(), r.owner, sandbox, int(number))
		require.NoError(c, err)
		require.True(c, pr.GetMerged(), "PR #%d is still waiting for a merge", number)
	}, 2*time.Minute, 2*time.Second)
}

func (r *githubRepo) cleanup(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	head := workingBranch(r.branch)
	prs, _, err := r.client.PullRequests.List(ctx, r.owner, sandbox,
		&github.PullRequestListOptions{Base: r.branch, Head: r.owner + ":" + head, State: "open"})
	require.NoError(t, err)
	for _, pr := range prs {
		require.Equal(t, r.owner+"/"+sandbox, pr.GetHead().GetRepo().GetFullName())
		require.Equal(t, head, pr.GetHead().GetRef())
		require.Equal(t, r.branch, pr.GetBase().GetRef())
		_, _, err := r.client.PullRequests.Edit(ctx, r.owner, sandbox, pr.GetNumber(), &github.PullRequest{State: new("closed")})
		require.NoError(t, err)
	}
	refs, _, err := r.client.Git.ListMatchingRefs(ctx, r.owner, sandbox, &github.ReferenceListOptions{Ref: "heads/" + head})
	require.NoError(t, err)
	for _, ref := range refs {
		if ref.GetRef() == "refs/heads/"+head {
			_, err := r.client.Git.DeleteRef(ctx, r.owner, sandbox, "heads/"+head)
			require.NoError(t, err)
		}
	}
	_, err = r.client.Git.DeleteRef(ctx, r.owner, sandbox, "heads/"+r.branch)
	require.NoError(t, err)
}
