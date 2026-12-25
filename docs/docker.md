# Docker mode

afm can re-exec itself inside a container, so the agents run in a clean, isolated
environment with all their tooling preinstalled.

## Running in Docker

```bash
docker run --rm -it --init \
  -p 127.0.0.1:9876:9876 \
  -v $(pwd):/project \
  -v ~/.claude:/home/afm/.claude \
  -v ~/.afm:/home/afm/.afm \
  -v ~/.codex:/tmp/host-codex:ro \
  -e AFM_HOST_UID=$(id -u) -e AFM_HOST_GID=$(id -g) \
  -e AFM_IN_DOCKER=1 \
  -e ANTHROPIC_API_KEY \
  akopichin/afm:latest \
  run flow.yaml
```

Notes on the flags:

- Install the skills before the first manual `docker run`, and again after switching
  to a new image: afm syncs its skills automatically only on the host, and the
  container sees them through the mounted `~/.claude` and `~/.afm` (see
  [Skills for Claude Code and Codex](getting-started.md#skills-for-claude-code-and-codex)).
  Run `afm install-skills` on the host, or, without a local afm, let the image do it:

  ```bash
  docker run --rm \
    -v ~/.claude:/home/afm/.claude -v ~/.afm:/home/afm/.afm -v ~/.codex:/home/afm/.codex \
    -e AFM_HOST_UID=$(id -u) -e AFM_HOST_GID=$(id -g) \
    akopichin/afm:latest install-skills
  ```
- `-v ~/.codex:/tmp/host-codex:ro` is needed only for Codex stages: the entrypoint
  copies the Codex login and skill links from there into the container. Skip it if
  you don't use Codex.

- `--init` runs Docker's init as the container's PID 1. It reaps the background
  processes an agent leaves behind once afm stops them at the end of a turn;
  without it they stay as zombies until the container exits. afm adds this flag
  itself when it starts the container.
- `-p 127.0.0.1:9876:9876` maps the dashboard port so `http://localhost:9876` works
  from the host (use the same port as `server.port`). With `--mode core` the same
  mapping exposes the API only and no tab is opened on the host
  ([Core mode](core-mode.md)).
- `-e AFM_IN_DOCKER=1` tells afm it is already inside a container, so it does **not**
  try to launch another container even if a mounted `~/.afm/config.yaml` has
  `docker.enabled: true`. Since afm now also **auto-detects** a container by its
  marker file (`/.dockerenv` / `/run/.containerenv`), this flag is optional for
  recursion prevention in a manual `docker run` like this — afm won't re-exec either
  way. Keep it anyway when using afm's official image, which sets it for you.
- For a Claude Pro/Max subscription, replace `-e ANTHROPIC_API_KEY` with
  `-e CLAUDE_CODE_OAUTH_TOKEN` (see [Authentication](#authentication-in-docker-mode)
  below).

Automatic Docker mode (`docker.enabled: true`) sets all of this — the port mapping,
`AFM_IN_DOCKER`, and the forwarded token — for you.

For [`afm run --exit-on-fail`](config-reference.md#exit-on-stage-failure), automatic
Docker mode forwards the CLI flag and passes an explicitly set host
`AFM_EXIT_ON_FAIL` value into the container. The host returns the container's
exit code, including 1 for a failed stage. If the host variable is unset, afm
does not pass it: an `AFM_EXIT_ON_FAIL` value baked into the image can then set
the in-container default. Use an explicit CLI value (`--exit-on-fail` or
`--exit-on-fail=false`) when the outcome must be independent of the image's
environment.

An explicitly set host `NO_COLOR` is also passed into the container. Inside it
afm's stdout is a terminal, so without this the [dashboard URL block](dashboard.md)
would be coloured despite the host setting.

When [per-flow git worktrees](flow-reference.md#per-flow-git-worktrees) are enabled
with automatic Docker mode, afm creates or reuses the worktree on the host and
passes its path into the container. The effective project root (`root_dir`, or
the parent of `.afm/`) must be inside the directory mounted from `--dir`.

Or enable automatic Docker mode in the config — then the plain `afm run` command
restarts itself inside the container:

```yaml
# .afm/config.yaml
docker:
  enabled: true             # or set AFM_USE_DOCKER=1
  # image: akopichin/afm:latest
```

The image includes Claude Code, Codex CLI, Node 22, Python 3.12, Go 1.26, and git. The container
starts as root, but the entrypoint (`gosu`) immediately drops privileges to your host
uid/gid — files in the mounted volumes belong to you, not root.

### Your own docker run flags

`docker.run_args` in `config.yaml` adds flags to the `docker run` command that afm builds, for `afm run`
and `afm memory rebuild`:

```yaml
docker:
  enabled: true
  run_args:
    - --memory=8g
    - --network=my-net
    - --add-host=db:host-gateway
    - --publish=127.0.0.1:3000:3000
    - --volume=/data/models:/models     # writable; extra_mounts are read-only
    - --env=MY_TOKEN                    # the value comes from the environment of afm
```

- Write each item as `--flag` or `--flag=value`, with the long name of the flag: `--publish=…`, not `-p …`.
  afm checks only this form and the name; Docker checks the rest and reports an unknown flag or a bad value.
  Docker needs an absolute path in `--volume`: afm does not expand `~` here.
- afm sets `--detach`, `--entrypoint`, `--init`, `--rm`, `--stop-timeout`, `--user` and `--workdir` itself
  and rejects them. Its other flags come after yours, so for a repeated variable the value of afm wins.
- A list in the project's `.afm/config.yaml` replaces the list in `~/.afm/config.yaml`; `run_args: []`
  clears it. Flows, stage packs and pipeline packages cannot set these flags.
- Flags such as `--privileged` or `--volume=/:/host` give the agents access to your whole machine. Check the
  `.afm/config.yaml` of a project you did not write before you run it.
- Do not write a secret as `--env=NAME=value`: it would be visible in the list of processes. Use
  `--env=NAME` and set the variable for afm.
- Runs of several projects at once share a list from `~/.afm/config.yaml`: a fixed `--name` or a published
  port there works for one run at a time.

### Additional skill libraries

For [agent skills](flow-reference.md#agent-skills), a library inside the mounted
project or an existing `docker.extra_mounts` path uses that mount. An external
library may need its own read-only mount at the same absolute path, including
its `SKILL.md`, `scripts/`, and `references/`. To authorize an external library
requested in `flow.yaml`, set its path (or a containing directory) in the
merged `config.yaml` as `skills_dir` or `docker.extra_mounts`. A flow cannot
authorize a new external mount by itself. afm checks that the source exists and
is readable before Docker starts; it rejects the filesystem root, the whole
home directory, and parents of the project as skill mounts. Symlinks inside a
library may stay within it, but a link that escapes the library is rejected.

Started from a subdirectory, the container gets the flow file as an absolute path, found like
the flow argument of the command itself (a value of `--worktree` that looks like a path, or a
file named `run`, is not mistaken for it).

On resume, afm prepares mounts from the saved stage and team settings before
starting the container. If a saved library is now unavailable, the run stops
before an agent starts. A repeated flow reloads its declarations for the next
run; if they require a new external mount, restart `afm run`. These Docker
checks require a Docker-capable host to exercise; a build or a run inside an
already running container does not verify the host re-exec mount behavior.

## Authentication in Docker mode

The container is Linux — it has no access to the macOS Keychain where claude's OAuth
sessions live. The token has to be passed explicitly via an environment variable;
afm forwards it into the container automatically.

**Claude Pro/Max (claude.ai subscription):**

```bash
# One-time: generate a long-lived token
claude setup-token

# Add to ~/.zshrc / ~/.bashrc
export CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-...
```

**Anthropic API key:**

```bash
export ANTHROPIC_API_KEY=sk-ant-api-...
```

`ANTHROPIC_AUTH_TOKEN` and `ANTHROPIC_BASE_URL` are also supported — all of these are
forwarded in bare form (`-e KEY` with no value), so the secret doesn't leak into
`ps`/history.

## Non-Claude agents in Docker (autoShim)

If a stage uses a non-claude command (`command: glm51`, `command: deepseek`, …),
Docker offers two options:

- **Mounting:** afm locates the binary via `which` and mounts it into the container
  (`:ro`). Works if the agent has no external dependencies.
- **autoShim (recommended):** with `docker.autoShim: true`, afm generates a
  claude-compatible wrapper right inside the container from the `docker.agents.<cmd>`
  recipe — without mounting the binary and without passing tokens through files. The
  secret is read on the host and passed in as a transient env var.

```yaml
docker:
  autoShim: true
  agents:
    glm51:
      model: glm-5.1
      url: https://api.z.ai/api/anthropic
      auth: { from: "file:~/.ai-free/claude-glm/token", to: "env:ANTHROPIC_AUTH_TOKEN" }
```

Supported recipe `type`s:

| `type` | For |
|--------|-----|
| `claude` (default) | Anthropic-compatible endpoints (z.ai, DeepSeek's anthropic API, …) |
| `openai` | OpenAI-compatible `/chat/completions` — text only (planning/review) |
| `openai-agent` | OpenAI-compatible providers with a real tool-loop (autonomous/interactive) |
| `cursor` | The local `cursor-agent` CLI baked into the image — agentic (autonomous/interactive), authenticated with `CURSOR_API_KEY` |
| `codex` | OpenAI Codex CLI — auth via a mounted `~/.codex` OAuth state, no secret in config |

For a `claude` recipe, its explicit `model` is passed as `--model` on every
invocation, including resumed sessions. It takes precedence over Claude Code's
`model` setting, an inherited `ANTHROPIC_MODEL`, and `--model` in
`client.extra_args`. The wrapper also maps the Haiku, Sonnet and Opus aliases to
the recipe's model. A Claude proxy wrapper without a model keeps Claude Code's
normal model selection. These overrides apply to generated Docker wrappers.

A `cursor` recipe runs the real `cursor-agent` CLI inside the container. The image
installs a pinned version (`2026.10.22-27dcf5f`) with `scripts/install-cursor-agent.sh`,
which checks the archive's sha256 for Linux x64 and arm64 before unpacking. The
generated wrapper starts `cursor-agent -p --force --output-format stream-json
--model <model>` and translates its events for afm; `model` defaults to `auto`.
The recipe's `auth` must target `CURSOR_API_KEY`, which reaches `cursor-agent` only
through the environment — never argv or logs. `url` is not used and is ignored (older
recipes that set it keep working). A run that ends without a successful result, or with
a non-zero exit, fails honestly. `cursor` recipes cannot be used as an
[AI verify](verify.md#choosing-a-verifier) command: their structured verdict is
unverified. The Cursor Cloud Agents API adapter is gone.

An `openai` recipe has no tools, so it cannot open the files the prompt names by path: the plans of the
stages in `depends_on` and the required skills of `skills_dir`. Use `openai-agent` for a stage that needs them, or
pass the content as an [artifact](artifacts.md).

An `openai-agent` recipe also checks its final answer when afm asks for a structured
one (for verify and helpers): the adapter validates it with `afm schema validate` and
asks the model to correct a schema violation up to twice, and it returns a tool error
instead of running a command when the model's tool-call `arguments` are not a valid
`{"command": string}`. The adapter also defaults `AFM_WAIT_ANSWER_TIMEOUT` to 600 (when unset), so one
`afm stage wait-answer` holds for up to ten minutes.

Each recipe can also set a per-recipe **`reasoning`** level (`minimal`, `low`,
`medium`, `high`, `xhigh`, `max`):

```yaml
docker:
  agents:
    glm51:
      model: glm-5.1
      reasoning: high
      url: https://api.z.ai/api/anthropic
      auth: { from: "file:~/.ai-free/claude-glm/token", to: "env:ANTHROPIC_AUTH_TOKEN" }
```

afm clamps the level to each family's native control and bakes it into the generated
wrapper: `claude` recipes get `--effort`, `codex` gets `model_reasoning_effort`, and
`openai`/`openai-agent` get `reasoning_effort` in the request body. `cursor-agent` has
no such control, so `cursor` ignores the field. Because the wrappers are generated inside the
container, `reasoning` on a recipe is **Docker-only**. As with the top-level
[`client.reasoning`](config-reference.md#reasoning-effort), an unrecognized value is
not rejected by afm's `afm run` preflight — it is forwarded to the wrapper as-is and
`afm run` prints a startup warning. The provider backend may still reject a value it
doesn't accept and fail that invocation.

A recipe works for helpers too. A role-only helper profile, or the built-in
`default` one, runs the command of the stage or `client.command` it is attached
to, so a stage with `command: glm51` starts its helpers through the same
generated wrapper, with the recipe's secret and system prompt. A profile with
its own `command` can name another recipe. On a restart afm prepares the
wrappers, mounts and secrets for the commands of unfinished saved helper tasks
as well as for the current flow. A task keeps the recipe it was created with:
if the recipe in `docker.agents` changed since, its next turn fails with
`executor_changed` and the task does not start on the new model or account (see
[Which executor a helper runs](collaboration.md#which-executor-a-helper-runs)).
A helper whose command is the bare `claude` gets the Claude credentials of afm's
process. For any other command they are passed only when its effective
`runtime_context` is `wrapper`, set in the profile or in
`collaboration.runtime_context` ([Runtime context](collaboration.md#runtime-context)).

Full recipes and per-provider notes are in
[`config.example.yaml`](https://github.com/akopichin/afm/blob/main/config.example.yaml)
and the [`examples/cursor-agent/`](https://github.com/akopichin/afm/tree/main/examples/cursor-agent)
flow.

## Running a pipeline package in Docker

`afm run --pipeline` adds the package snapshot to the container as a read-only
mount at the same absolute path, so `AFM_PIPELINE_DIR` and package skills resolve
inside and outside. The host writes a launch record and re-executes afm in the
container with `--pipeline-launch=<file>`; the container assembles the run from
the mounted snapshot and does not fetch the package again. Recipes and secrets use
the same bare `-e NAME` transport as other autoShim agents, and secret values never
appear in the command line. The image must contain this version of afm: an older
image rejects the launch record. See [Pipeline packages](pipelines.md).

## MCP in Docker

`/mcp` is served in the container by default, with **every permission group**: it is on the
published API port, so a host MCP client uses `http://127.0.0.1:<port>/mcp` or
`afm mcp serve --connect http://127.0.0.1:<port>`. The endpoint has no
authentication and agents in the container can reach it too, so they can approve plans and
change budgets. Use `--mcp-allow read` or `--mcp-off` if they must not; see
[MCP](mcp.md#local-access).

The afm process on the host (before the re-exec) registers the run in `~/.afm/active-runs/`, so
[`afm serve`](serve.md) lists it. The host stops a Docker run gracefully only (`SIGINT`); it never
kills the container, and it does not stop a container whose afm process is gone
(`active_orphaned`): stop it with `docker stop <container>`. Inside the container `docker stop` sends
`SIGTERM`, which afm treats like `Ctrl+C` and drains the run. The stop can take up to 110
seconds, so afm starts the container with `--stop-timeout=120` instead of Docker's default 10
seconds before `SIGKILL`; a container started by an earlier afm needs `docker stop -t 120 <container>`; see
[Core mode](core-mode.md#lifetime) and [Stopping afm run](stage-lifecycle.md#stopping-afm-run).

A stop signal (`Ctrl+C`, `SIGTERM`) that reaches the host afm **before the container has
started** is an ordinary stop of the preparation: the command exits `130` with
`afm: interrupted before the run started`. A stop ends at once what afm
waits for: the browser image probe (it no longer waits for its 5-minute limit) and the pause
between `docker run` retries after Docker itself failed. The credential check, the skill mounts,
the file browser manifest and the creation of the managed browser are short synchronous steps that
do not watch for the stop, so they may still run after it; afm checks for the stop before it opens
the dashboard tab and before each `docker run` attempt. The task file, the managed browser and the run registry record are removed, and no
container or dashboard tab is opened. Once the container is running, the signal is forwarded
to it once and afm waits for the container's own exit code. A signal that arrives while
the container is being launched, before the forwarding is set up, does not kill afm but does not
reach the container either: press `Ctrl+C` again or use `docker stop <container>`.

## Project file browser

Inside a running Docker container the dashboard header can show a folder-icon button
that opens a **read-only** project file browser. It is Docker-only: a plain host run
doesn't have it (`/api/files/*` returns `404` and the button isn't shown).

- **On by default; opt out to disable.** `docker.file_browser.enabled` defaults to
  `true` (an unset value means enabled). Set it to `false` in the config to turn the
  browser off. The env var `AFM_FILE_BROWSER` takes priority over the config in both
  directions (`AFM_FILE_BROWSER=1` force-enables, `AFM_FILE_BROWSER=0` force-disables).
- **What it does:** a lazy-loading source tree of the project mount and any
  `extra_mounts` explicitly opted in with `browse: true`; opens text files with syntax
  highlighting (Go, TypeScript/TSX, JavaScript/JSX, Python); shows a
  `HEAD → working tree` diff per file — or, for a file inside a
  [per-flow git worktree](flow-reference.md#per-flow-git-worktrees), a diff against the
  branch's fork point, so work the agent has already committed on the worktree branch
  still shows; lets you select files and insert
  `[AFM file: "<absolute container path>"]` references into a plan review comment or a
  pending-question comment — the agent reads the file with its own tools, nothing is
  copied into `feedback.md`/the answer.
- **Changed-files view (All / Unstaged / vs HEAD / vs base).** A toolbar switches between
  the full tree and flat lists of changed files, each row showing an **M**/**A**/**D**
  status badge. Available only when the browsed root is a git repository root. The extra
  **vs base** list appears only when the root contains a
  [per-flow git worktree](flow-reference.md#per-flow-git-worktrees); it lists the files
  the worktree branch changed since its fork point (work committed on the branch),
  rendered under `.worktrees/<flow>/`.
- **Review notes.** An externally started flow review pause still exposes its
  banner and stored notes; file-line clicks create local comments instead — see
  [Dashboard → Review notes](dashboard.md#review-notes-pause-the-whole-flow-and-comment-on-files-docker-mode).
- **File comments.** Click a line to draft a comment without pausing the flow. The
  **Files / Comments (N)** list keeps comments across file and tab switches; **Send**
  or **Send all (N)** addresses one message to the Assistant or a reachable agent —
  see [Dashboard → File comments](dashboard.md#file-comments-docker-mode).
- **Strictly read-only.** `.git` and `.afm` are always hidden, in any letter case (`.GIT/config` is `404`). No create/edit/rename/
  delete. File content is capped at 2 MiB, diffs at 4 MiB; symlinks are listed but not
  opened.
- **`extra_mounts` accept an object form with `browse`** (the legacy plain-string list
  still works, staying `browse: false`):

  ```yaml
  docker:
    enabled: true
    file_browser:
      enabled: true

    extra_mounts:
      - path: ../shared-contracts
        name: contracts       # optional UI label; default = basename(path)
        browse: true           # source mount — VISIBLE in the file browser
      - path: ~/.ai-free
        browse: false           # credential mount — mounted to the agent, NOT browseable
      - ~/.legacy-agent          # legacy scalar form = browse:false
  ```

  This is a deliberate safe default: after upgrading afm, every existing
  `extra_mounts` entry stays private. Only add `browse: true` for a code root you're
  comfortable showing.
- **Security: loopback-only port.** The dashboard port is **always** published as
  `-p 127.0.0.1:<port>:<port>`, not reachable from other hosts on your LAN. The
  dashboard exposes unauthenticated mutating stage/flow APIs (plus, optionally, the
  project file browser and the [Assistant](dashboard.md#assistant-a-free-form-chat-alongside-the-run)),
  so this boundary is unconditional — it does not depend on whether those features are
  enabled. Use an SSH tunnel for remote access rather than widening the publish.

## Desktop runtime checks

AFM Desktop checks the serving host's Docker CLI, engine and image at startup and before creating a run. Open **Settings → Environment** to see the last result, repeat the check or download the selected image. A Desktop-managed host defaults to the release image matching its bundled AFM. A configured image takes precedence. When an override is incompatible, the launcher can use the matching image for the pending run. See the [Desktop guide](https://github.com/akopichin/afm/tree/main/desktop#runtime-readiness).
