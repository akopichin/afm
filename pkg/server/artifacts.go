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

// Addressing is by stage id and name; a client-supplied path is never joined.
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

	img, err := runfile.OpenImage(root, path.Join(id, "artifacts", name))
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
	defer img.Close()

	w.Header().Set("Content-Type", img.Type)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Referrer-Policy", "no-referrer")
	// Not immutable: retry reuses the stage dir and may rename over the same name.
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", artifactETag(name, img.Size(), img.ModTime.UnixNano()))

	http.ServeContent(w, r, name, img.ModTime, img)
}

func parseArtifactPath(urlPath string) (id, name string, ok bool) {
	rest := strings.TrimPrefix(urlPath, "/api/stages/")
	parts := strings.SplitN(rest, "/artifacts/", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func artifactETag(name string, size, mtimeNano int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", name, size, mtimeNano)))
	return `"` + hex.EncodeToString(sum[:]) + `"`
}
