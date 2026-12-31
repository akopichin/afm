package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	yesString = "yes"
	noString  = "no"
)

var errInputEnded = errors.New("input ended before the wizard finished")

// Panics with errInputEnded at end of input: "" would otherwise answer every remaining prompt.
func promptLine(scanner *bufio.Scanner, w io.Writer, label string) string {
	_, _ = fmt.Fprint(w, label)
	if !scanner.Scan() {
		panic(errInputEnded)
	}
	return strings.TrimSpace(scanner.Text())
}

// defaultIdx is 0-based; bad input re-prompts.
func promptChoice(scanner *bufio.Scanner, w io.Writer, label string, options []string, defaultIdx int) int {
	_, _ = fmt.Fprintln(w, label)
	for i, opt := range options {
		marker := ""
		if i == defaultIdx {
			marker = " [default]"
		}
		_, _ = fmt.Fprintf(w, "  %d. %s%s\n", i+1, opt, marker)
	}
	for {
		raw := promptLine(scanner, w, "> ")
		if raw == "" {
			return defaultIdx
		}
		n, err := strconv.Atoi(raw)
		if err == nil && n >= 1 && n <= len(options) {
			return n - 1
		}
		_, _ = fmt.Fprintf(w, "Please enter a number between 1 and %d.\n", len(options))
	}
}

// Unrecognized input returns def.
func promptYesNo(scanner *bufio.Scanner, w io.Writer, label string, def bool) bool {
	raw := strings.ToLower(promptLine(scanner, w, label))
	switch raw {
	case "y", yesString:
		return true
	case "n", noString:
		return false
	default:
		return def
	}
}

func promptInt(scanner *bufio.Scanner, w io.Writer, label string, def int) int {
	raw := promptLine(scanner, w, label)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}

// 1-based, "1,2"; empty returns defaults, invalid indices are skipped.
func parsePhaseSelection(raw string, numOptions int, defaults []int) []int {
	if strings.TrimSpace(raw) == "" {
		return defaults
	}
	var result []int
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 || n > numOptions {
			continue
		}
		result = append(result, n-1)
	}
	return result
}
