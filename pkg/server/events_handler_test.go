package server

import (
	implbus "github.com/akopichin/afm-engine/testkit/orchestrator/bus"
	"github.com/akopichin/afm/contracts/state"

	bus "github.com/akopichin/afm/contracts/events"

	implstagefiles "github.com/akopichin/afm-engine/testkit/orchestrator/stagefiles"

	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	implstate "github.com/akopichin/afm-engine/testkit/state"
	"github.com/akopichin/afm/contracts/mcp"
	"github.com/akopichin/afm/internal/testenv"
)

func TestHandleEvents_ReplaysTransitionsAndNotices(t *testing.T) {
	srv, runDir := setupTestServer(t)

	if err := writableStore(srv).Apply(&state.Transition{
		StageID: testStageID, From: state.StatusAwaitingApproval, To: state.StatusAwaitingUserInput,
		Event: "ask_user",
	}); err != nil {
		t.Fatal(err)
	}

	noticesLine := `{"time":"2026-07-27T10:00:00Z","type":"agent_completed","stage_id":"s1","data":"planning"}` + "\n"
	if err := os.WriteFile(filepath.Join(runDir, "notices.jsonl"), []byte(noticesLine), 0644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/api/events", nil)
	w := httptest.NewRecorder()
	srv.handleEvents(w, req)

	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var events []feedEvent
	if err := json.Unmarshal(w.Body.Bytes(), &events); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	var sawStatusChanged, sawAskUser, sawAgentCompleted bool
	for _, e := range events {
		switch e.Type {
		case "stage_status_changed":
			sawStatusChanged = true
		case "ask_user":
			sawAskUser = true
		case "agent_completed":
			sawAgentCompleted = true
			if e.Data != "planning" {
				t.Errorf("agent_completed Data = %v, want %q", e.Data, "planning")
			}
		default:
		}
	}
	if !sawStatusChanged {
		t.Error("expected at least one stage_status_changed event")
	}
	if !sawAskUser {
		t.Error("expected an ask_user event derived from the ask_user transition")
	}
	if !sawAgentCompleted {
		t.Error("expected an agent_completed event from notices.jsonl")
	}
}

func TestHandleEvents_AcceptedStalemateVerifyResultReplays(t *testing.T) {
	srv, runDir := setupTestServer(t)

	appendVerifyNotice(t, runDir, testStageID, "verify_result", map[string]any{
		"verification_id": "v-1",
		"step":            2,
		"kind":            "agent",
		"command":         "codex",
		"verdict":         "accepted_stalemate",
		"reason":          "accepted after 2 unchanged round(s) (reviewer/author stalemate)",
	})

	req := httptest.NewRequest("GET", "/api/events?stage="+testStageID, nil)
	w := httptest.NewRecorder()
	srv.handleEvents(w, req)
	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var events []feedEvent
	if err := json.Unmarshal(w.Body.Bytes(), &events); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	var found map[string]any
	for _, e := range events {
		if e.Type != "verify_result" {
			continue
		}
		data, ok := e.Data.(map[string]any)
		if ok && data["verdict"] == "accepted_stalemate" {
			found = data
			break
		}
	}
	if found == nil {
		t.Fatal("expected an accepted_stalemate verify_result event to replay through /api/events")
	}
	if found["reason"] != "accepted after 2 unchanged round(s) (reviewer/author stalemate)" {
		t.Errorf("reason did not survive reconstruction: %v", found["reason"])
	}
	if found["command"] != "codex" {
		t.Errorf("command did not survive reconstruction: %v", found["command"])
	}
	if step, ok := found["step"].(float64); !ok || step != 2 {
		t.Errorf("step did not survive reconstruction: %v", found["step"])
	}
}

func TestReconstructNotices_DedupsDialogQuestionAndAnswerByContent(t *testing.T) {
	runDir := t.TempDir()
	lines := []string{
		`{"time":"2026-09-16T10:00:00Z","type":"dialog_question","stage_id":"s1","data":{"phase":"planning","id":"q1","title":"Which approach?"}}`,
		// A restart duplicate.
		`{"time":"2026-09-16T10:00:05Z","type":"dialog_question","stage_id":"s1","data":{"phase":"planning","id":"q1","title":"Which approach?"}}`,
		// Different lines must both survive: dedup is allowlist-gated.
		`{"time":"2026-09-16T10:00:01Z","type":"script_output","stage_id":"s1","data":"line one"}`,
		`{"time":"2026-09-16T10:00:02Z","type":"script_output","stage_id":"s1","data":"line one"}`,
		// A different type and title: its own row.
		`{"time":"2026-09-16T10:00:06Z","type":"dialog_answer","stage_id":"s1","data":{"phase":"planning","id":"q1","title":"Option B"}}`,
	}
	data := ""
	for _, l := range lines {
		data += l + "\n"
	}
	if err := os.WriteFile(filepath.Join(runDir, "notices.jsonl"), []byte(data), 0644); err != nil {
		t.Fatal(err)
	}

	out := reconstructNotices(runDir, "", resolveBuiltinNames)

	var dialogQuestions, dialogAnswers, scriptOutputs int
	for _, e := range out {
		switch e.Type {
		case "dialog_question":
			dialogQuestions++
		case "dialog_answer":
			dialogAnswers++
		case "script_output":
			scriptOutputs++
		default:
		}
	}
	if dialogQuestions != 1 {
		t.Errorf("dialog_question count = %d, want 1 (duplicate must be deduped)", dialogQuestions)
	}
	if dialogAnswers != 1 {
		t.Errorf("dialog_answer count = %d, want 1 (different type+title, must survive)", dialogAnswers)
	}
	if scriptOutputs != 2 {
		t.Errorf("script_output count = %d, want 2 (non-allowlisted type must never be deduped)", scriptOutputs)
	}
}

func TestReconstructNotices_AutoAnsweredDedupOnlyWhenDialog(t *testing.T) {
	runDir := t.TempDir()
	lines := []string{
		// Identical auto-answers collapse to one.
		`{"time":"2026-09-29T10:00:00Z","type":"auto_answered","stage_id":"s1","data":{"phase":"planning","id":"q1","answer":"Option B","from_options":true,"question_title":"Which approach?","dialog":true}}`,
		`{"time":"2026-09-29T10:00:05Z","type":"auto_answered","stage_id":"s1","data":{"phase":"planning","id":"q1","answer":"Option B","from_options":true,"question_title":"Which approach?","dialog":true}}`,
		// Without the dialog marker: both survive.
		`{"time":"2026-09-29T10:00:01Z","type":"auto_answered","stage_id":"s1","data":{"phase":"planning","id":"q2","answer":"⚙️ repairing (attempt 1)","from_options":false}}`,
		`{"time":"2026-09-29T10:00:02Z","type":"auto_answered","stage_id":"s1","data":{"phase":"planning","id":"q2","answer":"⚙️ repairing (attempt 2)","from_options":false}}`,
		// The answer is part of the dedup key.
		`{"time":"2026-09-29T10:00:06Z","type":"auto_answered","stage_id":"s1","data":{"phase":"planning","id":"q1","answer":"Option C","from_options":true,"question_title":"Which approach?","dialog":true}}`,
		// question_title is part of the dedup key.
		`{"time":"2026-09-29T10:00:07Z","type":"auto_answered","stage_id":"s1","data":{"phase":"planning","id":"q3","answer":"Yes","from_options":true,"question_title":"Use Postgres?","dialog":true}}`,
		`{"time":"2026-09-29T10:00:08Z","type":"auto_answered","stage_id":"s1","data":{"phase":"planning","id":"q3","answer":"Yes","from_options":true,"question_title":"Enable cache?","dialog":true}}`,
	}
	data := ""
	for _, l := range lines {
		data += l + "\n"
	}
	if err := os.WriteFile(filepath.Join(runDir, "notices.jsonl"), []byte(data), 0644); err != nil {
		t.Fatal(err)
	}

	out := reconstructNotices(runDir, "", resolveBuiltinNames)

	var navigable, repair int
	for _, e := range out {
		if e.Type != string(bus.EventAutoAnswered) {
			continue
		}
		m, _ := e.Data.(map[string]any)
		if dialog, _ := m["dialog"].(bool); dialog {
			navigable++
		} else {
			repair++
		}
	}
	if navigable != 4 {
		t.Errorf("navigable auto_answered count = %d, want 4 (identical collapse; distinct answer AND distinct question_title survive)", navigable)
	}
	if repair != 2 {
		t.Errorf("repair-progress auto_answered count = %d, want 2 (non-dialog notices must never be deduped)", repair)
	}
}

func TestHandleEvents_EarlyStageQAndASurviveGlobalLimit(t *testing.T) {
	runDir := t.TempDir()

	// Written first, so these are the oldest.
	implstagefiles.AppendNotice(runDir, "early", string(bus.EventDialogQuestion),
		mcp.DialogFeedNotice("planning", "q1", "Which approach?"))
	implstagefiles.AppendNotice(runDir, "early", string(bus.EventAutoAnswered),
		mcp.AutoAnsweredNotice("planning", "q1", "Option B", true, "Which approach?"))

	stageIDs := []string{"early"}
	for i := 0; i < 35; i++ {
		id := "noise" + strconv.Itoa(i)
		stageIDs = append(stageIDs, id)
		writeNotices(t, runDir, id, 300)
	}

	srv := newTestServerForRunDir(t, runDir, stageIDs)
	req := httptest.NewRequest("GET", "/api/events?stage=early", nil)
	rr := httptest.NewRecorder()
	srv.handleEvents(rr, req)

	var got []feedEvent
	mustDecode(t, rr, &got)

	questionIdx, answerIdx := -1, -1
	var questions, answers int
	for i, e := range got {
		if e.StageID != "early" {
			t.Fatalf("stage filter leaked stage %q", e.StageID)
		}
		switch e.Type {
		case string(bus.EventDialogQuestion):
			questions++
			questionIdx = i
		case string(bus.EventAutoAnswered):
			answers++
			answerIdx = i
		default:
		}
	}
	if questions != 1 {
		t.Errorf("dialog_question count = %d, want exactly 1 (survives the global limit, no duplicate)", questions)
	}
	if answers != 1 {
		t.Errorf("navigable auto_answered count = %d, want exactly 1 (survives the global limit, no duplicate)", answers)
	}
	if questionIdx >= 0 && answerIdx >= 0 && questionIdx > answerIdx {
		t.Errorf("question must sort before its answer: questionIdx=%d, answerIdx=%d", questionIdx, answerIdx)
	}
}

func TestHandleEvents_ScriptFailedAndStderrScriptOutputReplay(t *testing.T) {
	runDir := t.TempDir()
	stageID := "build"

	implstagefiles.AppendNotice(runDir, stageID, string(bus.EventScriptFailed), map[string]string{
		"error":       "exit status 1",
		"stderr_tail": "line1\nline2\n",
	})
	implstagefiles.AppendNotice(runDir, stageID, string(bus.EventScriptOutput), map[string]string{
		"hook":   "",
		"line":   "boom",
		"stream": "stderr",
	})

	srv := newTestServerForRunDir(t, runDir, []string{stageID})
	req := httptest.NewRequest("GET", "/api/events?stage="+stageID, nil)
	rr := httptest.NewRecorder()
	srv.handleEvents(rr, req)

	var events []feedEvent
	mustDecode(t, rr, &events)

	var sawScriptFailed, sawStderrScriptOutput bool
	for _, e := range events {
		if e.StageID != stageID {
			t.Fatalf("stage filter leaked stage %q", e.StageID)
		}
		data, ok := e.Data.(map[string]any)
		if !ok {
			continue
		}
		switch e.Type {
		case "script_failed":
			sawScriptFailed = true
			if data["error"] != "exit status 1" {
				t.Errorf("script_failed error = %v, want %q", data["error"], "exit status 1")
			}
			if data["stderr_tail"] != "line1\nline2\n" {
				t.Errorf("script_failed stderr_tail = %v, want %q", data["stderr_tail"], "line1\nline2\n")
			}
		case "script_output":
			if data["stream"] == "stderr" {
				sawStderrScriptOutput = true
				if data["line"] != "boom" {
					t.Errorf("script_output line = %v, want %q", data["line"], "boom")
				}
			}
		default:
		}
	}
	if !sawScriptFailed {
		t.Error("expected a script_failed event with error/stderr_tail intact")
	}
	if !sawStderrScriptOutput {
		t.Error("expected a script_output event with stream=stderr intact")
	}
}

func TestReconstructAgentActions_CoversAllPhasesIncludingAutonomous(t *testing.T) {
	stageDir := t.TempDir()

	planningLine := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"echo hi"}}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(stageDir, "planning.jsonl"), []byte(planningLine), 0644); err != nil {
		t.Fatal(err)
	}
	// Файл называется autonomous.jsonl, не autonomous_execution.jsonl (flow.PhaseJSONL).
	autonomousLine := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Write","input":{"file_path":"plan.md"}}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(stageDir, "autonomous.jsonl"), []byte(autonomousLine), 0644); err != nil {
		t.Fatal(err)
	}

	out := reconstructAgentActions(filepath.Dir(stageDir), filepath.Base(stageDir), 0)

	if len(out) != 2 {
		t.Fatalf("want 2 agent_action events (one per phase file), got %d: %+v", len(out), out)
	}
	tools := map[string]bool{}
	for _, e := range out {
		data, ok := e.Data.(map[string]string)
		if !ok {
			t.Fatalf("unexpected Data type: %#v", e.Data)
		}
		tools[data["tool"]] = true
	}
	if !tools["Bash"] || !tools["Write"] {
		t.Errorf("expected actions from both planning.jsonl (Bash) and autonomous.jsonl (Write), got tools: %v", tools)
	}
}

