# Contributing to afm

Thanks for your interest in improving afm! This guide covers building, testing, and
opening a pull request.

## Prerequisites

- Go (the version pinned in [`go.mod`](go.mod) — do not bump it without discussion)
- Node.js (for building the web dashboard)
- Python 3 (for schema compatibility and release checks)
- Docker (optional — only needed for Docker-mode features and their tests)

## Build and test

```bash
make build        # build the binary into bin/afm
make test         # run the full test suite with -race
make lint         # golangci-lint for the host, Linux and the contracts module (must be clean)
make lint-ci      # what CI runs: lint without --fix, generate-check, plus `go vet` for Windows
```

`make lint` applies fixes and also lints the separate `contracts` module. `make lint-ci`
runs golangci-lint without `--fix` and fails on any finding; its `generate-check` step regenerates the
status list and the schemas and fails if that changes a tracked file. It adds `contracts-lint-ci` and
`GOOS=windows go vet` of the main module and of `contracts`, so a test that only builds on
Unix needs the `//go:build unix` constraint.

Full AFM 3.x builds require read access to the private `github.com/akopichin/afm-engine`
module. Configure Git authentication and `GOPRIVATE=github.com/akopichin/afm-engine`
before downloading dependencies. Private sources must never be committed under
`vendor/`, uploaded as public caches, or copied into release archives. Run `go mod
tidy` after dependency changes and commit the module manifests and checksums.
The public CI tests `contracts`, `sdk`, and the dashboard without private access.
Use **Actions → CI → Run workflow** to check a branch. CI also runs on non-Desktop
tag pushes. In `akopichin/afm`, CI runs the full product build, engine tests on
Linux and macOS, and integration tests. See [CI configuration](docs/releases.md#afm-3x-ci-configuration)
for private module access.

To update the engine pin, push the engine commit first, then create an AFM branch:

```bash
GOWORK=off go get github.com/akopichin/afm-engine@<tag-or-commit>
GOWORK=off go mod tidy
```

Commit `go.mod` and `go.sum`, review transitive dependency changes, and preserve
the Go version. Merge only after AFM's product checks pass: they test the exact
engine revision selected by the module graph, including its internal suite,
independent example, and AFM integration module. Engine has no separate CI.
Never move an existing module tag; use a new tag or commit for each update.

For changes spanning both repositories, create an ignored workspace using
`./scripts/dev-workspace.sh /path/to/afm-engine`. Consumer versions in `go.mod`
remain pinned; validate the final revision with `GOWORK=off` as well.

Before committing, run `make lint build test`.

For stable and numbered alpha/beta releases, see
[Releases and prereleases](docs/releases.md). Release script and publication
configuration regression tests are included in `make test` (`go test ./scripts`).

## Maintaining the 1.x release line

`v1.x` maintains the old release line, starting from `v1.2.17`. Develop its fixes
and minor features on branches based on `v1.x`, and target **`v1.x`** when merging
or opening a pull request. `main` remains the current development line.

### Create a feature worktree

From the primary checkout:

```bash
git fetch origin --tags
git worktree add -b fix-v1-example .worktrees/fix-v1-example origin/v1.x
```

Choose a new name for each feature. Edit and commit inside that worktree, following
this branch's instructions and checks. For a pull request, push the feature branch
and select `v1.x` as its base. To merge locally, use a clean checkout of `v1.x`;
`git worktree list` shows where it is checked out. For example, if that checkout
is `.worktrees/v1.x`:

```bash
git -C .worktrees/v1.x pull --ff-only
git -C .worktrees/v1.x merge --ff-only fix-v1-example
```

If the base advanced, integrate the updated `v1.x` into the feature and validate
again before fast-forwarding. If `v1.x` has no checkout yet, create one first;
for a clone without a local `v1.x` branch, use
`git worktree add --track -b v1.x .worktrees/v1.x origin/v1.x`.

### Use dev-pipeline for a 1.x change

Use a current AFM 2.x binary to drive the pipeline; the feature worktree determines
which product source is changed. Create the feature worktree above **before**
starting AFM: `--worktree` names the feature branch, and a newly created AFM
worktree would otherwise start from the project checkout's current `HEAD`.

With [dev-pipeline](https://github.com/akopichin/afm-pipelines/tree/main/pipelines/dev-pipeline)
installed, run from the primary checkout so its pipeline, helper, configuration
and skill library remain available:

```bash
afm --dir . run pipelines/dev-pipeline/flow.yaml \
  --worktree fix-v1-example --port 8013
```

If using this project's older local entry point, replace
`pipelines/dev-pipeline/flow.yaml` with `pipelines/dev-pipeline-v1.yaml`.
These are optional installed/local workflows, not files guaranteed to exist in
a fresh AFM clone. Choose a free port if `8013` is already in use.

Give the planning stage the task and these constraints:

> Implement this change for AFM 1.x. The base branch and final merge target are
> `v1.x`. Set `base_branch` to `v1.x` in `plan/project.json`. Use the 1.x code and
> its contribution rules. Locate the target checkout with `git worktree list`
> (in this setup, `.worktrees/v1.x`).

For an existing plan stored in an ignored directory such as `tmp/`, copy it into
the feature worktree, give the agent its path and include it in the contract's
`input_paths`. Otherwise it is not automatically copied from the primary checkout
or included in the helper's evidence fingerprint.

The merge stage prepares and validates the candidate, requests merge approval,
and fast-forwards the clean `v1.x` checkout after approval. It does **not** push
or release. Reuse the same worktree name to continue an unfinished run; use a new
name for another feature. Existing runs keep their saved stage commands and model
bindings when the pipeline YAML changes.

### Publish a patch or minor release

After merging, push the maintenance branch and wait for its CI checks to pass:

```bash
git push origin v1.x
./scripts/release.sh --dry-run patch --branch v1.x
```

Choose one release command, from any checkout with the updated release tooling:

| Bump | Command | Example from `v1.2.17` |
| --- | --- | --- |
| Patch | `make release-patch v1.x` | `v1.2.18` |
| Minor | `make release-minor v1.x` | `v1.3.0` |

The explicit branch argument fetches and releases the **pushed `origin/v1.x`
commit**, regardless of the caller's checkout or uncommitted changes. A branch
push alone runs CI; the release command pushes the version tag and triggers the
build/publication workflow. Major bumps are rejected for `v1.x`.

Stable 1.x releases update Homebrew `afm@1` (command `afm-1`) and Docker
`akopichin/afm:1`. The regular `afm` cask, Docker `latest`, and GitHub Latest stay
on the current main release line. The separate 1.x cask and Docker tag become
available after the first maintenance release. See
[Releases and prereleases](docs/releases.md) for installation and channel details.

## Documentation

User docs live under [`docs/`](docs/) and are published to
[akopichin.github.io/afm](https://akopichin.github.io/afm/) via MkDocs Material. To
preview locally:

```bash
pip install -r docs/requirements.txt
mkdocs serve            # http://localhost:8000
```

The Pages workflow builds with `mkdocs build --strict`, so broken links or missing
anchors fail CI — check `mkdocs build --strict` locally before pushing doc changes.

Design specs and implementation plans live under `docs/superpowers/` (excluded from
the public site).

## Pull requests

- Keep changes focused; one logical change per PR.
- Add or update tests for behavior changes. Execution regressions belong in
  `afm-engine/internal`; product and HTTP integration tests remain in AFM.
- Make sure `make lint` and `make test` pass.
- Note which agents/models you tested against (Claude, GLM, DeepSeek, Cursor, …) when
  relevant — behavior can differ between agent CLIs.

## Reporting issues

Include the afm version (`afm --version`), the `flow.yaml` (redacted as needed), and
the relevant `.afm/runs/<run>/` logs — the event log and per-stage `<phase>.log` are
usually enough to reproduce.

## Maintaining the 2.x release line

`v2.x` starts at stable `v2.2.6` and retains its self-contained public build,
vendored dependencies, and CI. Base fixes on that branch and validate them there.
Use `make release-patch v2.x` or `make release-minor v2.x` only when publication
is intended; major bumps on maintenance branches are rejected. Maintenance
releases update `afm@2` / `afm-2` and Docker `:2`, leaving the primary channels unchanged.
See [the release guide](docs/releases.md) for dry runs and channel routing.

## Maintaining the 3.x release line

`v3.x` starts from the 3.5.0 release and stays on its own pinned private engine
version. Base fixes on that branch and validate them there. An engine fix for 3.x
needs an engine branch from the pinned tag, not the engine's `main`.
Use `make release-patch v3.x` or `make release-minor v3.x` only when publication
is intended. Maintenance releases update `afm@3` / `afm-3` and Docker `:3`,
leaving the primary channels unchanged.
