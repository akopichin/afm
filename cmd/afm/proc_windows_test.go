package main

import (
	"errors"
	"os/exec"
	"testing"
)

// Windows has no process groups or POSIX signals. Every test that drives a child afm starts it through
// startAfmChildWithFiles, which skips first, so none of the stubs below ever runs; they only keep the tests
// compiling for go vet.

func requireProcessGroups(t *testing.T) {
	t.Helper()
	t.Skip("needs POSIX process groups and signals")
}

var errNoProcessGroups = errors.New("process groups are not available on Windows")

func inOwnProcessGroup(*exec.Cmd)     {}
func processGroupOf(int) (int, error) { return 0, errNoProcessGroups }
func testProcessGroup() int           { return 0 }
func freezeGroup(int)                 {}
func killGroup(int)                   {}
func freezeProcess(int) error         { return errNoProcessGroups }
func killProcess(int) error           { return errNoProcessGroups }
func interruptProcess(int)            {}
func processExists(int) bool          { return false }
