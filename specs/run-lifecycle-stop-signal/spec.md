# Run lifecycle: the stop request before the run starts

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline; updated for afm engine `v1.3.0`.

## Scope
- The SIGINT/SIGTERM context of `afm run` from the start of `RunE`, and what a stop request does while afm prepares
  the run, on the host and before a Docker container starts (`afm:cmd/afm/run.go`, `afm:cmd/afm/run_environment.go`).
- Split from [run-lifecycle-stop](../run-lifecycle-stop/spec.md), which keeps the drain and the server stop; shares the
  `RUN` prefix and uses `RUN-R50` here. IDs keep their numbers.

## Requirements

### RUN-R50 The stop request is caught from the start of the command
`afm run` installs the SIGINT/SIGTERM context first in `RunE`; task loading (the wait for stdin with `--task @-` and
for `--task @file`, a FIFO without a writer included, share one `readUntilStopped`), pipeline preparation and worktree
creation all run under it and one context serves every repeat cycle. A request that ends such a step makes the command
exit 130 with `afm: interrupted before the run started`; a request that arrived during a step without a context is
checked before the run. In Docker mode the handler stays until `docker.ReExec` returns. The browser image probe and the pause between
`docker run` retries end with the context; the credential check, the skill mounts, the file browser manifest and the
creation of the managed browser (`browser.New`) are synchronous and do not watch the context, so they may still run after the
request; afm checks it (`preparationError`) before the dashboard tab opener and before each `docker run` attempt. A preparation
refusal that comes with a stop request is a stop (130), as is a failed attempt, the last one included; a stop-aborted
image probe does not print "browser disabled". No run, container, task file, browser manager or registry record is left
and deferred cleanups run; `git worktree add` and the package fetch end with the context. Once the container runs,
`docker.ReExec` forwards the signal to it once and afm waits for the container's code. SIGTERM (`docker stop`, `kill`,
a supervisor) therefore drains the run like Ctrl+C and exits 130 (0 in the final core hold).

Evidence: `afm:cmd/afm/run_signal_test.go` `TestCoreChild_SIGTERMStopsTheRunLikeCtrlC`,
`TestRunChild_StopDuringTaskFetchCleansUp`, `TestRunChild_StopDuringWorktreeCreationEndsGit`,
`TestRunChild_StopDuringPipelinePreparationEndsTheFetch`, `TestRun_StopRequestedDuringPreparationStartsNothing`,
`TestRunChild_StopBeforeTheContainerStartsCleansUp`, `TestRunChild_StopAfterTheContainerStartedReachesItOnce`;
`afm:cmd/afm/run_browser_test.go` `TestReexecFlow_StoppedRunEndsAsAStop`; `afm:cmd/afm/run_discovery_test.go`
`TestReexecWithRetry_StopDuringAFailedAttemptEndsAsAStop`; `afm:cmd/afm/run_task_test.go`
`TestLoadTask_StopRequestEndsTheWaitForStdin`; `afm:cmd/afm/run_task_unix_test.go` `TestLoadTask_StopRequestEndsTheWaitForAFIFO`;
`afm:cmd/afm/run.go` `signal.NotifyContext`; `afm:cmd/afm/run_environment.go` `dockerRunConfig`;
`afm:cmd/afm/exit.go` `preparationError`.

#### RUN-S47 SIGTERM during the run
- GIVEN a core run with a running stage agent
- WHEN the process receives SIGTERM
- THEN it drains like Ctrl+C: the agent ends, the port is free and the process exits 130.

#### RUN-S48 A request during task loading
- GIVEN `afm run --task <URL>` whose server does not answer
- WHEN SIGINT arrives
- THEN the command exits 130 well before the fetch timeout, creates no run and leaves no registry record.

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| RUN-E50 | stop request before the run started | `afm: interrupted before the run started`, exit 130, nothing created | `TestRun_StopRequestedDuringPreparationStartsNothing` |

## Coverage gaps and discrepancies
- **RUN-G40** (resolved): SIGTERM now is a clean stop like SIGINT (RUN-R50); `afm:docs/core-mode.md` states it.
- **RUN-G44** (accepted): a signal that arrives inside `docker.ReExec` before it registers its forwarding does not
  kill afm and does not reach the container; a second Ctrl+C or `docker stop` does.
- **RUN-G45** (resolved by RUN-R50): `--task @file` pointing at a FIFO ends on a stop request.
- **RUN-G48** (doc-only until contracts v0.4.4 is pinned): afm does not set `ReExecConfig.StopTimeout`, so `docker stop`
  without `-t` kills the container after 10 s; the stop takes up to `runstop.Interrupted` (110 s), see EXE-R41.
