# AFM Desktop: performance acceptance, release and delivery evidence

Split from [desktop](../desktop/spec.md).


## Performance acceptance

Run the same workload before and after changes and report OS, architecture and runtime version. Inventory workload is 100 projects and 1,000 runs, warm up then record p50 and p95 over at least 50 samples. The seed gate is p95 under 50 ms with zero render/persistence updates for identical results. Add burst tests for notice ordering, streamed chat and repeated project switches. Count outstanding requests, subscribers and native targets after 100 switches. Keep idle discovery single-flight, suspend unnecessary hidden work, coalesce updates, bound caches and close subscriptions. Hidden active stage pages keep their workflow alive.

On a Mac measure ten packaged launches to usable Home (initial p95 target 3 s) and 100 keyboard switches at idle and during a burst (p95 target 100 ms). Record process-tree RSS before and after opening and closing 20 project tabs. Verify target and listener counts return to baseline and report sustained growth. Report unmeasured native metrics separately from headless figures. Add a watch-burst workload (10 tasks, 1,000 runs): burst poll, store save and idle p50/p95, with no timer while no task exists and no polling while hidden without a need, and a reply-latency workload comparing cold, cached and uncached environment import.

## Release follow-up

Desktop tags use the ds-v* release workflow. It publishes macOS ZIP and Linux tar.gz archives for arm64 and x64, SHA-256 checksums, and the macOS Homebrew cask. Windows packaging and Apple notarization remain follow-up work.

## Delivery evidence (headless, Linux arm64 container)

Run from `desktop/`. Node v22.23.5, Electron 45.4.1 (package only), AFM sidecar `afm version 3.1.11-desktop.dev` (sha256 `7417dc42…23c8`, built from this branch on the host; the container cannot fetch the private engine module, so `npm run sidecar` is run by the Mac wrapper).

| Command | Expected output | Observed |
| --- | --- | --- |
| `npm run check` | exit 0, no output after the banner | pass |
| `npm test` | `# fail 0` | 457 tests, 456 pass, 0 fail, 1 skipped (Linux-incompatible case); includes real `afm serve`/`afm run` in temporary homes and the Costs collector, history and UI suites (DS-15) |
| `npm run perf` | inventory p95 < 50 ms, 0 identical updates, 0 outstanding requests/subscribers | p95 0.9 ms / 2.6 ms, 0, 0 |
| `npm run perf` (costs workloads) | 1,000 runs through Costs for 60 polls: no requests or history while closed, the 50 followed runs keep every observation (≥ 55 snapshots each), poll p95 < 500 ms; retained worst case (50 runs, seven days, 1,124 snapshots each): file < 16 MB, saving poll p95 < 500 ms, seven-day read p95 < 300 ms. The ceilings are regression guards set above the measured values | macOS arm64: churn poll p95 5.2 ms, 261 KiB, read p95 7.6 ms; retained history 5.4 MiB, saving poll p95 47 ms, read p95 72 ms |
| `npm run build && npm run check:package` | `… afm version 3.1.11-desktop.dev linux/arm64`, `AFM sha256 …` equal to the tested AFM, `chrome-devtools-mcp 1.12.0 (packaged files, no external PATH)` | pass; the packaged runtime itself is not executed in this container (missing GUI libraries), Mac only |
| `AFM_DESKTOP_BINARY=/usr/local/bin/afm node scripts/build.js` | refused: no `AFM_CHROME_EXECUTABLE` support | refused |

### Assistant tasks round (DS-07, DS-09, DS-11, DS-13, DS-14)

Linux arm64 container, Node v22.23.5, Electron 45.4.1 (package only), AFM sidecar `afm version 3.1.11-desktop.1b6616bf linux/arm64` (sha256 `851a93f3…d33d3`, identical to the packaged copy).

| Command | Observed |
| --- | --- |
| `npm run build && npm run check:package` | pass; packaged AFM equals the tested AFM; chrome-devtools-mcp 1.12.0 starts from packaged files; packaged Electron not executed (no GUI libraries) |
| `npm run check` | pass |
| `npm test` | 297 tests: 296 pass, 0 fail, 1 skipped (zsh absent); run with `AFM_DESKTOP_BINARY` set to the sidecar |
| `npm run perf` | pass; watch-burst: burst poll 25.5 ms, save 8.4 ms, idle p50 4.0 ms / p95 5.3 ms; idle inventory p95 3.9 ms, 0 renderer updates for identical results, 0 polls while hidden; streamed chat 1 IPC message for 2500 deltas; subscribers 0 after churn; cached first text 43 ms (cold ~415 ms, uncached ~350–460 ms, environment import ~310–325 ms) |

