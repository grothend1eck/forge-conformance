//go:build acceptance

package forge_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	gitea "gitea.dev/sdk"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/updatecli/updatecli/acceptance"
)

const (
	giteaImage   = "gitea/gitea:28.2.0@sha256:30777c91280d973fa02be48b1ade735bd6859e8f6f7af3b4444d519437852504"
	forgejoImage = "data.forgejo.org/forgejo/forgejo:17.0.0@sha256:06d38310de496a10186d952bdad5ca764c153c8023ede8dfa0944c79a1dc5412"
	owner        = "maintainer"
	bot          = "updatecli-bot"
)

func giteaInstance(name, image string) acceptance.Implementation {
	var s giteaServer
	repo := func(t *testing.T) repository { return s.newRepo(t) }
	protected := func(t *testing.T) protectedRepository { return s.protectedRepo(t) }
	labeled := func(t *testing.T) labelRepository { return s.newRepo(t) }
	people := func(t *testing.T) peopleRepository { return s.newRepo(t) }
	return acceptance.Implementation{
		ParallelCases: true,
		Start: func(t *testing.T) {
			t.Parallel()
			s.start(t, name, image)
		},
		Capabilities: []acceptance.Binding{
			publication.Bind(repo),
			missingBranch.Bind(func(t *testing.T) branchOverride { return branchOverride{repository: s.newRepo(t)} }),
			description.Bind(repo),
			draftTitle.Bind(func(t *testing.T) draftRepository { return s.newRepo(t) }),
			customDraftPrefix.Bind(protected),
			autoMergeCreate.Bind(protected),
			autoMergeUpdate.Bind(protected),
			deleteAfterMerge.Bind(protected),
			draftAutoMerge.Bind(func(t *testing.T) draftMergeRepository { return s.protectedRepo(t) }),
			labels.Bind(labeled),
			createLabel.Bind(labeled),
			existingLabelsOnly.Bind(labeled),
			exclusiveLabels.Bind(func(t *testing.T) exclusiveLabelRepository { return s.newRepo(t) }),
			preserveLabels.Bind(labeled),
			assignees.Bind(people),
			reviewers.Bind(people),
			reviewBeforeMerge.Bind(protected),
			cleanup.Bind(func(t *testing.T) cleanupRepository { return s.newRepo(t) }),
			ignoreForks.Bind(func(t *testing.T) forkRepository { return s.newRepo(t) }),
			anonymousRead.Bind(s.anonymous),
			organizationLabels.Bind(s.organizationRepo),
			checkout.Bind(func(t *testing.T) project { return s.newRepo(t).project }),
			search.Gap(),
			branches.Bind(func(t *testing.T) lookup { return s.newRepo(t).branchLookup() }),
			branchAge.Gap(),
			tagAge.Gap(),
			latestTag.Bind(s.tagHistory),
			tags.Bind(func(t *testing.T) lookup {
				r := s.newRepo(t)
				l := r.tagLookup(t, r.createTag)
				l.missingRepoError = "looking for Gitea tag: Not Found"
				return l
			}),
			releases.Bind(s.released),
			releaseTypes.Bind(s.releaseTypes),
			emptyReleases.Bind(func(t *testing.T) project { return s.newRepo(t).project }),
			releaseAge.Bind(s.released),
			releaseNotes.Bind(s.released),
			tagNotes.Bind(func(t *testing.T) lookup {
				l := s.released(t)
				l.kind = "gitea/tag"
				return l
			}),
			publishRelease.Bind(func(t *testing.T) releaseTarget {
				r := s.newRepo(t)
				return releaseTarget{r.project, r}
			}),
		},
	}
}

type giteaServer struct {
	url, token string
	ownerAuth  gitea.ClientOption
	botAuth    gitea.ClientOption
}