func TestReconstructAgentActions_IgnoresVerifyStepLogs(t *testing.T) {
	stageDir := t.TempDir()
	line := func(tool string) []byte {
		return []byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"` + tool + `","input":{"command":"ls"}}]}}` + "\n")
	}
	if err := os.WriteFile(filepath.Join(stageDir, "planning.jsonl"), line("AuthorTool"), 0o644); err != nil {
		t.Fatal(err)
	}
	stepDir := filepath.Join(stageDir, "verify", "1")
	if err := os.MkdirAll(stepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stepDir, "agent.jsonl"), line("VerifierTool"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := reconstructAgentActions(filepath.Dir(stageDir), filepath.Base(stageDir), 0)
	if len(out) != 1 || out[0].Data.(map[string]string)["tool"] != "AuthorTool" {
		t.Fatalf("replayed actions = %+v, want only the author's", out)
	}
}

func TestReconstructAgentActions_LimitsTheTextLikeTheLiveEvent(t *testing.T) {
	long := strings.Repeat("x", 300)
	toolLine := func(tool, key string) string {
		return `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"` + tool + `","input":{"` + key + `":"` + long + `"}}]}}` + "\n"
	}
	textLine := `{"type":"assistant","message":{"content":[{"type":"text","text":"` + long + `"}]}}` + "\n"
	stageDir := t.TempDir()
	log := toolLine("Bash", "command") + toolLine("WebSearch", "query") + toolLine("Read", "file_path") + textLine
	if err := os.WriteFile(filepath.Join(stageDir, "planning.jsonl"), []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		limit int
		want  map[string]int // длина текста по имени инструмента
	}{
		{0, map[string]int{"Bash": 300, "WebSearch": 300, "Read": 300, "text": 300}},
		{50, map[string]int{"Bash": 53, "WebSearch": 53, "Read": 300, "text": 300}},
	} {
		got := map[string]int{}
		for _, e := range reconstructAgentActions(filepath.Dir(stageDir), filepath.Base(stageDir), tc.limit) {
			data := e.Data.(map[string]string)
			got[data["tool"]] = len(data["detail"])
		}
		if !maps.Equal(got, tc.want) {
			t.Errorf("limit %d: text lengths = %v, want %v", tc.limit, got, tc.want)
		}
	}
}

// The tail of a huge log starts in the middle of a line: the IDs still count from the beginning of the file.
func TestReconstructAgentActions_IDIsThePlaceInTheWholeLog(t *testing.T) {
	stageDir := t.TempDir()
	action := `{"type":"assistant","message":{"content":[{"type":"text","text":"same"},{"type":"text","text":"same"}]}}` + "\r\n"
	f, err := os.Create(filepath.Join(stageDir, "planning.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Sparse lines of 1 MiB before the actions, more of them than the tail that is read.
	const lineSize = 1 << 20
	first := int64(maxLogTailBytes + 2*lineSize)
	for end := int64(lineSize); end <= first; end += lineSize {
		if _, err := f.WriteAt([]byte("\n"), end-1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.WriteAt([]byte(action+action), first); err != nil {
		t.Fatal(err)
	}

	var ids []string
	for _, e := range reconstructAgentActions(filepath.Dir(stageDir), filepath.Base(stageDir), 0) {
		ids = append(ids, e.Data.(map[string]string)["id"])
	}
	second := first + int64(len(action))
	want := []string{
		fmt.Sprintf("planning:%d:0", first), fmt.Sprintf("planning:%d:1", first),
		fmt.Sprintf("planning:%d:0", second), fmt.Sprintf("planning:%d:1", second),
	}
	if !slices.Equal(ids, want) {
		t.Errorf("IDs = %v, want %v", ids, want)
	}
}

func mustDecode(t *testing.T, rr *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rr.Body.Bytes(), v); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
}

func writeNotices(t *testing.T, runDir, stageID string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		data := map[string]string{"hook": "", "line": "line " + strconv.Itoa(i)}
		implstagefiles.AppendNotice(runDir, stageID, string(bus.EventScriptOutput), data)
	}
}

func newTestServerForRunDir(t *testing.T, runDir string, stageIDs []string) *Server {
	t.Helper()
	store, err := implstate.Open(runDir, stageIDs)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	srv := New(Config{
		RedactSecrets: testenv.RedactSecrets,
		Port:          0,
		RunDir:        runDir,
		Store:         store,
		UIBus:         implbus.NewUIBus(),
	})
	srv.useFakes(fakeStageActions{}, nil)
	return srv
}

func newTestServerWithStages(t *testing.T, counts map[string]int) *Server {
	t.Helper()
	runDir := t.TempDir()
	stageIDs := make([]string, 0, len(counts))
	for id := range counts {
		stageIDs = append(stageIDs, id)
	}
	slices.Sort(stageIDs)
	for _, id := range stageIDs {
		writeNotices(t, runDir, id, counts[id])
	}
	return newTestServerForRunDir(t, runDir, stageIDs)
}

func TestHandleEvents_StageFilterCapsAt2000(t *testing.T) {
	srv := newTestServerWithStages(t, map[string]int{"noise": 2100})
	req := httptest.NewRequest("GET", "/api/events?stage=noise", nil)
	rr := httptest.NewRecorder()
	srv.handleEvents(rr, req)
	var got []feedEvent
	mustDecode(t, rr, &got)
	if len(got) != 2000 {
		t.Fatalf("per-stage cap: want 2000, got %d", len(got))
	}
}

func TestHandleEvents_GlobalCapRaisedTo10000(t *testing.T) {
	srv := newTestServerWithStages(t, map[string]int{"noise": 11000})
	req := httptest.NewRequest("GET", "/api/events", nil)
	rr := httptest.NewRecorder()
	srv.handleEvents(rr, req)
	var got []feedEvent
	mustDecode(t, rr, &got)
	if len(got) != 10000 {
		t.Fatalf("global cap: want 10000, got %d", len(got))
	}
}

func TestReconstructEventHistory_PerStageReaches2000NotBottleneckedByMaxLines(t *testing.T) {
	runDir := t.TempDir()
	stageID := "solo"
	if err := os.MkdirAll(filepath.Join(runDir, stageID), 0755); err != nil {
		t.Fatal(err)
	}

	// Above both the per-stage cap and maxLinesPerLog.
	var buf []byte
	for i := 0; i < 2500; i++ {
		buf = append(buf, []byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"echo `+strconv.Itoa(i)+`"}}]}}`+"\n")...)
	}
	if err := os.WriteFile(filepath.Join(runDir, stageID, "planning.jsonl"), buf, 0644); err != nil {
		t.Fatal(err)
	}

	srv := newTestServerForRunDir(t, runDir, []string{stageID})
	got, err := srv.reconstructEventHistory(stageID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2000 {
		t.Fatalf("per-stage reconstruction: want exactly 2000 (cap), got %d — maxLinesPerLog must not bottleneck below the per-stage cap", len(got))
	}
}

