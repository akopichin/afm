# CLI: afm init

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline; updated for afm engine `v1.3.0`.

## Scope
- The interactive `afm init` wizard after the flow is built: writing and validating the file, the "What next?" loop, and the `.gitignore` entry (`afm:cmd/afm/init.go`).
- Part of the `RUN` family, IDs continue the shared numbering; composition of `afm run` is in [run-lifecycle-cli](../run-lifecycle-cli/spec.md).

## Terms
- **afm-root**: the parent of `.afm/`, chosen as `--dir` > `AFM_DIR` > `.`.

## Requirements

### RUN-R52 `afm init` keeps the user's edit and ends with the input
After the wizard writes `.afm/flows/<name>.yaml` and validation fails, the command asks "What next?". Choosing to edit
by hand only waits for Enter and re-reads the file with `flow.ParseFile`, so the user's fix is never overwritten by the
wizard's flow; restarting the wizard rebuilds and rewrites the file; exiting leaves the invalid file and returns an
error. End of input at the wait (stdin closed) is an error `input ended before the file was fixed`, not a retry loop.
After success the entry `.afm/secrets.env` is added to the `.gitignore` of the afm-root (`--dir`), not of the current
directory; a failure there is a warning.

Evidence: `afm:cmd/afm/init_test.go` `TestWriteValidFlow_ManualEditIsNotOverwritten`, `TestWriteValidFlow_EndOfInputIsAnError`,
`TestInitCmd_GitignoreGoesToTheAfmRoot`, `TestEnsureGitignoreEntry`; `afm:cmd/afm/init.go` `writeValidFlow`

#### RUN-S49 Manual fix after an invalid flow
- GIVEN the wizard wrote a flow that fails validation
- WHEN the user fixes the file and presses Enter at "Press Enter once you've fixed the file"
- THEN the command validates the user's file as it is and prints `✓ Created`; the file is not rewritten

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| RUN-E52 | stdin ends while waiting for the manual fix | error `flow.yaml left invalid at <path>: input ended before the file was fixed` | `TestWriteValidFlow_EndOfInputIsAnError` |

## Coverage gaps and discrepancies
- **RUN-G46** (untested): if stdin ends already during the wizard questions, the wizard returns an empty flow name.
