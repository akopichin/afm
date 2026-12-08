# HTTP API: file browser and run-file reads

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline.

## Scope
- Read-only project file browser (`/api/files/*`) and its containment boundary.
- Reads of run files the agent writes (plan, verify reports, raw helper answers, artifacts, phase logs) through one
  primitive, `afm:internal/runfile`.
- Out of scope: modes, guards and stage views (`../http-api/spec.md`); live updates and SDK
  (`../http-api-live/spec.md`). Part of the `API` family; IDs continue the shared numbering.

## Terms
- **manifest roots**: allowed browse roots handed over by the host (`contracts/docker` `FileRootManifest`).

## Requirements

### API-R13 File browser stays inside manifest roots and is read-only
Roots come from the host manifest: the project and only `browse: true` extra mounts. Raw rel-paths are checked
before cleaning (no traversal, absolute, NUL, `.git`/`.afm` in any letter case); access uses a root fd with Linux `openat2`
containment and no symlinks; without that capability the browser is off. Reads open regular files only
(FIFOs never hang). The API is GET-only, 404 when disabled, and hides absolute roots and raw git stderr; listing and search also hide
`.git`/`.afm` in any case.

Evidence: `afm:contracts/docker/manifest_test.go` `TestBuildFileRootManifest_OnlyBrowseable`;
`afm:pkg/server/workspace/roots_test.go` `TestValidateRelPath`;
`afm:pkg/server/workspace/hidden_case_linux_test.go` `TestListAndSearch_HideServiceDirectoriesInAnyCase`; `afm:pkg/server/workspace/access_linux_test.go`
`TestOpenat_BlocksTraversalAndSymlink`; `afm:pkg/server/workspace/fifo_linux_test.go` `TestReadReference_FIFO_DoesNotHang`;
`afm:pkg/server/workspace/diff_test.go` `TestDiff_GitSymlinkRefused`, `TestDiff_GitfileOutsideRootRefused`;
`afm:pkg/server/files_handlers_test.go` `TestFiles_DisabledReturns404`, `TestFilesChanged_NonGET`

#### API-S10 symlink escape
- GIVEN a browseable root containing a symlink to `/etc`
- WHEN the client reads a path through that symlink
- THEN the read is refused

#### API-S11 private extra mount
- GIVEN an `extra_mounts` entry without `browse: true`
- WHEN the host builds the file-root manifest
- THEN that mount is not a browse root and its path is not exposed

### API-R14 Verify reports are read through the run root
`GET` of a stage verify report resolves under the run root; invalid stage/verification ids are rejected
and symlink escapes refused, so a client id never yields an arbitrary file read.

Evidence: `afm:pkg/server/verify_report_test.go` `TestHandleVerifyReport_RejectsSymlinkEscape`,
`TestHandleVerifyReport_RejectsInvalidVerificationID`, `TestHandleVerifyReport_RejectsNonGET`

### API-R33 Agent-written run files are read as regular files without following links
The plan, verify report, raw helper answer, artifact (including images), phase-log replay for `/api/events` and every
MCP read open the file step by step from the run root without following symlinks (also inside the run and through a
symlinked stage directory) and without blocking, and accept only a regular file (`internal/runfile`: `OpenBeneath`,
`Open`, `Read`, `OpenImage`; Windows opens a path component with reparse points refused). A FIFO, device or symlink
answers 404 at once. `GET /api/stages/{id}/plan`: 404 `plan not found` without the run path, 413 `plan too large`
above 4 MiB. A file that grows past its limit while read is refused. An image (png/jpeg/gif, ≤ 10 MiB, ≤ 8192 px each
side) is served and embedded only up to the size checked at open, so bytes appended later are never sent. The phase-log
replay reads the last 64 MiB at most, up to the size at open, keeping the same last 2400 lines.

Evidence: `afm:pkg/server/run_file_reads_unix_test.go` `TestRunFileRoutes_RefuseAFIFOWithoutBlocking`,
`TestRunFileRoutes_DoNotFollowASymlink`, `TestRunFileRoutes_DoNotFollowASymlinkedDirectory`,
`TestPlanRoute_NotFoundBodyHasNoPath`, `TestPlanRoute_RefusesAnOversizedPlan`,
`TestEventsReplay_SkipsAFIFOPhaseLogWithoutBlocking`, `TestEventsReplay_DoesNotFollowASymlinkedPhaseLog`;
`afm:internal/runfile/runfile_test.go` `TestReadReturnsAFileUpToTheLimitAndRefusesALargerOne`,
`TestReadRefusesASymlinkAnywhereInThePath`; `afm:internal/runfile/image_test.go`
`TestOpenImage_ServesOnlyTheCheckedBytesOfAGrowingFile`

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| API-E12 | workspace disabled / capability unsupported | 404 on `/api/files/*` | `TestFiles_DisabledReturns404` |
| API-E13 | non-GET on files API | 405 | `TestFilesChanged_NonGET` |
| API-E14 | invalid verification or stage id | 400 | `TestHandleVerifyReport_RejectsInvalidVerificationID` |
| API-E24 | agent-written run file is a FIFO, device or symlink | 404 without waiting | `TestRunFileRoutes_RefuseAFIFOWithoutBlocking` |
| API-E25 | plan above 4 MiB | 413 `plan too large` | `TestPlanRoute_RefusesAnOversizedPlan` |

## Coverage gaps and discrepancies
- **API-G05** (untested on macOS): workspace containment tests are `//go:build linux`; macOS runs disable the
  browser rather than test it.
- **API-G12** (untested): the Windows branch of `internal/runfile` (`open_windows.go`) is checked only by compilation
  and lint; CI has no Windows job.
