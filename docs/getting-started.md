# Getting started

## How it works

Each stage goes through phases by default:

```
1. Planning   — AI builds a stage plan → you review and approve (or revise)
2. Execution  — AI implements the approved plan (+ optional code review)
```

Stages can run in parallel; dependencies via `depends_on` guarantee the correct
order. Plans and artifacts of dependent stages are automatically substituted into
the prompt.

**Autonomous track (optional).** A stage marked `agents: [auto]` skips
planning/approval entirely: an agent with skills does the work in a single
`autonomous_execution` step and writes `execution_summary.md` (the artifact
dependent stages read instead of a plan). See the
[Autonomous track](autonomous-track.md).

**Reliability.** The state of every run is written to an event log
`.afm/runs/<run>/events.jsonl` (append + fsync) — this is the single source of
truth. If a run is interrupted, `afm run` automatically resumes from the same
point: completed stages are skipped, interrupted ones are retried. While `afm run`
is active, it holds an exclusive lock on the run directory (`.lock`) — a concurrent
`afm approve/retry/revise` from another process can't corrupt the live log. See
[the event log](internals/event-log.md).

## Installation

**Via Homebrew (recommended):**

```bash
brew install --cask akopichin/afm/afm
afm install-skills   # optional: /afm-run, /afm-check, etc. in Claude Code and Codex
```

