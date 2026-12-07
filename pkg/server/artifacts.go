package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/akopichin/afm/internal/runfile"
)

// handleArtifact serves an immutable image artifact a stage published under <runDir>/<stageID>/artifacts/<name>.
// Addressing is opaque (stageID + name); no client-supplied path is ever joined.
func (s *Server) handleArtifact(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	id, name, ok := parseArtifactPath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !isValidStageID(id) {
		http.Error(w, "invalid stage id", http.StatusBadRequest)
		return
	}
	if !isValidArtifactName(name) {
		http.NotFound(w, r)
		return
	}

	root, err := os.OpenRoot(s.runDir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()

	f, fi, contentType, err := runfile.OpenImage(root, path.Join(id, "artifacts", name))
	switch {
	case errors.Is(err, runfile.ErrTooLarge):
		http.Error(w, "artifact too large", http.StatusRequestEntityTooLarge)
		return
	case errors.Is(err, runfile.ErrDimensionsTooLarge):
		http.Error(w, "artifact dimensions too large", http.StatusRequestEntityTooLarge)
		return
	case errors.Is(err, runfile.ErrNotImage):
		http.Error(w, "unsupported artifact type", http.StatusUnsupportedMediaType)
		return
	case err != nil:
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Referrer-Policy", "no-referrer")
	// NOT immutable: the same stage dir is reused across retry/revision and the prompt permits renaming over
	// the same final name, so the bytes behind a URL CAN change within a run.
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", artifactETag(name, fi.Size(), fi.ModTime().UnixNano()))

	// ServeContent honors If-None-Match/If-Modified-Since (→ 304) and Range,
	// and will not override the Content-Type we already set.
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// parseArtifactPath splits /api/stages/{id}/artifacts/{name} into id and name.
// It returns ok=false when the path does not carry both segments.
func parseArtifactPath(urlPath string) (id, name string, ok bool) {
	rest := strings.TrimPrefix(urlPath, "/api/stages/")
	parts := strings.SplitN(rest, "/artifacts/", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// artifactETag is a quoted, opaque validator derived from name, size and mtime.
func artifactETag(name string, size, mtimeNano int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", name, size, mtimeNano)))
	return `"` + hex.EncodeToString(sum[:]) + `"`
}
