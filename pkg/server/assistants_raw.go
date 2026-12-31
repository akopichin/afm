package server

import (
	"encoding/json"
	"errors"
	"net/http"

	implorchestrator "github.com/akopichin/afm-engine/engine/inspection/orchestrator"

	"github.com/akopichin/afm/internal/runfile"
)

const maxAssistantRawBytes = 1 << 20

// os.OpenRoot keeps symlinks and ".." inside the run dir.
// no-store: result.json.raw is rewritten on every turn of the same task id.
func (s *Server) handleAssistantRawResult(w http.ResponseWriter, r *http.Request, taskID string) {
	if s.assistantsReader == nil {
		http.NotFound(w, r)
		return
	}

	data, err := readRunFile(s.runDir, implorchestrator.TaskRawResultRelPath(taskID), maxAssistantRawBytes)
	if errors.Is(err, runfile.ErrTooLarge) {
		http.Error(w, "raw answer too large", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]string{"content": string(data)})
}
