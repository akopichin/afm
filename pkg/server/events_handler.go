package server

import (
	implexecutor "github.com/akopichin/afm-engine/engine/inspection/executor"
	implorchestrator "github.com/akopichin/afm-engine/engine/inspection/orchestrator"
	bus "github.com/akopichin/afm/contracts/events"

	implstagefiles "github.com/akopichin/afm-engine/engine/inspection/stagefiles"

	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/akopichin/afm/contracts/flow"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/runfile"
)

// maxReplayEvents bounds the GLOBAL /api/events history. Raised to 10000 so the whole-flow feed is deep
// enough on long runs.
const maxReplayEvents = 10000

// maxStageReplayEvents bounds the PER-STAGE /api/events?stage=<id> history.
const maxStageReplayEvents = 2000

// Названия FSM-событий (Transition.Event) и производных feed-типов, которые из них выводятся, текстуально
// совпадают — общие константы вместо повторяющихся строковых литералов (goconst).
const (
	eventAskUser       = "ask_user"
	eventUserAnswered  = "user_answered"
	eventScheduleRetry = "schedule_retry"
	eventFail          = "fail"
	typeRetryScheduled = "retry_scheduled"
	typeRetryExhausted = "retry_exhausted"
)

// feedEvent — одна запись реплея истории ленты событий. Для остальных типов (agent_action/notices) Seq
// остаётся нулевым.
type feedEvent struct {
	Type      string    `json:"type"`
	StageID   string    `json:"stage_id"`
	Data      any       `json:"data,omitempty"`
	Timestamp time.Time `json:"timestamp"`
	Seq       uint64    `json:"seq,omitempty"`
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	stage := r.URL.Query().Get("stage")
	events, err := s.reconstructEventHistory(stage)
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(events)
}

