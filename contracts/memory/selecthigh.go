package memory

import (
	"strings"
)

// SelectHigh returns the "## High" section of content, heading included, up to the next "## " heading.
func SelectHigh(prioritized string) string {
	lines := strings.Split(prioritized, "\n")

	highStart := -1
	highEnd := len(lines)

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)

		if highStart == -1 {
			if strings.EqualFold(trimmed, "## High") {
				highStart = i + 1
			}
		} else {
			if strings.HasPrefix(trimmed, "## ") && !strings.EqualFold(trimmed, "## High") {
				highEnd = i
				break
			}
		}
	}

	if highStart == -1 {
		return ""
	}

	result := strings.Join(lines[highStart:highEnd], "\n")
	return strings.TrimSpace(result)
}
