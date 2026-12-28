# Acceptance tests

`make test-acceptance` builds Updatecli and starts Gitea and Forgejo in
Docker. Each case gets its own repository. The anonymous read test makes
its repository public inside the container. No forge credentials are needed.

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
* **Implementation:** add an entry to [TestForge](forge/forge_test.go). `Start` runs once.
  Enable `ParallelCases` only if the fixtures are independent.
* **Family:** add a package under `acceptance/` with one `Suite` per
  group of implementations. Use `//go:build acceptance` for CLI and Docker tests.
  The PR job runs `./acceptance/...`.

Use `Gap()` if the provider supports a feature Updatecli lacks,
`NotApplicable()` if the provider has no equivalent, and `Untested()` if
an implementation still needs a test.

CI discovers the cases before starting any services. Expand a suite in
the job summary to see its capabilities. Missing bindings, skipped cases
and failed setup or cleanup fail the job.

## Fuzzing

Fuzz pure Go functions in their own packages. When plugins implement
the same rule, pass each one to a [shared property](forge/draft.go).
Use `f.Attr("capability", "forge/draft-title")` to identify the check.
`go test` replays the seeds on PRs. For a longer run:

```sh
go test -run '^$' -fuzz '^FuzzDraftTitle$' -fuzztime=1m ./pkg/plugins/resources/gitea/pullrequest
```

The [nightly workflow](../.github/workflows/fuzz.yaml) splits targets across
up to eight runners. Set `f.Attr("capability", "family/feature")` in the
shared property to group its targets in the summary. On failure, run the
commands in the summary from the repo root. Commit the minimized input under
the package's `testdata/fuzz/` to replay it on every PR.
