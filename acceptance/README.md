# Acceptance tests

`make test-acceptance` builds Updatecli and runs `./acceptance/...` as on a
pull request. The forge tests start Gitea, Forgejo and GitLab CE in Docker.
Each case gets its own repository. No external credentials are needed.

To repeat a case with the same binary:

```sh
UPDATECLI_BIN="$PWD/bin/updatecli" go test -tags=acceptance -count=1 \
  -run '^TestSuiteForge$/^gitea@forgejo$/^publish$/^lifecycle$' ./acceptance/forge
```

## Adding a check

Put `//go:build acceptance` on CLI tests. A standalone `TestXxx` can use
[CLI.Run](cli.go) directly. For checks shared by several implementations,
declare an `acceptance.Suite` in a top-level `TestSuiteXxx` function.
CI calls that function during discovery, so start services in `Start`
and create fixtures in `Bind`.

* **Regression:** add an example to the relevant [cases](forge/pullrequest_test.go).
  Every implementation bound to them runs it.
* **Capability:** use `acceptance.Define` and bind a fixture constructor
  in each [adapter](forge/gitea_test.go). Each case gets its own fixture.
* **Implementation:** add an entry to the [suite](forge/forge_test.go).
  `Start` runs once. Enable `ParallelCases` only if fixtures are independent.
* **Family:** add a package under `acceptance/`. No workflow changes are needed.

Use `Gap()` for a feature the underlying system supports but Updatecli lacks,
`NotApplicable()` when it has no equivalent, and `Untested()` for missing
coverage. A skipped or missing case fails CI.

## Environments

By default a fixture owns its data. Set `Environment: acceptance.Public`
for anonymous reads from a public service and add the host to `NO_PROXY`
in `CLI.Env`. `ACCEPTANCE_PUBLIC=true` includes those checks locally.

Use `acceptance.Protected("name")` for a dedicated account. Only the matching
job in [environments.yaml](../.github/workflows/environments.yaml) sets
`ACCEPTANCE_ENVIRONMENT=protected:name` and supplies credentials. It runs
the packages that declared cases for that environment.

Nightly and manual runs on `main` include public checks and configured
environments. The summary marks cases outside the run as `deferred`.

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
   `main`. Store `ACCEPTANCE_GITHUB_PRIVATE_KEY` only in that environment.
   The workflow call must name the secret for the job to resolve it.
   Set `ACCEPTANCE_GITHUB_CLIENT_ID` as a repository variable to enable
   the job. To run it manually, dispatch **Acceptance** on `main`.

Set the repository variable `ACCEPTANCE_GITHUB_REVIEWER` to the login of a
consenting collaborator to exercise review requests and assignments.
Otherwise those capabilities are marked untested.

## Fuzzing

Fuzz pure Go functions in their own packages. When plugins implement
the same rule, pass each one to a [shared property](forge/draft.go).
Use `f.Attr("capability", "forge/draft-title")` to identify the check.
`go test` replays the seeds on PRs. For a longer run:

```sh
go test -run '^$' -fuzz '^FuzzDraftTitle$' -fuzztime=1m ./pkg/plugins/resources/gitea/pullrequest
```

The [nightly workflow](../.github/workflows/fuzz.yaml) uses up to eight
runners with two workers each. Each target gets one minute until there are
160 targets, then they share 160 minutes of fuzzing. On failure, run the
commands in the summary from the repo root. Commit the minimized input under
the package's `testdata/fuzz/` to replay it on every PR.
