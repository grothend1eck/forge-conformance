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
