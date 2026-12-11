package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	implstate "github.com/akopichin/afm-engine/engine/inspection/state"
	"github.com/akopichin/afm-engine/host"
	"github.com/akopichin/afm/contracts/accounting"
	"github.com/akopichin/afm/contracts/state"
)

// captureStream redirects *streamVar (os.Stdout or os.Stderr) for the duration of fn and returns everything
// written to it. For capturing both streams at once, see captureOutput below.
func captureStream(t *testing.T, streamVar **os.File, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := *streamVar
	*streamVar = w
	defer func() { *streamVar = orig }()

	fn()

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// captureStdout redirects os.Stdout for the duration of fn and returns everything written to it.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	return captureStream(t, &os.Stdout, fn)
}

// captureStderr redirects os.Stderr for the duration of fn and returns everything written to it.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	return captureStream(t, &os.Stderr, fn)
}

// writeEventsLog writes authoritative stage transitions, including multiple transitions per stage.
func writeEventsLog(t *testing.T, runDir string, transitions []state.Transition) {
	t.Helper()
	if err := os.MkdirAll(runDir, 0755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	for _, tr := range transitions {
		data, err := json.Marshal(tr)
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(data)
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(runDir, "events.jsonl"), buf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckReadsStatusFromLogNotSnapshot(t *testing.T) {
	chdirTemp(t)

	runDir := filepath.Join(".afm", "runs", "flow-20260101-120000")
	writeEventsLog(t, runDir, []state.Transition{
		{Seq: 1, Time: time.Now(), StageID: cmdInit, From: state.StatusPending, To: state.StatusRunning, Event: "start"},
		{Seq: 2, Time: time.Now(), StageID: cmdInit, From: state.StatusRunning, To: state.StatusDone, Event: "finish"},
	})

	staleSnapshot := state.RunState{Stages: map[string]state.StageState{
		cmdInit: {Status: state.StatusFailed, UpdatedAt: time.Now()},
	}}
	data, err := json.Marshal(staleSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "state.json"), data, 0644); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() {
		cmd := newCheckCmd()
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})

	if !strings.Contains(out, cmdInit) {
		t.Errorf("output should mention stage %q, got:\n%s", cmdInit, out)
	}
	if !strings.Contains(out, string(state.StatusDone)) {
		t.Errorf("output should show status %q from the log, got:\n%s", state.StatusDone, out)
	}
	if strings.Contains(out, string(state.StatusFailed)) {
		t.Errorf("output should NOT reflect the stale state.json snapshot (%q), got:\n%s", state.StatusFailed, out)
	}
}

func TestCheckDoesNotBlockOnActiveRunLock(t *testing.T) {
	chdirTemp(t)

	runDir := makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusRunning)

	lock, err := implstate.TryLockRun(runDir)
	if err != nil {
		t.Fatalf("TryLockRun: %v", err)
	}
	defer lock.Close()

	out := captureStdout(t, func() {
		cmd := newCheckCmd()
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check must not block or fail while the run is locked: %v", err)
		}
	})

	if !strings.Contains(out, string(state.StatusRunning)) {
		t.Errorf("expected status %q in output, got:\n%s", state.StatusRunning, out)
	}
}

// TestCheckNoRuns verifies the error path when no run directories exist.
func TestCheckNoRuns(t *testing.T) {
	chdirTemp(t)

	if err := os.MkdirAll(filepath.Join(".afm", "runs"), 0755); err != nil {
		t.Fatal(err)
	}

	cmd := newCheckCmd()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true

	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error when no runs exist")
	}
}

func TestLastLogAction_OnlyPlanning(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "planning.log"), []byte("line one\nplanning last line"), 0644); err != nil {
		t.Fatal(err)
	}
	got := lastLogAction(dir)
	if got != "planning last line" {
		t.Errorf("got %q, want %q", got, "planning last line")
	}
}

func TestLastLogAction_ImplementationBeatsPlanning(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "planning.log"), []byte("planning last line"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "implementation.log"), []byte("implementation last line"), 0644); err != nil {
		t.Fatal(err)
	}
	got := lastLogAction(dir)
	if got != "implementation last line" {
		t.Errorf("got %q, want %q — later phase must win", got, "implementation last line")
	}
}

