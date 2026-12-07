package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"strings"

	implstagefiles "github.com/akopichin/afm-engine/engine/inspection/stagefiles"

	"github.com/akopichin/afm/internal/runfile"
)

// maxVerifyReportBytes caps the report.md we'll read into memory.
const maxVerifyReportBytes = 1 << 20 // 1 MiB

// handleVerifyReport serves the human-readable report.md of one AI-verify pass, addressed OPAQUELY by
// stage id + verification id — never an arbitrary client-supplied filesystem path.
func (s *Server) handleVerifyReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	id, verID, ok := parseVerifyReportPath(r.URL.Path)
	if !ok || !isValidStageID(id) || !isValidStageID(verID) {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	data, err := readRunFile(s.runDir, path.Join(id, implstagefiles.ReportRelPath(verID)), maxVerifyReportBytes)
	if errors.Is(err, runfile.ErrTooLarge) {
		http.Error(w, "report too large", http.StatusRequestEntityTooLarge)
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
	// report.md at this path is NOT guaranteed immutable: a multi-step verify pass rewrites report.md at the
	// same verID mid-pass, once per step.
	w.Header().Set("Cache-Control", "private, max-age=60")
	_ = json.NewEncoder(w).Encode(map[string]string{"content": string(data)})
}

// parseVerifyReportPath splits /api/stages/{id}/verify/{verID}/report into id and verID. It returns
// ok=false when the path does not carry both segments in the expected shape.
func parseVerifyReportPath(urlPath string) (id, verID string, ok bool) {
	rest := strings.TrimPrefix(urlPath, "/api/stages/")
	rest = strings.TrimSuffix(rest, "/report")
	parts := strings.SplitN(rest, "/verify/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// readRunFile reads the file rel names under runDir through runfile.Read: never through a symlink or a FIFO,
// and at most limit bytes.
func readRunFile(runDir, rel string, limit int64) ([]byte, error) {
	root, err := os.OpenRoot(runDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return runfile.Read(root, rel, limit)
}
