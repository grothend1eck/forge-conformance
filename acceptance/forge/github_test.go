//go:build acceptance && hosted

package forge_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-github/v69/github"
	"github.com/shurcooL/githubv4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	sandbox = "acceptance-github"
	check   = "acceptance/ci"
)

type githubSandbox struct {
	client       *github.Client
	owner, token string
}

func TestGitHubPullRequests(t *testing.T) {
	owner := os.Getenv("ACCEPTANCE_GITHUB_OWNER")
	token := os.Getenv("ACCEPTANCE_GITHUB_TOKEN")
	require.NotEmpty(t, owner, "set ACCEPTANCE_GITHUB_OWNER")
	require.NotEmpty(t, token, "set ACCEPTANCE_GITHUB_TOKEN to an installation token")
	client := github.NewClient(&http.Client{Timeout: 15 * time.Second}).WithAuthToken(token)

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

	s := &githubSandbox{client: client, owner: owner, token: token}
	s.removeStaleBranches(t)
	t.Run("publish", func(t *testing.T) { checkPublication(t, s.newRepo(t)) })
	t.Run("draft", func(t *testing.T) { checkDraftPreservation(t, s.newRepo(t)) })
	t.Run("auto-merge", func(t *testing.T) { checkAutoMerge(t, s.newRepo(t)) })
	t.Run("draft-prevents-auto-merge", func(t *testing.T) { checkDraftPreventsAutoMerge(t, s.newRepo(t)) })
}

type githubRepo struct {
	*githubSandbox
	base string
}

func (s *githubSandbox) newRepo(t *testing.T) *githubRepo {
	t.Helper()
	ctx := t.Context()
	base := fmt.Sprintf("acc-%d-%.12s", time.Now().Unix(), strings.ToLower(rand.Text()))
	git := s.client.Git
	parent, _, err := git.GetRef(ctx, s.owner, sandbox, "heads/main")
	require.NoError(t, err)
	tree, _, err := git.CreateTree(ctx, s.owner, sandbox, "", []*github.TreeEntry{{
		Path: new("version.yaml"), Type: new("blob"), Mode: new("100644"), Content: new(versionFile("v1")),
	}})
	require.NoError(t, err)
	// A status belongs to a commit, so each case needs a distinct history.
	commit, _, err := git.CreateCommit(ctx, s.owner, sandbox, &github.Commit{
		Message: new("Seed " + base), Tree: tree, Parents: []*github.Commit{{SHA: parent.Object.SHA}},
	}, nil)
	require.NoError(t, err)
	_, _, err = git.CreateRef(ctx, s.owner, sandbox, &github.Reference{
		Ref: new("refs/heads/" + base), Object: &github.GitObject{SHA: commit.SHA},
	})
	require.NoError(t, err)
	r := &githubRepo{githubSandbox: s, base: base}
	t.Cleanup(func() { r.cleanup(t) })
	return r
}

func (r *githubRepo) baseBranch() string { return r.base }

func (r *githubRepo) run(t *testing.T, mode string, change update) string {
	t.Helper()
	const user = "x-access-token"
	return change.run(t, mode, user, r.token,
		"UPDATECLI_GITHUB_USERNAME="+user, "UPDATECLI_GITHUB_TOKEN="+r.token,
		"NO_PROXY=github.com,api.github.com", "FORGE=github", "FORGE_URL=https://github.com",
		"OWNER="+r.owner, "REPOSITORY="+sandbox, "BRANCH="+r.base)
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

func (r *githubRepo) requests(t *testing.T) []pullRequest {
	t.Helper()
	prs, _, err := r.client.PullRequests.List(t.Context(), r.owner, sandbox,
		&github.PullRequestListOptions{Base: r.base, State: "all"})
	require.NoError(t, err)
	var requests []pullRequest
	for _, pr := range prs {
		require.Equal(t, r.owner+"/"+sandbox, pr.GetHead().GetRepo().GetFullName())
		requests = append(requests, pullRequest{
			number: int64(pr.GetNumber()), title: pr.GetTitle(), base: pr.GetBase().GetRef(), head: pr.GetHead().GetRef(),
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

func (r *githubRepo) requireCheck(t *testing.T) {
	t.Helper()
	rules, _, err := r.client.Repositories.GetRulesForBranch(t.Context(), r.owner, sandbox, r.base)
	require.NoError(t, err)
	for _, rule := range rules.RequiredStatusChecks {
		for _, status := range rule.Parameters.RequiredStatusChecks {
			if status.Context == check {
				return
			}
		}
	}
	t.Fatalf("%s must require %s", r.base, check)
}

func (r *githubRepo) passCheck(t *testing.T, sha string) {
	t.Helper()
	_, _, err := r.client.Repositories.CreateStatus(t.Context(), r.owner, sandbox, sha,
		&github.RepoStatus{Context: new(check), State: new("success")})
	require.NoError(t, err)
}

func (r *githubRepo) waitMerged(t *testing.T, number int64) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		pr, _, err := r.client.PullRequests.Get(t.Context(), r.owner, sandbox, int(number))
		require.NoError(c, err)
		require.True(c, pr.GetMerged(), "PR #%d is still waiting for a merge", number)
	}, 2*time.Minute, 2*time.Second)
}

// A canceled job can exit before t.Cleanup runs.
func (s *githubSandbox) removeStaleBranches(t *testing.T) {
	t.Helper()
	pattern := regexp.MustCompile(`^acc-([0-9]{10})-[a-z2-7]{12}$`)
	for base := range s.branches(t) {
		match := pattern.FindStringSubmatch(base)
		if match == nil {
			continue
		}
		created, err := strconv.ParseInt(match[1], 10, 64)
		require.NoError(t, err)
		if time.Since(time.Unix(created, 0)) > 24*time.Hour {
			r := githubRepo{githubSandbox: s, base: base}
			r.cleanup(t)
		}
	}
}

func (r *githubRepo) cleanup(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	head := workingBranch(r.base)
	prs, _, err := r.client.PullRequests.List(ctx, r.owner, sandbox,
		&github.PullRequestListOptions{Base: r.base, Head: r.owner + ":" + head, State: "open"})
	require.NoError(t, err)
	for _, pr := range prs {
		require.Equal(t, r.owner+"/"+sandbox, pr.GetHead().GetRepo().GetFullName())
		require.Equal(t, head, pr.GetHead().GetRef())
		require.Equal(t, r.base, pr.GetBase().GetRef())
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
	_, err = r.client.Git.DeleteRef(ctx, r.owner, sandbox, "heads/"+r.base)
	require.NoError(t, err)
}
