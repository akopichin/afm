//go:build windows

package runfile

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// openAt opens the single component name inside dir. FILE_OPEN_REPARSE_POINT opens a symlink or junction itself, and
// openAt refuses it; a Windows file system has no FIFO to block on.
func openAt(dir *os.File, name string, wantDir bool) (*os.File, error) {
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	attrs := &windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(dir.Fd()),
		ObjectName:    objectName,
		Attributes:    windows.OBJ_CASE_INSENSITIVE,
	}
	attrs.Length = uint32(unsafe.Sizeof(*attrs))
	options := uint32(windows.FILE_SYNCHRONOUS_IO_NONALERT | windows.FILE_OPEN_FOR_BACKUP_INTENT | windows.FILE_OPEN_REPARSE_POINT)
	if wantDir {
		options |= windows.FILE_DIRECTORY_FILE
	}
	var h windows.Handle
	err = windows.NtCreateFile(&h, windows.FILE_GENERIC_READ, attrs, &windows.IO_STATUS_BLOCK{}, nil,
		windows.FILE_ATTRIBUTE_NORMAL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.FILE_OPEN, options, 0, 0)
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = windows.CloseHandle(h)
		if err == nil {
			err = errors.New("a link in a run file path")
		}
		return nil, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	return os.NewFile(uintptr(h), name), nil
}