func TestLastLogAction_ReviewOnly(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "review.log"), []byte("review last line"), 0644); err != nil {
		t.Fatal(err)
	}
	got := lastLogAction(dir)
	if got != "review last line" {
		t.Errorf("got %q, want %q — review.log was not covered before this fix", got, "review last line")
	}
}

// writeUsageLog writes usage.jsonl fixtures for read-only accounting checks.
func writeUsageLog(t *testing.T, runDir string, recs []accounting.UsageRecord) {
	t.Helper()
	if err := os.MkdirAll(runDir, 0755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	for _, rec := range recs {
		data, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(data)
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(runDir, "usage.jsonl"), buf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckShowsCostColumnsAndTotal(t *testing.T) {
	chdirTemp(t)
	// Деньги показываются только при show_money (дефолт — скрыто); эта проверка
	// именно про денежные колонки, поэтому явно включаем флаг.
	t.Setenv("AFM_ACCOUNTING_SHOW_MONEY", "1")

	runDir := makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusDone)
	writeUsageLog(t, runDir, []accounting.UsageRecord{
		{
			RecordVersion: 1,
			StageID:       cmdInit,
			Phase:         "implementation",
			Model:         "claude-sonnet-4-5",
			Metered:       true,
			Priced:        true,
			Tokens: accounting.Tokens{
				UncachedInput: 10_000,
				CacheRead:     47_600,
				CacheWrite5m:  18_600,
				Output:        9_300,
			},
			EstimatedCostUSD: 1.2345,
		},
	})

	out := captureStdout(t, func() {
		cmd := newCheckCmd()
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})

	if !strings.Contains(out, "EST. COST") {
		t.Errorf("expected an EST. COST column header, got:\n%s", out)
	}
	if !strings.Contains(out, "$1.2345") {
		t.Errorf("expected the stage row to show the priced cost $1.2345, got:\n%s", out)
	}
	if !strings.Contains(out, "TOTAL") {
		t.Errorf("expected a TOTAL summary line, got:\n%s", out)
	}
	if strings.Contains(out, "$0.00") {
		t.Errorf("must never render a bogus $0.00, got:\n%s", out)
	}
}

func TestCheck_ShowMoneyOffKeepsTokensDropsCost(t *testing.T) {
	chdirTemp(t)

	runDir := makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusDone)
	writeUsageLog(t, runDir, []accounting.UsageRecord{
		{
			RecordVersion: 1, StageID: cmdInit, Phase: "implementation", Model: "claude-sonnet-4-5",
			Metered: true, Priced: true,
			Tokens:           accounting.Tokens{UncachedInput: 10_000, CacheRead: 47_600, CacheWrite5m: 18_600, Output: 9_300},
			EstimatedCostUSD: 1.2345,
		},
	})

	out := captureStdout(t, func() {
		cmd := newCheckCmd()
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})

	if !strings.Contains(out, "TOKENS") {
		t.Errorf("show_money off: expected a TOKENS column, got:\n%s", out)
	}
	if !strings.Contains(out, "TOTAL") {
		t.Errorf("show_money off: expected a TOTAL token line, got:\n%s", out)
	}
	for _, banned := range []string{"EST. COST", "$1.2345", "$"} {
		if strings.Contains(out, banned) {
			t.Errorf("show_money off: stdout must not contain %q, got:\n%s", banned, out)
		}
	}
}

func TestCheckWithoutUsageDataRendersCleanly(t *testing.T) {
	chdirTemp(t)

	makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusDone)

	out := captureStdout(t, func() {
		cmd := newCheckCmd()
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})

	if strings.Contains(out, "EST. COST") {
		t.Errorf("no usage.jsonl: cost columns should be omitted entirely, got:\n%s", out)
	}
	if strings.Contains(out, "$0.00") {
		t.Errorf("no usage.jsonl: must never render a bogus $0.00, got:\n%s", out)
	}
	if !strings.Contains(out, "No usage data") {
		t.Errorf("no usage.jsonl: expected a clean \"No usage data\" note, got:\n%s", out)
	}
	if !strings.Contains(out, cmdInit) {
		t.Errorf("the stage table itself must still render, got:\n%s", out)
	}
}

