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
- A flow without `use` is read exactly as before: no expanded file, same errors.
- Every command that reads a flow does the expansion: `afm run`, `afm validate`, `repeat`, the budget
  export of the dashboard, `afm memory rebuild`, and the flow of a pipeline package.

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
| `agents`, `resources`, `requirements` | As in a pipeline package. `resources` lists what is copied into the snapshot; `agents.yaml` is always included. |
| `params` | The parameters of the pack, see below. |
| `stage` | The stage. Any subset of the [stage fields](flow-reference.md#stage-fields), except `id`, `depends_on` and `inputs`. |

`entrypoint` and `roles` are not allowed, even empty. An unknown key is an error with its path.

### The stage may be partial

The pack does not know the other stages of your flow, so `stage` has no `id`, `depends_on` or `inputs`
(the flow always supplies them). Everything else is optional: the pack may set only a `verify` block and
leave the agent to the flow. Nothing in `stage` is validated on its own — only the stage that comes out
of the expansion is, as any other stage.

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
  A parameter is inserted into shell text without quoting, so quote it where the command needs it, as the
  example does with `"${params.test_command}"`.

### Files of the pack

- `${pack.dir}` is how a command or a prompt finds a script or a skill file of the pack.
- `skills_dir` is the one path afm rewrites: in the fields the stage takes from the pack, a relative
  `skills_dir` (also in `assistants[].skills_dir`) points into the snapshot, and must be a directory inside
  it. `${pack.dir}/skills` works too; a path outside the snapshot is an error. A `skills_dir` written in the
  flow keeps its usual meaning, a path of your project.
- Other paths — `plan`, `artifacts`, a `script` that names project files — stay paths of your project.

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
- `auth` works as in pipeline recipes: the secret is read from your environment by reference, and the
  pack gets nothing beyond what its recipe passes. A recipe for a Claude client needs the `auth` block,
  also when it only sets the model.
- The recipes of a pack are available to every stage of the flow, not only to the stage that uses it.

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

The whole output is a YAML document, so `afm validate --show-resolved flow.yaml > resolved.yaml` is the
same flow without packs. For every pack stage the comment names the pack, its version, the source (and the
commit for Git), the snapshot hash, each parameter with its origin (`flow` or `default`), and the fields that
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
  `flow.resolved.yaml` in `.afm/runs/<run>/`. Secret values are never recorded, only the `auth.from`
  references of the recipes.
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

What the continued run takes from your `flow.yaml` *now*: the fields that tie a stage to the graph and that
the engine reads from the flow file anyway — `depends_on`, `inputs` and `budget`. The rest of an edited pack
stage does not apply to the run that is already going: it applies to a new run.

afm does not do this silently. Once at the start of a continued run, it compares the record with the flow
and the sources as they are now, and warns about:

- an edited `use`, `with` or field next to `use`;
- an edited pack folder, or a tag that now names another commit;
- a pack stage that was removed from the flow or added to it;
- a source that changed and no longer loads as a pack.

```text
afm: resuming run review-20261223-101500-ab12
warning: stage packs changed since run review-20261223-101500-ab12 started:
  stage "review": its source now has other content: version 1.2.1, commit 32afed3cc457, sha256:ab12cd34ef56; this run continues on stage pack review 1.2.0, git https://example.com/team/afm-stages.git//stages/review@v1.2.0, commit 7c2e9a41d0b3, sha256:60bd5f1e9a27, the change applies to a new run
```

The same text is a notice in the stage's feed in the dashboard, and it survives a reconnect. There is no
refusal: the run goes on. To apply the change, start a new run (`--worktree <new name>` or
`--worktree-clear`).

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
  the container exits), the same mechanism that `afm run --pipeline` uses. A flow without packs does not
  create one.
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
- The flow schema (`schema/flow.schema.json`) does not know `use` and `with` yet, so an editor that validates
  against it flags them; `afm validate` is the authority.