func (s *giteaServer) start(t *testing.T, name, image string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	prefix := strings.ToUpper(name) + "__"
	const port = "3000/tcp"
	c, err := testcontainers.Run(ctx, image,
		testcontainers.WithEnv(map[string]string{
			prefix + "database__DB_TYPE":                                  "sqlite3",
			prefix + "security__INSTALL_LOCK":                             "true",
			prefix + "server__OFFLINE_MODE":                               "true",
			prefix + "server__DISABLE_SSH":                                "true",
			prefix + "service__DISABLE_REGISTRATION":                      "true",
			prefix + "picture__ENABLE_FEDERATED_AVATAR":                   "false",
			prefix + "cron.update_checker__ENABLED":                       "false",
			prefix + "actions__ENABLED":                                   "false",
			prefix + "repository.pull-request__WORK_IN_PROGRESS_PREFIXES": "WIP:,HOLD:",
		}),
		testcontainers.WithExposedPorts(port),
		testcontainers.WithHostConfigModifier(func(cfg *container.HostConfig) {
			cfg.PortBindings = network.PortMap{network.MustParsePort(port): {{HostIP: netip.MustParseAddr("127.0.0.1")}}}
		}),
		testcontainers.WithWaitStrategyAndDeadline(90*time.Second, wait.ForHTTP("/api/v1/version").
			WithPort(port).WithForcedIPv4LocalHost().WithStartupTimeout(90*time.Second)),
	)
	testcontainers.CleanupContainer(t, c)
	require.NoError(t, err)
	mapped, err := c.MappedPort(ctx, port)
	require.NoError(t, err)
	s.url = "http://127.0.0.1:" + mapped.Port()

	createUser := func(user string) gitea.ClientOption {
		t.Helper()
		password := rand.Text()
		code, _, err := c.Exec(ctx, []string{name, "admin", "user", "create",
			"--username", user, "--password", password, "--email", user + "@example.test",
			"--must-change-password=false"}, tcexec.WithUser("git"))
		require.NoError(t, err)
		require.Zero(t, code, "create %s", user)
		return gitea.SetBasicAuth(user, password)
	}
	s.ownerAuth = createUser(owner)
	s.botAuth = createUser(bot)
	actor := s.newClient(t, s.botAuth)
	token, _, err := actor.Users.CreateAccessToken(ctx, gitea.CreateAccessTokenOption{
		Name: "acceptance", Scopes: []gitea.AccessTokenScope{"write:repository", "write:issue", "read:user", "read:organization"},
	})
	require.NoError(t, err)
	require.NotEmpty(t, token.Token)
	s.token = token.Token
}

func (s *giteaServer) newClient(t *testing.T, auth gitea.ClientOption) *gitea.Client {
	t.Helper()
	client, err := gitea.NewClient(s.url, auth, gitea.SetHTTPClient(&http.Client{Timeout: 15 * time.Second}))
	require.NoError(t, err)
	return client
}

type giteaRepo struct {
	project
	client *gitea.Client
	server *giteaServer
}

func (s *giteaServer) newRepo(t *testing.T) *giteaRepo {
	t.Helper()
	return s.createRepo(t, owner)
}

func (s *giteaServer) createRepo(t *testing.T, namespace string) *giteaRepo {
	t.Helper()
	name := "app-" + strings.ToLower(rand.Text())
	// The SDK initializes its services lazily on the first request.
	client := s.newClient(t, s.ownerAuth)
	repos := client.Repositories
	opts := gitea.CreateRepoOption{
		Name: name, Private: true, AutoInit: true, DefaultBranch: "main",
	}
	if namespace == owner {
		created, _, err := repos.CreateRepo(t.Context(), opts)
		require.NoError(t, err)
		require.False(t, created.DefaultDeleteBranchAfterMerge)
	} else {
		_, _, err := client.Organizations.CreateOrg(t.Context(), gitea.CreateOrgOption{Name: namespace})
		require.NoError(t, err)
		_, _, err = repos.CreateOrgRepo(t.Context(), namespace, opts)
		require.NoError(t, err)
	}
	_, _, err := repos.CreateFile(t.Context(), namespace, name, "version.yaml", gitea.CreateFileOptions{
		FileOptions: gitea.FileOptions{BranchName: "main", NewBranchName: "stable"},
		Content:     base64.StdEncoding.EncodeToString([]byte(versionFile("v1"))),
	})
	require.NoError(t, err)
	_, err = repos.AddCollaborator(t.Context(), namespace, name, bot, gitea.AddCollaboratorOption{Permission: new(gitea.AccessModeWrite)})
	require.NoError(t, err)
	return &giteaRepo{
		project: project{kind: "gitea", url: s.url, owner: namespace, name: name, branch: "stable", user: bot, token: s.token},
		client:  client, server: s,
	}
}