func TestCheck_AccountingDisabledHidesCost(t *testing.T) {
	chdirTemp(t)
	t.Setenv("AFM_ACCOUNTING", "0")

	runDir := makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusDone)
	writeUsageLog(t, runDir, []accounting.UsageRecord{
		{
			RecordVersion: 1, StageID: cmdInit, Phase: "implementation", Model: "claude-sonnet-4-5",
			Metered: true, Priced: true,
			Tokens:           accounting.Tokens{UncachedInput: 10_000, Output: 9_300},
			EstimatedCostUSD: 1.2345,
		},
	})

	stdout, stderr := captureOutput(t, func() {
		cmd := newCheckCmd()
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})

	for _, banned := range []string{"EST. COST", "$1.2345", "TOTAL", "No usage data"} {
		if strings.Contains(stdout, banned) {
			t.Errorf("accounting disabled: stdout must not contain %q, got:\n%s", banned, stdout)
		}
	}
	if !strings.Contains(stdout, cmdInit) {
		t.Errorf("accounting disabled: the stage table must still render, got:\n%s", stdout)
	}
	if stderr != "" {
		t.Errorf("accounting disabled: expected empty stderr, got:\n%s", stderr)
	}
}

// captureOutput captures stdout and stderr separately; check writes directly to process streams.
func captureOutput(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origOut, origErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	defer func() { os.Stdout, os.Stderr = origOut, origErr }()

	fn()

	if err := outW.Close(); err != nil {
		t.Fatal(err)
	}
	if err := errW.Close(); err != nil {
		t.Fatal(err)
	}
	var outBuf, errBuf bytes.Buffer
	if _, err := io.Copy(&outBuf, outR); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(&errBuf, errR); err != nil {
		t.Fatal(err)
	}
	return outBuf.String(), errBuf.String()
}

