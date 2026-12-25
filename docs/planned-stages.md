# Planned stages

Some work cannot be split into stages before it starts: how many companies to study, or which parts a change
falls into, is something an agent finds out in the first stage. With a **planned stages** flow, that stage
writes a file listing the stages to add, and afm adds them to the same run when the flow reaches an
**insertion point**. The stages after the point wait for all of them.

Nothing here is about code. afm knows four general things: a template, an insertion point, a plan file and
`depends_on`. The names of your stages and templates, their roles, and any review or approval step are yours.
A flow that studies markets works the same way as one that changes a repository, and none of it needs Git.

```yaml
max_parallel_total: 4              # optional: at most 4 stages work at once

templates:                         # what the plan can choose from
  research: { use: ./packs/research }        # a stage pack
  summary:                                   # or a stage written here, without id and depends_on
    description: Merges several reports into one page.
    agents: [auto]
    prompt: Merge the reports into one.

stages:
  - id: choose
    agents: [auto]
    prompt: Pick the competitors and write the stage plan.
  - id: deep-dive                  # the insertion point: no agent
    depends_on: [choose]
    stages_from: choose/stages.json   # <stage id>/<file in its directory>
    max_stages: 8                  # optional, 20 by default
  - id: publish
    depends_on: [deep-dive]        # waits for every stage the plan added
    agents: [auto]
    prompt: Publish the results of the stages you depend on.
```

Two complete flows are in the repository:

