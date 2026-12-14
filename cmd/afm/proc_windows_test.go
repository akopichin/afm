package main

import (
	"errors"
	"os/exec"
)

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
