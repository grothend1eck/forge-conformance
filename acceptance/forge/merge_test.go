//go:build acceptance

package forge_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/acceptance"
)

type protectedRepository interface {
	repository
	mergeScheduled(t *testing.T, number int64) bool
	requireCIAbsent(t *testing.T, sha string)
	passCheck(t *testing.T, pr pullRequest)
	waitMerged(t *testing.T, number int64)
}

var reviewBeforeMerge = acceptance.Define("review-before-merge", acceptance.Cases[protectedRepository]{
	"on-create": func(t *testing.T, repo protectedRepository) {
		checkReviewFailure(t, repo, "v2")
	},
	"on-update": func(t *testing.T, repo protectedRepository) {
		repo.run(t, "apply", update{version: "v2"})
		first := openRequest(t, repo, "v2")
		next := checkReviewFailure(t, repo, "v3")
		require.Equal(t, first.number, next.number)
	},
})

func checkReviewFailure(t *testing.T, repo protectedRepository, version string) pullRequest {
	t.Helper()
	repo.requireApplyError(t, update{version: version, reviewer: "missing-user", autoMerge: true}, "requesting reviewers")
	pr := openRequest(t, repo, version)
	require.False(t, repo.mergeScheduled(t, pr.number))
	return pr
}

func checkGatedMerge(t *testing.T, repo protectedRepository, pr pullRequest, version string) {
	t.Helper()
	require.True(t, repo.mergeScheduled(t, pr.number), "no auto-merge scheduled for PR #%d", pr.number)
	require.Equal(t, versionFile("v1"), repo.file(t, repo.baseBranch()))
	repo.requireCIAbsent(t, pr.sha)
	repo.passCheck(t, pr)
	repo.waitMerged(t, pr.number)
	require.Equal(t, versionFile(version), repo.file(t, repo.baseBranch()))
}

var autoMergeCreate = acceptance.Define("auto-merge-create", acceptance.Cases[protectedRepository]{
	"required-check": func(t *testing.T, repo protectedRepository) {
		repo.run(t, "apply", update{version: "v2", autoMerge: true})
		checkGatedMerge(t, repo, openRequest(t, repo, "v2"), "v2")
	},
})

var autoMergeUpdate = acceptance.Define("auto-merge-update", acceptance.Cases[protectedRepository]{
	"previous-head-passed": func(t *testing.T, repo protectedRepository) {
		repo.run(t, "apply", update{version: "v2"})
		first := openRequest(t, repo, "v2")
		require.False(t, repo.mergeScheduled(t, first.number))
		repo.passCheck(t, first)

		report := repo.run(t, "apply", update{version: "v3", autoMerge: true})
		next := openRequest(t, repo, "v3")
		require.Equal(t, first.number, next.number)
		require.NotEqual(t, first.sha, next.sha)
		require.Equal(t, "Bump app to v3", next.title)
		require.NotNil(t, report.Actions["bump"])
		require.Equal(t, next.title, report.Actions["bump"].Title)
		checkGatedMerge(t, repo, next, "v3")
	},
})

var deleteAfterMerge = acceptance.Define("delete-after-merge", acceptance.Cases[protectedRepository]{
	"working-branch": func(t *testing.T, repo protectedRepository) {
		repo.run(t, "apply", update{version: "v2", autoMerge: true, deleteBranch: true})
		pr := openRequest(t, repo, "v2")
		checkGatedMerge(t, repo, pr, "v2")
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
			if _, exists := repo.branches(t)[pr.head]; !exists {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("branch %q still exists after merge", pr.head)
	},
})

type draftMergeRepository interface {
	draftRepository
	protectedRepository
	initialDraft() update
}

func checkDraftMerge(t *testing.T, repo protectedRepository, pr pullRequest, version, base string) {
	t.Helper()
	require.True(t, pr.draft)
	require.False(t, repo.mergeScheduled(t, pr.number), "auto-merge scheduled for draft PR #%d", pr.number)
	repo.passCheck(t, pr)
	require.Equal(t, pr, openRequest(t, repo, version))
	require.Equal(t, base, repo.branches(t)[pr.base])
	require.False(t, repo.mergeScheduled(t, pr.number))
}

var draftAutoMerge = acceptance.Define("draft-auto-merge", acceptance.Cases[draftMergeRepository]{
	"on-create": func(t *testing.T, repo draftMergeRepository) {
		base := repo.branches(t)[repo.baseBranch()]
		change := repo.initialDraft()
		change.autoMerge = true
		repo.run(t, "apply", change)
		pr := openRequest(t, repo, change.version)
		require.Equal(t, change.title, pr.title)
		checkDraftMerge(t, repo, pr, change.version, base)
	},
	"remains-draft": func(t *testing.T, repo draftMergeRepository) {
		draft := createDraft(t, repo)
		base := repo.branches(t)[draft.base]
		for _, change := range []update{
			{version: "v3", autoMerge: true},
			{version: "v4", title: "Custom title", autoMerge: true},
		} {
			next := checkDraftUpdate(t, repo, draft, change)
			checkDraftMerge(t, repo, next, change.version, base)
			draft.sha = next.sha
		}
	},
})
