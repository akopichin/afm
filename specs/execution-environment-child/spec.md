# Execution environment: redaction, secret resolution and child settings

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline.

## Scope
- Redaction of helper output, secret resolution precedence, run-scoped child settings and child `afm` processes.
- Split from [execution-environment](../execution-environment/spec.md); part of the `EXE` family, IDs keep their numbers (`R09–R12`).

## Terms
- **Transport secret**: as in [execution-environment](../execution-environment/spec.md).

## Requirements

### EXE-R09 Helper output is redacted at write time
Everything `RunHelperAgent` writes or reports (raw `.jsonl`, action log, live activity, stderr log, answer)
passes the run's redactor, including JSON-escaped spellings and secrets split across stderr writes. The
run's secret list covers `secrets.env` layers, recipe and hook refs and provider credentials; values shorter
than 4 bytes are not redacted. An author's own mesh token is redacted from its raw output and logs.

Evidence: `engine:internal/executor/hardening_test.go` `TestRunHelperAgent_RedactsEverythingItWrites`, `TestRunHelperAgent_RedactsSecretsAcrossStderrFraming`; `engine:internal/executor/mesh_redaction_test.go` `TestRunAgent_MeshTokenRedactedFromRawOutputAndLogs`; `engine:internal/engine/agent_environment.go` `loadRedactionSecrets`

### EXE-R10 Secret resolution precedence
`docker.LoadSecretLayers` reads `~/.afm/secrets.env` then `<afm-root>/.afm/secrets.env` (later file wins), or
only `docker.secrets_file` when set. `secrets.ResolveRef("env:VAR")` takes a non-empty value from those layers,
else the process environment; `file:PATH` reads a trimmed non-empty file (`~` expanded). Any other form is an
error. Missing files are ignored.

Evidence: `afm:contracts/docker/secrets_test.go` `TestLoadSecretLayers_DefaultAndOverride`; `afm:contracts/secrets/secrets_test.go` `TestResolveRef_EnvAndFile`, `TestLoadSecrets_MergesLayers`

#### EXE-S05 Project layer wins
- GIVEN `K=global` in the global and `K=project` in the project `secrets.env`, and `K=env` in the process
- WHEN `env:K` is resolved
- THEN the value is `project`

### EXE-R11 Child settings belong to the run
The engine prepends the run's command bridge (a temp dir symlinking this afm) only to child `PATH`, and uses
the run's executable as the process-group anchor; afm's own `PATH`, CWD and environment are not changed. No
bridge is created when `afm` on `PATH` is already this binary. Generated wrapper scripts resolve through
`WrapperDir`, prepended to `PATH` and used to resolve the command path, only for generated commands.

Evidence: `engine:internal/runenv/environment_test.go` `TestChildSettingsStayWithTheirRun`; `engine:internal/engine/run_environment_test.go` `TestPrepareRunEnvironment_SkipsShimWhenPathAlreadyHasThisAfm`; `engine:internal/executor/executor_test.go` `TestRunSetsWrapperDirInPATH`

### EXE-R12 Child afm processes start clean
afm processes started by `afm serve` get the parent environment without transport secrets, browser
transport, `AFM_IN_DOCKER` or any run-scoped `AFM_*` invocation variable; git commands of pipeline fetches drop
transport secrets.

Evidence: `afm:pkg/childenv/childenv_test.go` `TestForAFMChildDropsContainerAndRunScopedVars`, `TestStripTransportDropsSecretTransport`; `afm:pkg/serve/launch.go`; `afm:pkg/pipeline/git.go`

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| EXE-E04 | `env:VAR` found nowhere / empty `file:` | `secret not found: env:VAR …` / `secret file is empty` | `afm:contracts/secrets/secrets_test.go` `TestResolveRef_EnvAndFile` |
| EXE-E05 | Ref not `env:` or `file:` | `auth.from must be env:VAR or file:PATH` | `afm:contracts/secrets/secrets.go` `ResolveRef` |

## Coverage gaps and discrepancies
- **EXE-G03** (code≠doc): afm `AGENTS.md` names `pkg/secrets`; the resolver lives in `afm:contracts/secrets`
  plus `afm:contracts/docker` `LoadSecretLayers`.
- **EXE-G04** (untested): EXE-S05 ordering — the test writes only a project file (no `HOME` redirect); global
  layer and process-env fallback order are code-only.
- **EXE-G06** (doc-only): "no secrets in logs" for author runs relies on not printing env; only helper and
  mesh output is redacted. `--debug` prompt logs are unredacted.
