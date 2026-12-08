# Verify gate: isolation of the AI verifier and shell steps

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline.

## Scope
- What the AI verifier is denied (session, credentials, browser, edits), the shell step environment and the command lease.
- Split from [verify](../verify/spec.md); IDs keep their numbers.

## Terms
- **Step**, **Pass**: as in [verify](../verify/spec.md).

## Requirements

### VER-R09 AI verifier is isolated from the author
The AI verifier runs a fresh session (no `--resume`/`--session-id`), with empty
`AFM_STAGE_DIR`, no dialog phase, no managed browser, and `CODEX_VERIFY=1`. Its
raw actions are not streamed to the feed. Cross-agent and browser transport
secrets are stripped; Claude author credentials are stripped unless the verifier
itself is Claude; a recipe keeps only its own secret.

Evidence: engine:internal/executor/verify_agent_test.go `TestRunVerifyAgent_FreshSessionNoResumeNoStageDir`, `TestRunVerifyAgent_StripsClaudeAuthorCredentials`, `TestVerifyEnv_ClaudeVerifierKeepsClaudeCredentials`, `TestRunVerifyAgent_KeepsOwnRecipeSecretButStripsOthers`; engine:internal/executor/dialog_phase_env_test.go `TestRunVerifyAgent_NoDialogPhase`; engine:internal/orchestrator/browser_policy_test.go `TestRunnerForVerify_NoBrowser`; engine:internal/orchestrator/verify_quiet_test.go `TestVerifyExecutorConfig_PublishesNoRawActions`

#### VER-S06 Verifier gets no browser
- GIVEN a run with a managed browser descriptor
- WHEN an AI verify runner is built
- THEN it carries no browser descriptor

### VER-R10 Shell step environment is sanitized and cancellable
A shell step runs via the shell in its own process group, without cross-agent or
browser transport secrets; cancel/Pause kills the group; a pre-cancelled context
or already-paused stage never starts it.

Evidence: engine:internal/orchestrator/verify_shell_security_test.go `TestRunVerifyShellCommand_StripsCrossAgentTransportSecrets`, `TestRunVerifyShellCommand_PreCancelledCtxNeverStarts`; engine:internal/orchestrator/browser_policy_test.go `TestSanitizedShellVerifyEnv_StripsBrowserTransport`; engine:internal/orchestrator/verify_shell_procgroup_test.go `TestRunVerifyShellCommand_KillsProcessGroupOnCancel`

### VER-R11 Read-only is prompt-level; tree changes only warn
The verify prompt instructs the reviewer to be read-only. The engine fingerprints
the Git tree (excluding `.afm/`) before and after each AI step and, if it
changed, emits a durable `verify_tree_modified` warning; the verdict is unchanged.
No warning is emitted when the fingerprint is unavailable.

Evidence: engine:internal/orchestrator/verify_tree_modified_test.go `TestVerifyAgentStep_WarnsWhenVerifierModifiedTree`, `TestVerifyAgentStep_NoWarnWhenFingerprintUnavailable`, `TestVerifyTreeModified_IsDurable`; afm:contracts/assets/prompts/verify.md

#### VER-S07 Verifier edits a file
- GIVEN an AI verifier that writes a tracked file and returns `pass`
- WHEN the step finishes
- THEN the step passes and a tree-modified warning is published

### VER-R12 Command lease swaps to the verifier's command
Before an AI step the stage's command lease moves to the step command
(release-before-acquire); the same command is a no-op. After the pass the lease
returns to the author. Waiting for a slot is aborted by Pause/Revise, and the
verifier then never starts.

Evidence: engine:internal/orchestrator/verify_lease_test.go `TestRunVerification_SwapsLeaseToVerifierCommandAndBackToAuthor`, `TestRunVerification_SameCommandAsAuthorNeverReleasesLease`; engine:internal/orchestrator/verify_pause_test.go `TestRunVerification_LeaseWaitAbortsOnPause_VerifierNeverStarts`
