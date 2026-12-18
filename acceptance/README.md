# Acceptance tests

Run `make test-acceptance` with Docker running locally. It builds Updatecli
and starts Gitea and Forgejo in parallel. Each test gets a private repository
and runs the CLI as a collaborator. No forge credentials are needed.

To repeat one case with the same build:

```sh
UPDATECLI_BIN="$PWD/bin/updatecli" go test -tags=acceptance -count=1 \
  -run '^TestPullRequests$/^forgejo$/^draft$' ./acceptance/forge
```

`forge/pullrequest_test.go` describes the behavior. `forge/gitea_test.go`
sets up both servers and reads back the result. Add a regression to the
shared check to run it on every implementation that uses it. Register a
new capability with `t.Run` and `acceptance.Parallel`:

```go
t.Run("draft", acceptance.Parallel(s.newRepo, checkDraftPreservation))
```

Register `draft` on servers that support drafts, `auto-merge` on those
with merge scheduling and required checks, and `draft-prevents-auto-merge`
where drafts and scheduling coexist.

`CLI.Run(t, args...)` returns `Stdout`, `Stderr` and `ExitCode`. Each run
gets a fresh home. Set `CLI.Dir` to reuse a working directory across runs.
`CLI.Pipeline(t, mode, manifest)` resolves the manifest from the test package.

`forge.FuzzDraftTitle` supplies the seeds and checks for title prefixes.
The plugin's `FuzzDraftTitle` passes its prefixes and title function.
`go test` replays the seeds on every pull request. The scheduled job
discovers fuzz targets and saves failing inputs. Copy a reproducer into
the package's `testdata/fuzz/<target>/` and run `go test` there.

## GitHub.com

Pull requests compile the hosted tests. `GitHub acceptance` runs them on
`main` nightly and on manual dispatch. The same four checks run serially,
each on a new branch in `<owner>/acceptance-github`. The tests close open
requests and delete their branches. Closed requests remain visible.

One-time setup:

1. Create a public, standalone `acceptance-github` repository under the same
   owner. Initialize `main`, disable Actions, protect `main` against updates
   and deletion, and allow auto-merge.
2. Add an active branch ruleset for `acc-*`. Require the `acceptance/ci`
   status, allow creation without it, and leave deletion enabled. Give the
   App no bypass. The test posts the status after checking that the PR waits.
3. Install a dedicated private GitHub App only on `acceptance-github`.
   Give it read/write access to **Contents**, **Pull requests** and
   **Commit statuses**. Disable webhooks.
4. In the source repository, restrict the `github-acceptance` environment
   to the `main` branch. Store the App's PEM as the environment secret
   `ACCEPTANCE_GITHUB_PRIVATE_KEY`. Set the **repository variable**
   `ACCEPTANCE_GITHUB_CLIENT_ID` to the App's client ID to enable the job.

For a local run, use a short-lived installation token in
`ACCEPTANCE_GITHUB_TOKEN` and set `ACCEPTANCE_GITHUB_OWNER`:

```sh
go build -o bin/updatecli .
UPDATECLI_BIN="$PWD/bin/updatecli" go test -tags=acceptance,hosted \
  -count=1 -v -timeout=12m ./acceptance/forge
```
