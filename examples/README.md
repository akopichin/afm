# Example flows

Ready-to-run `flow.yaml` files that show afm's main features. **Copy one into a
scratch project and adapt it** — don't run them inside the afm repository itself.
Agents run against the current working directory, so running an example in place lets
them write into these sources (e.g. the `basic` flow implements a JWT backend/frontend,
`buttons` creates `GREETING.md`).

| Example | What it shows |
|---------|---------------|
| [`playground/`](playground/) | No-model interactive demo: parallel workers, Cost charts, budget hold and resume. Run its launcher directly; it creates a separate directory. |
| [`basic/`](basic/) | A classic three-stage feature: planning → implementation → review, with `depends_on` and artifacts. |
| [`interactive/`](interactive/) | An interactive stage that asks the user a question through the file-based dialog protocol. |
| [`cursor-agent/`](cursor-agent/) | Using a non-Claude agent (`type: cursor`, the local `cursor-agent` CLI baked into the Docker image) via Docker autoShim. |
| [`buttons/`](buttons/) | Predefined one-click stage actions in the dashboard stage header. |
| [`verify/`](verify/) | AI-verify: a shell test gate followed by a read-only AI code review before a stage is marked done. |
| [`agent-team-review/`](agent-team-review/) | A `team:` of two reviewer agents: the stage agent asks them for a review with `afm agent send`, waits for both answers, fixes the findings, then passes a verify gate. |
| [`on-message-helper/`](on-message-helper/) | A stage helper with `trigger: on_message`: it waits for requests, answers each in its own turn with a result bound to the request, and is closed when the stage is done. |
| [`stage-packs/`](stage-packs/) | A reusable `review` stage pack (test gate, AI review, skill, agent recipe) plugged into two flows with `use`/`with`. Its flows live in `flows/`, so they are not copied as a single `flow.yaml`. |
| [`planned-research/`](planned-research/) | [Planned stages](../docs/planned-stages.md) with no code and no Git: an agent picks competitors, one research stage per company is added and run side by side, a digest waits for all of them. |
| [`planned-code/`](planned-code/) | Planned stages for a code change: a planner splits it into parts, `implement` stages (test gate) and a `review` stage come from stage packs in `stages/` through `templates_from`. The packs are next to the flow, so run it by its path instead of copying `flow.yaml` alone. |

Copy one into a scratch project and run it there:

```bash
mkdir /tmp/afm-demo && cp examples/basic/flow.yaml /tmp/afm-demo/
cd /tmp/afm-demo && afm run flow.yaml
```

See the [full documentation](https://akopichin.github.io/afm/) for every
`flow.yaml` field.
