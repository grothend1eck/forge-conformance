//go:build acceptance

package forge_test

import (
	"context"
	"crypto/rand"
	"io"
	"log"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/updatecli/updatecli/acceptance"
	gl "gitlab.com/gitlab-org/api/client-go"
)

const gitLabImage = "gitlab/gitlab-ce:19.3.9-ce.0@sha256:7cb320e8da464484b270b5442d2e626d08cb12981219df703dd0caccee78072e"

type gitLabServer struct {
	url, token          string
	client, maintainer  *gl.Client
	botID, maintainerID int64
}

func gitLabInstance() acceptance.Implementation {
	var s gitLabServer
	repo := func(t *testing.T) repository { return s.newRepo(t) }
	protected := func(t *testing.T) protectedRepository { return s.newRepo(t) }
	labeled := func(t *testing.T) labelRepository { return s.newRepo(t) }
	people := func(t *testing.T) peopleRepository { return s.newRepo(t) }
	branch := func(t *testing.T) lookup { return s.newRepo(t).branchLookup() }
	tag := func(t *testing.T) lookup {
		r := s.newRepo(t)
		return r.tagLookup(t, r.createTag)
	}
	return acceptance.Implementation{
		Start:         s.start,
		ParallelCases: true,
		Capabilities: []acceptance.Binding{
			publication.Bind(func(t *testing.T) repository {
				r := s.newRepo(t)
				// GitLab can serve this cached list after Updatecli pushes its branch.
				opts := &gl.ListBranchesOptions{ListOptions: gl.ListOptions{PerPage: 30}}
				branches, _, err := s.client.Branches.ListBranches(r.id, opts, gl.WithContext(t.Context()))
				require.NoError(t, err)
				require.Len(t, branches, 2)
				return r
			}),
			missingBranch.Bind(func(t *testing.T) branchOverride {
				return branchOverride{s.newRepo(t), `get GitLab branch "absent"`}
			}),
			description.Bind(repo),
			draftTitle.Bind(func(t *testing.T) draftRepository { return s.newRepo(t) }),
			customDraftPrefix.NotApplicable(),
			autoMergeCreate.Bind(protected),
			autoMergeUpdate.Bind(protected),
			deleteAfterMerge.Bind(protected),
			draftAutoMerge.Bind(func(t *testing.T) draftMergeRepository { return s.newRepo(t) }),
			labels.Bind(labeled),
			createLabel.Bind(labeled),
			existingLabelsOnly.Gap(),
			exclusiveLabels.NotApplicable(),
			preserveLabels.Gap(),
			assignees.Bind(people),
			reviewers.Bind(people),
			reviewBeforeMerge.Untested(),
			cleanup.Gap(),
			ignoreForks.Bind(func(t *testing.T) forkRepository { return s.newRepo(t) }),
			anonymousRead.Bind(s.anonymous),
			organizationLabels.Bind(s.organizationRepo),
			checkout.Bind(func(t *testing.T) project { return s.newRepo(t).project }),
			search.Bind(func(t *testing.T) searchFixture {
				group := s.newGroup(t)
				r := s.createRepo(t, &group.ID)
				s.createRepo(t, &group.ID)
				return searchFixture{r.project, r.name, "main"}
			}),
			branches.Bind(branch),
			branchAge.Bind(branch),
			tags.Bind(tag),
			tagAge.Bind(tag),
			latestTag.Bind(s.tagHistory),
			releases.Bind(s.released),
			releaseTypes.NotApplicable(),
			emptyReleases.Bind(func(t *testing.T) project { return s.newRepo(t).project }),
			releaseAge.Bind(s.released),
			releaseNotes.Bind(s.released),
			tagNotes.Gap(),
			publishRelease.Bind(func(t *testing.T) releaseTarget {
				r := s.newRepo(t)
				return releaseTarget{r.project, r}
			}),
		},
	}
}