func TestCheck_LoadErrorMatrix(t *testing.T) {
	exitCodeOf := func(t *testing.T, err error) int {
		t.Helper()
		if err == nil {
			return 0
		}
		var exitErr *host.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.Code
		}
		t.Fatalf("expected either nil or *ExitError, got %v (%T)", err, err)
		return -1
	}

	t.Run("missing usage.jsonl", func(t *testing.T) {
		chdirTemp(t)
		makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusDone)

		var runErr error
		stdout, stderr := captureOutput(t, func() {
			cmd := newCheckCmd()
			cmd.SilenceErrors = true
			cmd.SilenceUsage = true
			runErr = cmd.Execute()
		})

		if exitCodeOf(t, runErr) != 0 {
			t.Errorf("missing usage.jsonl: exit code = %d, want 0", exitCodeOf(t, runErr))
		}
		if !strings.Contains(stdout, "No usage data") {
			t.Errorf("missing usage.jsonl: expected stdout \"No usage data\", got:\n%s", stdout)
		}
		if stderr != "" {
			t.Errorf("missing usage.jsonl: expected empty stderr, got:\n%s", stderr)
		}
	})

	t.Run("corrupt usage.jsonl", func(t *testing.T) {
		chdirTemp(t)
		runDir := makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusDone)
		if err := os.WriteFile(filepath.Join(runDir, "usage.jsonl"), []byte("not valid json\n"), 0644); err != nil {
			t.Fatal(err)
		}

		var runErr error
		stdout, stderr := captureOutput(t, func() {
			cmd := newCheckCmd()
			cmd.SilenceErrors = true
			cmd.SilenceUsage = true
			runErr = cmd.Execute()
		})

		if exitCodeOf(t, runErr) != 3 {
			t.Errorf("corrupt usage.jsonl: exit code = %d, want 3", exitCodeOf(t, runErr))
		}
		if !strings.Contains(stdout, cmdInit) {
			t.Errorf("corrupt usage.jsonl: expected the stage table to still render on stdout, got:\n%s", stdout)
		}
		if strings.Contains(stdout, "EST. COST") {
			t.Errorf("corrupt usage.jsonl: no cost columns should render, got:\n%s", stdout)
		}
		if !strings.Contains(stderr, "corrupt") {
			t.Errorf("corrupt usage.jsonl: expected stderr to mention \"corrupt\", got:\n%s", stderr)
		}
	})

	t.Run("other read error", func(t *testing.T) {
		chdirTemp(t)
		runDir := makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusDone)
		// usage.jsonl as a DIRECTORY is a portable way to force a read error (EISDIR) without chmod, which is
		// unstable across users/CI (e.g. root always bypasses permission bits).
		if err := os.MkdirAll(filepath.Join(runDir, "usage.jsonl"), 0755); err != nil {
			t.Fatal(err)
		}

		var runErr error
		stdout, stderr := captureOutput(t, func() {
			cmd := newCheckCmd()
			cmd.SilenceErrors = true
			cmd.SilenceUsage = true
			runErr = cmd.Execute()
		})

		if exitCodeOf(t, runErr) != 3 {
			t.Errorf("other read error: exit code = %d, want 3", exitCodeOf(t, runErr))
		}
		if !strings.Contains(stdout, cmdInit) {
			t.Errorf("other read error: expected the stage table to still render on stdout, got:\n%s", stdout)
		}
		if strings.Contains(stderr, "corrupt") {
			t.Errorf("other read error: stderr must never say \"corrupt\" for a non-parse failure, got:\n%s", stderr)
		}
		if !strings.Contains(stderr, "cannot read") {
			t.Errorf("other read error: expected stderr to mention \"cannot read\", got:\n%s", stderr)
		}
	})

	t.Run("normal", func(t *testing.T) {
		chdirTemp(t)
		runDir := makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusDone)
		writeUsageLog(t, runDir, []accounting.UsageRecord{
			{
				RecordVersion: 1, StageID: cmdInit, Phase: "implementation", Model: "claude-sonnet-4-5",
				Metered: true, Priced: true,
				Tokens:           accounting.Tokens{UncachedInput: 1000, Output: 200},
				EstimatedCostUSD: 0.05,
			},
		})

		var runErr error
		stdout, stderr := captureOutput(t, func() {
			cmd := newCheckCmd()
			cmd.SilenceErrors = true
			cmd.SilenceUsage = true
			runErr = cmd.Execute()
		})

		if exitCodeOf(t, runErr) != 0 {
			t.Errorf("normal: exit code = %d, want 0", exitCodeOf(t, runErr))
		}
		if !strings.Contains(stdout, "TOTAL") {
			t.Errorf("normal: expected a TOTAL line on stdout, got:\n%s", stdout)
		}
		if stderr != "" {
			t.Errorf("normal: expected empty stderr, got:\n%s", stderr)
		}
	})
}

func TestCoverageNote_SumsCountNotGroups(t *testing.T) {
	led := &accounting.Ledger{}
	rec := accounting.UsageRecord{
		StageID: "docs", Phase: "implementation",
		Metered: true, Priced: false, Channel: "claude-cli", Model: "some-unknown-model",
	}
	led.Add(rec)
	led.Add(rec)

	got := coverageNote(led)
	if got != "2 unpriced" {
		t.Errorf("coverageNote = %q, want %q", got, "2 unpriced")
	}
}

func TestStatusColor_PausedGetsItsOwnColor(t *testing.T) {
	// paused needs a human decision (Continue), same class as awaiting_approval — it must not fall into the
	// same colorGray bucket as genuinely inert statuses like pending/ready.
	if got := statusColor(state.StatusPaused); got == colorGray {
		t.Error("statusColor(paused) = colorGray, want a distinct attention color")
	}
}

// A stage waiting for a provider usage limit is yellow, and LAST ACTION names the provider and until when (UTC).
func TestCheck_AwaitingQuotaIsYellowAndNamesProviderAndUntil(t *testing.T) {
	chdirTemp(t)
	until := time.Date(2026, 10, 23, 23, 51, 0, 0, time.UTC)
	runDir := filepath.Join(".afm", "runs", "flow-20260101-120000")
	writeEventsLog(t, runDir, []state.Transition{
		{Seq: 1, Time: time.Now(), StageID: cmdInit, From: state.StatusPending, To: state.StatusRunning, Event: "start"},
		{Seq: 2, Time: time.Now(), StageID: cmdInit, From: state.StatusRunning, To: state.StatusAwaitingQuota, Event: "await_quota", Quota: &state.QuotaWait{
			Provider: "claude", Window: "five_hour", Source: state.QuotaSourceStructured, Until: until, Target: "implementation",
		}},
	})

	out := captureStdout(t, func() {
		cmd := newCheckCmd()
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})

	if !strings.Contains(out, colorYellow+"awaiting_quota") {
		t.Errorf("awaiting_quota must be yellow, got:\n%q", out)
	}
	for _, want := range []string{"claude", "five_hour", "2026-10-23 23:51:00 UTC"} {
		if !strings.Contains(out, want) {
			t.Errorf("LAST ACTION must mention %q, got:\n%s", want, out)
		}
	}
}

