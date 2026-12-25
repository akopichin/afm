# Stage packs

A stage pack describes one stage once — its agent, verify steps, scripts, skills and prompts —
so that any flow can plug it in with `use:` instead of copying YAML and scripts from flow to flow.
The flow decides where the stage sits in the graph and tunes it with parameters and field
overrides; fixing the pack fixes every flow that uses it.

```yaml
stages:
  - id: implement
    agents: [planning, implementation]

  - use: ./stage-packs/review      # the pack
    id: review
    depends_on: [implement]
    with:                          # the pack's parameters
      test_command: go test ./...
      max_failures: 2
```

A stage pack is not a [pipeline package](pipelines.md). A pipeline package is a whole flow that you
start with `afm run --pipeline`; a stage pack is one stage inside a flow you already have. A pipeline's
own flow can use stage packs too.

A runnable example is in
[`examples/stage-packs`](https://github.com/akopichin/afm/tree/main/examples/stage-packs): one `review`
pack used by two flows with different predecessors and parameters.

## How it works

afm expands every stage with `use` **before** the flow is validated and before the run exists. The
result is an ordinary flow: the stage's fields come from the pack, the parameters and `${pack.dir}`
are filled in, and your overrides are applied. The orchestrator never sees a pack.

- The expanded flow is written to the run directory as `flow.resolved.yaml`; see it before running with
  [`afm validate --show-resolved`](#inspecting-the-expanded-flow).
- A flow with neither `use` nor `with` in any stage is read exactly as before: no expanded file, same errors.
  A `with` without `use` is an error, so a typo does not slip through.
- These read a flow through the expansion: `afm run`, `afm validate`, `repeat`, the budget export of the
  dashboard, `afm memory rebuild`, and the flow of a pipeline package. A place that cannot expand refuses a
  flow with `use` instead of ignoring it: `afm init` rejects `use` when it validates a draft, and a reader of an
  already expanded `flow.resolved.yaml` finds no `use` in it.

## The pack: `stage.yaml`

A pack is a folder with a `stage.yaml` manifest. It follows the rules of
[`pipeline.yaml`](pipelines.md#package-format-manifest-v2) — name, version, `resources`, `agents`,
`requirements`; paths stay inside the folder and symlinks are rejected — but `kind` is `stage`, and in
place of `entrypoint` and `roles` the manifest holds `params` and the stage itself.

```yaml
schema_version: 2
kind: stage
name: review
version: 1.0.0
description: "Review of a stage's changes: a test gate, then a read-only AI review"
agents: agents.yaml          # optional: agent recipes of the pack
resources:                   # copied into the snapshot
  - scripts
  - skills
requirements:
  tools: [bash]
params:
  test_command: {default: make test}
  max_failures: {type: int, default: 2}
  reviewer_command: {default: review-reviewer}
stage:
  name: "Review"
  agents: [auto]
  skills: [review]
  skills_dir: skills
  verify:
    steps:
      - name: tests
        run: bash "${pack.dir}/scripts/gate.sh" "${params.test_command}"
      - name: review
        command: ${params.reviewer_command}
        prompt: |
          Review the changes of this stage. Follow ${pack.dir}/skills/review/SKILL.md.
    max_failures: ${params.max_failures}
```

| Key | Meaning |
|---|---|
| `schema_version`, `kind` | `2` and `stage`. Both are required. |
| `name`, `version` | Required. Names of the pack's agent commands start with `<name>-`. |
| `agents`, `resources` | As in a pipeline package. `resources` lists what is copied into the snapshot. `agents` is the path of the recipes file inside the pack (any name, `agents.yaml` in the example); it is copied into the snapshot, and without the key the pack has no recipes. |
| `requirements` | The same syntax as in a pipeline package, and an unknown key is an error. A stage pack's requirements are not checked when a run starts: only a pipeline package's own manifest is (`afm run --pipeline`, `afm pipelines inspect`). List the tools in `description` as well. |
| `params` | The parameters of the pack, see below. |
| `stage` | The stage. A subset of the [stage fields](flow-reference.md#stage-fields) of a flow, except `id`, `depends_on` and `inputs`. |

`entrypoint` and `roles` are not allowed, even empty. An unknown key is an error with its path.

### The stage may be partial

The pack does not know the other stages of your flow, so `stage` has no `id`, `depends_on` or `inputs`
(the flow always supplies them). Everything else is optional: the pack may set only a `verify` block and
leave the agent to the flow. When the pack is loaded, afm checks the structure of `stage`: it is a mapping,
its keys are known stage fields and appear once, and it does not hold `id`, `depends_on` or `inputs`.
`use` and `with` are fields of the flow only, and `stage.yaml` rejects them. The values are checked only
on the stage that comes out of the expansion, after the parameters are substituted, as on any other stage.

### Parameters

`params` maps a name (`[a-z][a-z0-9_]*`) to a declaration with `type` and `default`:

| Type | Value |
|---|---|
| `string` | Text. The default when `type` is omitted. |
| `int` | A whole number. |
| `bool` | `true` or `false`. |
| `list` | A YAML list; its items may be any values, such as `artifacts` entries. |

A parameter without a `default` is required: every `use` must pass it in `with`. A `default` must have the
declared type.

### `${params.x}` and `${pack.dir}`

Placeholders are replaced in the **values** of the pack's `stage` (and in the fields you write next to
`use`), never in keys:

- `${params.name}` is the parameter's value. When it is the whole value (`max_failures: ${params.max_failures}`),
  the field gets the parameter's type: an int, a bool or a list. Inside text it is inserted as text; a list
  cannot be inserted into text.
- `${pack.dir}` is the absolute path of the pack's [snapshot](#snapshots-and-reproducibility).
  Use it in commands and prompts to reach the pack's own files: `bash "${pack.dir}/scripts/gate.sh"`.
  There is no environment variable for it, and the agent's working directory is still your project, not
  the pack. Quote it: the path contains your home directory.
- `$${params.x}` stays the literal text `${params.x}`. Other `${...}` — shell variables such as `${HOME}`
  — are left alone.
- An unknown `${params.y}` or `${pack.z}` is an error that names the field.
- Values passed in `with` are inserted as written; a placeholder inside them is not expanded again.
  A parameter is inserted into shell text as it is, without escaping, and the shell then reads it
  together with the rest of the command. The example passes `test_command` as one quoted argument, which
  keeps a simple command such as `go test ./...` unchanged. A command with quotes of its own
  (`go test -run "Test A" ./...`) or with something the shell expands inside double quotes (`$1`, `$(...)`,
  backticks) changes before the script receives it: put such a command in a script of your project and pass
  the path (`test_command: ./scripts/test.sh`).

### Files of the pack

- `${pack.dir}` is how a command or a prompt finds a script or a skill file of the pack.
- `skills_dir` is the one path afm rewrites: in the fields the stage takes from the pack, a relative
  `skills_dir` (also in `assistants[].skills_dir`) points into the snapshot, and must be a directory inside
  it. `${pack.dir}/skills` works too; a path outside the snapshot is an error. A `skills_dir` written in the
  flow keeps its usual meaning, a path of your project.
- Other paths — `plan`, `artifacts`, a `script` that names project files — keep their usual meaning in a
  flow, they are not rewritten. A `./` path in `plan` or `artifacts` follows the ordinary rules of a flow
  (the directories of the stages it depends on, the stage's own run directory), not the pack's folder.
  See [Flow reference](flow-reference.md#stage-fields).

## Using a pack: `use` and `with`

`use` names the pack: a path or a Git source.

```yaml
stages:
  - use: ./stage-packs/review          # local folder
    id: review
    depends_on: [implement]

  - use:
      git: https://example.com/team/afm-stages.git
      ref: v1.2.0                      # a tag or a full commit
      path: stages/docs                # the folder in the repository (optional)
    id: docs
    depends_on: [implement]
```

- A local path is relative to the directory of the flow file (`~/…` and absolute paths work too). In the
  flow of a pipeline package a local pack must lie inside the package and be listed in its `resources`.
- A Git source is `{git, ref, path}`. `ref` is required: a tag or a full commit. A branch works but follows
  the branch, so a new run may get a different version. A URL written as a string (`use: https://…`) is an
  error that shows this form.
- A pack can be used several times in one flow, under different `id`s.
- One flow uses one snapshot of a pack: two sources of the same pack name with different content are an
  error that names both stages.

### Rules of the stage

1. **`with`** sets the pack's parameters. An unknown parameter, a value of the wrong type or a missing
   required parameter is a load error. `with` without `use` is an error too.
2. **Fields next to `use`** replace the pack's fields **as a whole**: a scalar replaces a scalar, a list
   replaces a list, `verify` replaces `verify`. There is no merging, so you can always tell where a verify
   step came from. They apply after the parameters are substituted, and may use the same placeholders.
3. **`id`, `depends_on`, `inputs`** are always set in the flow. `id` is required.
4. Any other key next to `use` must be a stage field; an unknown one is an error rather than a silently
   ignored typo.
5. A stage is a **script stage** (`script`) or an **agent stage** (`agents`, `plan`). If the pack sets one of
   the two, the flow cannot set the other. If the pack sets neither, the flow decides.
6. `artifacts` are declared by the pack; the flow may replace them.
7. `*` aliases and `<<` merge keys: aliases work in the fields you write next to `use`. A merge key in a
   stage with `use` is rejected.

```yaml
  - use: ./stage-packs/review
    id: review-docs
    depends_on: [write-guide, write-faq]
    with:
      test_command: npm run lint:docs
      max_failures: 1
    description: |                       # replaces the pack's description
      Review docs/guide.md and docs/faq.md, and fix what you find.
```

## Agents of the pack

A pack may bring agent recipes in an `agents.yaml` of the same format as the `docker.agents` and
`collaboration.profiles` layers of a [pipeline package](pipelines.md#agent-layers):

```yaml
docker:
  agents:
    review-reviewer:
      model: claude-opus-5-5
      auth: { from: "env:CLAUDE_CODE_OAUTH_TOKEN", to: "env:CLAUDE_CODE_OAUTH_TOKEN" }
```

- Command and profile names must start with the pack's name (`review-`).
- **The flow wins.** A recipe of the pack is used only when your `.afm/config.yaml`, the flow's pipeline
  or its options do not define a command of the same name. If they do, yours is used and the pack's is
  ignored. Pipelines have the opposite priority, because a pipeline package is the base layer under your
  options.
- Two different packs cannot define the same name.
- `auth` works as in pipeline recipes: it hands a credential to the agent that runs this command. The value
  is named by reference (`from`); the project's and the global `secrets.env` come before your process
  environment. It does not restrict the environment of the pack's scripts: a verify `run:` step gets the
  environment of the run, with the secrets afm filters out of every child process, whatever the recipes
  say. A recipe for a Claude client needs the `auth` block, also when it only sets the model.
- The recipes of a pack are available to every stage of the flow, not only to the stage that uses it.

## Templates from stage packs

A [planned stages](planned-stages.md) flow picks the stages it adds from its `templates`. A template can be a pack:
`use` and `with` mean what they mean for a stage, and the fields written next to `use` replace the pack's fields as
a whole.

```yaml
templates:
  research: { use: ./packs/research, with: { depth: 2 } }
```

A whole folder of packs can be a library. `templates_from` takes every direct subfolder that has a `stage.yaml`, and
the name of the folder is the name of the template:

```yaml
templates_from:
  - use: ./stages                          # every pack of the folder
  - use: { git: https://github.com/acme/stages.git, ref: v1.2.0, path: stages }
    pick: [review, implement]              # only these
```

- `use` is a local folder or a Git source with a required `ref`, as for a stage. Folders inside the packs are not searched.
- `pick` is optional. A name that is not in the folder is an error that lists the names it has.
- One name from two places (two libraries, or a library and `templates`) is an error before the run: there is no hidden priority.
- There is no `with` for a library, because parameters differ from pack to pack. A pack with a required parameter that
  a library would take is an error that says so: declare it in `templates` with its `with`, or leave it out with `pick`.
- Without `pick` afm prepares the run for **every** pack of the folder, so the commands, recipes and secrets of each
  are needed. For a repository that is not yours, name what you need with `pick`.
- A Git library is resolved once: the `ref` becomes one commit and every pack is read from it.
- A template takes the `description` of its pack when it has none of its own. It is what the planning agent
  reads, so `afm validate` warns when both are empty.

A template made from a pack shows in `afm validate --show-resolved` as `templates/<name>`, and its source is
recorded in `stage-packs.json` like that of a stage.

Continuing a run, a template is taken from the record whole, `budget` too, and not from the flow as it is now: the run
saves its templates when it starts. A template or library added to the flow later does not reach a run that has
started, and afm warns about it. With `repeat`, edits of `pick` and `templates` apply from the next cycle within the packs the process
loaded at the start; a new pack or library needs a restart.

## Inspecting the expanded flow

`afm validate` expands the packs and reports an invalid result with where each field came from. Add
`--show-resolved` to print the flow as afm runs it:

```bash
afm validate --show-resolved examples/stage-packs/flows/docs-site.yaml
```

```yaml
# OK: "docs-site" — 3 stage(s), valid
# stage "review-docs": review 1.0.0, local /…/examples/stage-packs/review, sha256:5aca6e135fa3
#   params: max_failures=1 (flow), reviewer_command=review-reviewer (default), test_command=npm run lint:docs (flow)
#   from the pack: name, agents, skills, skills_dir, verify
#   from the flow: id, depends_on, description
…
  # from stage pack review 1.0.0, local /…/examples/stage-packs/review, sha256:5aca6e135fa3
  - id: review-docs
    depends_on: [write-guide, write-faq]
    description: |
      Review docs/guide.md and docs/faq.md, and fix what you find.
    name: "Review"
    agents: [auto]
    …
```

The output is the expanded flow as YAML, to read before a run. Saved to a file, it holds the stages
without `use`, but not what the packs add to the configuration of a run: their agent recipes, helper
profiles and the mounts of the snapshots. Run from that file, a command such as `review-reviewer` is no
longer defined, and the snapshot paths must still exist. Run the original flow to get all of it.

For every pack stage the comment names the pack, its version, the source (and the commit for Git), the snapshot hash, each parameter with its origin (`flow` or `default`), and the fields that
came from the pack and from the flow.

A validation error in the expanded stage says the same, because the YAML that failed is not the file you
wrote:

```text
Error: invalid flow.yaml: parse yaml: yaml: unmarshal errors:
  line 9: cannot unmarshal !!str `zero` into int
  stage "review" comes from stage pack review 1.0.0, local /…/review, sha256:5aca6e135fa3;
  from the pack: name, agents, description, skills, skills_dir, verify; from the flow: id, depends_on, max_parallel
  line numbers are those of the expanded flow: afm validate --show-resolved prints it
```

The errors you can get before the run starts: the pack or its `stage.yaml` is not found, an unknown or
mistyped parameter, a missing required parameter, a stage type conflict, an unknown placeholder, a missing
`id`, a `skills_dir` outside the pack, two snapshots of one pack, a command name without the pack's prefix,
and any error of the final stage.

## Snapshots and reproducibility

Before the run starts, afm copies each pack into a read-only snapshot named by its content hash, in
`~/.afm/cache/pipelines/snapshots/<sha256>`, the cache that pipeline packages use. `${pack.dir}` is that
directory. A local folder is snapshotted too: editing the folder, or moving a Git tag, does not change a
run in progress.

- A **new run** resolves everything again: the Git `ref` becomes a commit, a local folder is snapshotted
  as it is now.
- The run directory records every pack: name, version, the source with its `ref`, the commit, the snapshot,
  and each stage with its `use`, `with` and overrides. The record is `stage-packs.json` next to
  `flow.resolved.yaml` in `.afm/runs/<run>/`. The recipes' secrets are recorded only as `auth.from`
  references, never as values. Every value you write in `with` or next to `use` is recorded as written in
  `stage-packs.json`. It also reaches `flow.resolved.yaml` when it ends up in a field the expanded stage
  keeps (a `with` value is lost there if the flow replaces the field that used it). Do not put a secret in
  either place: pass the name of an environment variable and read it in the pack's script. `afm run` and
  `afm validate` warn when such a value looks like a well-known access token (GitHub, GitLab, OpenAI,
  Anthropic, Slack, AWS, Google, Telegram); other secrets pass unnoticed.
- A pipeline package that uses Git packs records their commits in its binding as well, so a new run of the
  same pipeline commit takes the same pack commits even if a tag has moved since.
- A Git source is taken from the local cache when its full commit is there, so no network is needed. A
  branch or a tag fetches. A snapshot that is missing is rebuilt from the same content when that is possible
  (the repository is reachable, or the folder still has the same content).
- All cycles of one `afm run` with [`repeat`](flow-reference.md#repeat-run-successful-flows-again) use the
  versions the process started with. A flow that adds a new pack between cycles stops with `cycle N not
  started … restart`; a new pack applies after a restart of afm. Edits of `with` and overrides apply to the
  next cycle on the same snapshots.

## Continuing a run and the change warning

Run **the same command** again to continue an interrupted run, as for any run. A stage that comes from a pack
continues exactly as recorded: the recorded snapshot, source, `use`, `with` and overrides. The Git `ref` is
not resolved again, and the recipes come from the recorded packs.

When afm expands the flow for a continued run, it takes `depends_on`, `inputs` and `budget` of a pack stage
from your `flow.yaml` *now*, and the rest from the record. That is only the expanded text: the run itself
restores its stages and their order from the stage registry it saved. Of these three fields only `budget`
is applied to the continued run; an edited `depends_on` does not change the order, and an edited `inputs`
does not change the inputs of a stage that is already registered. The rest of an edited pack stage does
not apply to the run that is already going either: all of it applies to a new run.

afm does not do this silently. Once at the start of a continued run, it compares the record with the flow
and the sources as they are now, and warns about:

- an edited `use`, `with` or field next to `use`; a change of `depends_on`, `inputs` or `budget` alone is
  not reported, since afm takes those from the flow file when it expands it. Renaming the `id` of a pack stage is reported
  twice: the old id is "no longer in the flow file" and the new one is "not part of this run";
- an edited pack folder, or a tag that now names a pack with other content. A tag moved to a commit where
  the pack's files are the same gives no warning;
- a pack stage that was removed from the flow, or added to it on a pack the run already recorded;
- a source that changed and no longer loads as a pack.

A stage added on a pack **the run did not record** stops the start when afm expands the edited flow file on
the run's record of packs: `the run afm continues did not use this pack`. Remove the stage until the run
ends, or start a new run. Two cases do not stop: a run that recorded no packs expands the flow afresh
(a first `use` added to a plain flow expands without an error), and a run of a local pipeline continues on
its own snapshot of the pipeline, so a stage added to the source folder is only reported as a change.

Adding a stage to the flow file does not add it to a run that is already going: a run that has saved its
stage registry continues on the stages it has, so a new pack stage, whether on a recorded pack or on a
first `use`, runs only in a new run.

```text
afm: resuming run review-20261223-101500-ab12
warning: stage packs changed since run review-20261223-101500-ab12 started:
  stage "review": its source now has other content: version 1.2.1, commit 32afed3cc457, sha256:ab12cd34ef56; this run continues on stage pack review 1.2.0, git https://example.com/team/afm-stages.git//stages/review@v1.2.0, commit 7c2e9a41d0b3, sha256:60bd5f1e9a27, the change applies to a new run
```

The same text is a notice in the stage's feed in the dashboard, and it survives a reconnect. A warning is not
a refusal: the run goes on. To apply the change, start a new run (`--worktree <new name>` or
`--worktree-clear`). A new run of a **Git pipeline** takes the pack commits from the newest binding of the
same pipeline commit, whatever the worktree, as long as that binding is in the current afm-root (`--dir`):
a moved tag reaches such a run only when the pipeline itself has a new commit. In another afm-root with no
such binding, the same pipeline commit resolves the tags again and may get the new content.

A source that is unreachable now (no network, the folder is gone) is not reported as a change; checking a Git
tag asks the repository, for at most 30 seconds.

If the recorded snapshot is gone and cannot be rebuilt, the start stops with the reason, what to restore, and
the command to continue from the record. A run started under another `HOME` records snapshot paths of that
home; restore that directory, or start a new run.

## Docker

With Docker enabled, the **host** expands the flow and the container runs that result. The container does not
resolve `use`, does not go to Git and builds no snapshots of its own.

- The snapshot of every pack is mounted into the container read-only at the **same absolute path** as on the
  host, so `${pack.dir}` is right inside the container. A pack with a `skills_dir` works in Docker.
- The host hands the expansion to the container in a launch record (`.afm/pipelines/launch/`, removed after
  the container exits), the same mechanism that `afm run --pipeline` uses. A direct run of a flow file
  without packs creates none. `afm run --pipeline` always has its launch record; it carries the
  expanded flow only when the pipeline's flow uses packs.
- A continued Docker run mounts the **recorded** snapshots, not the current ones, and the change warning is
  worked out by the host and printed by the container.
- The container's afm must be of the same version as the host's: an older image rejects a launch record that
  carries packs. Use an image built from the same release. See [Docker mode](docker.md).
- A run started in Docker can be continued without it, and the other way round, under the same `HOME`.

`afm memory rebuild` still reads the flow inside the container and resolves its packs there.

## Limits

- One stage per pack, and a pack cannot use another pack.
- No `model`/`reasoning` fields on a stage: the agent is selected by the command and its recipe.
- No `env:` field on a stage.
- There is no registry or list of trusted sources. A pack's scripts run because your flow names the pack, as
  with `--pipeline`: use only packs you trust, and prefer a tag or a full commit to a branch.
- The flow schema (`schema/flow.schema.json`) knows `use` and `with`, but not the parameters of your pack, and
  an editor may flag a field that holds `${params.x}` instead of its value; `afm validate` is the authority.
