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

// yamlNode parses src and returns its top-level value node.
func yamlNode(t *testing.T, src string) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Content[0]
}

// newCache is a pipelines cache root that the test can remove: snapshots are published read-only.
func newCache(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	// Registered after the TempDir so it runs first and TempDir's RemoveAll can enter the snapshots.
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

// useTestTempDir keeps temporary files, the flow the parser reads among them, in the test's own directory.
func useTestTempDir(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, dir)
	}
}
