//go:build windows

package main

import "os"

// Windows has no access(2); the read-only attribute maps to the mode bits.
func writable(_ string, info os.FileInfo) bool { return info.Mode().Perm()&0o200 != 0 }

func writableDir(dir string) bool {
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}