func TestReconstructEventHistory_QAOnCompletedStageVisibleWithinCap(t *testing.T) {
	runDir := t.TempDir()
	stageID := "chat"
	if err := os.MkdirAll(filepath.Join(runDir, stageID), 0755); err != nil {
		t.Fatal(err)
	}

	implstagefiles.AppendNotice(runDir, stageID, string(bus.EventDialogQuestion), map[string]any{
		"phase": "planning", "id": "q1", "title": "Which approach?",
	})
	implstagefiles.AppendNotice(runDir, stageID, string(bus.EventDialogAnswer), map[string]any{
		"phase": "planning", "id": "q1", "title": "Option B",
	})
	writeNotices(t, runDir, stageID, 1500)

	srv := newTestServerForRunDir(t, runDir, []string{stageID})
	if err := writableStore(srv).Apply(&state.Transition{
		StageID: stageID, From: state.StatusPending, To: state.StatusDone, Event: "done",
	}); err != nil {
		t.Fatal(err)
	}

	got, err := srv.reconstructEventHistory(stageID)
	if err != nil {
		t.Fatal(err)
	}
	var sawQuestion, sawAnswer bool
	for _, e := range got {
		switch e.Type {
		case string(bus.EventDialogQuestion):
			sawQuestion = true
		case string(bus.EventDialogAnswer):
			sawAnswer = true
		default:
		}
	}
	if !sawQuestion {
		t.Error("dialog_question evicted: Q&A on a completed stage must stay visible within the 2000 cap")
	}
	if !sawAnswer {
		t.Error("dialog_answer evicted: Q&A on a completed stage must stay visible within the 2000 cap")
	}
}

