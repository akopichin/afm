package workspace

import (
	"path/filepath"
	"strings"
)

// Ids the frontend expects.
const (
	langGo    = "go"
	langYAML  = "yaml"
	langPlain = "plain"
)

func detectLanguage(name string) string {
	// CODEMANIFEST (goga) has no extension but holds YAML.
	if strings.EqualFold(filepath.Base(name), "CODEMANIFEST") {
		return langYAML
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".go":
		return langGo
	case ".ts", ".tsx":
		return "typescript"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	case ".py", ".pyi":
		return "python"
	case ".yaml", ".yml":
		return langYAML
	case ".md", ".markdown":
		return "markdown"
	case ".sh", ".bash":
		return "bash"
	default:
		return langPlain
	}
}
