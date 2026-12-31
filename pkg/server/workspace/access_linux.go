//go:build linux

package workspace

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// Beneath the root fd, no symlinks, including /proc magic links.
const resolveFlags = unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_SYMLINKS

const (
	openDirReadOnly      = unix.O_RDONLY | unix.O_DIRECTORY
	openFileReadNonblock = unix.O_RDONLY | unix.O_NONBLOCK // never block on a FIFO
)

// Access goes through openat, so the kernel, not string math, enforces containment.
type rootHandle struct {
	root Root
	dirf int // O_DIRECTORY|O_PATH fd
}

// O_PATH: the directory is only an anchor for openat2.
func openRootDir(path string) (int, error) {
	return unix.Open(path, unix.O_DIRECTORY|unix.O_PATH|unix.O_CLOEXEC, 0)
}

func (r *rootHandle) openat(relPath string, flags int) (int, error) {
	how := &unix.OpenHow{
		Flags:   uint64(flags | unix.O_CLOEXEC),
		Resolve: resolveFlags,
	}
	fd, err := unix.Openat2(r.dirf, relPath, how)
	if err != nil {
		switch {
		case errors.Is(err, unix.ELOOP), errors.Is(err, unix.EXDEV):
			// ELOOP: a symlink component. EXDEV: a ".." or mount escape.
			return -1, ErrSymlink
		case errors.Is(err, unix.ENOENT):
			return -1, ErrNotFound
		default:
			return -1, err
		}
	}
	return fd, nil
}

func probeOpenat2Supported(dirf int) error {
	how := &unix.OpenHow{
		Flags:   uint64(unix.O_PATH | unix.O_CLOEXEC),
		Resolve: resolveFlags,
	}
	fd, err := unix.Openat2(dirf, ".", how)
	if err != nil {
		return err
	}
	return unix.Close(fd)
}

func closeFD(fd int) error {
	return unix.Close(fd)
}

// A real gitfile is one short `gitdir: <path>` line.
const maxGitfileBytes = 4 << 10

// Opened through openat2, so containment and symlinks are the kernel's job.
func (r *rootHandle) gitEntry(relGit string) (isDir, isRegular bool, content []byte, err error) {
	fd, err := r.openat(relGit, unix.O_PATH)
	if err != nil {
		return false, false, nil, err
	}
	pf := os.NewFile(uintptr(fd), relGit)
	st, serr := pf.Stat()
	_ = pf.Close()
	if serr != nil {
		return false, false, nil, serr
	}
	mode := st.Mode()
	switch {
	case mode.IsDir():
		return true, false, nil, nil
	case mode.IsRegular():
		rfd, rerr := r.openat(relGit, unix.O_RDONLY)
		if rerr != nil {
			return false, true, nil, rerr
		}
		rf := os.NewFile(uintptr(rfd), relGit)
		data, derr := io.ReadAll(io.LimitReader(rf, maxGitfileBytes))
		_ = rf.Close()
		if derr != nil {
			return false, true, nil, derr
		}
		return false, true, data, nil
	default:
		return false, false, nil, nil
	}
}