func TestHandleEvents_StageFilterSurvivesFlowWideNoticeNoise(t *testing.T) {
	runDir := t.TempDir()
	writeNotices(t, runDir, "early", 5)
	writeNotices(t, runDir, "noise", 2000)
	srv := newTestServerForRunDir(t, runDir, []string{"early", "noise"})
	req := httptest.NewRequest("GET", "/api/events?stage=early", nil)
	rr := httptest.NewRecorder()
	srv.handleEvents(rr, req)
	var got []feedEvent
	mustDecode(t, rr, &got)
	if len(got) < 5 {
		t.Fatalf("early notices truncated by flow-wide noise: got %d, want >= 5", len(got))
	}
}

func TestHandleEvents_QuotaNoticesReplayFromNoticesLog(t *testing.T) {
	srv, runDir := setupTestServer(t)
	implstagefiles.AppendNotice(runDir, testStageID, "quota_warning", map[string]string{
		"stage_id": testStageID, "provider": "claude", "window": "five_hour", "reset_at": "2026-10-23T23:50:00Z", "message": "Usage limit (claude, five_hour): the limit is close",
	})
	implstagefiles.AppendNotice(runDir, testStageID, "quota_wait", map[string]string{
		"stage_id": testStageID, "provider": "claude", "source": "structured", "until": "2026-10-23T23:51:00Z", "message": "Usage limit (claude): waiting until 2026-10-23 23:51:00 UTC",
	})
	implstagefiles.AppendNotice(runDir, testStageID, "quota_wait", map[string]string{"task_id": "t-1", "provider": "codex", "until": "2026-10-23T23:52:00Z"})
	implstagefiles.AppendNotice(runDir, testStageID, "quota_reset", map[string]string{"stage_id": testStageID, "provider": "claude"})
	implstagefiles.AppendNotice(runDir, "other-stage", "quota_wait", map[string]string{"stage_id": "other-stage", "provider": "claude"})

	for _, query := range []string{"/api/events", "/api/events?stage=" + testStageID} {
		w := httptest.NewRecorder()
		srv.handleEvents(w, httptest.NewRequest("GET", query, nil))
		var events []feedEvent
		if err := json.Unmarshal(w.Body.Bytes(), &events); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		var types []string
		for _, e := range events {
			if len(e.Type) > 6 && e.Type[:6] == "quota_" && e.StageID == testStageID {
				types = append(types, e.Type)
				data, _ := e.Data.(map[string]any)
				if data["provider"] == nil {
					t.Errorf("%s: %s lost its data: %+v", query, e.Type, e)
				}
				if e.Type == "quota_wait" && data["task_id"] == nil && data["until"] != "2026-10-23T23:51:00Z" {
					t.Errorf("%s: stage quota_wait until = %v, want RFC3339 UTC", query, data["until"])
				}
			}
		}
		slices.Sort(types)
		want := []string{"quota_reset", "quota_wait", "quota_wait", "quota_warning"}
		if !slices.Equal(types, want) {
			t.Errorf("%s: replayed quota notices = %v, want %v", query, types, want)
		}
	}
}
