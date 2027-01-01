# afm

## Build reliable AI workflows. Check every result. Know what it costs.

AFM runs teams of AI agents through a process you define: stages, roles, checks
and approval points. Start with [a ready-made pipeline](#run-a-ready-made-pipeline)
or [build your own flow](#build-your-own-flow).

Mix Claude, Codex and other compatible clients across roles. Answer questions,
approve plans, inspect results and limit spending in a live dashboard. Stop at any
point and resume later: AFM preserves the run's recorded progress.

[![CI](https://github.com/akopichin/afm/actions/workflows/ci.yml/badge.svg)](https://github.com/akopichin/afm/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/akopichin/afm?sort=semver)](https://github.com/akopichin/afm/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/akopichin/afm)](https://goreportcard.com/report/github.com/akopichin/afm)
[![License: MIT](https://img.shields.io/github/license/akopichin/afm)](LICENSE)
[![Docs](https://img.shields.io/badge/docs-akopichin.github.io%2Fafm-blue)](https://akopichin.github.io/afm/)
[![Telegram](https://img.shields.io/badge/Telegram-%40afm__development-26A5E4?logo=telegram&logoColor=white)](https://t.me/afm_development)

```bash
brew install --cask akopichin/afm/afm
```

The primary stable cask follows the 4.x line; older major versions have separate
[maintenance casks](docs/releases.md#install-a-release-channel-with-homebrew).
[GitHub Releases](https://github.com/akopichin/afm/releases) lists published versions.

[Linux and other setup](docs/getting-started.md#installation) · [Documentation ↓](#documentation)

![AFM playground: parallel agents, costs and a budget checkpoint](docs/assets/afm-playground.gif)

*The dashboard is real; agent output and prices in this demo are simulated.*

## Try it without model accounts

With AFM and Python 3 installed, run this from a checkout of this repository:

```bash
python3 examples/playground/run.py
```

It opens a separate playground with **simulated agents and real AFM state**.
Answer a question, watch parallel work, explore the Cost charts, then raise the
deliberately small budget to let the final report start. No provider login is
needed. Try `--scenario review` for five parallel reviewers or `--scenario refactor`
for two architects. See the [playground walkthrough](docs/playground.md).

## Run a ready-made pipeline

[**afm-pipelines**](https://github.com/akopichin/afm-pipelines) is the catalog of
reusable workflows. A package brings its flow, agent roles, skills and scripts;
AFM fetches it from Git and does not change your configuration.

| You want to | Pipeline | What you get |
|---|---|---|
| Make a small or medium change | [dev-spec-lite](https://github.com/akopichin/afm-pipelines/tree/main/pipelines/dev-spec-lite) | An agreed brief and split of the work, reviewed code, updated specs and a commit; a local merge if you approve it |
| Deliver a change that must be exercised in the running app | [dev-spec](https://github.com/akopichin/afm-pipelines/tree/main/pipelines/dev-spec) | An approved plan, independent review, live acceptance checks, updated specs and a commit; a local merge if you approve it |
| Review a branch, uncommitted changes or selected files | [review](https://github.com/akopichin/afm-pipelines/tree/main/pipelines/review) | One ranked report from five independent reviewers; no automatic fixes |
| Agree on a refactoring direction | [refactor](https://github.com/akopichin/afm-pipelines/tree/main/pipelines/refactor) | A workshop with two architects and approved plans; implementation is a separate step |
| Turn a product idea into a prototype | [product-prototype-build](https://github.com/akopichin/afm-pipelines/tree/main/pipelines/product-prototype-build) | Agreed scenarios, an interactive HTML prototype and its design system |
| Turn Figma frames into a page | [figma-to-web](https://github.com/akopichin/afm-pipelines/tree/main/pipelines/figma-to-web) | Static HTML compared with the frames in Chrome |

There is also [dev-spec-split](https://github.com/akopichin/afm-pipelines/tree/main/pipelines/dev-spec-split),
a trial version of `dev-spec` that splits a large task into stages you approve.

First check what the package needs. `inspect` shows its roles, models and missing
requirements, and starts no agents:

```bash
afm pipelines inspect github.com/akopichin/afm-pipelines//pipelines/dev-spec-lite@v2.15.0
```

Then run it from your project:

```bash
afm run --pipeline github.com/akopichin/afm-pipelines//pipelines/dev-spec-lite@v2.15.0 \
  --worktree my-change --idle-timeout 24h
```

- **Source format:** `<repo>//<folder>@<tag>`. Keep the double slash: it separates
  the repository from the package folder.
- **Setup:** these packages use Docker with autoShim and agent collaboration; some also
  need the managed browser. Follow the
  [catalog setup guide](https://github.com/akopichin/afm-pipelines/blob/main/docs/installer.md).
- **Models:** the default roles use both Claude and Codex models. Without access to them,
  [replace the roles' models](https://github.com/akopichin/afm-pipelines/blob/main/docs/model-bindings.md)
  with `--pipeline-options`. `inspect` does not test provider access.
- **Resume:** repeat the same command. For a new task, use a new worktree name.
- **Uncommitted changes:** run `review` without `--worktree`, in the current checkout.

## Pipelines, stage packs and planned stages

Reuse a whole process, reuse one stage of it, or let an agent work out the stages:

| | What it is | Use it when |
|---|---|---|
| [**Pipeline**](docs/pipelines.md) | A complete workflow in a folder or Git repository | You want to run a proven process with one command |
| [**Stage pack**](docs/stage-packs.md) | One stage with its prompt, checks, scripts and skills | You have your own flow and want to plug in a ready-made part |
| [**Planned stages**](docs/planned-stages.md) | Stages an agent adds to the current run, chosen from your templates | The parts of the work become clear only after someone has studied the task |

They combine: `dev-spec-lite` is a pipeline built from stage packs, and its
implementation stages are planned during the run, after you approve the split.

### Plug a stage into your flow

This flow takes the `refine` stage from the catalog: it studies the project, asks you
questions and writes an agreed brief. The next stage is your own.

```yaml
name: my-change
stages:
  - use:
      git: https://github.com/akopichin/afm-pipelines.git
      ref: stages-v1.3.0
      path: stages/refine
    id: refine

  - id: implement
    depends_on: [refine]
    agents: [auto]
    prompt: |
      Implement the change agreed in $AFM_STAGE_DIR/../refine/brief.md
      and $AFM_STAGE_DIR/../refine/delta.md.
    verify: "make test"
```

The catalog also has
[`implement`, `integrate`, `docs` and `merge`](https://github.com/akopichin/afm-pipelines/blob/main/stages/README.md).
To write your own pack, start from [`examples/stage-packs`](examples/stage-packs/).

### Let an agent plan the stages

Here the first stage chooses what to study. AFM adds a stage for each topic, and the
digest waits for all of them:

```yaml
name: market-research
max_parallel_total: 4

templates:
  research:
    description: Studies one competitor and writes a short report.
    agents: [auto]
    prompt: Study the competitor named in your task and report the findings.

stages:
  - id: choose
    agents: [auto]
    prompt: Pick the main competitors of our product. Plan one research stage for each.

  - id: deep-dive                    # the planned stages are added here
    depends_on: [choose]
    stages_from: choose/stages.json
    max_stages: 8

  - id: digest
    depends_on: [deep-dive]
    agents: [auto]
    prompt: Merge the reports of the stages you depend on into one digest.
```

AFM checks the plan before adding anything, and a restart does not add the stages twice.
Complete examples: [`planned-research`](examples/planned-research/) and
[`planned-code`](examples/planned-code/).

## Why you can rely on the result

- **Checks before completion.** Gate a stage with
  [test commands and independent AI review](docs/verify.md). A failed check sends the
  work back for correction within a limit you set. Agents can also exercise the app in a
  [managed browser](docs/browser.md). The [report's Verification table](docs/accounting.md#verification)
  shows each checked stage's outcome and correction rounds.
- **Your decisions stay yours.** Approve or comment on a plan before the work starts,
  and answer agents' [questions](docs/interactive-stages.md) during it.
- **Agents that work as a team.** Specialists exchange findings, share a board and wait
  for colleagues' replies. See [helpers and collaboration](docs/collaboration.md).
- **Durable progress.** Completed stages, approvals, conversations and pending waits
  survive restarts. Logs, events and artifacts stay on disk. See
  [resume on restart](docs/stage-lifecycle.md#resume-on-restart).
- **Lessons that carry forward.** Turn on [memory](docs/agent-memory.md) to take project
  rules into later runs.

A real development run: **7 stages, 235 agent jobs and over 35 hours elapsed**, from
planning to merge. It shows orchestration at scale, not a typical runtime or cost.

<p align="center">
<a href="docs/assets/long-flow.png"><img src="docs/assets/long-flow.png" alt="A completed development run: seven stages, model token breakdown and a timeline of 235 agent jobs over 35 hours" width="900"></a>
</p>

## Know what it costs

- **Cost tab:** time, tokens and estimated cost by stage, model and agent, with a
  [timeline of every agent job](https://akopichin.github.io/afm/dashboard/#models-and-agents).
- **[Budgets](docs/budgets.md):** limit a run, a stage or an agent. Choose a warning,
  finishing the active work, or a stop; raise the limit and continue.
- **[`afm report`](docs/accounting.md#afm-report):** the same numbers as Markdown or JSON,
  for a finished run or a snapshot of a running one. Use the dashboard for live state.

Dollar figures require `accounting.show_money: true` and known prices. They are
**list-price estimates**, including for subscription clients. A dollar budget needs
explicit complete rate cards. See [accounting](docs/accounting.md).

## Follow and control runs

| From | What you can do |
|---|---|
| [Dashboard](docs/dashboard.md) | Everything about one run, at `http://localhost:9876` by default |
| [AFM Desktop](desktop/README.md#install-and-open-desktop) | Import pipelines, start runs across projects, review diffs and compare costs |
| [Telegram bot](docs/telegram-bot.md) | Follow a running flow, answer questions and approve plans from your phone |
| [An AI client over MCP](docs/serve.md) | Let Claude Code or another client list, start and control runs through `afm serve` |
| [Go SDK](docs/sdk.md) | Drive AFM from your own program |

![AFM Desktop demo: import pipelines from GitHub, launch a run with the ACP Assistant, answer a stage question, review the patch and compare project costs](docs/assets/afm-desktop.gif)

*Desktop demo with synthetic projects, scripted agents and simulated prices.*

## Build your own flow

[Install AFM first](docs/getting-started.md), then run from your project:

```bash
afm init                                # scaffold a flow into .afm/flows/ interactively
afm run                                 # run the flow from .afm/flows (or: afm run path/to/flow.yaml)
```

A minimal `flow.yaml`:

```yaml
name: my-feature
description: "Add JWT auth"

stages:
  - id: backend
    name: "Backend API"
    description: "Implement the login/logout endpoints and JWT middleware."
    agents: [planning, implementation, review]
    verify: "make test"
    artifacts:
      - name: api-contract
        path: docs/api-contract.yaml
        description: "OpenAPI specification"

  - id: frontend
    name: "Frontend"
    description: "Build the login UI against the API contract."
    agents: [planning, implementation]
    depends_on: [backend]
    inputs:
      - backend.api-contract
    verify: "make test"
```

Replace `make test` with your project's test command. The frontend starts after
the backend and its verification pass, and receives the declared API contract.
A failed check sends the stage back for correction within its configured budget.

By default a stage plans first and waits for your approval in the dashboard, then
implements the plan. `agents: [auto]` skips planning and approval.

More flows live in [`examples/`](examples/), including an
[agent team with independent review](examples/agent-team-review/). Every field is in the
[flow.yaml reference](https://akopichin.github.io/afm/flow-reference/). To go further:

- [run a flow in its own Git worktree](docs/flow-reference.md#per-flow-git-worktrees);
- [repeat a successful flow](docs/flow-reference.md#repeat-run-successful-flows-again) or
  schedule prompts with [`/loop`](docs/loops.md);
- send events to notifications or metrics with [lifecycle hooks](docs/lifecycle-hooks.md).

## Documentation

Full documentation lives at **[akopichin.github.io/afm](https://akopichin.github.io/afm/)**:

| Topic | |
|-------|--|
| Install, first flow, approving plans | [Getting started](https://akopichin.github.io/afm/getting-started/) |
| Every `flow.yaml` field | [flow.yaml reference](https://akopichin.github.io/afm/flow-reference/) |
| `config.yaml`, `--dir`, `--debug` | [Configuration](https://akopichin.github.io/afm/config-reference/) |
| Running and writing pipeline packages | [Pipeline packages](https://akopichin.github.io/afm/pipelines/) |
| Reusable stages: `use`, `with`, `stage.yaml` | [Stage packs](https://akopichin.github.io/afm/stage-packs/) |
| Stages an agent adds during a run | [Planned stages](https://akopichin.github.io/afm/planned-stages/) |
| Statuses and resume | [Stage lifecycle](https://akopichin.github.io/afm/stage-lifecycle/) |
| `agents: [auto]` | [Autonomous track](https://akopichin.github.io/afm/autonomous-track/) |
| Test commands and independent AI review | [Verification](https://akopichin.github.io/afm/verify/) |
| Dialog with the agent | [Interactive stages](https://akopichin.github.io/afm/interactive-stages/) |
| Event notifications, secrets in hooks | [Lifecycle hooks](https://akopichin.github.io/afm/lifecycle-hooks/) |
| Carrying lessons across runs | [Agent memory](https://akopichin.github.io/afm/agent-memory/) |
| Token/cost tracking, `pricing:` overrides | [Cost accounting](https://akopichin.github.io/afm/accounting/) |
| Limits for a run, stage or agent | [Spending budgets](https://akopichin.github.io/afm/budgets/) |
| The web dashboard | [Dashboard](https://akopichin.github.io/afm/dashboard/) |
| AFM from a private Telegram chat | [Telegram bot](https://akopichin.github.io/afm/telegram-bot/) |
| Agent teams: run agents, conversations, board, helpers | [Helpers and collaboration](https://akopichin.github.io/afm/collaboration/) |
| Recurring prompts during a run | [Repeating prompts](https://akopichin.github.io/afm/loops/) |
| Exercising an app in Chrome | [Managed browser](https://akopichin.github.io/afm/browser/) |
| Running in Docker, non-Claude agents | [Docker mode](https://akopichin.github.io/afm/docker/) |
| Controlling one run from an AI client | [MCP](https://akopichin.github.io/afm/mcp/) |
| One MCP host for all runs | [Serve](https://akopichin.github.io/afm/serve/) |
| Driving afm from Go | [Go SDK](https://akopichin.github.io/afm/sdk/) |
| Event log, directory layout, prompts | [Internals](https://akopichin.github.io/afm/internals/directory-layout/) |

## Community

Follow AFM on Telegram: [@afm_development](https://t.me/afm_development).

<a href="https://t.me/afm_development">
  <img src="docs/assets/telegram-qr.png" alt="QR code for AFM on Telegram" width="200">
</a>

## Development

```bash
make build        # build (bin/afm)
make test         # tests (with -race)
make lint         # linter
make install      # go install
```

`make docker-build` packages prebuilt `binaries/linux_amd64/afm` and
`binaries/linux_arm64/afm` into a Docker image; it does not compile them.

See [CONTRIBUTING](CONTRIBUTING.md) to get started,
[Releases and prereleases](docs/releases.md) for release channels and maintenance
branches, and the [CHANGELOG](CHANGELOG.md) for release history.

## License

[MIT](LICENSE).