func (s *giteaServer) anonymous(t *testing.T) publicProject {
	t.Helper()
	r := s.newRepo(t)
	r.createRelease(t, "v1.9.0")
	r.createRelease(t, "v1.10.0")
	r.createTag(t, "v2.0.0")
	r.user, r.token = "", ""
	return publicProject{r.project, "v2.0.0", func(t *testing.T) {
		t.Helper()
		_, _, err := r.client.Repositories.EditRepo(t.Context(), r.owner, r.name, gitea.EditRepoOption{Private: new(false)})
		require.NoError(t, err)
	}}
}

func (s *giteaServer) protectedRepo(t *testing.T) *giteaRepo {
	t.Helper()
	r := s.newRepo(t)
	_, _, err := r.client.Repositories.CreateBranchProtection(t.Context(), r.owner, r.name, gitea.CreateBranchProtectionOption{
		RuleName: r.baseBranch(), EnableStatusCheck: true, StatusCheckContexts: []string{"ci"},
	})
	require.NoError(t, err)
	return r
}

func (r *giteaRepo) branches(t *testing.T) map[string]string {
	t.Helper()
	refs, _, err := r.client.Git.ListAllGitRefs(t.Context(), r.owner, r.name)
	require.NoError(t, err)
	branches := make(map[string]string)
	for _, ref := range refs {
		if name, ok := strings.CutPrefix(ref.Ref, "refs/heads/"); ok {
			branches[name] = ref.Object.SHA
		}
	}
	return branches
}

func (r *giteaRepo) file(t *testing.T, ref string) string {
	t.Helper()
	content, _, err := r.client.Repositories.GetFile(t.Context(), r.owner, r.name, ref, "version.yaml")
	require.NoError(t, err)
	return string(content)
}

func (r *giteaRepo) requests(t *testing.T) []pullRequest {
	t.Helper()
	prs, _, err := r.client.PullRequests.ListRepoPullRequests(t.Context(), r.owner, r.name, gitea.ListPullRequestsOptions{State: gitea.StateAll})
	require.NoError(t, err)
	var requests []pullRequest
	for _, listed := range prs {
		// The list uses the pull ref, which can lag behind a push to the branch.
		pr, _, err := r.client.PullRequests.GetPullRequest(t.Context(), r.owner, r.name, listed.Index)
		require.NoError(t, err)
		require.NotNil(t, pr.Base)
		require.NotNil(t, pr.Head)
		requests = append(requests, pullRequest{
			number: pr.Index, title: pr.Title, body: pr.Body, base: pr.Base.Ref, head: pr.Head.Ref,
			sha: pr.Head.Sha, open: pr.State == gitea.StateOpen, draft: pr.Draft,
		})
	}
	return requests
}

func (r *giteaRepo) markDraft(t *testing.T, pr pullRequest) {
	t.Helper()
	_, _, err := r.client.PullRequests.EditPullRequest(t.Context(), r.owner, r.name, pr.number,
		gitea.EditPullRequestOption{Title: "WIP: " + pr.title})
	require.NoError(t, err)
}

func (r *giteaRepo) existingLabel(t *testing.T, name string) {
	t.Helper()
	_, _, err := r.client.Repositories.CreateLabel(t.Context(), r.owner, r.name, gitea.CreateLabelOption{Name: name, Color: "#abcdef"})
	require.NoError(t, err)
}

func (r *giteaRepo) exclusivePair(t *testing.T) (string, string) {
	t.Helper()
	const low, high = "priority/low", "priority/high"
	for _, name := range []string{low, high} {
		label, _, err := r.client.Repositories.CreateLabel(t.Context(), r.owner, r.name, gitea.CreateLabelOption{
			Name: name, Color: "#abcdef", Exclusive: true,
		})
		require.NoError(t, err)
		require.True(t, label.Exclusive)
	}
	return low, high
}

func (r *giteaRepo) unusedLabel(t *testing.T) string {
	t.Helper()
	r.requireLabelAbsent(t, "dependencies")
	return "dependencies"
}

func (r *giteaRepo) requireLabelAbsent(t *testing.T, name string) {
	t.Helper()
	labels, _, err := r.client.Repositories.ListRepoLabels(t.Context(), r.owner, r.name, gitea.ListLabelsOptions{})
	require.NoError(t, err)
	for _, label := range labels {
		require.NotEqual(t, name, label.Name)
	}
}

