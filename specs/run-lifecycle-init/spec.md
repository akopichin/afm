# CLI: afm init

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline; updated for afm engine `v1.3.0`.

## Scope
- The interactive `afm init` wizard after the flow is built: writing and validating the file, the "What next?" loop, and the `.gitignore` entry (`afm:cmd/afm/init.go`).
- Part of the `RUN` family, IDs continue the shared numbering; composition of `afm run` is in [run-lifecycle-cli](../run-lifecycle-cli/spec.md).

## Terms
- **afm-root**: the parent of `.afm/`, chosen as `--dir` > `AFM_DIR` > `.`.

## Requirements

### RUN-R52 `afm init` keeps the user's edit and ends with the input
The wizard builds the flow in a draft (`os.MkdirTemp`, `flow.yaml`). The draft is copied to `.afm/flows/<name>.yaml`
(`os.MkdirAll` + `os.WriteFile`) on two grounds only: `flow.ParseFile` accepts it, or the user chose Exit, which saves it
as it is without another validation and so can replace an existing flow with an invalid draft. Until then a flow already
at that path is not touched.
When validation or the write of a validated draft fails the command asks "What next?": editing waits for Enter (the draft path is printed)
and re-reads the draft, so the user's fix is never overwritten by the wizard's flow; restarting the wizard rebuilds the
draft; exiting makes one last attempt to save the draft to the flow path as it is (valid or not) and ends the command with an error, with no further menu if that write fails. A failed save removes only the
directories that attempt created. End of input anywhere (a wizard question, the menu, the wait for Enter) is an error
(`input ended before the wizard finished`, or `…before the draft was fixed`), writes and changes no flow file and
leaves no draft; an empty flow name is asked again. After success the entry `.afm/secrets.env` is added to the
`.gitignore` of the afm-root (`--dir`), not of the current directory; a failure there is a warning.

Evidence: `afm:cmd/afm/init_test.go` `TestWriteValidFlow_ManualEditOfTheDraftIsSaved`,
`TestWriteValidFlow_EndOfInputIsAnError`, `TestWriteValidFlow_EndOfInputWritesNothing`, `TestWriteValidFlow_SaveFailureOffersAnotherName`,
`TestWriteValidFlow_FailedSaveThenEndOfInputWritesNothing`, `TestInitCmd_EndOfInputWritesNothing`,
`TestInitCmd_GitignoreGoesToTheAfmRoot`, `TestEnsureGitignoreEntry`; `afm:cmd/afm/init.go` `writeValidFlow`, `saveDraft`;
`afm:cmd/afm/init_prompts.go` `promptLine`

#### RUN-S49 Manual fix after an invalid flow
- GIVEN the wizard's draft fails validation
- WHEN the user fixes the draft and presses Enter at "Press Enter once you've fixed <draft path>"
- THEN the command validates the user's draft as it is, saves it to the flow path and prints `✓ Created`; the draft is not rewritten

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| RUN-E52 | stdin ends while waiting for the manual fix | error `flow.yaml not saved at <path>: input ended before the draft was fixed`; nothing written | `TestWriteValidFlow_EndOfInputIsAnError` |
| RUN-E53 | stdin ends during the wizard questions | error `input ended before the wizard finished`; nothing written | `TestInitCmd_EndOfInputWritesNothing` |

## Coverage gaps and discrepancies
- **RUN-G46** (resolved by RUN-R52): end of input during the wizard questions is an error and writes nothing.
- **RUN-G47** (ambiguous): a read error of the scanner other than end of input at a menu question is treated as end of input; its cause is not printed.
