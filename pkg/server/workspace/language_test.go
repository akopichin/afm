package workspace

import "testing"

func TestDetectLanguage(t *testing.T) {
	cases := map[string]string{
		"main.go":                          "go",
		"app.ts":                           "typescript",
		"App.tsx":                          "typescript",
		"index.js":                         "javascript",
		"App.jsx":                          "javascript",
		"esm.mjs":                          "javascript",
		"legacy.cjs":                       "javascript",
		"script.py":                        "python",
		"types.pyi":                        "python",
		"flow.yaml":                        "yaml",
		"config.yml":                       "yaml",
		"README.md":                        "markdown",
		"NOTES.markdown":                   "markdown",
		"build.sh":                         "bash",
		"lib.bash":                         "bash",
		"noext":                            "plain",
		"Alpha.GO":                         "go",
		"Config.YML":                       "yaml",
		"archive.TAR":                      "plain",
		"CODEMANIFEST":                     "yaml",
		"codemanifest":                     "yaml",
		"internal/core/model/CODEMANIFEST": "yaml",
		"CODEMANIFEST.bak":                 "plain", // near-miss: not exact base
		"CODEMANIFEST.yaml":                "yaml",
	}
	for name, want := range cases {
		if got := detectLanguage(name); got != want {
			t.Errorf("detectLanguage(%q) = %q, want %q", name, got, want)
		}
	}
}