func (s *gitLabServer) start(t *testing.T) {
	t.Helper()
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	const port = "80/tcp"
	c, err := testcontainers.Run(ctx, gitLabImage,
		testcontainers.WithLogger(log.New(io.Discard, "", 0)),
		testcontainers.WithExposedPorts(port),
		testcontainers.WithHostConfigModifier(func(cfg *container.HostConfig) {
			cfg.ShmSize = 256 << 20
			cfg.PortBindings = network.PortMap{network.MustParsePort(port): {{HostIP: netip.MustParseAddr("127.0.0.1")}}}
			cfg.ExtraHosts = []string{"version.gitlab.com:127.0.0.1"}
		}),
		testcontainers.WithEnv(map[string]string{
			"GITLAB_DISABLE_OPENSSH": "true",
			"GITLAB_SKIP_TAIL_LOGS":  "true",
			"GITLAB_OMNIBUS_CONFIG": `
external_url 'http://localhost'
puma['worker_processes'] = 0
# Leave threads for Gitaly callbacks during parallel pushes.
puma['max_threads'] = 12
prometheus_monitoring['enable'] = false
gitlab_kas['enable'] = false
gitlab_rails['gitlab_email_enabled'] = false
gitlab_rails['display_initial_root_password'] = false
gitlab_rails['store_initial_root_password'] = false
gitlab_rails['initial_gitlab_product_usage_data'] = false
gitlab_rails['usage_ping_enabled'] = false
gitlab_rails['rake_cache_clear'] = false`,
		}),
		testcontainers.WithWaitStrategyAndDeadline(8*time.Minute, wait.ForExec([]string{
			"curl", "--silent", "--fail", "--max-time", "5", "http://127.0.0.1/-/readiness?all=1",
		}).WithPollInterval(2*time.Second).WithStartupTimeout(8*time.Minute)),
	)
	testcontainers.CleanupContainer(t, c)
	require.NoError(t, err)
	mapped, err := c.MappedPort(ctx, port)
	require.NoError(t, err)
	s.url = "http://127.0.0.1:" + mapped.Port()

	// Only bootstrap needs Rails. Both API clients run as ordinary users.
	const bootstrap = `
ApplicationSetting.current.update!(signup_enabled: false, version_check_enabled: false)
%w[updatecli reviewer].each do |login|
  result = Users::CreateService.new(User.find_by!(username: 'root'),
    username: login, email: "#{login}@example.test", name: login,
    organization_id: Organizations::Organization.first.id,
    force_random_password: true, skip_confirmation: true).execute
  user = result.payload[:user]
  abort unless result.success? && user.active? && !user.admin?
  # Allow runs to cross midnight UTC, when GitLab expires tokens.
  token = user.personal_access_tokens.build(name: 'acceptance', scopes: ['api'], expires_at: Date.current + 2)
  token.set_token(ENV.fetch(login.upcase))
  token.save!
end`
	s.token = "glpat-" + rand.Text()[:20]
	reviewer := "glpat-" + rand.Text()[:20]
	code, _, err := c.Exec(ctx, []string{"gitlab-rails", "runner", bootstrap},
		tcexec.WithEnv([]string{"UPDATECLI=" + s.token, "REVIEWER=" + reviewer}))
	require.NoError(t, err)
	require.Zero(t, code, "initialize GitLab users")
	client := func(token, name string) (*gl.Client, int64) {
		t.Helper()
		api, err := gl.NewClient(token, gl.WithBaseURL(s.url), gl.WithoutRetries(),
			gl.WithHTTPClient(&http.Client{Timeout: 20 * time.Second}))
		require.NoError(t, err)
		user, _, err := api.Users.CurrentUser(gl.WithContext(ctx))
		require.NoError(t, err)
		require.Equal(t, name, user.Username)
		require.False(t, user.IsAdmin)
		return api, user.ID
	}
	s.client, s.botID = client(s.token, "updatecli")
	s.maintainer, s.maintainerID = client(reviewer, "reviewer")
}

type gitLabRepo struct {
	project
	server *gitLabServer
	id     int64
}

func (s *gitLabServer) newRepo(t *testing.T) *gitLabRepo {
	t.Helper()
	return s.createRepo(t, nil)
}

