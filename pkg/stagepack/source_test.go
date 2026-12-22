package stagepack

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/akopichin/afm/pkg/pipeline"
)

func TestParseSource(t *testing.T) {
	flowDir := filepath.Join(t.TempDir(), "flows")
	cases := []struct {
		name, use string
		want      pipeline.Source
	}{
		{"relative to the flow", "./packs/review", pipeline.Source{Kind: pipeline.SourceLocal, Location: filepath.Join(flowDir, "packs", "review")}},
		{"bare relative", "packs/review", pipeline.Source{Kind: pipeline.SourceLocal, Location: filepath.Join(flowDir, "packs", "review")}},
		{"parent of the flow", "../shared/review", pipeline.Source{Kind: pipeline.SourceLocal, Location: filepath.Join(filepath.Dir(flowDir), "shared", "review")}},
		{"absolute", "/opt/packs/review", pipeline.Source{Kind: pipeline.SourceLocal, Location: "/opt/packs/review"}},
		{"quoted number", `"42"`, pipeline.Source{Kind: pipeline.SourceLocal, Location: filepath.Join(flowDir, "42")}},
		{"git with path", "{git: https://example.com/team/afm-stages.git, ref: v1.2.0, path: stages/docs}",
			pipeline.Source{Kind: pipeline.SourceGit, Location: "https://example.com/team/afm-stages.git", Subdir: "stages/docs", Ref: "v1.2.0"}},
		{"git at the repository root", "{git: github.com/team/stages, ref: v1}",
			pipeline.Source{Kind: pipeline.SourceGit, Location: "https://github.com/team/stages", Ref: "v1"}},
		{"git over ssh", "{git: 'git@host.example:team/stages.git', ref: 0123456789abcdef0123456789abcdef01234567, path: ./review}",
			pipeline.Source{Kind: pipeline.SourceGit, Location: "git@host.example:team/stages.git", Subdir: "review", Ref: "0123456789abcdef0123456789abcdef01234567"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseSource(yamlNode(t, tc.use), flowDir)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseSourceResolvesAnAlias(t *testing.T) {
	flowDir := t.TempDir()
	list := yamlNode(t, "[&review ./packs/review, *review]")
	got, err := ParseSource(list.Content[1], flowDir)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(flowDir, "packs", "review"); got.Location != want {
		t.Fatalf("location %q, want %q", got.Location, want)
	}
}

func TestParseSourceRejects(t *testing.T) {
	cases := []struct {
		name, use, want string
	}{
		{"empty path", `""`, "use: the pack path is empty"},
		{"null", "~", "use: the pack path is empty"},
		{"bool", "false", "use: must be a path to a pack"},
		{"number", "42", "use: must be a path to a pack"},
		{"url as a path", "https://example.com/team/stages.git", "use: a Git pack is written as"},
		{"ssh url as a path", "git@host.example:team/stages.git", "use: a Git pack is written as"},
		{"list", "[a, b]", "use: must be a path"},
		{"no repository", "{ref: v1}", "use.git is required"},
		{"no ref", "{git: https://example.com/team/stages.git}", "use.ref is required"},
		{"unknown key", "{git: https://example.com/team/stages.git, ref: v1, branch: main}", "use.branch: unknown key"},
		{"path leaves the repository", "{git: https://example.com/team/stages.git, ref: v1, path: ../x}", "leaves the repository"},
		{"credentials in the url", "{git: 'https://user:secret@example.com/team/stages.git', ref: v1}", "credentials"},
		{"unsupported scheme", "{git: 'ftp://example.com/team/stages.git', ref: v1}", "unsupported URL scheme"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseSource(yamlNode(t, tc.use), t.TempDir())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}
