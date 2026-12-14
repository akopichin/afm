//go:build !windows

package main

import (
	"errors"
	"os/exec"
	"syscall"
	"testing"
)

// The tests that start an afm child manage its process groups; Windows has no such calls, so they sit behind
// these helpers and proc_windows_test.go only keeps the package compiling there.

// requireProcessGroups skips tests that signal child afm processes where the platform cannot.
func requireProcessGroups(*testing.T) {}

// inOwnProcessGroup makes cmd the leader of a new process group.
func inOwnProcessGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// processGroupOf returns the process group of pid.
func processGroupOf(pid int) (int, error) { return syscall.Getpgid(pid) }

// testProcessGroup returns the process group of the test process.
func testProcessGroup() int { return syscall.Getpgrp() }

// freezeGroup stops every process of the group pgid.
func freezeGroup(pgid int) { _ = syscall.Kill(-pgid, syscall.SIGSTOP) }

// killGroup kills every process of the group pgid.
func killGroup(pgid int) { _ = syscall.Kill(-pgid, syscall.SIGKILL) }

// freezeProcess stops the process pid.
func freezeProcess(pid int) error { return syscall.Kill(pid, syscall.SIGSTOP) }

// killProcess kills the process pid.
func killProcess(pid int) error { return syscall.Kill(pid, syscall.SIGKILL) }

// interruptProcess sends SIGINT to the process pid.
func interruptProcess(pid int) { _ = syscall.Kill(pid, syscall.SIGINT) }

// processExists reports whether pid names a live (or zombie) process.
func processExists(pid int) bool { return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }
