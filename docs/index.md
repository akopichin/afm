# afm

**Build reliable AI workflows. Check every result. Know what it costs.**

AFM runs teams of AI agents through a process you define: stages, roles, checks
and approval points. Start with a ready-made pipeline or build your own flow.
Mix Claude, Codex and other compatible clients across roles. Answer questions,
approve plans, inspect results and limit spending in the live dashboard. Stop
and resume later: AFM preserves the run's recorded progress.

- [Try the playground](playground.md): simulated agents, real dashboard,
  parallel work, Cost charts and a budget you can raise. No model account needed.
- [Run a pipeline](pipelines.md): inspect and run a package from the
  [afm-pipelines catalog](https://github.com/akopichin/afm-pipelines) for development,
  independent review or an architecture workshop.
- [Create your own flow](getting-started.md): choose stages, dependencies and checks;
  [stage packs](stage-packs.md) can supply reusable parts.

<details>
<summary>A real long run: 7 stages, 235 agent jobs, over 35 hours elapsed</summary>

<img src="assets/long-flow.png" alt="Completed development pipeline with model breakdown and parallel agent timeline" width="1000">

</details>

Explore [Cost and agent charts](dashboard.md#models-and-agents),
[spending budgets](budgets.md) and the [verification results in reports](accounting.md#verification)
to understand and control the work. Dollar figures are list-price estimates,
not invoices; they require known prices and explicit settings.

## Watch the playground

![AFM playground: your agents, your rules](assets/afm-playground.gif)

[Try it yourself](playground.md) to explore the full workflow.
The UI is real; agent output and prices are simulated.

## Why use AFM with your AI clients

- **Agents that coordinate directly.** QA reports a bug, Architect checks
  the finding, Frontend fixes it, and DevOps picks up QA's passing tests — through
  conversations, a shared board and durable waits. You follow and steer it in
  the stage **Feed** and the **Team** tab; see [Helpers and collaboration](collaboration.md).
- **Tasks measured in hours, not minutes.** Every run is written to an append-only
  event log; if it's interrupted, `afm run` resumes from the same point — completed
  stages are skipped, interrupted ones retried, and agents' conversations and waits
  come back with it.
- **Several models in one flow.** Assign different clients and models to roles
  in a pipeline; one can plan, another implement, and another review.
- **A human in the loop at the plan level.** Review and comment on the plan
  line-by-line *before* any code is written, like a merge request.
- **An explicit dependency graph and artifacts** between stages, instead of implicit
  shared context. [Planned stages](planned-stages.md) let a stage add work from
  declared templates after the task has been studied.
- **Checks before completion.** Run shell checks and independent AI review as
  [verification gates](verify.md); failed checks return the work for correction.
- **Everything on disk** — logs, events, and (with `--debug`) the exact prompt each
  agent received. You can see what happened after the fact.

## Quick start

```bash
brew install --cask akopichin/afm/afm
afm init   # scaffold a flow into .afm/flows/ interactively
afm run    # run the flow from .afm/flows (or: afm run path/to/flow.yaml)
```

A live dashboard comes up at `http://localhost:9876` (its URL is printed to the log).

Then head to **[Getting started](getting-started.md)** for the full walkthrough,
or the **[flow.yaml reference](flow-reference.md)** for every field.

The primary stable Homebrew cask is the **4.x** line; older major versions have
separate maintenance casks. See [releases and prereleases](releases.md) for channels
and [GitHub Releases](https://github.com/akopichin/afm/releases) for the latest
published version. On Linux, use the [prebuilt binary instructions](getting-started.md#installation).

## Documentation map

| Topic | Page |
|-------|------|
| Install, first flow, approving plans | [Getting started](getting-started.md) |
| Every `flow.yaml` field | [flow.yaml reference](flow-reference.md) |
| `config.yaml`, `--dir`, `--debug` | [Configuration](config-reference.md) |
| Complete reusable workflows | [Pipeline packages](pipelines.md) |
| Reusable stages and templates | [Stage packs](stage-packs.md) |
| Stages added during a run | [Planned stages](planned-stages.md) |
| Statuses and resume | [Stage lifecycle](stage-lifecycle.md) |
| `agents: [auto]` | [Autonomous track](autonomous-track.md) |
| Shell and AI verification gates | [Verification](verify.md) |
| `script:` stages and hooks | [Script stages & hooks](script-stages.md) |
| Event notifications and secrets in hooks | [Lifecycle hooks](lifecycle-hooks.md) |
| Dialog with the agent | [Interactive stages](interactive-stages.md) |
| Passing data between stages | [Artifacts & inputs](artifacts.md) |
| Carrying lessons across runs | [Agent memory](agent-memory.md) |
| Tokens, estimated costs and reports | [Cost accounting](accounting.md) |
| Run and stage limits | [Spending budgets](budgets.md) |
| The web dashboard | [Dashboard](dashboard.md) |
| AFM from a private Telegram chat | [Telegram bot](telegram-bot.md) |
| Helper roles, required tasks, discussion | [Helpers and collaboration](collaboration.md) |
| Recurring prompts during a run | [Repeating prompts](loops.md) |
| Driving a real Chrome from a stage | [Managed browser](browser.md) |
| Running in Docker, non-Claude agents | [Docker mode](docker.md) |
| Controlling a run from an AI client | [MCP](mcp.md) |
| One MCP host for all runs | [Serve](serve.md) |
| Driving afm from Go | [Go SDK](sdk.md) |
| Release channels and maintenance lines | [Releases](releases.md) |
| Event log, directory layout, prompts | [Internals](internals/directory-layout.md) |
