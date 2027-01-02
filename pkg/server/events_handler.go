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

// Global /api/events history; deep enough for the whole-flow feed on long runs.
const maxReplayEvents = 10000

const maxStageReplayEvents = 2000

// Названия FSM-событий и производных feed-типов совпадают.
const (
	eventAskUser       = "ask_user"
	eventUserAnswered  = "user_answered"
	eventScheduleRetry = "schedule_retry"
	eventFail          = "fail"
	typeRetryScheduled = "retry_scheduled"
	typeRetryExhausted = "retry_exhausted"
)

// Seq нулевой для agent_action и notices.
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
			continue
		}
		out = append(out, reconstructAgentActions(s.runDir, id, s.truncateOutput)...)
	}

	out = append(out, reconstructNotices(s.runDir, stageID, s.commandName)...)

	limit := maxReplayEvents
	if stageID != "" {
		out = slices.DeleteFunc(out, func(e feedEvent) bool { return e.StageID != stageID })
		limit = maxStageReplayEvents
	}

	// Stable: events of one transition share a timestamp, and journal order among them matters.
	slices.SortStableFunc(out, func(a, b feedEvent) int { return a.Timestamp.Compare(b.Timestamp) })
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

// Должно совпадать с live-публикацией.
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
		// Остальные события отдельным live-типом не публикуются.
	}
	return out
}

// Действия распределяются по времени равномерно между началом и концом фазы.
// Текст режется по limit так же, как live-событие: ключ дедупа ленты включает текст.
func reconstructAgentActions(runDir, stageID string, limit int) []feedEvent {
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
		// Точность не нужна, важен порядок внутри фазы и примерное место в ленте.
		end := mtime
		step := time.Second
		start := end.Add(-time.Duration(len(lines)) * step)
		for i, line := range lines {
			toolName, detail, ok := implexecutor.ParseToolAction(line, 0)
			if !ok {
				continue
			}
			detail = limitActionText(toolName, detail, limit)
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

// Имя инструмента, под которым приходит текст агента.
const agentTextTool = "text"

// Правило live-публикации движка: текст агента и файловые инструменты не режутся, остальное режется по limit.
// limit 0 — без ограничения.
func limitActionText(tool, detail string, limit int) string {
	switch tool {
	case agentTextTool, "Write", "Edit", "Read", "Glob", "Grep":
		return detail
	}
	if limit > 0 && len(detail) > limit {
		return detail[:limit] + "..."
	}
	return detail
}

// 2400 gives headroom above the 2000 per-stage cap.
const maxLinesPerLog = 2400

// Only the last lines are replayed anyway.
const maxLogTailBytes = 64 << 20

// The agent writes the log, so it is read through runfile: no symlink, FIFO or oversize file.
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
			continue
		}
		lines = append(lines, sc.Text())
		if len(lines) > maxLinesPerLog {
			lines = lines[1:]
		}
	}
	return lines, info.ModTime(), true
}

var dialogDedupTypes = map[string]bool{
	string(bus.EventDialogQuestion): true,
	string(bus.EventDialogAnswer):   true,
}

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
	seen := map[string]bool{}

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
			continue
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

func dialogNoticeDedupKey(typ, stageID string, data any) string {
	m, _ := data.(map[string]any)
	phase, _ := m["phase"].(string)
	id, _ := m["id"].(string)
	title, _ := m["title"].(string)
	questionTitle, _ := m["question_title"].(string)
	answer, _ := m["answer"].(string)
	return typ + "|" + stageID + "|" + phase + "|" + id + "|" + title + "|" + questionTitle + "|" + answer
}