Automated evidence: `test/watch-*.test.js`, `test/tasks-ui.test.js`, `test/environment-cache.test.js`, `test/assistant*.test.js` with deterministic fake providers. No paid provider was contacted.

Native checks not yet run (pending on the Mac): packaged Electron (`npm run sidecar && npm run build && npm run check:package`, `npm run smoke:mac`); creating a watch from chat and from Tasks for all/project/run scopes; exactly one banner per question/approval/finished event from a disposable AFM script run, fixed text, preferences ignored, click and Dock activation; pause/resume/stop and the summary dialog at 1360 × 860 and narrow width; hidden-window polling; `/clear` keeping watches; real zsh `ZDOTDIR` and exit-trap import, Electron Quit during a slow startup file; real Claude Code/Codex session resume.

Known limitations: no catch-up (events before the baseline, while Desktop is closed, during outages or pauses are not reported); a resolved key returning after the 200-key horizon may be reported again; four partial-failure recovery cases may report one already-pending question once; Codex scheduled summaries always use the deterministic fallback, interactive Codex is unchanged; Quit does not drain an in-flight summary (it is re-run after restart); the chat watch card is live-only; a warm Codex stdio transport was not shipped; native CLI login never resumes a session.

DS-15 evidence. Automated: collector, history store and UI suites in `npm test` (outage and stale data, gaps, resets, unavailable figures, the 50-run cap, price stripping, hidden-window gating, As of and Compare), plus the costs perf workloads above. Headless live check: a disposable real `afm run` script flow in `--mode core` returned `/api/status` and `/api/usage/analytics`, the two endpoints Costs reads, and finished `completed`. Not yet checked natively on a Mac (incomplete): Home and Costs in real Electron, the 15-second live refresh against a running AFM, As of and Compare, Graphite light and dark, a narrow window, keyboard focus after dialogs, the Live view hidden under the new dialogs, polling stopping when Costs is not shown, `npm run smoke:mac`, and a comparison with the real Cost tabs. Not implemented: a stored run status timeline and a run-level Running time (needs an AFM change).

The Finished view has regression checks for status switching, chart isolation, chart totals by completion, hidden prices, reports for unobserved runs, and the recorded completion cutoff. A macOS host check loaded real finished-run reports through `afm_run_report` and checked the since-start and seven-day results. On macOS arm64 with Node 22.14.0, the retained seven-day history read had a p95 of 75 ms.

Review findings are resolved with regressions in `test/review-fixes.test.js` and `test/sidecar.test.js` (runtime RR-01–06, interface UI-1–6, assistant/browser R1–R8).

On macOS arm64, the packaged production app opened a real dashboard stage after launching a flow from an empty project with ⌘⇧Enter. The external browser URL matched the dashboard, the assistant drawer opened and cancellation worked. The packaged MCP reported version 1.12.0. A separate stage-browser check reached the MCP but returned an empty initial page list. Desktop now loads about:blank before announcing that page. The corrected stage passed in real Electron on Linux arm64 under Xvfb: the packaged MCP listed the page, navigated and changed the DOM, and the sibling Live tab displayed that same DOM. The stage used a deterministic local provider. Repeating this path on macOS requires approval for the bundled AFM executable. The updated headless suite passed 126/126 in Docker, and package inspection passed.

Remaining native checks include layout against `reference/*.png`; drag over a native Live view; the real DOM shared with an agent through chrome-devtools-mcp and Electron's debugger; blocking of a real AFM dashboard inside a stage page; hidden-view CPU; the quit handler with a real provider; cold start, keyboard latency and process-tree RSS; real Claude Code/Codex replies. Windows is out of scope (no host locking). The Go side of this round (`afm run --no-worktree`, `no_worktree` and `pid` in the serve tools) is exercised by the staged sidecar, which includes it; the container cannot compile Go (private engine module), so the added Go unit test (`TestDisableWorktreesOutranksFlowAndConfig`) and `make lint` run on the host.

## Custom MCP delivery evidence (DS-24)

Automated coverage checks stdio and authenticated HTTP handshakes, project and
worktree scope, live ACP HTTP capability checks, OpenCode import and file
references, credential redaction, status updates, and Monaco form lifecycle.
In a macOS development Electron window, both editor themes rendered correctly
and a test ACP agent used the loopback MCP server with a file-backed Bearer
token. The test agent received the built-in AFM bridge in the same session.

DS-27 regression coverage includes the legacy-host row in `desktop/test/run-view.test.js` and the stopped-process tab and report in `desktop/test/workspace-ui.test.js`.
