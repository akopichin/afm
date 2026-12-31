# Cost accounting

afm records the token usage of every agent invocation and turns it into an
**estimated** dollar cost — visible from the CLI (`afm check`, `afm report`)
and live in the dashboard (header tile, per-stage rail figure, Cost tab).
Nothing here is a real invoice: it is a transparent, reproducible **list-price
estimate**, computed entirely from tokens afm observed and rates afm knows
about.

Spending **limits** (warnings at 80%, stops at 100%) are a separate feature that
reads the same usage records: see [Spending budgets](budgets.md).

## Where the numbers come from

Every agent process (`claude`, a GLM/Codex/DeepSeek shim, …) ends its
stream-json output with a terminal `result` line carrying a usage object.
afm's `pkg/accounting` package reads exactly that terminal line — never the
intermediate `assistant` messages, which repeat as a turn streams and would
double-count — normalizes it into a common `Tokens` shape, resolves a price
per category, and appends one record to `.afm/runs/<run>/usage.jsonl`. That
file is the single source of truth: `afm check`, `afm report`, and the
dashboard's `/api/status` all read (or are fed from) it, so they can never
disagree.

Helper invocations also write usage records. Each carries its task, profile,
and root stage IDs; its estimated cost contributes to that stage's total.
Task accounting can show a helper's own cost and the cost of its descendants
without counting child usage twice. See [Helpers and collaboration](collaboration.md).

## Token schema semantics

Different providers report usage differently; afm normalizes all of them
into one `Tokens` shape before pricing:

```go
type Tokens struct {
    UncachedInput   uint64
    CacheRead       uint64
    CacheWrite5m    uint64
    CacheWrite1h    uint64
    CacheWriteOther uint64
    Output          uint64
    ReasoningOutput uint64 // subset of Output, never added on top of it
}
```

- **Anthropic** (`claude` stream-json `result.usage`) — `input_tokens` is
  already **exclusive** of cache: cache-read and cache-creation tokens are
  reported separately. Cache creation nests a `cache_creation` object with
  `ephemeral_5m_input_tokens`/`ephemeral_1h_input_tokens`; anything left over
  after subtracting those two from `cache_creation_input_tokens` lands in
  `CacheWriteOther` (a provider result that reports total cache-write tokens
  without a TTL breakdown).
- **OpenAI / Codex** (`turn.completed.usage`) — `input_tokens` is
  **inclusive** of cache: cached and cache-write tokens are subsets of it, so
  afm computes `uncached_input = max(input_tokens - cached_input_tokens -
  cache_write_input_tokens, 0)`. If the subtraction would go negative (an
  inconsistent upstream count), it clamps to zero and the record carries an
  `inclusive input underflow: …` warning instead of silently producing a
  wrong number. Codex has no TTL concept, so its cache-write tokens land in
  `CacheWriteOther`.
- **OpenAI Chat Completions** (`prompt_tokens`/`completion_tokens`) — same
  inclusive-input shape as Codex, one level simpler: `prompt_tokens` is
  inclusive, `prompt_cached_tokens` is its cached subset, `completion_tokens`
  is the output (already inclusive of any reasoning tokens).

`ReasoningOutput` is purely informational — it is a subset of `Output` and is
never summed on top of it in `Total()`/cost.

## The cost formula

Cost is computed per category, at list-price rates in **USD per 1,000,000
tokens**:

```text
cost = uncached_input × rate.input
     + cache_read     × rate.cache_read
     + cache_write_5m × rate.cache_write_5m  (falls back to rate.cache_write)
     + cache_write_1h × rate.cache_write_1h  (falls back to rate.cache_write)
     + cache_write_other × rate.cache_write
     + output         × rate.output
```

An invocation is priced only if **every** token category it actually used
(count > 0) resolves to a rate — a rate table that's missing a category the
tokens use makes the whole invocation `unpriced`, not a total that silently
prices the missing category at `$0`. An explicit rate of `0` is different
from a missing rate: it's a deliberate "this category is free", and prices
that category as `$0.0000` normally.

### Cache write TTL (5m / 1h)

