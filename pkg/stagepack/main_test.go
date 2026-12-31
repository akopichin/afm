package stagepack

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/akopichin/afm/internal/testenv"
)

func TestMain(m *testing.M) {
	cleanup := testenv.Isolate()
	defer cleanup()
	m.Run()
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func yamlNode(t *testing.T, src string) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Content[0]
}

// Snapshots are published read-only, so the test must unlock them to remove.
func newCache(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	// Registered after TempDir, so it runs first and RemoveAll can enter the snapshots.
	t.Cleanup(func() {
		tree, err := os.OpenRoot(dir)
		if err != nil {
			return
		}
		defer tree.Close()
		_ = fs.WalkDir(tree.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = tree.Chmod(rel, 0o755)
			}
			return nil
		})
	})
	return dir
}

func useTestTempDir(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, dir)
	}
}
