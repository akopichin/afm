package main

import (
	"html"
	"regexp"
	"strings"
)

var (
	inlineCode   = regexp.MustCompile("`{1,3}[^`\n]+`{1,3}")
	boldText     = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	markdownLink = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^)\s"]+)\)`)
	heading      = regexp.MustCompile(`^#{1,6} +(.+)$`)
	bullet       = regexp.MustCompile(`^(\s*)[-*] +`)
)

func isFence(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "```") }

// toHTML turns the Markdown of agents into the HTML subset Telegram accepts.
// Unknown markup stays visible as text.
func toHTML(markdown string) string {
	var out, code []string
	inCode := false
	closeCode := func() {
		out = append(out, "<pre>"+html.EscapeString(strings.Join(code, "\n"))+"</pre>")
		code, inCode = nil, false
	}
	for _, line := range strings.Split(markdown, "\n") {
		switch {
		case isFence(line) && inCode:
			closeCode()
		case isFence(line):
			inCode = true
		case inCode:
			code = append(code, line)
		default:
			out = append(out, lineToHTML(line))
		}
	}
	if inCode {
		closeCode()
	}
	return strings.Join(out, "\n")
}

func lineToHTML(line string) string {
	if m := heading.FindStringSubmatch(line); m != nil {
		return "<b>" + inlineToHTML(strings.ReplaceAll(m[1], "**", "")) + "</b>"
	}
	return inlineToHTML(bullet.ReplaceAllString(line, "$1• "))
}

func inlineToHTML(text string) string {
	var code []string
	// Code is set aside, so bold and links can span it and its content stays untouched.
	text = inlineCode.ReplaceAllStringFunc(strings.ReplaceAll(text, "\x00", ""), func(span string) string {
		code = append(code, "<code>"+html.EscapeString(strings.Trim(span, "`"))+"</code>")
		return "\x00"
	})
	text = boldText.ReplaceAllString(html.EscapeString(text), "<b>$1</b>")
	text = markdownLink.ReplaceAllString(text, `<a href="$2">$1</a>`)
	for _, span := range code {
		text = strings.Replace(text, "\x00", span, 1)
	}
	return text
}

// splitMarkdown cuts a long text at line ends and reopens a code block that a cut went through.
func splitMarkdown(text string, limit int) []string {
	const fence = "\n```"
	var parts []string
	for textUnits(text) > limit {
		part, rest := textPrefix(text, limit-len(fence))
		if at := strings.LastIndex(part, "\n"); at > len(part)/2 {
			part, rest = part[:at], part[at+1:]+rest
		}
		if endsInCode(part) {
			part += fence
			rest = "```\n" + rest
		}
		parts = append(parts, part)
		text = rest
	}
	if strings.TrimSpace(text) != "" || len(parts) == 0 {
		parts = append(parts, text)
	}
	return parts
}

func endsInCode(text string) bool {
	open := false
	for _, line := range strings.Split(text, "\n") {
		if isFence(line) {
			open = !open
		}
	}
	return open
}