Anthropic caches are billed per TTL: a 5-minute ephemeral cache write and a
1-hour one carry different rates. `cache_write_5m`/`cache_write_1h` in a rate
card are the TTL-specific rates; the generic `cache_write` rate is the
fallback used both when a specific TTL rate isn't set AND for
`cache_write_other` (a cache-creation figure with no TTL breakdown at all,
either because the provider doesn't report one or the upstream schema
doesn't have the concept).

## Reported vs. estimated cost

Native `claude` results carry the vendor's own `total_cost_usd`. afm records
it (`reported_cost_usd`) purely as a **diagnostic** — it is never used as
afm's own cost figure, and never overrides the computed estimate. If the two
disagree by more than one cent (`costToleranceUSD`), the record is tagged
with the warning `reported_cost_differs_from_estimate`, and `afm report`'s
coverage appendix lists every such mismatch (reported vs. estimated) so a
human can look closer — rounding, a stale local rate table, or genuinely
different vendor billing are all plausible causes.

## The subscription caveat

**Estimated cost is a list-price estimate, not a bank charge.** A Claude Max
or Codex/Work subscription bills a flat fee regardless of token volume;
credits, negotiated enterprise pricing, and gateway markups are all invisible
to afm. The number afm shows answers "what would this have cost at list
price, token for token" — useful for comparing stages/runs/models against
each other, not for reconciling an actual invoice. This is also why the
dashboard and CLI both call the figure **"Est. cost"**, never a bare `$X`
with no qualifier.

## `pricing:` overrides

The built-in rate table covers a small, deliberately conservative set of
models (see `pkg/accounting/pricing.go`). Anything else — an internal model,
a renamed SKU, a channel with different billing than the same model's public
API — needs an explicit override in `config.yaml`:

```yaml
pricing:
  models:
    my-internal-model:
      input: 3.00          # USD / 1M tokens
      cache_read: 0.30
      cache_write: 5.00     # fallback for any TTL without its own rate
      cache_write_5m: 4.00
      cache_write_1h: 6.00
      output: 15.00
  channels:
    codex-work:              # channel/model override — more specific than models.*
      gpt-5.6-sol:
        cache_write: 0       # this channel doesn't bill cache writes
```

Precedence, most to least specific:

1. `pricing.channels.<channel>.<model>` in config
2. `pricing.models.<model>` in config
3. the built-in `<channel>/<model>` rate
4. the built-in `<model>` rate
5. no match at all → `unpriced`

**A config override merges onto a matching builtin, category by category** —
if the built-in table already has a rate card for that exact key, an
override that only sets `output` fills every other category (`input`,
`cache_read`, …) from the builtin instead of leaving them unset. This means
a narrow, one-line override doesn't accidentally turn a fully-priced builtin
model into a partially-unpriced one. An override for a key with no matching
builtin (a genuinely unknown model) is used as-is — there's nothing to merge
onto.

A negative rate anywhere in `pricing:` fails config validation at load time.

## Coverage: `unmetered` / `unpriced` / `partial`

Two independent things can go wrong with a given invocation, and afm names
them differently on purpose:

- **`unmetered`** — no usage was ever recorded for it at all: the agent
  exited before a terminal result line arrived, the process was interrupted,
  or the terminal envelope used a schema/contract version this build doesn't
  understand. There are no tokens and no cost to show — not `$0`, an
  explicit unknown (`—`).
- **`unpriced`** — usage *was* recorded (real token counts exist), but no
  rate could be resolved for the model/channel, or the resolved rate is
  missing a category the tokens actually used. The tokens are known and
  shown; the cost is not.

These roll up into a **`coverage`** verdict per stage/run, computed from
invocation *counts*, never from the money value:

| coverage | meaning | example |
|---|---|---|
| `full` | every metered invocation was priced | `$0.3995` |
| `partial` | at least one priced invocation, plus at least one `unmetered`/`unpriced` gap | `$0.3995+` |
| `none` | not a single invocation was priced | `—` |

The `+` suffix on `partial` is a promise: the shown total is a lower bound,
not the whole story — some invocations that happened aren't in it. An
explicit zero rate is a real priced result (`full`, `$0.0000`), not a gap.

Every gap is also visible individually: `afm report`'s "Coverage and
pricing" section lists unmetered/unpriced invocations grouped by
stage/phase/channel/model with a count, and the dashboard's Cost tab shows
the same grouped list as its coverage line (e.g. `codex/gpt-5.6-sol —
unpriced — add a rate in pricing:`).

## Health vs. coverage — two different axes

These are easy to conflate and answer different questions; afm keeps them
strictly separate everywhere (CLI, `/api/status`, dashboard):

- **`coverage`** — *"can I price the invocations I have?"* (`full` /
  `partial` / `none`, from counts, as above). A perfectly healthy run
  routinely has `partial`/`none` coverage — an unpriced Codex model isn't a
  failure, it just needs a `pricing:` entry.
- **`health`** — *"is the accounting writer itself working, and did the
  ledger load cleanly?"* (`ok` / `unavailable`). Once a live write to
  `usage.jsonl` fails, the store latches `unavailable` for the rest of that
  process; the dashboard shows the last good snapshot plus an amber
  "cost may be incomplete" banner. `health` makes **no claim of historical
  completeness** — a crash between a lost write and a restart can't be
  detected after the fact, so reopening the same run after a restart shows
  `health: ok` again (the loadable prefix is intact) even though a write was
  known to have failed in the previous process. `ok` means "nothing is
  currently known to be wrong", not "provably complete".

A run can be `health: ok` with `coverage: partial` (normal — some model just
isn't priced yet) or `health: unavailable` with `coverage: full` (the priced
prefix is fine, but afm knows further writes are failing). Neither axis
implies the other.

## Agent jobs and agent time

Tokens say how much an agent used; **agent jobs** say who ran and for how long.
An **agent job** is one run of an AI process — one turn of a stage author, a
helper, a verify step, a run agent, a memory pass or the Assistant — measured from
the process start to its exit. Shell and script commands are not jobs. An attempt
that never started (the executable is missing, setup failed) is not a job either:
it is counted separately and the dashboard says that such attempts are not in the
totals.

afm records every job in `.afm/runs/<run>/agent-jobs.jsonl`, next to
`usage.jsonl`. Each job has its own ID, and its usage record carries the same
`job_id`, so time and tokens of one run of an agent are joined exactly. The file
holds labels and IDs only — never tokens, money, command lines, environment or
message text. The Assistant writes its own `agent-jobs.jsonl` in its directory
under `.afm/side-agent/`.

The first line of the file is a header with `recording_started_at`: the moment afm
began recording jobs for this run. Everything before it is unknown to afm.

Three durations are easy to mix up:

| Figure | What it measures |
|---|---|
| **Run elapsed** | Wall-clock duration of the run, as in the header. |
| **Stage time** | One stage from its first start, including waiting and pauses (see [Stage time](dashboard.md#stage-time)). |
| **Agent time** | The sum of the durations of agent jobs. |

**Agent time can be longer than Run elapsed**: jobs of parallel stages and helpers
run at the same time, and every one of them adds its own duration. Time spent
waiting for you or paused is not agent time.

Two jobs are never merged because they look alike: two helpers with the same
profile are two rows, while several turns of one author are one row with several
jobs. The model of a job comes from the usage record (`model_source` `observed`)
or, while the job has not reported usage, from the configured hint
(`configured`). Records written before afm kept the source show `legacy`, and an
agent whose jobs used different models shows **Mixed models**.

The **Assistant** is not part of a run. Its jobs and tokens appear in the details
as a separate row marked **Outside run total** and are not added to the run's
totals, so the figures still equal the run total shown in the header.

### Legacy, partial and unknown

Agent time never invents a zero. A figure is shown as `—` (unknown) rather than
`0s` whenever afm cannot vouch for it, and a label says why:

- **Interrupted job** — afm was killed (for example `kill -9`) while a job ran.
  After a restart the job is `Interrupted` with an unknown duration, it is not
  drawn on the timeline, and its time does not keep ticking. The resumed attempt
  is a new job.
- **Partial time / tokens / cost** — some of the jobs behind a figure are unknown
  (an interrupted job, no usage reported, no price). The figure is a lower bound.
- **Unknown** — nothing behind the figure is known.
- **Legacy run** — a run recorded by an older afm has `usage.jsonl` but no
  `agent-jobs.jsonl`. Its tokens are counted and attributed to their stages, but
  its jobs and agent time are unknown. A run that is resumed by this version gets
  the file at that moment; work before `recording_started_at` stays unknown.

"No jobs and no tokens" is shown as a fact only when afm can prove it: the stage
started after `recording_started_at` and both journals are readable. A script-only
stage on a fresh run is a proven zero; the same stage on a legacy run is unknown.

One limit remains. If a run is resumed by an older afm binary after recording
began, that period is not recorded, and afm cannot detect the gap.

### Where the figures appear

- The dashboard's [Models & agents](dashboard.md#models-and-agents) details.
- The `data.analytics` block of `stage_finished` and `stage_failed`
  [lifecycle hook](lifecycle-hooks.md#stage-analytics)
  payloads: time and tokens of the stage, never money.
- `GET /api/usage/analytics`, the endpoint behind the details. `GET /api/status`
  reports it as `capabilities.usage_analytics` and an `analytics` object with a
  `revision` and the `mode` (`full`, `no_money` or `time_only`).

Agent jobs are measured whether or not accounting is displayed.
`accounting.enabled: false` hides tokens and money, and the details keep jobs
and agent time (`time_only`). Without money (`accounting.show_money: false`) the
details show tokens and time (`no_money`). In both modes the server leaves the
hidden figures out of the response instead of only hiding them in the page.
This is a display setting, not access control: `usage.jsonl` on disk still holds
the estimated cost, and `AFM_ACCOUNTING_SHOW_MONEY=1 afm report` shows it.

## Where cost shows up

**CLI:**

- `afm check` — an `EST. COST` column per stage plus a `TOTAL` line; a
  coverage note (`2 unmetered, 1 unpriced`) when the total isn't `full`.
- `afm report [run]` — a markdown report by default, or JSON with
  `--format json`; see [`afm report`](#afm-report) below.

**Dashboard:**

- **Header "Est. cost" tile** — a `RunMetrics` entry showing the run total;
  always a button that opens the Cost tab; an amber marker whenever there's
  a coverage gap or `health: unavailable`.
- **Per-stage rail figure** — a quiet right-aligned figure next to each
  running/finished stage in the stage list, shown once that stage has at
  least one priced record.
- **Cost tab** — a permanent workspace view: the same per-stage/overhead/
  total table as `afm report`, with each row expandable into a token-mix bar
  (cache-read / cache-write / output / uncached) and the full figure
  breakdown, plus the same coverage line naming exactly which
  model/channel needs a `pricing:` entry.
- **Models & agents** — a compact entry between the time summary and the stage
  table of the Cost tab opens details by model and by agent, the list of agent jobs
  and charts. See
  [Models & agents](dashboard.md#models-and-agents).

All three CLI and dashboard totals are computed from the same
`pkg/accounting` helpers (`Coverage`, `DisplayCost`, `CoverageIssue`) — they
are byte-identical for the same run, by construction, not by convention.

## `afm report`

```bash
afm report [run] [--format markdown|json] [--stage <id>]
```

`run` is a run id or a path; without it the latest run is used: the one whose ID carries the latest start time (within the same second, the greater ID). `afm check` picks the run the same way. Directories under `.afm/runs` that are not run IDs, and runs that hold neither `events.jsonl` nor a legacy `state.json`, are ignored. A run directory is read from where it is, and its project is taken from the `<project>/.afm/runs/<id>` path. Two limits come from the engine and leave the rest of the report printed: a directory renamed to anything but a run ID, a corrupt `graph_registry.json`, or a journal that grew during every read empties the stages and agents of the `analytics` catalog and adds an `analytics_meta_unavailable` diagnostic; and a run of a plain flow file that recorded neither a stage registry nor a stage order lists its stages alphabetically, because that flow is not stored with the run (a pipeline run has it in its snapshot). The command
reads the run's files only: it writes nothing and takes no lock, so it is safe
on a running run, and what it prints is a **snapshot** taken at `as_of`.

- **`--format`** — `markdown` (default) or `json`. Any other value is an error.
- **`--stage <id>`** — limits the report to one stage by its exact ID: that
  stage's cost row and its agent jobs, timing and models. An unknown ID is an
  error and prints nothing. Budgets stay run-wide; the ledger run total, run
  overhead and unattributed usage are left out of a stage report.
- **Modes** — `full`, `no_money` and `time_only` follow `accounting.enabled` and
  `accounting.show_money` (see below). `no_money` drops every money figure;
  `time_only` also drops tokens and the `cost` block, keeping jobs and agent
  time.
- **Budgets** — a separate run-wide reading (`budgets.scope: run_wide`), shown
  as the dashboard shows it: tokens for a token limit, money only for a money
  limit. If it can't be read, the block carries `unavailable_reason`.

Each block of the report has one named source, so numbers match the dashboard
**Cost** tab:

| Block | Source |
|---|---|
| `cost`, per-stage rows, run overhead, `unattributed` | usage ledger (`usage.jsonl` invocations), with coverage issues and reported-vs-estimated mismatches |
| `analytics` | agent-jobs journal (Facts): totals, models, agents, **all** jobs, timeline, completeness and health; the stages, their first starts and the agents come from the run's journal as the live run reads them, with task titles masked by the environment, the secrets.env, the configuration and the hooks of the run's own project: those of the configuration, of the stored stage definitions, the secret references the run recorded at its start in `hook-secret-refs.json` (a plain flow file's hooks are known by nothing else, so a run from before that record has none) and, for a pipeline run, of its flow and the recipes of its package and options file |
| `stages[].verify` | the run's notices (`notices.jsonl`), see [Verification](#verification) |
| `stage_time` | events log, grouped as in [Stage time](dashboard.md#stage-time) |

### Verification

For every stage with recorded [verify](verify.md) rounds the report says how its checks ended: a
**Verification** table in Markdown, `stages[].verify` in JSON.

| Field | Meaning |
|---|---|
| `outcome` | `pass`; `accepted_stalemate`: the stage was accepted although the reviewer still objected, see [Stalemate detection](verify.md#stalemate-detection-verifyreview_patience); `needs_changes`, `inconclusive` or `error`: the last check did not pass; `unfinished`: the stage is not done although its last recorded step passed or was still running |
| `rounds` | How many times the checks were run, restarts of the stage included |
| `rejected` | How many of those rounds returned the work to the author |
| `objection`, `report_path` | What the last rejection said and where its full report is; only for `accepted_stalemate` and `needs_changes` |

A stage without `verify` has no recorded round, which is not the same as a passed check. When the
history itself is missing or damaged, `sources.verify` says so.

```bash
# stages that went on without the reviewer's agreement
afm report --format json | jq '.stages[] | select(.verify.outcome == "accepted_stalemate") | {id, verify}'
```

### Offline and live reading

The report can't tell whether a process is still alive. A job that has no
finish record keeps its recorded status (`interrupted`, duration `null`) and is
annotated `end_recorded: false`, `liveness: "unknown"`; the diagnostics get
`open_jobs_without_end`. Open stage and run intervals are reported as
`{kind, since}` and are never added to a sum. For a running run, read the
dashboard for live state.

### Masking of task titles

The report masks secrets in task titles on a best-effort basis; it does not
guarantee what a live run does. A secret can show up in a title when:

- a hook refers to a secret with a relative `file:` path and `afm report` runs
  from a different working directory than the run did;
- the run has no `hook-secret-refs.json` (a run from before that file, or one
  whose write failed), so the references of a plain flow's hooks are unknown;
- the pipeline options file changed after the run started, so the recipes'
  `auth.from` secrets are not read.

### Exit codes

| Situation | Stdout | Exit |
|---|---|---|
| Usage ledger corrupt or unreadable (`full`, `no_money`) | report with diagnostics | `3` |
| Agent-jobs journal unusable (missing or corrupt header, unsupported version, I/O failure) | report with diagnostics | `3` |
| Journal degraded (bad or conflicting lines), Assistant journal errors | report with diagnostics | `0` |
| No journal (a run from before agent jobs) | report with explicit gaps | `0` |
| `time_only` with a corrupt usage ledger | report | `0` |
| Budgets unreadable | `unavailable_reason` in the report | `0` |
| `events.jsonl` corrupt or unsupported | nothing | error |
| Unknown `--format` or `--stage` | nothing | error |

With exit `3` a short reason goes to stderr.

### JSON overview

`schema_version` is `1`. Top-level keys: `as_of`, `mode`, `run`, `scope`,
`sources` (state and reason of each input), `stages`, `stage_time`, `cost`
(absent in `time_only`), `analytics`, `budgets` and `diagnostics`. Gaps are
explicit states and diagnostics, never zeros.

```bash
afm report "$RUN" --format json | jq '.cost.total.tokens.total'
afm report "$RUN" --stage build --format json | jq '.analytics.jobs[].status'
```

## Turning the display off

Cost is shown by default. To hide it everywhere — the dashboard tile/tab/rail,
`afm check`'s cost columns, and `afm report` — set:

```yaml
accounting:
  enabled: false
```

or, without touching config, the environment variable:

```bash
AFM_ACCOUNTING=0 afm run       # hide
AFM_ACCOUNTING=1 afm report    # show on demand, even when config disables it
```

Priority is **env `AFM_ACCOUNTING` > config > default on** (the same shape as
`AFM_FILE_BROWSER`): `AFM_ACCOUNTING=1/true` force-shows, `=0/false`
force-hides, empty/unset lets the config decide.

This is a **display switch only** — collection into
`.afm/runs/<run>/usage.jsonl` and
[`agent-jobs.jsonl`](#agent-jobs-and-agent-time) keeps running regardless. The data is still on
disk, so switching display back on reveals past runs too:
`AFM_ACCOUNTING=1 afm report <run>` renders a run recorded while the display
was off. With the display off, the dashboard omits every cost field from
`/api/status` (no tile/tab/rail), `afm check` falls back to its pre-accounting
columns, and `afm report` prints the time-only report (no tokens or money)
plus a one-line hint on stderr, exiting `0`.

## Showing tokens without money: `accounting.show_money`

Accounting has two independent display axes. `accounting.enabled` (above) turns
the whole surface on or off; `accounting.show_money` decides whether the
monetary (`$`) figures appear **when accounting is on**. Tokens are always
shown; money is hidden by default.

```yaml
accounting:
  show_money: true   # also show the Est. cost / $ figures (default: false)
```

or, without touching config:

```bash
AFM_ACCOUNTING_SHOW_MONEY=1 afm report   # show money on demand
AFM_ACCOUNTING_SHOW_MONEY=0 afm check    # tokens only
```

Priority is **env `AFM_ACCOUNTING_SHOW_MONEY` > config > default off**
(`=1/true` force-shows money, `=0/false` force-hides, empty/unset lets the
config decide). Like `enabled`, this is presentation only — the estimated cost
is still computed and recorded in `usage.jsonl`, so turning money back on
reveals it for past runs too.

With money **off** (the default) but accounting on:

- **Dashboard** — a new **Est. tokens** header tile (compact `1.2M`/`345K`
  format) is shown, placed before Est. cost; the **Est. cost** tile, the Cost
  tab's `Cost` column, and the per-stage rail's `$` figure are all hidden.
- **`afm check`** — drops the `EST. COST` column but keeps `TOKENS`/`CACHE`.
- **Models & agents** — shows tokens and agent time without the **Est. cost**
  column, sort option, chart button or any price label.
- **`afm report`** — omits every `$`/Est. Cost figure while still printing all
  token output (per-stage, overhead, totals, and the coverage appendix, which
  still notes reported-vs-estimated mismatches by fact even without the
  numbers). In JSON the money keys (`money`, `price`, `rates`, `*_usd`) are
  absent, except under `budgets`.

With money on, everything described earlier under "Where cost shows up" applies
as written.