func (s *gitLabServer) anonymous(t *testing.T) publicProject {
	t.Helper()
	r := s.newRepo(t)
	_, _, err := s.maintainer.RepositoryFiles.CreateFile(r.id, "README.md", &gl.CreateFileOptions{
		Branch: &r.branch, Content: new("# App\n"), CommitMessage: new("Add README"),
	}, gl.WithContext(t.Context()))
	require.NoError(t, err)
	r.createRelease(t, "v1.9.0")
	r.createRelease(t, "v1.10.0")
	r.createTag(t, "v2.0.0")
	// All tags point at the same commit, so use GitLab's order for "latest".
	tags, _, err := s.client.Tags.ListTags(r.id, nil, gl.WithContext(t.Context()))
	require.NoError(t, err)
	require.Len(t, tags, 3)
	r.user, r.token = "", ""
	return publicProject{r.project, tags[0].Name, func(t *testing.T) {
		t.Helper()
		_, _, err := s.maintainer.Projects.EditProject(r.id, &gl.EditProjectOptions{
			Visibility: new(gl.PublicVisibility),
		}, gl.WithContext(t.Context()))
		require.NoError(t, err)
	}}
}

func (s *gitLabServer) newGroup(t *testing.T) *gl.Group {
	t.Helper()
	name := "org-" + strings.ToLower(rand.Text())
	group, _, err := s.maintainer.Groups.CreateGroup(&gl.CreateGroupOptions{
		Name: &name, Path: &name, Visibility: new(gl.PrivateVisibility),
	}, gl.WithContext(t.Context()))
	require.NoError(t, err)
	return group
}

func (s *gitLabServer) organizationRepo(t *testing.T) organizationRepository {
	return s.createRepo(t, &s.newGroup(t).ID)
}

func (s *gitLabServer) createRepo(t *testing.T, namespace *int64) *gitLabRepo {
	t.Helper()
	api := gl.WithContext(t.Context())
	name := "app-" + strings.ToLower(rand.Text())
	p, _, err := s.maintainer.Projects.CreateProject(&gl.CreateProjectOptions{
		Name: &name, NamespaceID: namespace, Visibility: new(gl.PrivateVisibility), AutoDevopsEnabled: new(false),
		OnlyAllowMergeIfPipelineSucceeds: new(true), RemoveSourceBranchAfterMerge: new(false),
	}, api)
	require.NoError(t, err)
	require.True(t, p.OnlyAllowMergeIfPipelineSucceeds)
	require.False(t, p.RemoveSourceBranchAfterMerge)
	member, _, err := s.maintainer.ProjectMembers.AddProjectMember(p.ID, &gl.AddProjectMemberOptions{
		UserID: s.botID, AccessLevel: new(gl.DeveloperPermissions),
	}, api)
	require.NoError(t, err)
	require.Equal(t, gl.DeveloperPermissions, member.AccessLevel)
	_, _, err = s.maintainer.RepositoryFiles.CreateFile(p.ID, "version.yaml", &gl.CreateFileOptions{
		Branch: new("main"), Content: new(versionFile("v0")), CommitMessage: new("Set initial version"),
	}, api)
	require.NoError(t, err)
	_, _, err = s.maintainer.RepositoryFiles.UpdateFile(p.ID, "version.yaml", &gl.UpdateFileOptions{
		Branch: new("stable"), StartBranch: new("main"), Content: new(versionFile("v1")), CommitMessage: new("Prepare stable"),
	}, api)
	require.NoError(t, err)
	r := &gitLabRepo{
		project: project{kind: "gitlab", url: s.url, owner: p.Namespace.FullPath, name: name, branch: "stable", user: "updatecli", token: s.token},
		server:  s, id: p.ID,
	}
	// The maintainer can push before the Developer can clone the project.
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		refs, err := r.remoteBranches(t.Context())
		require.NoError(c, err)
		require.NotEmpty(c, refs[r.branch])
	}, 10*time.Second, 100*time.Millisecond)
	return r
}

