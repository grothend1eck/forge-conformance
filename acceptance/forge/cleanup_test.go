//go:build acceptance

package forge_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/acceptance"
)

type cleanupRepository interface {
	repository
	revertChange(t *testing.T, pr pullRequest)
}

var cleanup = acceptance.Define("cleanup", acceptance.Cases[cleanupRepository]{
	"empty-request": func(t *testing.T, repo cleanupRepository) {
		repo.run(t, "apply", update{version: "v2"})
		pr := openRequest(t, repo, "v2")
		repo.revertChange(t, pr)
		empty := openRequest(t, repo, "v1")
		require.Equal(t, pr.number, empty.number)
		require.NotEqual(t, pr.sha, empty.sha)

		repo.run(t, "apply", update{version: "v1"})
		all := repo.requests(t)
		require.Len(t, all, 1)
		require.Equal(t, pr.number, all[0].number)
		require.False(t, all[0].open)
		require.Equal(t, versionFile("v1"), repo.file(t, pr.base))
	},
})

type forkRepository interface {
	repository
	openFromFork(t *testing.T) int64
}

var ignoreForks = acceptance.Define("ignore-forks", acceptance.Cases[forkRepository]{
	"same-branch-name": func(t *testing.T, repo forkRepository) {
		number := repo.openFromFork(t)
		start := repo.requests(t)
		require.Len(t, start, 1)
		require.Equal(t, number, start[0].number)
		require.Equal(t, repo.baseBranch(), start[0].base)
		require.Equal(t, workingBranch(repo.baseBranch()), start[0].head)
		require.True(t, start[0].open)
		repo.run(t, "apply", update{version: "v2"})
		all := repo.requests(t)
		require.Len(t, all, 2)
		fork, pr := all[0], all[1]
		if fork.number != number {
			fork, pr = pr, fork
		}
		require.Equal(t, start[0], fork)
		require.NotEqual(t, fork.number, pr.number)
		require.True(t, pr.open)
		require.Equal(t, fork.head, pr.head)
		require.Equal(t, fork.base, pr.base)
		require.Equal(t, initialTitle, pr.title)
		require.Equal(t, repo.branches(t)[pr.head], pr.sha)
		require.Equal(t, versionFile("v2"), repo.file(t, pr.sha))
	},
})