func (r *giteaRepo) labels(t *testing.T, number int64) []string {
	t.Helper()
	got, _, err := r.client.Issues.GetIssueLabels(t.Context(), r.owner, r.name, number, gitea.ListLabelsOptions{})
	require.NoError(t, err)
	var names []string
	for _, label := range got {
		names = append(names, label.Name)
	}
	return names
}

func (r *giteaRepo) addLabel(t *testing.T, number int64, name string) {
	t.Helper()
	label, _, err := r.client.Repositories.CreateLabel(t.Context(), r.owner, r.name, gitea.CreateLabelOption{Name: name, Color: "#abcdef"})
	require.NoError(t, err)
	_, _, err = r.client.Issues.AddIssueLabels(t.Context(), r.owner, r.name, number, gitea.IssueLabelsOption{Labels: []int64{label.ID}})
	require.NoError(t, err)
}

func (r *giteaRepo) participant() string { return owner }

func (r *giteaRepo) createTag(t *testing.T, tag string) {
	t.Helper()
	_, _, err := r.client.Repositories.CreateTag(t.Context(), r.owner, r.name, gitea.CreateTagOption{
		TagName: tag, Target: r.branch,
	})
	require.NoError(t, err)
}

func (s *giteaServer) tagHistory(t *testing.T) lookup {
	t.Helper()
	r := s.newRepo(t)
	r.pushTags(t)
	// Gitea lists Git refs in name order: v3.0.99 follows v3.0.100.
	return lookup{project: r.project, kind: "gitea/tag", want: "v3.0.99", other: "v3.0.0"}
}

func (s *giteaServer) released(t *testing.T) lookup {
	t.Helper()
	r := s.newRepo(t)
	r.createTag(t, "v1.11.0")
	l := r.releaseLookup(t, r.createRelease)
	l.missingRepoError = "looking for Gitea release: Not Found"
	return l
}

func (s *giteaServer) releaseTypes(t *testing.T) project {
	t.Helper()
	r := s.newRepo(t)
	for _, release := range []gitea.CreateReleaseOption{
		{TagName: "v1.0.0"},
		{TagName: "v2.0.0", IsPrerelease: true},
		{TagName: "v3.0.0", IsPrerelease: true, IsDraft: true},
	} {
		release.Target, release.Title = r.branch, release.TagName
		_, _, err := r.client.Releases.CreateRelease(t.Context(), r.owner, r.name, release)
		require.NoError(t, err)
	}
	return r.project
}

func (r *giteaRepo) createRelease(t *testing.T, tag string) {
	t.Helper()
	_, _, err := r.client.Releases.CreateRelease(t.Context(), r.owner, r.name, gitea.CreateReleaseOption{
		TagName: tag, Target: r.branch, Title: tag, Note: "Changes in " + tag,
	})
	require.NoError(t, err)
}

func (r *giteaRepo) listReleases(t *testing.T) []publishedRelease {
	t.Helper()
	var all []publishedRelease
	opts := gitea.ListReleasesOptions{ListOptions: gitea.ListOptions{Page: 1, PageSize: 30}}
	for {
		releases, resp, err := r.client.Releases.ListReleases(t.Context(), r.owner, r.name, opts)
		require.NoError(t, err)
		for _, release := range releases {
			all = append(all, publishedRelease{release.TagName, release.Title})
		}
		if resp.NextPage == 0 {
			return all
		}
		require.Greater(t, resp.NextPage, opts.Page)
		opts.Page = resp.NextPage
	}
}

func (r *giteaRepo) revertChange(t *testing.T, pr pullRequest) {
	t.Helper()
	file, _, err := r.client.Repositories.GetContents(t.Context(), r.owner, r.name, pr.head, "version.yaml")
	require.NoError(t, err)
	_, _, err = r.client.Repositories.UpdateFile(t.Context(), r.owner, r.name, "version.yaml", gitea.UpdateFileOptions{
		FileOptions: gitea.FileOptions{BranchName: pr.head}, SHA: file.SHA,
		Content: base64.StdEncoding.EncodeToString([]byte(versionFile("v1"))),
	})
	require.NoError(t, err)
}

