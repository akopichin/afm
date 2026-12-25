# Prompts

All prompts are assembled in `pkg/prompts/builder.go` by the `Build()` function. The
templates themselves live under `assets/prompts/` and can be overridden per project
via the `prompts_dir` config option. This page documents each prompt type — its
structure and the default template content.

## Assembly structure (`Build`)

```
<system_rules>
  {Template}                    ← planning.md / implementation.md / review.md
  {OutputContractMD}            ← planning only: "## Output Contract (mandatory)..."
  [<interactive_rules>]         ← only if stage.Interactive = true
</system_rules>

[<context>
  [<dependency_plans>]          ← for each stage from depends_on: the path of its plan.md, or the text of its execution_summary.md
  [<artifacts>]                 ← artifact files from dependencies
</context>]

<stage id="..." name="...">
  <description>...</description>
  [<skills>...</skills>]
</stage>

[<prompt>...]                   ← stage.Prompt from flow.yaml
[<plan>...]                     ← plan.md (implementation/review)
[<previous_plan>...]            ← plan.vN.md (planning with feedback)
[<feedback>...]                 ← feedback.md (planning with feedback)
[{RetryContext}]                ← context on retry; includes the completion
                                 contract for implementation/review/autonomous
```

The contents of `<description>`, `<prompt>`, `<plan>`, `<previous_plan>`,
`<feedback>` and `<example_output>` pass through `escapeTags()` — XML tags are
neutralized to prevent prompt injection.

