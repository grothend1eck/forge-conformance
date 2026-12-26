# Acceptance tests

`make test-acceptance` builds Updatecli and starts Gitea and Forgejo in
Docker. The CLI runs as a collaborator on a private repository per case.
No forge credentials are needed.

`UPDATECLI_ACCEPTANCE=containers make test-acceptance` also starts GitLab CE,
as on pull requests. The CLI has the Developer role. The server starts once
and creates a private project per case. Use `UPDATECLI_ACCEPTANCE=gitlab`
and `ACCEPTANCE_PACKAGES=./acceptance/forge` to run GitLab alone.

To repeat a case with the same binary:

```sh
UPDATECLI_BIN="$PWD/bin/updatecli" go test -tags=acceptance -count=1 \
  -run '^TestForge$/^gitea@forgejo$/^draft-title$/^custom$' ./acceptance/forge
```

## Adding a check

* **Regression:** add an example to the relevant [cases](forge/pullrequest_test.go).
  Every implementation bound to them runs it.
* **Capability:** use `acceptance.Define` and bind a fixture constructor
  in each [adapter](forge/gitea_test.go). Each case gets its own fixture.
* **Implementation:** add an entry to `TestForge`. `Start` runs once.
  Enable `ParallelCases` only if the fixtures are independent.
* **Family:** add a package under `acceptance/` with one `Suite` per
  group of implementations. Use `//go:build acceptance` for CLI and Docker tests.
  The PR job runs `./acceptance/...`.

Use `Gap` if the provider supports a feature Updatecli lacks,
`NotApplicable` if the provider has no equivalent, and `Untested` if
an implementation still needs a test. Give a reason in each case.

CI discovers the cases before starting any services. The job summary
shows results for each capability. Missing bindings, skipped cases and
failed setup or cleanup fail the job.

## Fuzzing

Keep [shared properties](forge/draft.go) local and untagged. Each plugin
can pass its implementation to the same property from a `FuzzXxx` test.
`go test` replays the seeds on PRs. For a longer run:

```sh
go test -run '^$' -fuzz '^FuzzDraftTitle$' -fuzztime=1m ./pkg/plugins/resources/gitea/pullrequest
```

The [Fuzz workflow](../.github/workflows/fuzz.yaml) discovers Go fuzz targets
nightly. On failure it uploads logs and the minimized inputs. Keep a reproducer
under its package's `testdata/fuzz/` to replay it with `go test`.

## GitHub sandbox

The optional GitHub job writes only to a standalone `acceptance-github`
repository under the same owner. Each case creates its own base branch.
Cleanup closes open test PRs and removes their branches. Closed PRs remain
visible. Inspect leftover branches after an interrupted run before retrying.

1. Initialize `main`, disable Actions and enable auto-merge in the sandbox.
   Restrict updates and deletions on `main`. Require the `acceptance/ci`
   status on `acc-*`, allowing branch creation and deletion. Give the
   test App no bypass. Keep the `bug`, `documentation` and `enhancement` labels.
2. Install a dedicated GitHub App on that repository only. Grant read/write
   access to contents, pull requests and commit statuses.
3. Restrict the source repository's `github-acceptance` environment to
   `main`. Store `ACCEPTANCE_GITHUB_PRIVATE_KEY` as an environment secret.
   Set `ACCEPTANCE_GITHUB_CLIENT_ID` as a repository variable to enable
   the scheduled job. For a manual run, select `github` on `main`.

Set the repository variable `ACCEPTANCE_GITHUB_REVIEWER` to the login of a
consenting collaborator to exercise review requests and assignments.
Otherwise those capabilities are marked untested.

The job runs only on `main`. A deferred entry in another job's summary
means the case has no result in that run.
