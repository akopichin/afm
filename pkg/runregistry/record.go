// Package runregistry publishes one record per running afm process so a host can find runs it did not start.
package runregistry

import (
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
	"regexp"
	"time"
)

// Readers skip records with another version.
const SchemaVersion = 1

const MaxPreviousRunIDs = 20

var instanceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Worktree is empty when the run works in the project root.
type Project struct {
	Root     string `json:"root"`
	RunName  string `json:"run_name,omitempty"`
	Worktree string `json:"worktree,omitempty"`
}

// No secrets and no workflow state: a host reads state from the process's own API.
type Record struct {
	SchemaVersion int    `json:"schema_version"`
	InstanceID    string `json:"instance_id"`
	// Empty for runs started by hand.
	LaunchID string `json:"launch_id,omitempty"`
	PID      int    `json:"pid"`
	// Tells this process from a later one that reuses its PID.
	ProcessStart string  `json:"process_start,omitempty"`
	AFMVersion   string  `json:"afm_version,omitempty"`
	Mode         string  `json:"mode,omitempty"`
	Docker       bool    `json:"docker,omitempty"`
	Project      Project `json:"project"`
	RunsDir      string  `json:"runs_dir,omitempty"`
	// Empty until the HTTP server listens.
	APIURL         string    `json:"api_url,omitempty"`
	MCP            bool      `json:"mcp,omitempty"`
	Dashboard      bool      `json:"dashboard,omitempty"`
	RunID          string    `json:"run_id,omitempty"`
	PreviousRunIDs []string  `json:"previous_run_ids,omitempty"`
	Ready          bool      `json:"ready,omitempty"`
	StartedAt      time.Time `json:"started_at"`
	// A heartbeat, not proof of health.
	UpdatedAt time.Time `json:"updated_at"`
}

func Dir(home string) string {
	return filepath.Join(home, ".afm", "active-runs")
}

func NewInstanceID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("runregistry: no randomness: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

func ValidInstanceID(id string) bool {
	return instanceIDPattern.MatchString(id)
}
