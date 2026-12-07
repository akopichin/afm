package stagestatus_test

import (
	"strings"
	"testing"

	"github.com/akopichin/afm/internal/testenv"
)

// The projection must stay below the transports so both can import it.
func TestDoesNotImportTransports(t *testing.T) {
	forbidden := []string{
		"github.com/akopichin/afm/pkg/server",
		"github.com/akopichin/afm/pkg/mcpserver",
		"github.com/akopichin/afm/pkg/web",
		"github.com/modelcontextprotocol/go-sdk",
	}
	for _, dep := range testenv.ListDeps(t, "github.com/akopichin/afm/internal/stagestatus") {
		for _, bad := range forbidden {
			if dep == bad || strings.HasPrefix(dep, bad+"/") {
				t.Errorf("forbidden dependency %s", dep)
			}
		}
	}
}
