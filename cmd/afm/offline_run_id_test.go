package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm/contracts/state"
)

// afm-каталог "proj" передаётся через --dir: команда повтора, потерявшая --dir, не найдёт запусков.

const (
	runIDTestDir      = "proj"
	unknownSchemaLine = `{"seq":2,"time":"2026-01-02T10:00:01Z","kind":"task_created","schema_version":99}`
	runIDFeedback     = "it's wrong"
)

type runIDCase struct {
	name      string
	flags     []string
	stdin     string
	from      state.StageStatus
	wantTo    state.StageStatus
	wantEvent string
	// Flags the printed repeat gives between --dir and --run-id; wantNote is its last line.
	wantFlags string
	wantNote  string
}

func runIDCases() []runIDCase {
	return []runIDCase{
		{name: "approve", from: state.StatusAwaitingApproval, wantTo: state.StatusReady, wantEvent: "cli_approve"},
		{name: "retry", from: state.StatusFailed, wantTo: state.StatusPending, wantEvent: "cli_retry"},
		{
			name: "revise", flags: []string{flagFeedback, runIDFeedback},
			from: state.StatusAwaitingApproval, wantTo: state.StatusRevising, wantEvent: "cli_revise",
			wantFlags: ` --feedback='it'\''s wrong'`,
		},
		{
			name: "revise", stdin: "  " + runIDFeedback + " \n",
			from: state.StatusAwaitingApproval, wantTo: state.StatusRevising, wantEvent: "cli_revise",
			wantNote: "Pass the feedback on stdin again, as before.\n",
		},
	}
}

func (c runIDCase) title() string {
	if c.stdin != "" {
		return c.name + " from stdin"
	}
	return c.name
}

func (c runIDCase) args(extra ...string) []string {
	args := append([]string{"--dir", runIDTestDir, c.name}, c.flags...)
	return append(append(args, extra...), offlineStage)
}

// Written out independently of the product.
func (c runIDCase) wantRepeat(runID string) string {
	return "afm " + c.name + " --dir=" + runIDTestDir + c.wantFlags + " --run-id=" + runID + " " + offlineStage
}

// runIDs are newest first.
func (c runIDCase) wantAmbiguity(runIDs ...string) string {
	want := `Error: stage "impl" is in more than one run, so afm changed nothing: the runs that hold it have different ` +
		"run names (the part of a run ID before its start time: the --worktree name of the run, otherwise its flow " +
		"name), or the newest two of them started in the same second. Repeat the command with the run you mean:\n"
	for _, runID := range runIDs {
		want += "  " + c.wantRepeat(runID) + "\n"
	}
	return want + c.wantNote
}

// Without --run-id (named false) the message also prints the command for a stopped run.
func (c runIDCase) wantActive(runID string, named bool) string {
	want := "Error: run " + runID + " is active — " + c.name + " via the dashboard, or stop `afm run` first"
	if named {
		return want + "\n"
	}
	return want + ". To change a stopped run instead, name it with --run-id (the run IDs are the directory names in " +
		filepath.Join(runIDTestDir, ".afm", "runs") + "):\n  " + c.wantRepeat(runIDPlaceholder) + "\n" + c.wantNote
}

