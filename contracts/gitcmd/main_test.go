package gitcmd_test

import (
	"testing"

	"github.com/akopichin/afm/contracts/internal/testenv"
)

func TestMain(m *testing.M) {
	cleanup := testenv.Isolate()
	defer cleanup()
	m.Run()
}