The binary is updated via `brew upgrade --cask afm`; `afm run` refreshes the skills
on its own, see [Skills for Claude Code and Codex](#skills-for-claude-code-and-codex).

Alpha and beta channels are available as separate casks after their first
release: `brew install --cask akopichin/afm/afm-alpha` or
`brew install --cask akopichin/afm/afm-beta`. Run them with `afm-alpha` or
`afm-beta`; both can coexist with stable `afm`. See
[Releases and prereleases](releases.md) for updates and publishing commands.

**On Linux without Homebrew (prebuilt binary from GitHub Releases):**

```bash
curl -fsSL https://raw.githubusercontent.com/akopichin/afm/main/install-linux.sh | bash
# or pin a specific version (see the Releases page for available tags):
AFM_VERSION=vX.Y.Z bash -c "$(curl -fsSL https://raw.githubusercontent.com/akopichin/afm/main/install-linux.sh)"
```

The script detects the architecture (amd64/arm64), downloads the matching
`afm_linux_<arch>.tar.gz`, verifies its sha256 checksum, and installs the binary
into `/usr/local/bin` (or `~/.local/bin` if `/usr/local` is not writable). Then
optionally run `afm install-skills`.

**From source:**

```bash
make build        # build into bin/afm
make install      # install via `go install` (into your Go bin)
```

To also install the skills, run `./install.sh` after `make build` — it copies the
freshly built `bin/afm` into `$HOME/homebrew/bin` and runs `afm install-skills --force`
(see [Skills for Claude Code and Codex](#skills-for-claude-code-and-codex)).
`make install-skills` installs the skills straight from the source tree.

To run afm without a local install, see [Docker mode](docker.md).

## Quick start

### 1. Create a flow

```bash
afm init
```

Walks you through one of four archetypes — a single change (planning →
implementation → review), a build + verify loop, parallel tracks merging into an
integration stage, or fully custom stage-by-stage — then asks per-stage questions
(agent mode, plan vs. planning agent, which phases to run, and optional
artifacts/inputs/verify/interactive/custom-command settings). The result is
validated before the wizard reports success and written to `.afm/flows/<name>.yaml`
(the wizard prints the exact path). While the flow is invalid it lives in a temporary
draft instead of the flows directory, so a flow you already have under that name is not
touched until the draft validates or you choose Exit. The menu then offers three choices: edit the draft (the wizard prints its path,
then re-reads and validates what you saved and never overwrites it), start the wizard
again, or exit, which saves the draft to the flow path as it is, even if it is still invalid, and so replaces a flow that is already there. A failed write of a draft that validated, for
example into an unwritable directory, brings you back to the same menu. Exit makes one last attempt to write and ends the command with an error if it fails.

If the input ends, because stdin was closed or piped from a file that ran out, the wizard
stops with the error `input ended before the wizard finished` (or `…before the draft was
fixed` at the manual-edit question) and writes nothing; no half-built flow is left behind.
An empty flow name is asked for again. `.gitignore` is updated in the afm directory
(`--dir`), not in the current directory.

Or write `flow.yaml` by hand — see the
[flow.yaml reference](flow-reference.md).

```bash
afm validate flow.yaml
```

Checks a flow.yaml for structural errors (dependency cycles, unknown
`depends_on`/`inputs` references, …) without running any agents. The wizard runs
this automatically after generating a file; run it yourself after hand-editing a
flow.

### 2. Run

```bash
# A flow created by `afm init` lives in .afm/flows/ — just run:
afm run

# Or point at a flow file explicitly (e.g. one written by hand):
afm run path/to/flow.yaml
```

By default a web dashboard comes up (`http://localhost:9876`); its URL is printed
as a highlighted block (coloured in a terminal, plain text with `NO_COLOR` or when
output is not a terminal).

For an unattended run, disable the dashboard and make a failed stage fail the
command:

```bash
afm run --port=0 --require-approval --exit-on-fail path/to/flow.yaml
```

`--port=0` disables the dashboard; `--require-approval` fails if a stage needs
plan approval without one. `--exit-on-fail` returns exit code 1 when a stage
reaches `failed`, so CI can detect the failure. Use a flow whose stages can run
unattended, such as [`script:` stages](script-stages.md) or the
[autonomous track](autonomous-track.md). To serve only the HTTP API for another program, use
`afm run --mode core --port <port>`: see [Core mode](core-mode.md). See
[exit-on-fail configuration](config-reference.md#exit-on-stage-failure) and
[failure and resume behavior](stage-lifecycle.md#exit-on-stage-failure).

### 3. Approve plans

After the planning phase, each stage transitions to `awaiting_approval`. There are
two ways to approve:

**Via the web dashboard** — open `http://localhost:9876`, select a stage, review
the plan line by line, leave inline comments on specific lines (like in an MR), and
click "Approve" or "Send revision".

**Via the CLI:**

```bash
# View the plan
cat .afm/runs/<run-dir>/<stage-id>/plan.md

# Approve
afm approve backend-auth

# Not happy with it — ask for a redo
afm revise backend-auth --feedback "Need to add Redis for the token blacklist"

# Retry a failed stage
afm retry backend-auth
```

> CLI mutations (`approve`/`revise`/`retry`) work when `afm run` is NOT running
> (headless scenario). While `afm run` is active, approve through the dashboard —
> otherwise the command will report that the run is locked.

#### Which run a CLI command changes

A run's ID starts with its run name: the `--worktree` name the run was started
with, otherwise the flow name (`jwt-auth-20260416-152543-a3f9` is a run of
`jwt-auth`). Given only the stage ID, `approve`, `revise` and `retry` change the
newest run that holds the stage, when all the runs that hold it have one run name.
The command changes nothing when runs of several run names hold the same stage ID
(two flows, or one flow started under two `--worktree` names), when the newest two
runs that hold it started in the same second, or when a run that may hold the
stage cannot be read (for example, a newer afm wrote its log). It prints why and
how to repeat it with `--run-id`; when the stage is in several runs, a ready
command for each of them. Other refusals (a run that is still active, a stage that
is not in the state the command needs) print only the reason, with exit code 1 and
no usage text. When the run is active, the message names it, the run the stage
picked, and, without `--run-id`, prints the command that changes a stopped run
instead; put the ID of that run between the quotes in place of `<run-id>` (the IDs
are the directory names in `.afm/runs`):

```
Error: run jwt-auth-20260416-152543-a3f9 is active — approve via the dashboard, or stop `afm run` first. To change a stopped run instead, name it with --run-id (the run IDs are the directory names in .afm/runs):
  afm approve --run-id='<run-id>' backend-auth
```

The stage can be in several runs:

```
Error: stage "backend-auth" is in more than one run, so afm changed nothing: the runs that hold it have different run names (the part of a run ID before its start time: the --worktree name of the run, otherwise its flow name), or the newest two of them started in the same second. Repeat the command with the run you mean:
  afm approve --run-id=jwt-auth-20260416-152543-a3f9 backend-auth
  afm approve --run-id=sso-20260415-101010-b2c4 backend-auth
```

The printed commands repeat the flags you gave, such as `--feedback`, and names
the afm directory with `--dir` when you gave it by `--dir` or `AFM_DIR`. When
`revise` read the feedback from stdin, pass it on stdin again.

`--run-id` names the run: the name of its directory in `.afm/runs`. With it the
command changes only that run and never moves on to another one, so it also
reaches an older run of the same flow:

```bash
afm approve --run-id jwt-auth-20260416-152543-a3f9 backend-auth
afm revise --run-id jwt-auth-20260416-152543-a3f9 backend-auth --feedback "Split the plan"
```

### 4. Follow progress

```bash
afm check
```

```
Run: jwt-auth-20260416-152543-a3f9

STAGE                 STATUS                 UPDATED
-----                 ------                 -------
backend-auth          done                   15:31:02
frontend-login        running                15:31:45
integration-tests     pending                15:31:02
```

Without arguments `afm check` shows the latest run: the one whose ID carries the
latest start time. Directories in `.afm/runs` that are not runs are ignored (a run
needs `events.jsonl` or, for an older run, `state.json`). If
`config.yaml` cannot be read, `afm check` and `afm report` print a `config not
loaded…` warning and use the defaults. The LAST ACTION column cuts a long line by
characters, not bytes, so a multi-byte character is never split, and for a last log
line longer than 64 KiB it shows the beginning of that line.

Or in real time via the [web dashboard](dashboard.md) — stages, progress bar,
event feed, logs.

Once a run has recorded token usage, `afm check` also shows a per-stage token/cost
summary and `afm report` renders a full markdown cost breakdown (or JSON with `--format json`) — see
[Cost accounting](accounting.md) (and how to turn the display off).

## Skills for Claude Code and Codex

afm ships its skills inside the binary. `afm install-skills` writes them to
`~/.afm/skills` and links each one into the agents' skill folders:

- Claude Code: `~/.claude/skills/<name>`
- Codex: `$CODEX_HOME/skills/<name>`, or `~/.codex/skills/<name>` when `CODEX_HOME`
  is not set (it must be an absolute path)

The links are relative (`../../.afm/skills/<name>`). With the standard layout
(`~/.claude/skills` and `~/.codex/skills`, no custom `CODEX_HOME`) they also resolve
inside afm's Docker container, where `~/.claude` and `~/.afm` are mounted and `~/.codex` is copied
under `/home/afm`; a custom `CODEX_HOME` works on the host only. `afm run` repeats the
same sync on the host before every run, so the skills follow the installed afm; inside
a container it does nothing. A failed sync never stops the run — it prints a
one-line warning, and `afm install-skills` shows the details.
`~/.afm/skills` belongs to afm — don't put your own skills there.

There is one store per machine: if you keep several afm builds (for example stable
and alpha), the one that synced last decides which skill versions all agents see.

afm never touches entries it did not create: your own skills, symlinks that point
elsewhere (for example goga's), files, and skills under the old names (`afm`,
`live-run`, `mesh-driven-development`). A real folder with an afm skill name — a
copy installed by an older afm, or one you edited — is also left alone with a
warning; `afm install-skills --force` replaces it with a link and moves the folder to
a `.afm-skills-backup-*` directory next to the skills folder (the path is printed).
Run it once after upgrading from a version that copied the skills.

On Windows, creating symlinks needs Developer Mode (or administrator rights);
without it `afm install-skills` reports an error instead of copying the files. The
skill folders must also be on the same volume as `~/.afm` (a relative link cannot
cross volumes), so keep a custom `CODEX_HOME` on the same drive.

### Usage in Claude Code

After `./install.sh` (or `afm install-skills`) the following skills are available
in Claude Code and Codex:

- `/afm-run` — runs a flow, monitors it, and requests plan approvals right in the chat
- `/afm-check` — shows the status of the current run
- `/afm-init` — creates flow.yaml interactively
- `/afm-pipelines` — inspects and runs reusable pipeline packages from a local
  folder or Git (for example the
  [AFM Pipelines catalog](https://github.com/akopichin/afm-pipelines)), with
  project-specific model choices
- `/afm-retry` — retries a failed stage
- `/afm-review` — view a stage plan with feedback/approval
- `/afm-live-run` — exercise a change in the real running app via the managed Chrome browser
- `/afm-mesh-driven-development` — execute a plan inside an afm run by delegating tasks to named team/mesh agents

For example, ask the agent to "run the refactor pipeline in this project". The
skill resolves the source, runs `afm pipelines inspect` to show roles, effective
models and what is missing, offers role/model choices as an options file, and
runs the package only after you agree. Nothing is installed and
`.afm/config.yaml` is not edited; you can do the same by hand:

```bash
afm pipelines inspect ./my-pipeline
afm run --pipeline ./my-pipeline --pipeline-options ./my-options.yaml
```

Packages are versioned independently of AFM and can be pinned to a Git tag or
commit. See [Pipeline packages](pipelines.md).
