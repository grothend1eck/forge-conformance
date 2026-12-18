//go:build acceptance && !hosted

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

func TestPullRequests(t *testing.T) {
	for name, image := range map[string]string{
		"gitea":   "gitea/gitea:28.2.0@sha256:30777c91280d973fa02be48b1ade735bd6859e8f6f7af3b4444d519437852504",
		"forgejo": "data.forgejo.org/forgejo/forgejo:17.0.0@sha256:06d38310de496a10186d952bdad5ca764c153c8023ede8dfa0944c79a1dc5412",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := startGitea(t, name, image)
			t.Run("publish", acceptance.Parallel(s.newRepo, checkPublication))
			t.Run("draft", acceptance.Parallel(s.newRepo, checkDraftPreservation))
			t.Run("auto-merge", acceptance.Parallel(s.newRepo, checkAutoMerge))
			t.Run("draft-prevents-auto-merge", acceptance.Parallel(s.newRepo, checkDraftPreventsAutoMerge))
		})
	}
}

const (
	owner = "maintainer"
	bot   = "updatecli-bot"
)

type giteaServer struct {
	url, token string
	ownerAuth  gitea.ClientOption
}

func startGitea(t *testing.T, name, image string) *giteaServer {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	prefix := strings.ToUpper(name) + "__"
	const port = "3000/tcp"
	c, err := testcontainers.Run(ctx, image,
		testcontainers.WithEnv(map[string]string{
			prefix + "database__DB_TYPE":                "sqlite3",
			prefix + "security__INSTALL_LOCK":           "true",
			prefix + "server__OFFLINE_MODE":             "true",
			prefix + "server__DISABLE_SSH":              "true",
			prefix + "service__DISABLE_REGISTRATION":    "true",
			prefix + "picture__ENABLE_FEDERATED_AVATAR": "false",
			prefix + "cron.update_checker__ENABLED":     "false",
			prefix + "actions__ENABLED":                 "false",
		}),
		testcontainers.WithExposedPorts(port),
		testcontainers.WithHostConfigModifier(func(cfg *container.HostConfig) {
			cfg.PortBindings = network.PortMap{network.MustParsePort(port): {{HostIP: netip.MustParseAddr("127.0.0.1")}}}
		}),
		testcontainers.WithWaitStrategy(wait.ForHTTP("/api/v1/version").
			WithPort(port).WithForcedIPv4LocalHost().WithStartupTimeout(90*time.Second)),
	)
	testcontainers.CleanupContainer(t, c)
	require.NoError(t, err)
	mapped, err := c.MappedPort(ctx, port)
	require.NoError(t, err)
	url := "http://127.0.0.1:" + mapped.Port()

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
	s := &giteaServer{url: url, ownerAuth: createUser(owner)}
	actor := s.newClient(t, createUser(bot))
	token, _, err := actor.Users.CreateAccessToken(ctx, gitea.CreateAccessTokenOption{
		Name: "acceptance", Scopes: []gitea.AccessTokenScope{"write:repository", "write:issue", "read:user"},
	})
	require.NoError(t, err)
	require.NotEmpty(t, token.Token)
	s.token = token.Token
	return s
}

func (s *giteaServer) newClient(t *testing.T, auth gitea.ClientOption) *gitea.Client {
	t.Helper()
	client, err := gitea.NewClient(s.url, auth, gitea.SetHTTPClient(&http.Client{Timeout: 15 * time.Second}))
	require.NoError(t, err)
	return client
}

type giteaRepo struct {
	*giteaServer
	client *gitea.Client
	name   string
}

