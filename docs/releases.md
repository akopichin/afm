# Releases and prereleases

## Install a release channel with Homebrew

Each channel has its own cask and command. They can be installed together:

| Channel | Install | Command | Update |
|---|---|---|---|
| Primary stable (4.x after the transition) | `brew install --cask akopichin/afm/afm` | `afm` | `brew upgrade --cask afm` |
| Stable (3.x maintenance) | `brew install --cask akopichin/afm/afm@3` | `afm-3` | `brew upgrade --cask afm@3` |
| Stable (2.x maintenance) | `brew install --cask akopichin/afm/afm@2` | `afm-2` | `brew upgrade --cask afm@2` |
| Stable (1.x) | `brew install --cask akopichin/afm/afm@1` | `afm-1` | `brew upgrade --cask afm@1` |
| Alpha | `brew install --cask akopichin/afm/afm-alpha` | `afm-alpha` | `brew upgrade --cask afm-alpha` |
| Beta | `brew install --cask akopichin/afm/afm-beta` | `afm-beta` | `brew upgrade --cask afm-beta` |

The `afm@1`, `afm@2` and `afm@3` casks become available after the first
maintenance release of each line published with this configuration. Until 4.0.0
is published, the primary stable installation remains 3.5.0; preparing these
settings does not publish or switch any channel.

The `v2.x` branch starts at `v2.2.6`. Use `make release-patch v2.x` or
`make release-minor v2.x` after pushing the reviewed maintenance commit. Major
bumps are rejected. A later 2.x release updates only its versioned artifacts,
`afm@2`, and Docker `:2`; it cannot replace the primary channels.

The `v3.x` branch starts from the 3.5.0 release and follows the same rules:
`make release-patch v3.x` or `make release-minor v3.x` updates only its versioned
artifacts, `afm@3`, and Docker `:3`. This already applies before 4.0.0, so a fix
released as 3.5.1 reaches `afm@3` users but not the `afm` cask or Docker `latest`.
Prereleases of 1.x, 2.x and 3.x publish versioned artifacts only. Alpha and beta
casks belong to the current product line.

An alpha or beta cask becomes available after the first release of that channel
has been published. For example:

```bash
brew install --cask akopichin/afm/afm-alpha
afm-alpha --version
afm-alpha run
```

The commands use the same project configuration and run directories as `afm`.

## AFM Desktop releases

The top bar shows the running Desktop version next to Settings.

In Assistant chat, sending during a reply queues a follow-up in the selected
run or project. Paste a screenshot into the message field to attach it to a
message for a provider with image input.
Chat opens at the latest message and shows local timestamps. Run tabs use green
for running, yellow for attention, and gray for stopped runs.
Use **Tasks → New repeating task** to schedule a prompt with its own model
and optional Telegram delivery.

From a run with a local branch or worktree, open **Changes** from its toolbar
or press Command+D on macOS (Ctrl+D on Linux). Search the file tree by name or
path and choose a file to see its diff. **Since run start** uses the commit
recorded at launch. **Against main** uses the merge base with the locally
available main branch. Unified is the default. Desktop remembers your layout.

