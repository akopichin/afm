package runfile

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// An agent can append to an image after it passed the checks: what is served stays the checked bytes.
func TestOpenImage_ServesOnlyTheCheckedBytesOfAGrowingFile(t *testing.T) {
	var pic bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.White)
	if err := png.Encode(&pic, img); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "s1", "chart.png")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pic.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	checked, err := OpenImage(root, "s1/chart.png")
	if err != nil {
		t.Fatal(err)
	}
	defer checked.Close()
	grow, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := grow.Write(make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	_ = grow.Close()

	w := httptest.NewRecorder()
	http.ServeContent(w, httptest.NewRequest(http.MethodGet, "/chart.png", nil), "chart.png", checked.ModTime, checked)
	if w.Body.Len() != pic.Len() {
		t.Fatalf("served %d bytes, want the %d checked ones", w.Body.Len(), pic.Len())
	}
}
