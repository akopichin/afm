//go:build !unix

package serve

import (
	"errors"
	"os"
)

// Unsupported off unix: the single-writer guarantee relies on flock.
func lockFile(string) (*os.File, error) {
	return nil, errors.New("afm serve requires a unix host")
}