// A stage paused out of a quota park shows why it is paused instead of the stale agent log line.
func TestCheck_QuotaPausedShowsTheReason(t *testing.T) {
	chdirTemp(t)
	reset := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	runDir := filepath.Join(".afm", "runs", "flow-20260101-120000")
	writeEventsLog(t, runDir, []state.Transition{
		{Seq: 1, Time: time.Now(), StageID: cmdInit, From: state.StatusPending, To: state.StatusRunning, Event: "start"},
		{Seq: 2, Time: time.Now(), StageID: cmdInit, From: state.StatusRunning, To: state.StatusAwaitingQuota, Event: "await_quota", Quota: &state.QuotaWait{
			Provider: "claude", Source: state.QuotaSourceStructured, ResetAt: reset, PauseReason: state.QuotaPauseExceedsMaxWait,
		}},
		{Seq: 3, Time: time.Now(), StageID: cmdInit, From: state.StatusAwaitingQuota, To: state.StatusPaused, Event: "pause"},
	})

	out := captureStdout(t, func() {
		cmd := newCheckCmd()
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})

	if !strings.Contains(out, "2026-10-24 12:00:00 UTC") || !strings.Contains(out, "max_wait") {
		t.Errorf("a quota-paused stage must show the reset time and the reason, got:\n%s", out)
	}
}

// A human Pause of a stage that waits for a limit leaves no pause reason: LAST ACTION must not promise a resume
// at the old until, because only Continue probes now.
func TestCheck_ManualPauseOfQuotaWaitDoesNotPromiseResumeAtUntil(t *testing.T) {
	chdirTemp(t)
	runDir := filepath.Join(".afm", "runs", "flow-20260101-120000")
	writeEventsLog(t, runDir, []state.Transition{
		{Seq: 1, Time: time.Now(), StageID: cmdInit, From: state.StatusPending, To: state.StatusRunning, Event: "start"},
		{Seq: 2, Time: time.Now(), StageID: cmdInit, From: state.StatusRunning, To: state.StatusAwaitingQuota, Event: "await_quota", Quota: &state.QuotaWait{
			Provider: "claude", Window: "five_hour", Source: state.QuotaSourceStructured, Until: time.Date(2026, 10, 23, 23, 51, 0, 0, time.UTC),
		}},
		{Seq: 3, Time: time.Now(), StageID: cmdInit, From: state.StatusAwaitingQuota, To: state.StatusPaused, Event: "pause"},
	})

	out := captureStdout(t, func() {
		cmd := newCheckCmd()
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})

	if !strings.Contains(out, "Usage limit (claude, five_hour): paused while waiting; Continue probes now") {
		t.Errorf("a manually paused quota wait must say Continue probes now, got:\n%s", out)
	}
	if strings.Contains(out, "waiting until") {
		t.Errorf("a paused stage must not claim to wait until the old time, got:\n%s", out)
	}
}