func (r *gitLabRepo) branches(t *testing.T) map[string]string {
	t.Helper()
	refs, err := r.remoteBranches(t.Context())
	require.NoError(t, err)
	return refs
}

func (r *gitLabRepo) remoteBranches(ctx context.Context) (map[string]string, error) {
	// GitLab's branches endpoint can still list the previous head after a push.
	remote := git.NewRemote(memory.NewStorage(), &config.RemoteConfig{
		Name: "origin", URLs: []string{r.url + "/" + r.owner + "/" + r.name + ".git"},
	})
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	branches, err := remote.ListContext(ctx, &git.ListOptions{Auth: &githttp.BasicAuth{Username: r.user, Password: r.token}})
	if err != nil {
		return nil, err
	}
	refs := make(map[string]string)
	for _, branch := range branches {
		if branch.Name().IsBranch() {
			refs[branch.Name().Short()] = branch.Hash().String()
		}
	}
	return refs, nil
}

func (r *gitLabRepo) file(t *testing.T, ref string) string {
	t.Helper()
	content, _, err := r.server.client.RepositoryFiles.GetRawFile(r.id, "version.yaml",
		&gl.GetRawFileOptions{Ref: &ref}, gl.WithContext(t.Context()))
	require.NoError(t, err)
	return string(content)
}

func (r *gitLabRepo) requests(t *testing.T) []pullRequest {
	t.Helper()
	api := gl.WithContext(t.Context())
	mrs, resp, err := r.server.client.MergeRequests.ListProjectMergeRequests(r.id,
		&gl.ListProjectMergeRequestsOptions{Scope: new("all")}, api)
	require.NoError(t, err)
	require.Zero(t, resp.NextPage)
	var requests []pullRequest
	for _, listed := range mrs {
		require.Equal(t, r.id, listed.TargetProjectID)
		// The merge request diff is computed asynchronously after each push.
		sha := listed.SHA
		if listed.SourceProjectID == r.id {
			sha = r.branches(t)[listed.SourceBranch]
		}
		require.NotEmpty(t, sha)
		var mr *gl.MergeRequest
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			got, _, err := r.server.client.MergeRequests.GetMergeRequest(r.id, listed.IID, nil, api)
			require.NoError(c, err)
			require.Equal(c, sha, got.SHA)
			require.Equal(c, sha, got.DiffRefs.HeadSha)
			mr = got
		}, 30*time.Second, 200*time.Millisecond)
		requests = append(requests, pullRequest{
			number: mr.IID, title: mr.Title, body: mr.Description, head: mr.SourceBranch, base: mr.TargetBranch,
			sha: mr.SHA, open: mr.State == "opened", draft: mr.Draft,
		})
	}
	return requests
}

func (r *gitLabRepo) openFromFork(t *testing.T) int64 {
	t.Helper()
	api := gl.WithContext(t.Context())
	client := r.server.client
	fork, _, err := client.Projects.ForkProject(r.id, &gl.ForkProjectOptions{}, api)
	require.NoError(t, err)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		_, _, err := client.Branches.GetBranch(fork.ID, r.branch, api)
		require.NoError(c, err)
	}, time.Minute, time.Second)
	head := workingBranch(r.branch)
	_, _, err = client.RepositoryFiles.CreateFile(fork.ID, "fork.txt", &gl.CreateFileOptions{
		Branch: &head, StartBranch: &r.branch, Content: new("unrelated change"), CommitMessage: new("Edit from fork"),
	}, api)
	require.NoError(t, err)
	mr, _, err := client.MergeRequests.CreateMergeRequest(fork.ID, &gl.CreateMergeRequestOptions{
		Title: new("From another repository"), SourceBranch: &head, TargetBranch: &r.branch, TargetProjectID: &r.id,
	}, api)
	require.NoError(t, err)
	require.NotEqual(t, mr.SourceProjectID, mr.TargetProjectID)
	return mr.IID
}

func (r *gitLabRepo) initialDraft() update {
	return update{version: "v2", title: "Draft: " + initialTitle}
}