func writeRunIDRun(t *testing.T, id string, status state.StageStatus, extra ...string) string {
	t.Helper()
	dir := filepath.Join(runIDTestDir, ".afm", "runs", id)
	if err := os.MkdirAll(filepath.Join(dir, offlineStage), 0o755); err != nil {
		t.Fatal(err)
	}
	journal := `{"seq":1,"time":"2026-01-01T10:00:00Z","stage_id":"impl","from":"pending","to":"` + string(status) +
		`","event":"fixture"}` + "\n"
	for _, line := range extra {
		journal += line + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(journal), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, offlineStage, "plan.md"), []byte("plan of "+id), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func runFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	files := map[string][]byte{}
	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(root.FS(), path)
		files[path] = data
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func requireRunUntouched(t *testing.T, dir string, before map[string][]byte) {
	t.Helper()
	after := runFiles(t, dir)
	var changed []string
	for name, data := range before {
		if got, ok := after[name]; !ok || !bytes.Equal(got, data) {
			changed = append(changed, name)
		}
	}
	for name := range maps.Keys(after) {
		if _, ok := before[name]; !ok {
			changed = append(changed, name)
		}
	}
	if len(changed) > 0 {
		slices.Sort(changed)
		t.Fatalf("run %s changed: %v", filepath.Base(dir), changed)
	}
}

func requireOneTransition(t *testing.T, dir string, before map[string][]byte, c runIDCase) {
	t.Helper()
	journal, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	added, ok := bytes.CutPrefix(journal, before["events.jsonl"])
	if !ok || bytes.Count(added, []byte("\n")) != 1 {
		t.Fatalf("journal of %s = %q, want the old lines and one more", filepath.Base(dir), journal)
	}
	var tr state.Transition
	if err := json.Unmarshal(added, &tr); err != nil {
		t.Fatal(err)
	}
	if tr.StageID != offlineStage || tr.From != c.from || tr.To != c.wantTo || tr.Event != c.wantEvent {
		t.Errorf("transition = %+v, want %s → %s by %s", tr, c.from, c.wantTo, c.wantEvent)
	}
	if c.name != "revise" {
		return
	}
	feedback, err := os.ReadFile(filepath.Join(dir, offlineStage, "feedback.md"))
	if err != nil || !strings.HasSuffix(string(feedback), "\n"+runIDFeedback+"\n") {
		t.Errorf("feedback.md = %q, err = %v", feedback, err)
	}
}

// --dir sets a package global: later tests must not inherit it.
func runAFM(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	prevRootDir := rootDir
	defer func() { rootDir = prevRootDir }()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString(stdin); err != nil {
		t.Fatal(err)
	}
	w.Close()
	origStdin := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = origStdin; r.Close() }()
	stdout, stderr = captureOutput(t, func() { code = runMain(args) })
	return code, stdout, stderr
}

// TestMain turns the test binary into afm by afmRunTestChildArgsEnv.
func runAFMInChild(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0]) //nolint:gosec // G702: os.Args[0] here is the test binary itself
	cmd.Env = append(os.Environ(), afmRunTestChildArgsEnv+"="+string(raw))
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	var exitErr *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), out.String(), errOut.String()
}

