package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	implstate "github.com/akopichin/afm-engine/testkit/state"
	"github.com/akopichin/afm/contracts/state"
)

// Офлайн approve/retry/revise с --run-id и без него, через runMain: какой запуск меняется, какие байты остаются,
// что печатается, когда стадия не называет один запуск. Каталог afm — "proj" внутри рабочего каталога теста, его
// передаёт --dir: команда повтора, потерявшая --dir, не найдёт запусков.

const (
	runIDTestDir      = "proj"
	unknownSchemaLine = `{"seq":2,"time":"2026-01-02T10:00:01Z","kind":"task_created","schema_version":99}`
	runIDFeedback     = "it's wrong"
)

// runIDCase is one offline command: its flags before the stage, its stdin, and the transition it appends.
type runIDCase struct {
	name      string
	flags     []string
	stdin     string
	from      state.StageStatus
	wantTo    state.StageStatus
	wantEvent string
	// wantFlags are the flags the printed repeat command gives between --dir and --run-id, wantNote its last line.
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

// args is the command line of the case for the stage alone, with extra flags before the stage.
func (c runIDCase) args(extra ...string) []string {
	args := append([]string{"--dir", runIDTestDir, c.name}, c.flags...)
	return append(append(args, extra...), offlineStage)
}

// wantRepeat is the repeat command the case must print for runID, written out independently of the product.
func (c runIDCase) wantRepeat(runID string) string {
	return "afm " + c.name + " --dir=" + runIDTestDir + c.wantFlags + " --run-id=" + runID + " " + offlineStage
}

// writeRunIDRun writes the run id of the afm directory runIDTestDir: a journal that puts the stage into status,
// followed by the extra lines, and the stage's plan.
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

// runFiles reads every file of a run: the journal, the lock, the snapshot and the stage files.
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

// requireRunUntouched fails when anything in the run was written, created or removed.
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

// requireOneTransition checks that the command appended exactly its transition to the journal and, for revise,
// saved the feedback in this run.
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

// runAFM runs the afm command line with stdin and returns its exit code and output. The afm directory it sets with
// --dir is a global of the package: later tests must not inherit it.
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

// shellArgs lets sh parse a printed afm command line and returns the arguments it gives afm.
func shellArgs(t *testing.T, line string) []string {
	t.Helper()
	out, err := exec.Command("sh", "-c", `afm() { printf '%s\0' "$@"; }; `+line).Output()
	if err != nil {
		t.Fatalf("sh cannot run %q: %v", line, err)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

// Runs of two flows hold the stage. The stage alone changes nothing and prints a ready command for each run; the
// command for the older run changes that run alone.
func TestOfflineByStage_SharedStageOfTwoFlowsPrintsACommandPerRun(t *testing.T) {
	const older, newer = "zeta-20260101-100000-aaaa", "alpha-20260102-100000-bbbb"
	for _, c := range runIDCases() {
		t.Run(c.title(), func(t *testing.T) {
			chdirTemp(t)
			olderDir := writeRunIDRun(t, older, c.from)
			newerDir := writeRunIDRun(t, newer, c.from)
			olderBefore, newerBefore := runFiles(t, olderDir), runFiles(t, newerDir)

			code, stdout, stderr := runAFM(t, c.stdin, c.args()...)

			want := `Error: stage "impl" is in more than one run (runs of different flows, or runs of one flow ` +
				"started in the same second), so afm changed nothing. Repeat the command with the run you mean:\n" +
				"  " + c.wantRepeat(newer) + "\n" +
				"  " + c.wantRepeat(older) + "\n" + c.wantNote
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

// Two runs of one flow hold the stage: the stage alone means the newer one, --run-id changes the older one alone.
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

// Another process holds the run: named by --run-id, it is active and keeps its bytes. A run whose journal this build
// cannot read is active as well while its lock is held, by the stage alone and by --run-id.
func TestOffline_RunHeldByAnotherProcess(t *testing.T) {
	const run = "flow-20260101-100000-aaaa"
	for _, c := range runIDCases() {
		wantErr := "Error: run is active — " + c.name + " via the dashboard, or stop `afm run` first\n"
		t.Run(c.title()+" named", func(t *testing.T) {
			chdirTemp(t)
			dir := writeRunIDRun(t, run, c.from)
			holder, err := implstate.Open(dir, []string{offlineStage})
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Close()
			before := runFiles(t, dir)

			code, stdout, stderr := runAFM(t, c.stdin, c.args("--run-id", run)...)

			if code != 1 || stdout != "" || !strings.HasPrefix(stderr, wantErr) {
				t.Fatalf("code = %d, stdout = %q, stderr = %s", code, stdout, stderr)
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

				code, stdout, stderr := runAFM(t, c.stdin, c.args(extra...)...)

				if code != 1 || stdout != "" || !strings.HasPrefix(stderr, wantErr) {
					t.Fatalf("code = %d, stdout = %q, stderr = %s", code, stdout, stderr)
				}
				requireRunUntouched(t, dir, before)
			})
		}
	}
}

// The newer run of the flow holds a record of an unknown schema. The stage alone does not fall back to the older run
// and says how to name a run; --run-id changes the older run, and naming the unreadable run writes nothing into it.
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
			wantEnd := "), and afm does not fall back to an older run, so it changed nothing. To change another run, " +
				"name it (the run IDs are the directory names in " + filepath.Join(runIDTestDir, ".afm", "runs") + "):\n" +
				"  " + c.wantRepeat("<run-id>") + "\n" + c.wantNote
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

// An empty --run-id is an invalid run ID, not the stage alone: the only run that holds the stage keeps its bytes.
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