func (s *giteaServer) newRepo(t *testing.T) *giteaRepo {
	t.Helper()
	name := "app-" + strings.ToLower(rand.Text())
	// The SDK initializes its services lazily on the first request.
	client := s.newClient(t, s.ownerAuth)
	repos := client.Repositories
	_, _, err := repos.CreateRepo(t.Context(), gitea.CreateRepoOption{
		Name: name, Private: true, AutoInit: true, DefaultBranch: "main",
	})
	require.NoError(t, err)
	_, _, err = repos.CreateFile(t.Context(), owner, name, "version.yaml", gitea.CreateFileOptions{
		FileOptions: gitea.FileOptions{BranchName: "main", NewBranchName: "stable"},
		Content:     base64.StdEncoding.EncodeToString([]byte(versionFile("v1"))),
	})
	require.NoError(t, err)
	_, err = repos.AddCollaborator(t.Context(), owner, name, bot, gitea.AddCollaboratorOption{Permission: new(gitea.AccessModeWrite)})
	require.NoError(t, err)
	return &giteaRepo{giteaServer: s, client: client, name: name}
}

func (r *giteaRepo) baseBranch() string { return "stable" }

func (r *giteaRepo) run(t *testing.T, mode string, change update) string {
	t.Helper()
	return change.run(t, mode, bot, r.token,
		"UPDATECLI_GITEA_USERNAME="+bot, "UPDATECLI_GITEA_TOKEN="+r.token,
		"FORGE=gitea", "FORGE_URL="+r.url, "OWNER="+owner, "REPOSITORY="+r.name, "BRANCH="+r.baseBranch())
}

func (r *giteaRepo) branches(t *testing.T) map[string]string {
	t.Helper()
	refs, _, err := r.client.Git.ListAllGitRefs(t.Context(), owner, r.name)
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
	content, _, err := r.client.Repositories.GetFile(t.Context(), owner, r.name, ref, "version.yaml")
	require.NoError(t, err)
	return string(content)
}

func (r *giteaRepo) requests(t *testing.T) []pullRequest {
	t.Helper()
	prs, _, err := r.client.PullRequests.ListRepoPullRequests(t.Context(), owner, r.name, gitea.ListPullRequestsOptions{State: gitea.StateAll})
	require.NoError(t, err)
	var requests []pullRequest
	for _, pr := range prs {
		require.NotNil(t, pr.Base)
		require.NotNil(t, pr.Head)
		requests = append(requests, pullRequest{
			number: pr.Index, title: pr.Title, base: pr.Base.Ref, head: pr.Head.Ref,
			sha: pr.Head.Sha, open: pr.State == gitea.StateOpen, draft: pr.Draft,
		})
	}
	return requests
}

func (r *giteaRepo) markDraft(t *testing.T, pr pullRequest) {
	t.Helper()
	_, _, err := r.client.PullRequests.EditPullRequest(t.Context(), owner, r.name, pr.number,
		gitea.EditPullRequestOption{Title: "WIP: " + pr.title})
	require.NoError(t, err)
}

func (r *giteaRepo) mergeScheduled(t *testing.T, number int64) bool {
	t.Helper()
	events, _, err := r.client.Issues.ListIssueTimeline(t.Context(), owner, r.name, number, gitea.ListIssueCommentOptions{})
	require.NoError(t, err)
	for _, event := range events {
		if event.Type == "pull_scheduled_merge" {
			return true
		}
	}
	return false
}

func (r *giteaRepo) requireCheck(t *testing.T) {
	t.Helper()
	_, _, err := r.client.Repositories.CreateBranchProtection(t.Context(), owner, r.name, gitea.CreateBranchProtectionOption{
		RuleName: r.baseBranch(), EnableStatusCheck: true, StatusCheckContexts: []string{"ci"},
	})
	require.NoError(t, err)
}

func (r *giteaRepo) passCheck(t *testing.T, sha string) {
	t.Helper()
	_, _, err := r.client.Repositories.CreateStatus(t.Context(), owner, r.name, sha,
		gitea.CreateStatusOption{Context: "ci", State: gitea.StatusSuccess})
	require.NoError(t, err)
}

func (r *giteaRepo) waitMerged(t *testing.T, number int64) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		pr, _, err := r.client.PullRequests.GetPullRequest(t.Context(), owner, r.name, number)
		require.NoError(c, err)
		require.True(c, pr.HasMerged, "PR #%d is still waiting for a merge", number)
	}, 15*time.Second, 100*time.Millisecond)
}
