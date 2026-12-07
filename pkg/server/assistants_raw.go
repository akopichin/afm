package server

import (
	"encoding/json"
	"errors"
	"net/http"

	implorchestrator "github.com/akopichin/afm-engine/engine/inspection/orchestrator"

	"github.com/akopichin/afm/internal/runfile"
)

// maxAssistantRawBytes caps the raw answer file we'll read into memory — same discipline as
// maxVerifyReportBytes.
const maxAssistantRawBytes = 1 << 20 // 1 MiB

// handleAssistantRawResult serves the raw text a helper task's final turn produced — addressed OPAQUELY by
// task id, under os.OpenRoot(s.runDir) so no symlink or ".." component can escape the run directory. Mirrors
// handleVerifyReport's shape, with one deliberate deviation: Cache-Control is "no-store", not a positive
// max-age — result.json.raw is rewritten (or cleared) on every turn of the SAME task id, so any cached copy
// could show an answer the file no longer holds.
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
