package mcp

import (
	"strings"
)

// DialogSnippet returns the first non-empty line, trimmed and truncated on a rune boundary.
func DialogSnippet(text string) string {
	lines := strings.Split(text, "\n")

	var firstLine string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			firstLine = trimmed
			break
		}
	}

	if firstLine == "" {
		return ""
	}

	runes := []rune(firstLine)

	maxRunes := 120
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}

	return firstLine
}

// DialogFeedNotice is the payload for both the live bus event and the durable notice.
func DialogFeedNotice(phase, id, title string) map[string]any {
	return map[string]any{
		"phase": phase,
		"id":    id,
		"title": title,
	}
}

// AutoAnsweredNotice is the auto_answered payload plus question_title and dialog:true.
func AutoAnsweredNotice(phase, id, answer string, fromOptions bool, questionTitle string) map[string]any {
	return map[string]any{
		"phase":          phase,
		"id":             id,
		"answer":         answer,
		"from_options":   fromOptions,
		"question_title": questionTitle,
		"dialog":         true,
	}
}