func (r *giteaRepo) openFromFork(t *testing.T) int64 {
	t.Helper()
	client := r.server.newClient(t, r.server.botAuth)
	_, _, err := client.Repositories.CreateFork(t.Context(), r.owner, r.name, gitea.CreateForkOption{})
	require.NoError(t, err)
	head := workingBranch(r.branch)
	_, _, err = client.Repositories.CreateFile(t.Context(), bot, r.name, "fork.txt", gitea.CreateFileOptions{
		FileOptions: gitea.FileOptions{BranchName: r.branch, NewBranchName: head},
		Content:     base64.StdEncoding.EncodeToString([]byte("unrelated change")),
	})
	require.NoError(t, err)
	pr, _, err := client.PullRequests.CreatePullRequest(t.Context(), r.owner, r.name,
		gitea.CreatePullRequestOption{Title: "From another repository", Base: r.branch, Head: bot + ":" + head})
	require.NoError(t, err)
	require.NotEqual(t, pr.Head.RepoID, pr.Base.RepoID)
	return pr.Index
}

func (s *giteaServer) organizationRepo(t *testing.T) organizationRepository {
	return s.createRepo(t, "org-"+strings.ToLower(rand.Text()))
}

func (r *giteaRepo) createOrganizationLabel(t *testing.T, name string) int64 {
	t.Helper()
	label, _, err := r.client.Organizations.CreateOrgLabel(t.Context(), r.owner,
		gitea.CreateOrgLabelOption{Name: name, Color: "#abcdef"})
	require.NoError(t, err)
	return label.ID
}

func (r *giteaRepo) labelID(t *testing.T, number int64, name string) int64 {
	t.Helper()
	got, _, err := r.client.Issues.GetIssueLabels(t.Context(), r.owner, r.name, number, gitea.ListLabelsOptions{})
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, name, got[0].Name)
	return got[0].ID
}

func (r *giteaRepo) assignees(t *testing.T, number int64) []string {
	t.Helper()
	pr, _, err := r.client.PullRequests.GetPullRequest(t.Context(), r.owner, r.name, number)
	require.NoError(t, err)
	var names []string
	for _, user := range pr.Assignees {
		names = append(names, user.UserName)
	}
	return names
}

func (r *giteaRepo) reviewers(t *testing.T, number int64) []string {
	t.Helper()
	reviews, _, err := r.client.PullRequests.ListPullReviews(t.Context(), r.owner, r.name, number, gitea.ListPullReviewsOptions{})
	require.NoError(t, err)
	var names []string
	for _, review := range reviews {
		if review.State == gitea.ReviewStateRequestReview && review.Reviewer != nil {
			names = append(names, review.Reviewer.UserName)
		}
	}
	return names
}

func (r *giteaRepo) initialDraft() update {
	return update{version: "v2", title: "WIP: " + initialTitle}
}

func (r *giteaRepo) mergeScheduled(t *testing.T, number int64) bool {
	t.Helper()
	var scheduled bool
	var opts gitea.ListIssueCommentOptions
	for {
		events, resp, err := r.client.Issues.ListIssueTimeline(t.Context(), r.owner, r.name, number, opts)
		require.NoError(t, err)
		for _, event := range events {
			switch event.Type {
			case "pull_scheduled_merge":
				scheduled = true
			case "pull_cancel_scheduled_merge":
				scheduled = false
			}
		}
		if resp.NextPage == 0 {
			return scheduled
		}
		opts.Page = resp.NextPage
	}
}

func (r *giteaRepo) passCheck(t *testing.T, pr pullRequest) {
	t.Helper()
	status, _, err := r.client.Repositories.CreateStatus(t.Context(), r.owner, r.name, pr.sha,
		gitea.CreateStatusOption{Context: "ci", State: gitea.StatusSuccess})
	require.NoError(t, err)
	require.Equal(t, "ci", status.Context)
	require.Equal(t, gitea.StatusSuccess, status.State)
}

func (r *giteaRepo) requireCIAbsent(t *testing.T, sha string) {
	t.Helper()
	checks, _, err := r.client.Repositories.ListStatusesBySHA(t.Context(), r.owner, r.name, sha, gitea.ListStatusesOption{})
	require.NoError(t, err)
	for _, status := range checks {
		require.NotEqual(t, "ci", status.Context)
	}
}

func (r *giteaRepo) waitMerged(t *testing.T, number int64) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		pr, _, err := r.client.PullRequests.GetPullRequest(t.Context(), r.owner, r.name, number)
		require.NoError(c, err)
		require.True(c, pr.HasMerged, "PR #%d is still waiting for a merge", number)
	}, 15*time.Second, 100*time.Millisecond)
}
