package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"unicode/utf8"
)

const maxContentBytes = 2 << 20

// Embedded in agent prompts.
func buildMarker(abs string) string {
	encoded, _ := json.Marshal(abs) // Marshal of a string never errors
	return "[AFM file: " + string(encoded) + "]"
}

func (fs *fsImpl) Read(ctx context.Context, rootID, relPath string) (File, error) {
	if err := ctx.Err(); err != nil {
		return File{}, err
	}

	rh, clean, err := fs.resolve(rootID, relPath)
	if err != nil {
		return File{}, err
	}

	// Opening a FIFO without O_NONBLOCK blocks until a writer shows up.
	fd, err := rh.openat(clean, openFileReadNonblock)
	if err != nil {
		return File{}, err
	}
	f := os.NewFile(uintptr(fd), clean)
	defer f.Close()

	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		// Directories and special files get the same error.
		return File{}, ErrNotFound
	}
	if st.Size() > maxContentBytes {
		return File{}, ErrTooLarge
	}

	data, err := io.ReadAll(io.LimitReader(f, maxContentBytes+1))
	if err != nil {
		return File{}, ErrReadFailed
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return File{}, ErrBinary
	}

	abs := filepath.Join(rh.root.Path, clean)
	return File{
		Path:        clean,
		DisplayPath: rh.root.Label + "/" + clean,
		Reference:   buildMarker(abs),
		Language:    detectLanguage(clean),
		Size:        st.Size(),
		ModifiedAt:  st.ModTime(),
		Content:     string(data),
		ETag:        fmt.Sprintf("\"%x-%x\"", st.ModTime().UnixNano(), st.Size()),
	}, nil
}

// Does not read the content.
func (fs *fsImpl) Reference(ctx context.Context, rootID, relPath string) (Reference, error) {
	if err := ctx.Err(); err != nil {
		return Reference{}, err
	}

	rh, clean, err := fs.resolve(rootID, relPath)
	if err != nil {
		return Reference{}, err
	}

	// O_NONBLOCK: see Read.
	fd, err := rh.openat(clean, openFileReadNonblock)
	if err != nil {
		return Reference{}, err
	}
	f := os.NewFile(uintptr(fd), clean)
	defer f.Close()

	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return Reference{}, ErrNotFound
	}

	abs := filepath.Join(rh.root.Path, clean)
	return Reference{
		Path:        clean,
		DisplayPath: rh.root.Label + "/" + clean,
		Reference:   buildMarker(abs),
	}, nil
}
