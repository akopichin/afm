package server

import (
	"strings"
	"testing"

	"github.com/akopichin/afm/internal/testenv"
)

const webPkg = "github.com/akopichin/afm/pkg/web"

// API собирается без Web UI: UI подключает launcher, а не сервер.
func TestBoundary_ServerDoesNotImportWeb(t *testing.T) {
	for _, dep := range testenv.ListDeps(t, ".") {
		if dep == webPkg || strings.HasPrefix(dep, webPkg+"/") {
			t.Errorf("pkg/server depends on %s", dep)
		}
	}
}

// Бинарник всё равно содержит UI: его подключает cmd/afm.
func TestBoundary_BinaryImportsWeb(t *testing.T) {
	for _, dep := range testenv.ListDeps(t, "../../cmd/afm") {
		if dep == webPkg {
			return
		}
	}
	t.Errorf("cmd/afm does not depend on %s", webPkg)
}
