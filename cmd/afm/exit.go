package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"

	"github.com/akopichin/afm-engine/host"

	orchestrator "github.com/akopichin/afm/contracts/control"
)

// 128 + SIGINT.
const interruptedExitCode = 130

// Unfinished, but neither failed nor interrupted (EX_TEMPFAIL).
const budgetHeldExitCode = 75

// A committed failure wins over a later signal; neither prints usage.
func runExitError(signalCtx context.Context, runErr error, runDir string) error {
	var failed *orchestrator.StageFailedError
	if errors.As(runErr, &failed) {
		fmt.Fprintf(os.Stderr, "afm: %s (run dir: %s)\n", singleLineRunError(failed.Error()), singleLineRunError(runDir))
		printAdditionalRunErrors(runErr)
		return &host.ExitError{Code: 1, Silent: true}
	}
	if signalCtx.Err() != nil && errors.Is(runErr, context.Canceled) {
		fmt.Fprintln(os.Stderr, "afm: interrupted — run `afm run` again to resume")
		return &host.ExitError{Code: interruptedExitCode, Silent: true}
	}
	return fmt.Errorf("run: %w", runErr)
}

// A stop before the run started: the step mostly saw only its context end, and there is nothing to resume.
func preparationError(ctx context.Context, err error) error {
	if err == nil || ctx.Err() == nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "afm: interrupted before the run started")
	return &host.ExitError{Code: interruptedExitCode, Silent: true}
}

// Show joined persistence errors without repeating the primary failure or cancellation.
func printAdditionalRunErrors(err error) {
	if err == nil || err == context.Canceled {
		return
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, inner := range joined.Unwrap() {
			printAdditionalRunErrors(inner)
		}
		return
	}
	var failed *orchestrator.StageFailedError
	if errors.As(err, &failed) {
		printAdditionalRunErrors(errors.Unwrap(err))
		return
	}
	fmt.Fprintf(os.Stderr, "afm: %s\n", singleLineRunError(err.Error()))
}

func singleLineRunError(message string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, message)
}