func (r *gitLabRepo) markDraft(t *testing.T, pr pullRequest) {
	t.Helper()
	_, _, err := r.server.maintainer.MergeRequests.UpdateMergeRequest(r.id, pr.number,
		&gl.UpdateMergeRequestOptions{Title: new("Draft: " + pr.title)}, gl.WithContext(t.Context()))
	require.NoError(t, err)
}

func (r *gitLabRepo) mergeScheduled(t *testing.T, number int64) bool {
	t.Helper()
	return r.request(t, number).MergeWhenPipelineSucceeds
}

func (r *gitLabRepo) request(t *testing.T, number int64) *gl.MergeRequest {
	t.Helper()
	mr, _, err := r.server.client.MergeRequests.GetMergeRequest(r.id, number, nil, gl.WithContext(t.Context()))
	require.NoError(t, err)
	return mr
}

func (r *gitLabRepo) existingLabel(t *testing.T, name string) {
	t.Helper()
	_, _, err := r.server.maintainer.Labels.CreateLabel(r.id,
		&gl.CreateLabelOptions{Name: &name, Color: new("#abcdef")}, gl.WithContext(t.Context()))
	require.NoError(t, err)
}

func (r *gitLabRepo) unusedLabel(t *testing.T) string {
	t.Helper()
	r.requireLabelAbsent(t, "dependencies")
	return "dependencies"
}

func (r *gitLabRepo) requireLabelAbsent(t *testing.T, name string) {
	t.Helper()
	labels, _, err := r.server.client.Labels.ListLabels(r.id, nil, gl.WithContext(t.Context()))
	require.NoError(t, err)
	for _, label := range labels {
		require.NotEqual(t, name, label.Name)
	}
}

func (r *gitLabRepo) labels(t *testing.T, number int64) []string {
	return r.request(t, number).Labels
}

func (r *gitLabRepo) createOrganizationLabel(t *testing.T, name string) int64 {
	t.Helper()
	label, _, err := r.server.maintainer.GroupLabels.CreateGroupLabel(r.owner,
		&gl.CreateGroupLabelOptions{Name: &name, Color: new("#abcdef")}, gl.WithContext(t.Context()))
	require.NoError(t, err)
	return label.ID
}

func (r *gitLabRepo) labelID(t *testing.T, number int64, name string) int64 {
	t.Helper()
	require.Contains(t, r.request(t, number).Labels, name)
	labels, _, err := r.server.client.Labels.ListLabels(r.id, &gl.ListLabelsOptions{
		Search: &name, IncludeAncestorGroups: new(true),
	}, gl.WithContext(t.Context()))
	require.NoError(t, err)
	require.Len(t, labels, 1)
	require.False(t, labels[0].IsProjectLabel)
	return labels[0].ID
}

func (r *gitLabRepo) addLabel(t *testing.T, number int64, name string) {
	t.Helper()
	_, _, err := r.server.maintainer.MergeRequests.UpdateMergeRequest(r.id, number,
		&gl.UpdateMergeRequestOptions{AddLabels: &gl.LabelOptions{name}}, gl.WithContext(t.Context()))
	require.NoError(t, err)
}

func (r *gitLabRepo) participant() string { return strconv.FormatInt(r.server.maintainerID, 10) }

func (r *gitLabRepo) createTag(t *testing.T, tag string) {
	t.Helper()
	_, _, err := r.server.client.Tags.CreateTag(r.id, &gl.CreateTagOptions{TagName: &tag, Ref: &r.branch}, gl.WithContext(t.Context()))
	require.NoError(t, err)
}

func (s *gitLabServer) tagHistory(t *testing.T) lookup {
	t.Helper()
	r := s.newRepo(t)
	r.pushTags(t)
	opts := &gl.ListTagsOptions{ListOptions: gl.ListOptions{Page: 1, PerPage: 100}}
	first, resp, err := s.client.Tags.ListTags(r.id, opts, gl.WithContext(t.Context()))
	require.NoError(t, err)
	require.Len(t, first, 100)
	require.EqualValues(t, 2, resp.NextPage)
	opts.Page = resp.NextPage
	last, _, err := s.client.Tags.ListTags(r.id, opts, gl.WithContext(t.Context()))
	require.NoError(t, err)
	require.Len(t, last, 1)
	for _, tag := range first {
		require.NotEqual(t, last[0].Name, tag.Name)
	}
	return lookup{project: r.project, kind: "gitlab/tag", want: first[0].Name, other: last[0].Name}
}

