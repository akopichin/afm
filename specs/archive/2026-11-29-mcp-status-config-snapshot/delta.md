# One stage-configuration snapshot per MCP status response

## ADDED

### Requirement: mcp-serve-status/MCP-R40 — The MCP stage list reads one stage-configuration snapshot
One `afm_run_status` response, and the status resource built the same way, MUST take every stage's display
name and its declared `./` artifacts from a single read of the run's stage configuration
(`RuntimeStageProvider.StageConfigs`), so one response never pairs a stage name from one registry revision with
artifact declarations from another. The next response MUST read the configuration again and reflect the
current registry. Reading a declared artifact by its id keeps resolving the declaration against the current
registry on every read.

Evidence: `afm:pkg/mcpserver/status.go` `stageSummaries`; `afm:pkg/mcpserver/artifacts.go` `stageArtifacts`,
`declaredRefs`, `declaredPath`; `afm:pkg/mcpserver/status_test.go` `TestStatusStageListUsesOneConfigSnapshot`;
`afm:pkg/mcpserver/artifacts_test.go` `TestArtifactDeclaredFollowsRuntimeRegistry`.

#### Scenario: MCP-S40 — The stage configuration changes between two status reads
- GIVEN a run whose stage configuration returns a new revision on every read, each revision naming the stage and its declared artifact differently, and the declared files of both revisions exist in the stage directory
- WHEN an MCP client calls `afm_run_status` twice
- THEN each response reads the configuration exactly once and lists the stage name with only the declared artifact of that same revision, the first response showing the first revision and the second response the next one

## MODIFIED

## REMOVED
