# Agent memory: rebuild under Docker

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline; updated for afm engine `v1.3.0`.

## Scope
- The Docker re-exec of `afm memory rebuild` (`afm:cmd/afm/memory_rebuild_docker.go`).
- Split from [agent-memory-rebuild](../agent-memory-rebuild/spec.md); IDs keep their numbers.

## Terms
- **re-exec**: the host runs the same command again inside the container.

## Requirements

### MEM-R43 Docker re-exec
If Docker mode is enabled and the process is not already inside a container, rebuild re-execs into
the container before taking any lock, forwarding its options, an absolute flow path and an absolute
`--dir`. Before re-exec, flow/run/memory paths must be reachable in the container (project dir or
`docker.extra_mounts`), and the memory dir must be under the project dir (extra mounts are
read-only). A claude-type client needs auth for the container. The container always gets `--run <id>` of the run the host chose
(also when the user gave none), so the container cannot pick another run. A missing run is reported as
`find a completed run of flow "X" [in worktree "Y"] in <runs>: no matching run found`.

Evidence: afm:cmd/afm/memory_rebuild_docker_test.go `TestRebuildDockerReExec_SkippedWhenDockerDisabled`,
`TestRebuildDockerReExec_SkippedWhenInDocker`, `TestRebuildDockerReExec_ClaudeCommandRequiresAuth`,
`TestRebuildDockerArgs_ReconstructsFromOptions`, `TestRebuildDockerPreflight_RelativePathOutsideRootFails`, `TestRebuildDockerMemoryWritable_ExternalPathFailsEvenIfMounted`, `TestRebuildHandler_DockerEnabled_SkipsReExecInsideContainer`;
afm:cmd/afm/memory_rebuild_docker.go

#### MEM-S33 External memory dir under Docker
- GIVEN Docker enabled and `memory.path` resolving outside the project dir but inside an extra mount
- WHEN `afm memory rebuild` runs on the host
- THEN it fails with `docker: memory.path resolves to ... outside the project directory` before re-exec

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| MEM-E38 | Docker path unreachable / memory outside project | `docker: ...` preflight error, no re-exec | afm:cmd/afm/memory_rebuild_docker_test.go |