func (s *gitLabServer) released(t *testing.T) lookup {
	t.Helper()
	r := s.newRepo(t)
	r.createTag(t, "v1.11.0")
	return r.releaseLookup(t, r.createRelease)
}

func (r *gitLabRepo) createRelease(t *testing.T, tag string) {
	t.Helper()
	_, _, err := r.server.client.Releases.CreateRelease(r.id, &gl.CreateReleaseOptions{
		TagName: &tag, Ref: &r.branch, Name: &tag, Description: new("Changes in " + tag),
	}, gl.WithContext(t.Context()))
	require.NoError(t, err)
}

func (r *gitLabRepo) listReleases(t *testing.T) []publishedRelease {
	t.Helper()
	releases, err := gl.ScanAndCollect(func(page gl.PaginationOptionFunc) ([]*gl.Release, *gl.Response, error) {
		return r.server.client.Releases.ListReleases(r.id, nil, gl.WithContext(t.Context()), page)
	})
	require.NoError(t, err)
	var all []publishedRelease
	for _, release := range releases {
		all = append(all, publishedRelease{release.TagName, release.Name})
	}
	return all
}

func gitLabIDs(users []*gl.BasicUser) []string {
	var ids []string
	for _, user := range users {
		ids = append(ids, strconv.FormatInt(user.ID, 10))
	}
	return ids
}

func (r *gitLabRepo) assignees(t *testing.T, number int64) []string {
	return gitLabIDs(r.request(t, number).Assignees)
}

func (r *gitLabRepo) reviewers(t *testing.T, number int64) []string {
	return gitLabIDs(r.request(t, number).Reviewers)
}

func (r *gitLabRepo) requireCIAbsent(t *testing.T, sha string) {
	t.Helper()
	statuses, _, err := r.server.client.Commits.GetCommitStatuses(r.id, sha, nil, gl.WithContext(t.Context()))
	require.NoError(t, err)
	require.Empty(t, statuses)
}

func (r *gitLabRepo) passCheck(t *testing.T, pr pullRequest) {
	t.Helper()
	api := gl.WithContext(t.Context())
	opts := gl.SetCommitStatusOptions{State: gl.Running, Ref: &pr.head, Name: new("acceptance")}
	job, _, err := r.server.client.Commits.SetCommitStatus(r.id, pr.sha, &opts, api)
	require.NoError(t, err)
	require.Positive(t, job.PipelineID)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		mr, _, err := r.server.client.MergeRequests.GetMergeRequest(r.id, pr.number, nil, api)
		require.NoError(c, err)
		require.NotNil(c, mr.HeadPipeline)
		require.Equal(c, job.PipelineID, mr.HeadPipeline.ID)
		require.Equal(c, pr.sha, mr.HeadPipeline.SHA)
		require.Equal(c, "running", mr.HeadPipeline.Status)
	}, 20*time.Second, 200*time.Millisecond)
	opts.State, opts.PipelineID = gl.Success, &job.PipelineID
	completed, _, err := r.server.client.Commits.SetCommitStatus(r.id, pr.sha, &opts, api)
	require.NoError(t, err)
	require.Equal(t, pr.sha, completed.SHA)
	require.Equal(t, job.PipelineID, completed.PipelineID)
}

func (r *gitLabRepo) waitMerged(t *testing.T, number int64) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		mr, _, err := r.server.client.MergeRequests.GetMergeRequest(r.id, number, nil, gl.WithContext(t.Context()))
		require.NoError(c, err)
		require.Equal(c, "merged", mr.State)
	}, time.Minute, 300*time.Millisecond)
}