// sh parses the printed line, as a user's shell would.
func shellArgs(t *testing.T, line string) []string {
	t.Helper()
	out, err := exec.Command("sh", "-c", `afm() { printf '%s\0' "$@"; }; `+line).Output()
	if err != nil {
		t.Fatalf("sh cannot run %q: %v", line, err)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

func TestOfflineByStage_SharedStageOfTwoFlowsPrintsACommandPerRun(t *testing.T) {
	const older, newer = "zeta-20260101-100000-aaaa", "alpha-20260102-100000-bbbb"
	for _, c := range runIDCases() {
		t.Run(c.title(), func(t *testing.T) {
			chdirTemp(t)
			olderDir := writeRunIDRun(t, older, c.from)
			newerDir := writeRunIDRun(t, newer, c.from)
			olderBefore, newerBefore := runFiles(t, olderDir), runFiles(t, newerDir)

			code, stdout, stderr := runAFM(t, c.stdin, c.args()...)

			want := c.wantAmbiguity(newer, older)
			if code != 1 || stdout != "" || stderr != want {
				t.Fatalf("code = %d, stdout = %q, stderr:\n%s\nwant code 1, no stdout, stderr:\n%s", code, stdout, stderr, want)
			}
			requireRunUntouched(t, olderDir, olderBefore)
			requireRunUntouched(t, newerDir, newerBefore)

			code, _, stderr = runAFM(t, c.stdin, shellArgs(t, c.wantRepeat(older))...)
			if code != 0 {
				t.Fatalf("repeat for %s: code = %d, stderr = %s", older, code, stderr)
			}
			requireOneTransition(t, olderDir, olderBefore, c)
			requireRunUntouched(t, newerDir, newerBefore)
		})
	}
}

// Without AFM_DIR, in a directory whose own runs have the same IDs, the command must still hit that root.
func TestOfflineByStage_RepeatNamesTheRootGivenByAFMDir(t *testing.T) {
	const older, newer = "zeta-20260101-100000-aaaa", "alpha-20260102-100000-bbbb"
	for _, c := range runIDCases() {
		t.Run(c.title(), func(t *testing.T) {
			chdirTemp(t)
			olderDir := writeRunIDRun(t, older, c.from)
			newerDir := writeRunIDRun(t, newer, c.from)
			// The current directory holds runs with the same IDs.
			if err := os.CopyFS(".afm", os.DirFS(filepath.Join(runIDTestDir, ".afm"))); err != nil {
				t.Fatal(err)
			}
			cwdOlderDir, cwdNewerDir := filepath.Join(".afm", "runs", older), filepath.Join(".afm", "runs", newer)
			before := map[string]map[string][]byte{}
			for _, dir := range []string{olderDir, newerDir, cwdOlderDir, cwdNewerDir} {
				before[dir] = runFiles(t, dir)
			}

			t.Setenv(rootDirEnv, runIDTestDir)
			code, stdout, stderr := runAFM(t, c.stdin, append(append([]string{c.name}, c.flags...), offlineStage)...)
			if want := c.wantAmbiguity(newer, older); code != 1 || stdout != "" || stderr != want {
				t.Fatalf("code = %d, stdout = %q, stderr:\n%s\nwant code 1, no stdout, stderr:\n%s", code, stdout, stderr, want)
			}

			if err := os.Unsetenv(rootDirEnv); err != nil {
				t.Fatal(err)
			}
			code, _, stderr = runAFM(t, c.stdin, shellArgs(t, c.wantRepeat(older))...)
			if code != 0 {
				t.Fatalf("repeat for %s without %s: code = %d, stderr = %s", older, rootDirEnv, code, stderr)
			}
			requireOneTransition(t, olderDir, before[olderDir], c)
			for _, dir := range []string{newerDir, cwdOlderDir, cwdNewerDir} {
				requireRunUntouched(t, dir, before[dir])
			}
		})
	}
}

// Candidates are per run name (the ID before the start time): only the newest; same start second is ambiguous.
func TestOfflineByStage_RunNamesAndStartSeconds(t *testing.T) {
	c := runIDCases()[0] // the choice of the run is the same for every command
	for _, tc := range []struct {
		name string
		runs []string // the runs that hold the stage
		// Without wantChanged, wantCandidates are the runs the printed commands name, newest first.
		wantChanged    string
		wantCandidates []string
	}{
		{
			name:           "two worktree names",
			runs:           []string{"wt-a-20260101-100000-aaaa", "wt-b-20260102-100000-bbbb"},
			wantCandidates: []string{"wt-b-20260102-100000-bbbb", "wt-a-20260101-100000-aaaa"},
		},
		{
			name:        "older runs of one second",
			runs:        []string{"flow-20260101-100000-aaaa", "flow-20260101-100000-bbbb", "flow-20260102-100000-cccc"},
			wantChanged: "flow-20260102-100000-cccc",
		},
		{
			name:           "newest runs of one second",
			runs:           []string{"flow-20260101-100000-aaaa", "flow-20260102-100000-bbbb", "flow-20260102-100000-cccc"},
			wantCandidates: []string{"flow-20260102-100000-bbbb", "flow-20260102-100000-cccc"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chdirTemp(t)
			before := map[string]map[string][]byte{}
			for _, run := range tc.runs {
				dir := writeRunIDRun(t, run, c.from)
				before[dir] = runFiles(t, dir)
			}

			code, stdout, stderr := runAFM(t, c.stdin, c.args()...)

			changed := ""
			if tc.wantChanged != "" {
				changed = filepath.Join(runIDTestDir, ".afm", "runs", tc.wantChanged)
				if code != 0 {
					t.Fatalf("code = %d, stderr = %s, want %s changed", code, stderr, tc.wantChanged)
				}
				requireOneTransition(t, changed, before[changed], c)
			} else if want := c.wantAmbiguity(tc.wantCandidates...); code != 1 || stdout != "" || stderr != want {
				t.Fatalf("code = %d, stdout = %q, stderr:\n%s\nwant code 1, no stdout, stderr:\n%s", code, stdout, stderr, want)
			}
			for dir, files := range before {
				if dir != changed {
					requireRunUntouched(t, dir, files)
				}
			}
		})
	}
}

func TestOfflineInRun_ChangesOnlyTheNamedOlderRun(t *testing.T) {
	const older, newer = "flow-20260101-100000-aaaa", "flow-20260102-100000-bbbb"
	wantStdout := map[string]string{
		"approve": "approved stage \"impl\": ready to run\n",
		"retry":   "stage \"impl\" retried: run 'afm run' to restart\n",
		"revise":  "feedback saved for stage \"impl\" -- orchestrator will re-plan\n",
	}
	for _, c := range runIDCases() {
		t.Run(c.title(), func(t *testing.T) {
			chdirTemp(t)
			olderDir := writeRunIDRun(t, older, c.from)
			newerDir := writeRunIDRun(t, newer, c.from)
			olderBefore, newerBefore := runFiles(t, olderDir), runFiles(t, newerDir)

			code, stdout, stderr := runAFM(t, c.stdin, c.args("--run-id", older)...)

			if code != 0 || stdout != wantStdout[c.name] {
				t.Fatalf("code = %d, stdout = %q, stderr = %s", code, stdout, stderr)
			}
			requireOneTransition(t, olderDir, olderBefore, c)
			requireRunUntouched(t, newerDir, newerBefore)
		})
	}
}

// The test holds the lock as afm run would. An unreadable journal still counts as active while locked.
func TestOffline_RunHeldByAnotherProcess(t *testing.T) {
	const run = "flow-20260101-100000-aaaa"
	for _, c := range runIDCases() {
		t.Run(c.title()+" named", func(t *testing.T) {
			chdirTemp(t)
			dir := writeRunIDRun(t, run, c.from)
			holder, err := implstate.TryLockRun(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Close()
			before := runFiles(t, dir)

			code, stdout, stderr := runAFMInChild(t, c.stdin, c.args("--run-id", run)...)

			if want := c.wantActive(run, true); code != 1 || stdout != "" || stderr != want {
				t.Fatalf("code = %d, stdout = %q, stderr = %q, want %q", code, stdout, stderr, want)
			}
			requireRunUntouched(t, dir, before)
		})
		for mode, extra := range map[string][]string{"by stage": nil, "named": {"--run-id", run}} {
			t.Run(c.title()+" unreadable "+mode, func(t *testing.T) {
				chdirTemp(t)
				dir := writeRunIDRun(t, run, c.from, unknownSchemaLine)
				lock, err := implstate.TryLockRun(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer lock.Close()
				before := runFiles(t, dir)

				code, stdout, stderr := runAFMInChild(t, c.stdin, c.args(extra...)...)

				if want := c.wantActive(run, mode == "named"); code != 1 || stdout != "" || stderr != want {
					t.Fatalf("code = %d, stdout = %q, stderr = %q, want %q", code, stdout, stderr, want)
				}
				requireRunUntouched(t, dir, before)
			})
		}
	}
}

// Unknown schema in the newer run: no fallback to the older one by stage alone.
func TestOffline_UnknownSchemaInTheNewerRun(t *testing.T) {
	const older, newer = "flow-20260101-100000-aaaa", "flow-20260102-100000-bbbb"
	for _, c := range runIDCases() {
		t.Run(c.title(), func(t *testing.T) {
			chdirTemp(t)
			olderDir := writeRunIDRun(t, older, c.from)
			newerDir := writeRunIDRun(t, newer, c.from, unknownSchemaLine)
			olderBefore, newerBefore := runFiles(t, olderDir), runFiles(t, newerDir)

			code, stdout, stderr := runAFM(t, c.stdin, c.args()...)

			wantStart := `Error: cannot tell which run holds stage "impl": run ` + newer + " cannot be read ("
			wantEnd := "), and afm does not fall back to another run, so it changed nothing. To change another run, " +
				"name it (the run IDs are the directory names in " + filepath.Join(runIDTestDir, ".afm", "runs") + "):\n" +
				"  " + c.wantRepeat(runIDPlaceholder) + "\n" + c.wantNote
			if code != 1 || stdout != "" || !strings.HasPrefix(stderr, wantStart) || !strings.HasSuffix(stderr, wantEnd) ||
				!strings.Contains(stderr, "schema_version=99") {
				t.Fatalf("code = %d, stdout = %q, stderr:\n%s\nwant code 1, no stdout, stderr:\n%s…%s", code, stdout, stderr, wantStart, wantEnd)
			}
			requireRunUntouched(t, olderDir, olderBefore)
			requireRunUntouched(t, newerDir, newerBefore)

			code, stdout, stderr = runAFM(t, c.stdin, c.args("--run-id", newer)...)
			if code != 1 || stdout != "" || !strings.HasPrefix(stderr, "Error: run "+newer+": ") {
				t.Fatalf("named unreadable run: code = %d, stdout = %q, stderr = %s", code, stdout, stderr)
			}
			requireRunUntouched(t, newerDir, newerBefore)
			requireRunUntouched(t, olderDir, olderBefore)

			code, _, stderr = runAFM(t, c.stdin, c.args("--run-id", older)...)
			if code != 0 {
				t.Fatalf("named older run: code = %d, stderr = %s", code, stderr)
			}
			requireOneTransition(t, olderDir, olderBefore, c)
			requireRunUntouched(t, newerDir, newerBefore)
		})
	}
}

func TestOfflineInRun_EmptyRunIDDoesNotFallBackToTheStage(t *testing.T) {
	for _, c := range runIDCases() {
		t.Run(c.title(), func(t *testing.T) {
			chdirTemp(t)
			dir := writeRunIDRun(t, "flow-20260101-100000-aaaa", c.from)
			before := runFiles(t, dir)

			code, stdout, stderr := runAFM(t, c.stdin, c.args("--run-id=")...)

			if code != 1 || stdout != "" || !strings.HasPrefix(stderr, `Error: invalid run ID ""`) {
				t.Fatalf("code = %d, stdout = %q, stderr = %s", code, stdout, stderr)
			}
			requireRunUntouched(t, dir, before)
		})
	}
}

// Opening the named run to look for the stage may leave its lock file.
func TestOfflineInRun_RunWithoutTheStageKeepsItsJournalAndStageFiles(t *testing.T) {
	const holder, named = "flow-20260101-100000-aaaa", "other-20260102-100000-bbbb"
	for _, c := range runIDCases() {
		t.Run(c.title(), func(t *testing.T) {
			chdirTemp(t)
			holderDir := writeRunIDRun(t, holder, c.from)
			namedDir := filepath.Join(runIDTestDir, ".afm", "runs", named)
			if err := os.MkdirAll(filepath.Join(namedDir, "review"), 0o755); err != nil {
				t.Fatal(err)
			}
			journal := `{"seq":1,"time":"2026-01-02T10:00:00Z","stage_id":"review","from":"pending","to":"` +
				string(c.from) + `","event":"fixture"}` + "\n"
			if err := os.WriteFile(filepath.Join(namedDir, "events.jsonl"), []byte(journal), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(namedDir, "review", "plan.md"), []byte("plan of review"), 0o644); err != nil {
				t.Fatal(err)
			}
			holderBefore, namedBefore := runFiles(t, holderDir), runFiles(t, namedDir)

			code, stdout, stderr := runAFM(t, c.stdin, c.args("--run-id", named)...)

			if code != 1 || stdout != "" || !strings.Contains(stderr, `does not contain stage "impl"`) {
				t.Fatalf("code = %d, stdout = %q, stderr = %s", code, stdout, stderr)
			}
			namedAfter := runFiles(t, namedDir)
			delete(namedAfter, ".lock")
			if !maps.EqualFunc(namedAfter, namedBefore, bytes.Equal) {
				t.Fatalf("files of the named run: %q, want %q and at most a lock file", slices.Sorted(maps.Keys(namedAfter)),
					slices.Sorted(maps.Keys(namedBefore)))
			}
			requireRunUntouched(t, holderDir, holderBefore)
		})
	}
}

func TestOffline_RefusalsPrintNoUsageText(t *testing.T) {
	const run = "flow-20260101-100000-aaaa"
	c := runIDCases()[0]
	for name, tc := range map[string]struct {
		status    state.StageStatus
		hold      bool
		extra     []string
		wantInErr string
	}{
		"wrong status":       {status: state.StatusRunning, wantInErr: `stage "impl" is running`},
		"invalid run ID":     {status: c.from, extra: []string{"--run-id", "nope"}, wantInErr: `invalid run ID "nope"`},
		"active, no run ID":  {status: c.from, hold: true, wantInErr: "name it with --run-id"},
		"active, named run":  {status: c.from, hold: true, extra: []string{"--run-id", run}, wantInErr: "stop `afm run` first"},
		"no run for a stage": {status: c.from, extra: nil, wantInErr: `no active run found for stage "missing"`},
	} {
		t.Run(name, func(t *testing.T) {
			chdirTemp(t)
			dir := writeRunIDRun(t, run, tc.status)
			if tc.hold {
				holder, err := implstate.TryLockRun(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer holder.Close()
			}
			args := c.args(tc.extra...)
			if name == "no run for a stage" {
				args[len(args)-1] = "missing"
			}

			code, _, stderr := runAFMInChild(t, "", args...)

			if code != 1 || !strings.Contains(stderr, tc.wantInErr) || strings.Contains(stderr, "Usage:") {
				t.Fatalf("code = %d, stderr = %s", code, stderr)
			}
			if tc.hold && name == "active, named run" && strings.Contains(stderr, "name it with --run-id") {
				t.Errorf("--run-id was given, the hint is superfluous: %s", stderr)
			}
		})
	}
}

// An ID with a space put in place of <run-id> stays one argument.
func TestOffline_ActiveHintTakesRunIDWithSpace(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell")
	}
	const (
		held  = "flow-20260101-100000-aaaa"
		other = "team blue-20260101-100000-bbbb"
	)
	chdirTemp(t)
	dir := writeRunIDRun(t, held, state.StatusAwaitingApproval, unknownSchemaLine)
	lock, err := implstate.TryLockRun(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()

	_, _, stderr := runAFMInChild(t, "", "--dir", runIDTestDir, "approve", offlineStage)

	var repeat string
	for line := range strings.Lines(stderr) {
		if strings.HasPrefix(line, "  afm approve ") {
			repeat = strings.TrimSpace(line)
		}
	}
	if repeat == "" {
		t.Fatalf("no repeat command in:\n%s", stderr)
	}
	filled := strings.Replace(repeat, "<run-id>", other, 1)
	out, err := exec.Command(sh, "-c", "printf '%s\\n' "+strings.TrimPrefix(filled, "afm ")).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"approve", "--dir=" + runIDTestDir, "--run-id=" + other, offlineStage}
	if got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"); !slices.Equal(got, want) {
		t.Fatalf("the shell reads %q as %q, want %q", filled, got, want)
	}
}