After a Desktop upgrade, open **Settings → Environment → Docker for runs** to check the versions. **Installed AFM** comes from the selected Docker image. **Required AFM** comes from the connected `afm serve` process. If the image already matches the bundled CLI and the host still reports the previous version, choose **Restart AFM host** in Environment and then **Check again**. Active runs continue through the host restart. See [host lifetime](serve.md#lifetime).

Install the macOS app with `brew install --cask akopichin/afm/afm-desktop`.
When the tap is already installed, use `brew install --cask afm-desktop`.
Update it with `brew upgrade --cask afm-desktop`. Homebrew selects the correct
archive for the Mac's processor and checks its SHA-256 digest.

Desktop has its own stable version sequence. Once the intended commit is on
`origin/main`, run one command from the repository:

| Change | Command | Next tag from ds-v0.0.1 |
|---|---|---|
| Patch | `make ds-release-patch` | `ds-v0.0.2` |
| Minor | `make ds-release-minor` | `ds-v0.1.0` |
| Major | `make ds-release-major` | `ds-v1.0.0` |

Each target fetches `origin/main` and tags, calculates the version from stable
Desktop tags, and pushes a single annotated tag for the published main commit.
To preview it, use `./scripts/release.sh --dry-run --desktop patch --branch main`.

The Desktop workflow selects the latest stable AFM CLI release once per run.
Each macOS and Linux build (arm64 or x64) verifies and bundles the corresponding
CLI executable from that release. It still builds the Desktop assets, runs tests,
performance checks and package inspection, and opens the packaged app on macOS.
Package inspection checks that the Deep Agents runtime dependencies are present.
Where Electron can run on the build host, it also checks streaming replies from
OpenAI and Anthropic test endpoints using the code inside `app.asar`. After
all four builds pass it publishes a GitHub Release named **AFM Desktop** with the
version from the tag. Download the `afm-desktop-<version>-darwin-<arch>.zip` for
Mac or `afm-desktop-<version>-linux-<arch>.tar.gz` for Linux and verify it with
the accompanying `SHA256SUMS`. Extract the archive and open **AFM Desktop**.
Home lists active runs first. Command+Shift+K (Ctrl+Shift+K on Linux) opens a searchable list of active runs across projects. Project and connected-run tabs show active runs first. Select × beside an inactive tab to close it locally and keep its run history.

On Home, hover or focus a project tile and choose **×** to remove it from recent
projects. Its files and running processes stay on disk and on the host. Use the
pin icon to keep a compact copy above Recent projects. Hover or
focus a path on either card size and choose **Copy** to copy the full path. In
Settings → Models or the quick model picker (Command+M on macOS, Ctrl+M on Linux),
choose a provider default, a listed model, or **Custom model…** to enter an ID.
In Settings → Models, choose **×** next to a custom provider and confirm to remove it.
Codex suggestions come from the installed client's account-specific model list.
In **Settings → Models**, switch local Codex between CLI and ACP, or add a
Claude Code container as **Claude Code · Remote ACP**. Use **Edit** on the
remote provider's card to change its workspace within the bridge's configured
root. OpenAI- and Anthropic-compatible endpoints can run as Deep Agents.
In chat, use `/resume` to search saved conversations and `/backlog list` to
see saved plans. See the [Desktop Assistant guide](https://github.com/akopichin/afm/blob/main/desktop/README.md#assistant-chat).
The macOS app uses an ad-hoc signature and may require manual approval.
The repository’s Latest release continues to track the CLI. Release any new AFM
capabilities Desktop depends on before tagging Desktop. The `afm-release` environment publishes
the GitHub Release with the workflow token and updates the Desktop cask with `RELEASE_TOKEN`.
For a build-only rehearsal, run **AFM Desktop release** from the Actions tab with
the intended version (for example `0.0.1`). This uploads the archives as workflow artifacts.

## AFM 3.x CI configuration

AFM owns validation, archive builds, and publication. The private `afm-engine`
repository has no active workflows. The **CI** workflow runs on non-Desktop tag
pushes and on manual dispatch. Choose **Actions → CI → Run workflow** or run
`gh workflow run ci.yml --ref <branch>` to check a branch. Public checks run
without private module access. Product checks run in `akopichin/afm` for the same
events, with private module access withheld from Dependabot. To validate an
external contribution, review it and push the reviewed revision to a branch in
AFM, then dispatch CI for that branch.

Configure these under AFM **Settings → Secrets and variables → Actions**:

| Kind | Name | Value |
|---|---|---|
| Repository secret | `ENGINE_READ_TOKEN` | Fine-grained token with **Contents → Read-only**, restricted to `afm-engine` |
| Repository secret | `RELEASE_TOKEN` | Token with Contents write access to `homebrew-afm` |
| Repository secrets | `DOCKERHUB_USERNAME`, `DOCKERHUB_TOKEN` | Docker image publisher credentials |

Create the engine token in [GitHub developer settings](https://github.com/settings/personal-access-tokens/new).
Select resource owner `akopichin` and repository access **Only select repositories →
afm-engine**. Set an expiration and replace the secret before it expires.
Store the value through the interactive prompt:

```bash
gh secret set ENGINE_READ_TOKEN --repo akopichin/afm
```

The old `ENGINE_BUILD_DISPATCH_TOKEN` secret and `ENGINE_BUILD_REF` variable are
unused and can be removed after migration. The built-in AFM `GITHUB_TOKEN`
cannot read a different private repository; the dedicated read token is required.

Product checks download the engine version selected by AFM's `go.mod` with
`GOWORK=off`. They check out that exact Git commit for engine tests on Linux and
macOS and for the separate example and AFM integration modules. Integration
workspaces are temporary; the product build uses downloaded, pinned modules.
See [Contributing](https://github.com/akopichin/afm/blob/main/CONTRIBUTING.md)
for the engine pin update procedure. Updating a dependency requires a new AFM
commit with `go.mod` and `go.sum`; CI never follows engine `main` implicitly.

Go and linter caches are disabled in jobs handling private sources, and engine
checkouts live outside the public working tree. Only binary archives, checksums,
the build manifest, and generated Homebrew casks are retained as artifacts.
No vendor directory or private module cache is uploaded. Dashboard dependencies
use the ordinary npm cache.

Explicit version tag pushes run the same product checks alongside archive
builds. AFM publishes CLI archives for macOS, Linux, and Windows on arm64 and
x64. Before publication, an Intel Mac runner verifies the checksum of
`afm_darwin_amd64.tar.gz`, signs a local copy as Homebrew does, and runs it to
check the version.
Docker preparation uses only verified archives and public runtime files.
Publication waits for validation, archives, the Intel check, and Docker
preparation, then consumes those artifacts without recompiling. Only the publication job has Contents write
permission and uses publisher secrets. It uses AFM's `afm-release` environment;
configure any release protection rules there and set its environment variable
`AFM_DISTRIBUTION_APPROVED=true` after resolving engine distribution. The existing
engine distribution gate remains required. No engine repository secrets are used.

## Publish a version

Start from a clean working tree and fetch tags before calculating a version:

```bash
git fetch origin --tags
```

The Make targets create an annotated Git tag and push it to `origin`. GitHub
Actions then builds the Docker image and binaries, publishes the GitHub Release,
and updates the matching Homebrew cask.

When introducing changes to the release workflow, commit and push them to the
branch being released, run CI manually for that branch, and wait for it to
succeed. Each tag uses the workflow and GoReleaser configuration from its own
commit. Then fetch tags and run the
desired release target, which pushes the tag and starts publication. This lets
`main` contain alpha or beta code without publishing it as a stable `1.x` release.

| Version bump | Stable | Alpha | Beta |
|---|---|---|---|
| Major | `make release-major` | `make release-major-alpha` | `make release-major-beta` |
| Minor | `make release-minor` | `make release-minor-alpha` | `make release-minor-beta` |
| Patch | `make release-patch` | `make release-patch-alpha` | `make release-patch-beta` |

The base is the highest stable `vMAJOR.MINOR.PATCH` tag reachable from `HEAD`,
or `v0.0.0` if there is none. Prerelease tags do not change that base. The counter
starts at 1 and increases independently for each target version and channel,
including matching local tags on other branches to avoid reusing a tag name.

For example, starting from stable `v1.2.17`, with no existing `v2.0.0` tags:

```bash
make release-major-alpha  # v2.0.0-alpha.1
make release-major-alpha  # v2.0.0-alpha.2
make release-major-beta   # v2.0.0-beta.1
make release-major-beta   # v2.0.0-beta.2
make release-major        # v2.0.0
```

After `v2.0.0`, the next `make release-major-alpha` starts `v3.0.0-alpha.1`.
Stable releases also require an explicit command. Use `make release-major` when
the `2.0.0` prerelease is ready for a stable release.

The `v1.x` maintenance branch starts at `v1.2.17` and has its own stable release
line. Push changes to that branch, then run from any checkout with the
updated release tooling:

```bash
git push origin v1.x
make release-patch v1.x   # v1.2.17 -> v1.2.18
# Or choose a minor release instead:
make release-minor v1.x   # v1.2.17 -> v1.3.0
```

An explicit branch argument fetches that branch and tags from `origin`, captures
its published commit SHA, and tags that SHA. It does not switch branches or use
uncommitted changes, local-only commits, or the caller's local branch tip. A dirty
caller checkout is allowed in this mode. Without a branch argument, the existing
clean-checkout requirement and `HEAD` behavior apply. `main` is also supported:
`make release-patch main`.

The version base is the highest stable tag reachable from the selected commit.
Maintenance branches named `vMAJOR.x` must have a matching stable version base;
a major bump is rejected on these branches. Tags remain global, so an existing
tag outside the branch also prevents reusing that version. Branch publication
does not create a release until a release command pushes a version tag.

Preview the remote maintenance release without creating or pushing a tag:

```bash
./scripts/release.sh --dry-run patch --branch v1.x
./scripts/release.sh --dry-run minor --branch v1.x
```

Preview the next version without creating or pushing a tag:

```bash
./scripts/release.sh --dry-run major alpha
./scripts/release.sh --dry-run minor beta
./scripts/release.sh --dry-run patch
```

## Published artifacts

Alpha and beta versions are marked as prereleases in GitHub. They update only
their own Homebrew cask, and their Docker image is available by its exact tag,
for example `akopichin/afm:v2.0.0-alpha.1`. Stable `4.x` releases update the
`afm` cask and Docker `latest`. Stable `1.x`, `2.x` and `3.x` releases update only `afm@1`, `afm@2` or `afm@3` and Docker `1`, `2` or `3`,
as well as their exact version tag. They are stable GitHub Releases, but never replace GitHub's Latest release.
`1.x`, `2.x` and `3.x` prereleases publish exact-tag artifacts without updating any Homebrew cask
or floating Docker tag.

Release archives contain a binary named `afm` (`afm.exe` on Windows). Homebrew
renames the installed prerelease binary to `afm-alpha` or `afm-beta` so the
commands can coexist with the stable version.

The `afm@1` cask installs the archive's `afm` binary as `afm-1`; upgrades keep
that command on the latest stable `1.x`, including minor releases. In the `v1.x`
branch, Docker mode defaults to `akopichin/afm:1` so it stays on the same major
line. An explicit `docker.image` or `AFM_DOCKER_IMAGE` still takes precedence.
Both commands use the same project configuration and run directories; use
separate projects or `--dir` values when keeping independent runs for each major.