The `<skills>` block is included when a stage has required `skills` or a
`skills_dir` catalog. Team agents receive the same loading rules on every
turn. The block lists the required skills in order: the `SKILL.md` path for a skill the
library has by that exact name, the native mechanism for any other. It also says what to do
when a required skill is missing. It lists
catalog metadata and absolute `SKILL.md` paths, not the full skill bodies; user
supplied names, descriptions, and paths are escaped. The catalog alone asks the
agent to choose relevant skills. This is a prompt contract, not an enforced
tool call. See [Agent skills](../flow-reference.md#agent-skills).

A dependency with a `plan.md` gives only the absolute path of that file and a note: it is the plan of
another stage, not this agent's task, to open when the work needs to know what that stage did and
why. The note says the dependency is not finished yet when its status is not `done`, which happens with
`eager_planning`. A dependency on the autonomous track gives the whole text of its
`execution_summary.md`, since that is a result and not instructions. A missing or empty file gives
`(plan not available)` and a warning in the feed.

For implementation and review, afm appends a completion contract requiring a
non-empty `.done` file. For autonomous execution, it requires a non-empty
`execution_summary.md`. This contract gives the exact absolute stage path and is
added by code on every attempt, including when `prompts_dir` replaces a template.
It asks the author to describe what changed, why, and how it verified the work.
When an autonomous summary is missing or empty, a supported CLI can receive one
Stop hook reminder in the current session; after exit, afm can append a summary
correction prompt to each of two separate continuation attempts. These prompts
ask the author to finish any outstanding work before writing the file.

JSON result contracts are available in the relevant prompts before the agent
answers, and a question is checked by `afm stage ask` when the agent asks it. A
format-only correction receives the same schema in its prompt. For verify and for
helpers that cannot delegate, afm also asks the CLI for its own structured-output
mode (native schema mode, see [AI verify](../verify.md#native-schema-mode)); other
combinations keep prompt guidance and the same server-side validation.

## 1. Planning agent

**When:** the first run of a stage → creates `plan.md`.

Template (`assets/prompts/planning.md`):

```
# Planning Agent

You are a planning agent. Your task is to create a detailed implementation plan for the stage described below.

## Output Contract (mandatory)

The plan MUST be markdown with these top-level sections (exact names):
- `## Tasks` — numbered checkboxes with concrete, actionable steps.
- `## Assumptions` — every non-obvious choice. Use `- none` if no assumptions.
- `## Acceptance Criteria` — checkboxes for verifiable behavior.

Any missing section will cause the stage to be re-prompted once, then failed.

## Rules

- Do NOT ask questions. Make decisions autonomously.
- Do NOT propose interactive workflows or browser previews.
- Do NOT wait for approval. Produce the complete plan in one go.
- Output ONLY the plan markdown — no preamble, no explanation.
```

An additional `planningContract` block is appended after the template, restating the
required sections.

## 2. Planning with feedback (Revise)

**When:** the user clicked Revise → `plan.md` is recreated taking the notes into
account. Same as Planning, plus the previous plan (`plan.vN.md`) and the feedback
(`feedback.md`) are added to the context.

## 3. Planning re-prompt (missing sections)

**When:** a plan is missing a required section → a single re-prompt. This is **not**
built through `Build()` — it's a plain string that asks the agent to add only the
missing sections to the existing plan, without rewriting the rest.

## 4. Implementation agent

**When:** after the plan is approved → executes the tasks.

Template (`assets/prompts/implementation.md`):

```
# Implementation Agent

You are an implementation agent. Execute the implementation plan provided in `<plan>`.

## Output Contract (mandatory)

When ALL work is complete:
1. Verify all `## Tasks` checkboxes from the plan are done.
2. If the plan defines success criteria or blocking conditions, re-run the checks and confirm EVERY one of them passes.
3. If `<Required Artifacts>` section appears, every listed file MUST exist at the EXACT path shown.
4. Create a `.done` file in the stage directory with a brief summary of what was accomplished.

Without `.done` the stage is treated as incomplete (one retry, then failed).
Missing declared artifact fails the stage immediately.

## No Self-Justified Completion

NEVER create `.done` while any success criterion from the plan is unmet.
Excuses do not change the result: "pre-existing failure", "unrelated to this stage",
"out of scope", "was already broken before me" — none of these turn a failed
criterion into a passed one. If the plan says "all tests must pass" and any test
fails, the criterion is unmet, period.

If a criterion cannot be met, do NOT write `.done`. Instead write `report.md`
in the stage directory describing exactly what is unmet, the evidence (command
output), and what you tried. Let the stage fail honestly — a false "done" is
worse than a failed stage.

## Process

Work task by task. Run tests after each. Commit after each completed task.
Follow TDD: write tests first.
```

If the stage declares `artifacts:` in flow.yaml, a "Required output artifacts" list
(name — description → path) is appended to the artifacts context.

## 5. Review agent

**When:** after implementation (if the stage has `review` in `agents`) or as a
standalone stage.

Template (`assets/prompts/review.md`):

```
# Review Agent

Review the changes made during the implementation stage.

## Output Contract (mandatory)

Output MUST contain these sections (exact names):
- `## Verdict` — `approved` or `needs_changes` (one word).
- `## Critical issues` — blockers, or `- none`.
- `## Suggestions` — non-blocking improvements, or `- none`.

## What to review

- Correctness: matches the plan?
- Code quality: clean, readable, well-structured?
- Test coverage: adequate?
- Edge cases: error conditions handled?
```

## 6. Summary agent (reserved — not currently invoked)

The `summary.md` template ships and is loaded into `Prompts.Summary`, but the field
is **not wired into any run today** — no flow phase invokes a summary agent. It's kept
as a reserved slot; treat this section as documentation of the template, not of a
lifecycle step that runs.

Template (`assets/prompts/summary.md`):

```
# Summary Agent

Produce the final report for the completed flow run.

## Output Contract (mandatory)

Output MUST contain these sections:
- `## Summary` — one paragraph overview.
- `## Per stage` — bullet list `- <stage>: <what happened>`.
- `## Issues` — concerns from review phase, or `- none`.

Read implementation and review logs from each stage in the run directory.
```

## 7. Interactive rules

Added to `system_rules` when `stage.Interactive = true`. The two `afm stage`
commands are the main path; hand-written files are a short fallback at the end
(see [Interactive stages](../interactive-stages.md)).

```xml
<interactive_rules>
Ask the user questions with the two afm commands below. They pick the question id, write the file and check the question, so you never write dialog files yourself.
Your stage directory is AFM_STAGE_DIR="{stageDir}" (the commands read it from the environment).

1. Ask: pass the question text on stdin and one --option per answer option (the heredoc lines start at column 0):
afm stage ask --option "A" --option "B" <<'EOF'
## Full context here

Your question?
EOF
   Put ALL context in the text: descriptions, trade-offs, examples. Use markdown freely.
   Options are optional. The user can always send a free-text answer or feedback, including when you list options. Do not disable free text.
   It prints {"id":"qN","wait":"afm stage wait-answer qN"}. Asking the same question again returns the same id, so repeating the command is safe.
2. Wait: run the printed wait command with the Bash tool timeout set to at least 120 seconds (e.g. 150000 ms):
   afm stage wait-answer qN
   Exit 0 prints the answer as JSON {"id","answer","from_options"}: continue with it.
   from_options=true means a listed option was selected; false means free text or feedback. Feedback answers the current question and resumes you, but is not implicit approval or an override. Process it and ask a follow-up if the required explicit decision is still missing.
   Exit 75 prints {"status":"waiting"}: the user has not answered yet. This is EXPECTED and is NOT a signal to stop. Run the EXACT SAME command again, as many times as it takes.
3. A mistake in your call exits 1 with {"error","message"} on stderr (message names the field). Fix the call as the message says and run it again. Do NOT switch to writing files by hand because of such an error.
   error question_pending means an earlier question is still open: wait for its answer first, then ask the next one.

Ask ONE question at a time and wait for its answer before the next. If you have several questions, ask them one by one (recommended) or combine them into a SINGLE question with numbered sub-questions.
You MUST keep waiting until the answer arrives. Do NOT end your turn, do NOT write "I'll wait" and return control.
Do NOT use ScheduleWakeup, background tasks, async waits, or "wait for a notification" — those mechanisms DO NOT EXIST here. The ONLY way to receive the user's answer is `afm stage wait-answer`.
Do NOT write to plan.md / output artifact yet — finish waiting for and processing all answers first, then produce the artifact in one go.

Fallback, ONLY if `afm stage ask` itself is unavailable (command not found, or it fails for a reason other than your call being invalid): write the files by hand.
  Question file: $AFM_STAGE_DIR/{phase}.q<N>.question.json, answer file: $AFM_STAGE_DIR/{phase}.q<N>.answer.json
  The prefix is EXACTLY "{phase}" — NOT the stage id "{stageID}". Ids are q1, q2, … (never reused); one open question at a time.
  Wait with a blocking Bash loop and re-run it after a command timeout: while [ ! -f "$AFM_STAGE_DIR/{phase}.qN.answer.json" ]; do sleep 15; done && cat "$AFM_STAGE_DIR/{phase}.qN.answer.json"
  Question JSON Schema (the filename owns the question ID):
  {the question JSON Schema}
</interactive_rules>
```

## 8. Helper stream extension

A helper's work is shown live when its wrapper speaks the optional afm
extension of Claude's stream-json. afm sets `AFM_STREAM_EXTENSION=1` only for a
helper with an activity consumer; format-repair and verify runs never get it, so
their wrappers keep the buffered output. A wrapper that ignores the variable
works as before: tool calls with an `id` and their `tool_result` still show a
start and an outcome, a call without an `id` stays a plain action line, and the
last text may be marked as the answer, but messages are not updated live.

Version 1 of the extension, one JSON object per line:

- `{"type":"system","subtype":"afm_stream","version":1}` — first line; tells
  afm the wrapper streams live.
- An `assistant` text or `tool_use` line may carry
  `"afm":{"item_id":"…","partial":true|false}`. Lines with the same `item_id`
  are revisions of one message; `partial:true` marks a snapshot that may still
  grow. A `tool_use` block carries a stable `id`.
- A `user` line with a `tool_result` block ends the tool with that
  `tool_use_id`. Its `"afm":{"tool":"…","detail":"…","exit_code":N}` repeats the
  tool name and command (`exit_code` only when known); tool output is never
  published.
- `{"type":"afm_final","version":1,"text":"…","item_id":"…"}` — the answer
  candidate, named explicitly so afm does not guess which message is final.
  `item_id` is set only when it equals a streamed message.

afm redacts every text before it is shown or saved and holds back a growing
message's tail while it could still be the start of a secret. Live updates of a
growing message come at most once a second and saved ones at most every five
seconds; an unfinished snapshot is never written to the task log. Unknown
fields and versions are ignored.