// An ordinary pause (not out of a quota park) keeps the normal LAST ACTION even though the stage still carries
// its earlier quota series.
func TestCheck_OrdinaryPauseIgnoresCarriedQuota(t *testing.T) {
	chdirTemp(t)
	runDir := filepath.Join(".afm", "runs", "flow-20260101-120000")
	writeEventsLog(t, runDir, []state.Transition{
		{Seq: 1, Time: time.Now(), StageID: cmdInit, From: state.StatusPending, To: state.StatusRunning, Event: "start"},
		{Seq: 2, Time: time.Now(), StageID: cmdInit, From: state.StatusRunning, To: state.StatusAwaitingQuota, Event: "await_quota", Quota: &state.QuotaWait{
			Provider: "claude", Source: state.QuotaSourceStructured, Until: time.Date(2026, 10, 23, 23, 51, 0, 0, time.UTC),
		}},
		{Seq: 3, Time: time.Now(), StageID: cmdInit, From: state.StatusAwaitingQuota, To: state.StatusRunning, Event: "quota_reset"},
		{Seq: 4, Time: time.Now(), StageID: cmdInit, From: state.StatusRunning, To: state.StatusPaused, Event: "pause"},
	})

	out := captureStdout(t, func() {
		cmd := newCheckCmd()
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})

	if strings.Contains(out, "Usage limit") {
		t.Errorf("a stage paused from running must not show the old usage limit, got:\n%s", out)
	}
}

// A run that declared no budget has no Budgets section; the table is unchanged.
func TestCheck_NoBudgetsNoSection(t *testing.T) {
	chdirTemp(t)
	makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusDone)
	out := captureStdout(t, func() {
		cmd := newCheckCmd()
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		if err := cmd.Execute(); err != nil {
			t.Fatalf("check: %v", err)
		}
	})
	if strings.Contains(out, "Budgets") {
		t.Errorf("a run without budgets printed a Budgets section:\n%s", out)
	}
}

// An unreadable budget journal is one note; the command and its exit code are unaffected, with accounting
// display off as well.
func TestCheck_BudgetReadFailureIsOneNote(t *testing.T) {
	chdirTemp(t)
	t.Setenv("AFM_ACCOUNTING", "0")
	runDir := makeRunState(t, "flow-20260101-120000", cmdInit, state.StatusDone)
	if err := os.WriteFile(filepath.Join(runDir, "usage.jsonl"), []byte("not json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var runErr error
	stdout, _ := captureOutput(t, func() {
		cmd := newCheckCmd()
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		runErr = cmd.Execute()
	})
	if runErr != nil {
		t.Fatalf("check failed on an unreadable budget journal: %v", runErr)
	}
	if got := strings.Count(stdout, "Budgets: unavailable"); got != 1 {
		t.Errorf("%d budget notes, want 1:\n%s", got, stdout)
	}
	if !strings.Contains(stdout, cmdInit) {
		t.Errorf("the stage table disappeared:\n%s", stdout)
	}
}

func TestLastLogAction_TruncatesByRunes(t *testing.T) {
	dir := t.TempDir()
	line := strings.Repeat("ж", 100)
	if err := os.WriteFile(filepath.Join(dir, "planning.log"), []byte("first\n"+line+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	got := lastLogAction(dir)
	if want := strings.Repeat("ж", 60) + "..."; got != want {
		t.Errorf("got %q, want 60 whole runes and an ellipsis", got)
	}
}

// A long log is read from its end: the window may begin inside a rune, and the last line is still whole.
func TestLastLogAction_ReadsOnlyTheTailOfALongLog(t *testing.T) {
	dir := t.TempDir()
	filler := strings.Repeat("жж жж жж\n", lastLogBlockBytes) // far more than the tail window, odd rune offsets
	if err := os.WriteFile(filepath.Join(dir, "implementation.log"), []byte(filler+"готово"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := lastLogAction(dir); got != "готово" {
		t.Errorf("got %q, want the last line", got)
	}
}

func TestLastLogAction_BlankLatestLogFallsBackToTheEarlierOne(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "planning.log"), []byte("planned"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "implementation.log"), []byte(" \n\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := lastLogAction(dir); got != "planned" {
		t.Errorf("got %q, want the earlier log's line", got)
	}
}

// A last line longer than the block read from the end still shows its beginning, not a slice of its middle.
func TestLastLogAction_LongLastLineShowsItsBeginning(t *testing.T) {
	dir := t.TempDir()
	body := "earlier\nACTION: " + strings.Repeat("ж", 3*lastLogBlockBytes) + "\n\n"
	if err := os.WriteFile(filepath.Join(dir, "implementation.log"), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	got := lastLogAction(dir)
	if want := "ACTION: " + strings.Repeat("ж", 52) + "..."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
