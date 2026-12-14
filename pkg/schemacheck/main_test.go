package schemacheck_test

import (
	"testing"

	"github.com/akopichin/afm/internal/testenv"
)

func TestMain(m *testing.M) {
	cleanup := testenv.Isolate()
	defer cleanup()
	m.Run()
}
