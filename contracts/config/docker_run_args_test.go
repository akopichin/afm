package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeLayer(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestDockerRunArgs_ProjectReplacesGlobal(t *testing.T) {
	const global = "docker:\n  run_args: [--memory=8g, --privileged]\n"
	for _, tc := range []struct {
		name    string
		project string
		want    []string
	}{
		{name: "absent keeps global", project: "docker:\n  enabled: true\n", want: []string{"--memory=8g", "--privileged"}},
		{name: "own list", project: "docker:\n  run_args: [--network=my-net]\n", want: []string{"--network=my-net"}},
		{name: "empty list clears", project: "docker:\n  run_args: []\n", want: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := LoadFrom(writeLayer(t, global), writeLayer(t, tc.project))
			if err != nil {
				t.Fatalf("LoadFrom: %v", err)
			}
			if !slices.Equal(cfg.Docker.RunArgs, tc.want) {
				t.Errorf("run_args = %q, want %q", cfg.Docker.RunArgs, tc.want)
			}
		})
	}
}

func TestDockerRunArgs_Rejected(t *testing.T) {
	for _, tc := range []struct {
		arg     string
		wantErr string
	}{
		{arg: "--memory 8g", wantErr: "--flag=value"},
		{arg: "-m=8g", wantErr: "--flag=value"},
		{arg: "8g", wantErr: "--flag=value"},
		{arg: "--", wantErr: "--flag=value"},
		{arg: "", wantErr: "--flag=value"},
		{arg: "--user=0", wantErr: "set by afm"},
		{arg: "--entrypoint=sh", wantErr: "set by afm"},
		{arg: "--detach", wantErr: "set by afm"},
		{arg: "--rm=false", wantErr: "set by afm"},
	} {
		t.Run(tc.arg, func(t *testing.T) {
			_, err := LoadFrom(t.TempDir(), writeLayer(t, "docker:\n  run_args: ['"+tc.arg+"']\n"))
			if err == nil || !strings.Contains(err.Error(), "docker.run_args") || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %v, want docker.run_args and %q", err, tc.wantErr)
			}
		})
	}
}

// A value may hold spaces and further "=": only the flag name is checked.
func TestDockerRunArgs_ValueIsNotInterpreted(t *testing.T) {
	want := []string{"--env=GREETING=hello world", "--volume=/data/my models:/models", "--add-host=db:host-gateway"}
	cfg, err := LoadFrom(t.TempDir(), writeLayer(t, "docker:\n  run_args:\n    - '"+strings.Join(want, "'\n    - '")+"'\n"))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if !slices.Equal(cfg.Docker.RunArgs, want) {
		t.Errorf("run_args = %q, want %q", cfg.Docker.RunArgs, want)
	}
}
