package stagestatus_test

import (
	"os/exec"
	"strings"
	"testing"
)

// The projection must stay below the transports so both can import it.
func TestDoesNotImportTransports(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/akopichin/afm/internal/stagestatus").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	forbidden := []string{
		"github.com/akopichin/afm/pkg/server",
		"github.com/akopichin/afm/pkg/mcpserver",
		"github.com/akopichin/afm/pkg/web",
		"github.com/modelcontextprotocol/go-sdk",
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, bad := range forbidden {
			if dep == bad || strings.HasPrefix(dep, bad+"/") {
				t.Errorf("forbidden dependency %s", dep)
			}
		}
	}
}