// reconstructEventHistory reconstructs the feed.
func (s *Server) reconstructEventHistory(stageID string) ([]feedEvent, error) {
	var out []feedEvent

	history, err := s.store.History()
	if err != nil {
		return nil, err
	}
	for _, t := range history {
		out = append(out, transitionToFeedEvents(t)...)
	}

	snap := s.store.Snapshot()
	for id := range snap.Stages {
		if stageID != "" && id != stageID {
			continue // per-stage: skip other stages' agent-action reconstruction
		}
		out = append(out, reconstructAgentActions(s.runDir, id)...)
	}

	out = append(out, reconstructNotices(s.runDir, stageID, s.commandName)...) // stage-aware (Step 3b)

	limit := maxReplayEvents
	if stageID != "" {
		out = slices.DeleteFunc(out, func(e feedEvent) bool { return e.StageID != stageID })
		limit = maxStageReplayEvents
	}

	// Stable: one transition emits several events with one timestamp, and the journal order among them is the story.
	slices.SortStableFunc(out, func(a, b feedEvent) int { return a.Timestamp.Compare(b.Timestamp) })
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

// transitionToFeedEvents восстанавливает stage_status_changed и дополнительные ask/answer/retry-события,
// совпадающие с live-публикацией.
func transitionToFeedEvents(t state.Transition) []feedEvent {
	out := []feedEvent{{
		Type: "stage_status_changed", StageID: t.StageID, Data: string(t.To),
		Timestamp: t.Time, Seq: t.Seq,
	}}
	switch {
	case t.Event == eventAskUser:
		out = append(out, feedEvent{Type: eventAskUser, StageID: t.StageID, Timestamp: t.Time, Seq: t.Seq})
	case t.Event == eventUserAnswered:
		out = append(out, feedEvent{Type: eventUserAnswered, StageID: t.StageID, Timestamp: t.Time, Seq: t.Seq})
	case t.Event == eventScheduleRetry:
		out = append(out, feedEvent{Type: typeRetryScheduled, StageID: t.StageID, Data: t.Reason, Timestamp: t.Time, Seq: t.Seq})
	case t.Event == eventFail && t.Reason == implorchestrator.ReasonRetriesExhausted:
		out = append(out, feedEvent{Type: typeRetryExhausted, StageID: t.StageID, Timestamp: t.Time, Seq: t.Seq})
	default:
		// Остальные Event (approved/revised/manual_retry и т.п.) сегодня в проде отдельным live-типом не
		// публикуются — для них достаточно уже добавленного stage_status_changed.
	}
	return out
}

// reconstructAgentActions парсит <phase>.jsonl каждой фазы стадии тем же парсером, что и живой лог, и
// распределяет найденные действия равномерно во времени между началом и концом фазы.
func reconstructAgentActions(runDir, stageID string) []feedEvent {
	root, err := os.OpenRoot(runDir)
	if err != nil {
		return nil
	}
	defer root.Close()
	var out []feedEvent
	for _, p := range flow.Phases() {
		lines, mtime, ok := readLogTail(root, path.Join(stageID, flow.PhaseJSONL(p)))
		if !ok || len(lines) == 0 {
			continue
		}
		// Окно интерполяции: [mtime - len(lines)*shortStep, mtime]. Абсолютная точность не нужна — важно, чтобы
		// записи одной фазы шли по порядку и попадали в примерно правильный участок общей ленты.
		end := mtime
		step := time.Second
		start := end.Add(-time.Duration(len(lines)) * step)
		for i, line := range lines {
			toolName, detail, ok := implexecutor.ParseToolAction(line, 200)
			if !ok {
				continue
			}
			out = append(out, feedEvent{
				Type:      "agent_action",
				StageID:   stageID,
				Data:      map[string]string{"tool": toolName, "detail": detail},
				Timestamp: start.Add(time.Duration(i) * step),
			})
		}
	}
	return out
}

// maxLinesPerLog bounds how many trailing lines readLogTail keeps per file. 2400 gives comfortable headroom
// above the 2000 per-stage cap while bounding worst case regardless of total log size.
const maxLinesPerLog = 2400

// maxLogTailBytes bounds how much of a phase log the replay reads: only its last lines are replayed anyway.
const maxLogTailBytes = 64 << 20

// readLogTail returns the last maxLinesPerLog lines within the last maxLogTailBytes of the log rel names and its
// mtime. The agent writes the log, so it is read through runfile: never a symlink, a FIFO or past its size.
func readLogTail(root *os.Root, rel string) ([]string, time.Time, bool) {
	f, info, err := runfile.Open(root, rel)
	if err != nil {
		return nil, time.Time{}, false
	}
	defer f.Close()
	offset := max(info.Size()-maxLogTailBytes, 0)
	sc := bufio.NewScanner(io.NewSectionReader(f, offset, info.Size()-offset))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	lines := make([]string, 0, maxLinesPerLog)
	for skipPartial := offset > 0; sc.Scan(); skipPartial = false {
		if skipPartial {
			continue // the tail starts inside a line
		}
		lines = append(lines, sc.Text())
		if len(lines) > maxLinesPerLog {
			lines = lines[1:]
		}
	}
	return lines, info.ModTime(), true
}

// dialogDedupTypes — allowlist of notice types deduped by content in reconstructNotices.
var dialogDedupTypes = map[string]bool{
	string(bus.EventDialogQuestion): true,
	string(bus.EventDialogAnswer):   true,
}

// isDialogDedupable reports whether a notice takes part in the dialog content dedup.
// dialog_question/dialog_answer always qualify.
func isDialogDedupable(typ string, data any) bool {
	if dialogDedupTypes[typ] {
		return true
	}
	if typ == string(bus.EventAutoAnswered) {
		m, _ := data.(map[string]any)
		dialog, _ := m["dialog"].(bool)
		return dialog
	}
	return false
}

// reconstructNotices reads the shared notices.jsonl. O(file) time, O(cap) memory; only invoked on an
// /api/events request, not a hot path. Verify notices are presented like the live stream (presentVerifyData).
func reconstructNotices(runDir, stageID string, commandName func(string) string) []feedEvent {
	f, err := os.Open(filepath.Join(runDir, "notices.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()

	ringCap := maxReplayEvents
	if stageID != "" {
		ringCap = maxStageReplayEvents
	}
	ring := make([]feedEvent, 0, ringCap)
	seen := map[string]bool{} // dialog_question/dialog_answer content dedup (unchanged intent)

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		if implstagefiles.IsActivityLine(sc.Bytes()) {
			continue // the activity API replays these; here they would evict real notices from the ring
		}
		var e struct {
			Time    time.Time `json:"time"`
			Type    string    `json:"type"`
			StageID string    `json:"stage_id"`
			Data    any       `json:"data,omitempty"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if stageID != "" && e.StageID != stageID {
			continue // per-stage: only this stage's notices enter the ring
		}
		if isDialogDedupable(e.Type, e.Data) {
			key := dialogNoticeDedupKey(e.Type, e.StageID, e.Data)
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		data := presentVerifyData(e.Type, e.Data, commandName)
		ring = append(ring, feedEvent{Type: e.Type, StageID: e.StageID, Data: data, Timestamp: e.Time})
		if len(ring) > ringCap {
			ring = ring[1:]
		}
	}
	return ring
}

// dialogNoticeDedupKey builds the content dedup key for a dialog notice: type + stage_id + phase + id +
// title + question_title + answer.
func dialogNoticeDedupKey(typ, stageID string, data any) string {
	m, _ := data.(map[string]any)
	phase, _ := m["phase"].(string)
	id, _ := m["id"].(string)
	title, _ := m["title"].(string)
	questionTitle, _ := m["question_title"].(string)
	answer, _ := m["answer"].(string)
	return typ + "|" + stageID + "|" + phase + "|" + id + "|" + title + "|" + questionTitle + "|" + answer
}
