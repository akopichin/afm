# Dialog: reading question files safely

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline; updated for afm engine `v1.3.0`.

## Scope
- How the unanswered-question scan reads `<phase>.q<N>.question.json` (`GET /dialog`, the MCP status, wait and notifier) in `afm:contracts/mcp`.
- Part of the `DLG` family; the questions themselves are in [dialog-approval-questions](../dialog-approval-questions/spec.md).

## Terms
- **question file**: `<phase>.q<N>.question.json` in the stage directory, written by the agent.

## Requirements

### DLG-R31 The question scan reads only regular single-link files within the size limit
The scan opens a question file without following symbolic links and without blocking, and reads it only when it is a
regular file with a single hard link; a FIFO, device, symbolic link or hard-linked file is skipped unread and is never
repaired, so a polled scan cannot hang and a file shared with another name is not rewritten. A file is read up to
`MaxQuestionBytes` + 1 (256 KiB + 1); a larger question stays an open malformed question with its text cut at that
size, as the engine classifies it. The fix is in the `contracts` module: afm takes it only after a new contracts version
is published and the pins in afm and in the engine are bumped; with the pinned v0.4.1 a FIFO named like a question still
hangs the scan.

Evidence: `afm:contracts/mcp/dialog_special_files_unix_test.go` `TestFindUnansweredQuestions_SkipsAFIFOWithoutBlocking`,
`TestFindUnansweredQuestions_SkipsASymlink`, `TestFindUnansweredQuestions_LeavesAHardLinkedQuestionUnread`,
`TestFindUnansweredQuestions_ReadsAtMostTheQuestionLimit`; `afm:contracts/mcp/question_file.go` `readQuestionFile`

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| DLG-E30 | question file is a FIFO, device, symlink or hard-linked | skipped unread, no repair, no wait | `TestFindUnansweredQuestions_SkipsAFIFOWithoutBlocking` |

## Coverage gaps and discrepancies
- **DLG-G30** (untested): `CommitQuestionRepair` and `preserveQuestionRaw` re-read the question and its raw copies with `os.ReadFile`; a swap to a FIFO between the scan and the commit remains a window (engine DLGP-G06).
- **DLG-G31** (untested): the Windows branch (`question_file_windows.go`) is checked only by compilation; CI has no Windows job.