| Example | What it shows |
|---|---|
| [`examples/planned-research`](https://github.com/akopichin/afm/tree/main/examples/planned-research) | No code and no Git: pick competitors, research each side by side, write one digest. |
| [`examples/planned-code`](https://github.com/akopichin/afm/tree/main/examples/planned-code) | A code change split into parts: `implement` stages with a test gate, a `review` stage after them. Templates come from stage packs. |

## Templates

A template is a stage that has no `id`, `depends_on`, `inputs`, `plan`, `eager_planning`, `stages_from` or
`max_stages`: the plan supplies the id and the dependencies, and the stage supplies everything else, including
`verify`, `skills`, `script_before` and `budget`. The planning agent only **picks** a template and writes the task, so
it cannot weaken a check or change a command. A different timeout or model is a different template.

```yaml
templates:
  review:
    name: "Review"
    description: "Reviews the parts of a change together."   # what the planning agent reads
    agents: [auto]
    verify:
      - run: make test
```

The `description` is how the planning agent chooses, so write it for that reader. A template without one is
accepted, but `afm validate` warns about it; a pack template takes the description of its pack. `afm validate` also
warns about an insertion point in a flow that has no templates (only an empty plan can pass it), and `afm run` and
`afm validate` warn about templates in a flow that has no insertion point.

A template can be a [stage pack](stage-packs.md#templates-from-stage-packs): `use` and `with` work as they do for a
stage, and a whole folder of packs can be a library with `templates_from`.

## Insertion points

A stage with `stages_from` is an insertion point. It runs no agent. It has only `id`, `name`, `depends_on`,
`stages_from` and `max_stages`; the stage named in `stages_from` must be among its `depends_on`. One stage can be the
author for several points, each with its own file. `max_stages` limits how many stages that point adds; the default
is 20 and a flow can raise it. `add_stage.enabled: false` does not switch a point off: it is about adding stages by hand,
and the author of the flow declared the point.

When the flow reaches the point, afm reads the file again, checks it, writes all the stages in **one journal
record**, and completes the point. Nothing of the group starts before that record. A crash before it adds nothing; a
crash after it adds everything, and a resumed run does not add the group twice.

- A new stage without `depends_on` waits for what the point waited for. With `depends_on` it waits only for the stages
  it names.
- Every stage that depended on the point also waits for the whole group and gets the results of its stages
  in its prompt, like those of any other dependency. The point itself has no result and is left out.
- A stage that only plans and depends on a point plans after the group is added, even with `eager_planning`.

## The plan file

The author writes a JSON file in its stage directory, at the path the prompt gives it:

```json
{
  "version": 1,
  "stages": [
    {"id": "acme",   "template": "research", "name": "Acme",   "task": "Price, audience, weak spots."},
    {"id": "globex", "template": "research", "name": "Globex", "task": "The same."},
    {"id": "digest", "template": "summary",  "name": "Digest", "task": "Common findings.", "depends_on": ["acme", "globex"]}
  ]
}
```

| Key | |
|---|---|
| `id` | A new stage id: letters, digits, `.`, `_`, `-`. Letter case does not make two ids different. |
| `template` | One of the flow's templates. |
| `name` | Optional title for people. |
| `task` | The text the stage gets, after the prompt of its template, as data. Write down what it needs: it does not see the dialog of the author. |
| `depends_on` | Optional, stages of this same file. Without it a stage starts as soon as the point is reached, side by side with the others. |

- Other keys are a mistake. The command, the model, the checks and the budget come from the template, never from the plan.
- `"stages": []` adds nothing and the flow goes on. A missing or unreadable file is a mistake.
- The file is at most 256 KiB. It must lie inside the directory of the author: a link in its place is a mistake.

You do not write this format into the author's prompt. afm adds a `<stage_plan>` block to it: the path and limit of
every file, the format, the templates with their `description`, and the ids already taken.

### Checking the file

The check runs at the author, when it reports it is done, before `verify` and before `pre_completion` helpers. It
lists every mistake at once: format, unknown template, an id that is taken, repeated or unsafe, `depends_on` outside
the plan, a cycle, too many stages. The mistakes go back to the author as an ordinary correction and spend its
`verify.max_failures`, also when the stage has no `verify`. When none is left the author fails with the mistakes in its
reason. For a `script` author a mistake is a failure at once.

To check a file before any run:

```text
$ afm validate --stage-plan stages.json flow.yaml
Error: stage plan stages.json is not valid for insertion point "research":
stages[0] ("a"): unknown template "nope"; the flow has "research"
stages[1] ("a"): id is taken by stages[0] ("a"); letter case does not count
stages[1] ("a"): depends_on "zzz" is not a stage of this plan
```

`afm validate` also checks the flow: the templates like stages (commands, helper profiles, prices for a money
budget), and the points. It picks the point whose `stages_from` is the end of the file path, and otherwise the one with the
lowest `max_stages`. For a file from the directory of a run, such as `run/pick/out/many.json`, the point
`stages_from: pick/out/many.json` matches; when several points match, the longest `stages_from` wins.

## After the group is added

- **The plan is frozen.** If the author runs again and changes the file, the graph stays as it is and the feed of the
  author shows a warning.
- **A failed added stage** is repaired like any stage: press **Retry**. To tell its agent something, use
  [**Restart with note**](dashboard.md#restart-with-note) once the stage runs again. The stages after it keep waiting.
- **A stop or a hold never fails the point.** Ctrl+C, a flow review pause or a budget hold delay it; it goes on after
  the hold or in the next start.
- **No agent to talk to.** A running point refuses notes, buttons and Pause, and no helper can be attached to it.

## Resuming a run

The templates are saved with the run when it starts, together with its stages. Editing the flow or a pack between two
starts changes neither the stages already added nor those the plan has not added yet: the run goes on with what it
started with. For packs afm warns about the change in the console and in the run feed, as described in
[stage packs](stage-packs.md#continuing-a-run-and-the-change-warning). A run begun by an earlier afm has no
templates and runs as before; a run that holds a group cannot be opened by an afm older than this feature.

## The dashboard

- Before the point works, the list of stages shows only the ordinary stages: the point is not a piece of work and is
  not counted in "X of Y done".
- After the group is added, its stages appear in place of the point without reloading the page.
- A point that failed (a wrong file at the point) or is paused is shown as an ordinary stage, with the reason it
  failed. A hidden point would hide the reason the run stopped. For a failed point, fix the file and press **Retry**:
  the file is read again. A paused point needs no new file: press **Continue**. If a budget holds it, **Continue**
  opens the budget window: raise the limit there and choose **Save and continue**, which releases the held point.
- `/api/status` marks the point with `stages_from`, and `hidden` while it is not shown; `afm report`, `afm check`,
  MCP and the SDK follow the same rule.
- **+ Stage** with a stage that depends on a point shows the file of the plan, not the point.

## Limiting parallel stages: `max_parallel_total`

`max_parallel` limits the stages of one agent command. A plan can add many stages with one command, or with several,
so the run also has one limit for all of them together: `max_parallel_total`. See
[Configuration](config-reference.md#limiting-working-stages-max_parallel_total) for the levels. With
`max_parallel_total: 2` and a group of five stages, two work and three wait.

A stage takes a place while it is `planning`, `revising`, `running` (its verify too), `retrying`, or waiting for its
helpers or `pre_completion` rounds. It gives the place back when it waits for a person, a colleague or a usage limit,
is paused or ends. Helpers are not counted apart from their stage. So a stage that asks you a question lets the next
one start. When you answer, the stage goes on at once, even if that puts the number over the limit; no new stage
starts until it is back under.

Because a stage keeps its place while it waits for its helpers, a small limit can hold the other stages when a
helper waits for a stage that has no place. Raise the limit or answer the helper.

## Shared working directory

Stages of a run share the project directory. A planning agent that runs two parts side by side is saying they do not
touch the same files; afm cannot check that. Tell the planner in its prompt to chain the parts that overlap with
`depends_on` (the `planned-code` example does), and use `max_parallel_total` to keep the machine from running every
test suite at once. Separate working copies for parallel code stages are not part of this version.

## Limits

- Templates are chosen from the flow and cannot be added by the plan; no template is added to a run that is
  already going.
- A plan cannot be changed after the group is added, and an insertion point cannot be inside a template.
- There is no re-planning when an added stage finds the plan was wrong: Retry the stage and send it a note, or edit
  the rest of the run by hand with **+ Stage**.
