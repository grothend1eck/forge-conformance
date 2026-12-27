//go:build acceptance

package forge_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/updatecli/updatecli/acceptance"
)

var description = acceptance.Define("description", acceptance.Cases[repository]{
	"custom": func(t *testing.T, repo repository) {
		repo.run(t, "apply", update{version: "v2", body: "See the v2 notes."})
		pr := openRequest(t, repo, "v2")
		require.Contains(t, pr.body, "See the v2 notes.")

		repo.run(t, "apply", update{version: "v3", body: "See the v3 notes."})
		next := openRequest(t, repo, "v3")
		require.Equal(t, pr.number, next.number)
		require.Contains(t, next.body, "See the v3 notes.")
		require.NotContains(t, next.body, "See the v2 notes.")
	},
})

type labelRepository interface {
	repository
	existingLabel(t *testing.T, name string)
	unusedLabel(t *testing.T) string
	requireLabelAbsent(t *testing.T, name string)
	labels(t *testing.T, number int64) []string
	addLabel(t *testing.T, number int64, name string)
}

var labels = acceptance.Define("labels", acceptance.Cases[labelRepository]{
	"create-and-update": func(t *testing.T, repo labelRepository) {
		repo.existingLabel(t, "bug")
		repo.existingLabel(t, "enhancement")
		repo.run(t, "apply", update{version: "v2", label: "bug"})
		pr := openRequest(t, repo, "v2")
		require.Equal(t, []string{"bug"}, repo.labels(t, pr.number))
		repo.run(t, "apply", update{version: "v3", label: "enhancement"})
		require.Equal(t, pr.number, openRequest(t, repo, "v3").number)
		require.Contains(t, repo.labels(t, pr.number), "enhancement")
	},
})

var createLabel = acceptance.Define("create-label", acceptance.Cases[labelRepository]{
	"missing": func(t *testing.T, repo labelRepository) {
		name := repo.unusedLabel(t)
		repo.run(t, "apply", update{version: "v2", label: name})
		pr := openRequest(t, repo, "v2")
		require.Equal(t, []string{name}, repo.labels(t, pr.number))
	},
})

var existingLabelsOnly = acceptance.Define("existing-labels-only", acceptance.Cases[labelRepository]{
	"missing": func(t *testing.T, repo labelRepository) {
		name := repo.unusedLabel(t)
		repo.run(t, "apply", update{version: "v2", label: name, existingLabelsOnly: true})
		pr := openRequest(t, repo, "v2")
		require.Empty(t, repo.labels(t, pr.number))
		repo.requireLabelAbsent(t, name)
	},
})

var preserveLabels = acceptance.Define("preserve-labels", acceptance.Cases[labelRepository]{
	"maintainer-edit": func(t *testing.T, repo labelRepository) {
		repo.existingLabel(t, "bug")
		repo.existingLabel(t, "enhancement")
		repo.run(t, "apply", update{version: "v2", label: "bug"})
		pr := openRequest(t, repo, "v2")
		repo.addLabel(t, pr.number, "documentation")
		require.ElementsMatch(t, []string{"bug", "documentation"}, repo.labels(t, pr.number))
		repo.run(t, "apply", update{version: "v3", label: "enhancement"})
		require.Equal(t, pr.number, openRequest(t, repo, "v3").number)
		want := []string{"bug", "documentation", "enhancement"}
		require.ElementsMatch(t, want, repo.labels(t, pr.number))
		repo.run(t, "apply", update{version: "v4"})
		require.Equal(t, pr.number, openRequest(t, repo, "v4").number)
		require.ElementsMatch(t, want, repo.labels(t, pr.number))
	},
})

type organizationRepository interface {
	labelRepository
	createOrganizationLabel(t *testing.T, name string) int64
	labelID(t *testing.T, number int64, name string) int64
}

var organizationLabels = acceptance.Define("organization-labels", acceptance.Cases[organizationRepository]{
	"existing-label": func(t *testing.T, repo organizationRepository) {
		const name = "dependencies"
		id := repo.createOrganizationLabel(t, name)
		require.Positive(t, id)
		repo.run(t, "apply", update{version: "v2", label: name})
		pr := openRequest(t, repo, "v2")
		require.Equal(t, []string{name}, repo.labels(t, pr.number))
		require.Equal(t, id, repo.labelID(t, pr.number, name))
	},
})

type peopleRepository interface {
	repository
	participant() string
	assignees(t *testing.T, number int64) []string
	reviewers(t *testing.T, number int64) []string
}

var assignees = acceptance.Define("assignees", acceptance.Cases[peopleRepository]{
	"on-create": func(t *testing.T, repo peopleRepository) {
		user := repo.participant()
		repo.run(t, "apply", update{version: "v2", assignee: user})
		pr := openRequest(t, repo, "v2")
		require.Equal(t, []string{user}, repo.assignees(t, pr.number))
		repo.run(t, "apply", update{version: "v3"})
		require.Equal(t, pr.number, openRequest(t, repo, "v3").number)
		require.Equal(t, []string{user}, repo.assignees(t, pr.number))
	},
})

var reviewers = acceptance.Define("reviewers", acceptance.Cases[peopleRepository]{
	"on-update": func(t *testing.T, repo peopleRepository) {
		repo.run(t, "apply", update{version: "v2"})
		pr := openRequest(t, repo, "v2")
		require.Empty(t, repo.reviewers(t, pr.number))
		user := repo.participant()
		for _, v := range []string{"v3", "v4"} {
			repo.run(t, "apply", update{version: v, reviewer: user})
			require.Equal(t, pr.number, openRequest(t, repo, v).number)
			require.Equal(t, []string{user}, repo.reviewers(t, pr.number))
		}
		repo.run(t, "apply", update{version: "v5"})
		require.Equal(t, pr.number, openRequest(t, repo, "v5").number)
		require.Equal(t, []string{user}, repo.reviewers(t, pr.number))
	},
})
