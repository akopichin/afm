package serve

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/akopichin/afm/pkg/runregistry"
)

// uncertain is non-terminal: the host crashed after accepting but before it knew the child's pid.
const (
	StateAccepted  = "accepted"
	StateStarting  = "starting"
	StateReady     = "ready"
	StateFailed    = "failed"
	StateUncertain = "uncertain"
	StateLost      = "lost"
	StateExited    = "exited"
)

const (
	outcomeLaunchFailed  = "launch_failed"
	outcomeUnknown       = "unknown"
	outcomeProcessExited = "process_exited"
)

var ErrRequestConflict = errors.New("request_id was already used with different parameters")

// Only the task's digest is kept; the text lives in the tasks directory.
type LaunchParams struct {
	MatchingImage bool     `json:"matching_image,omitempty"`
	Project       string   `json:"project"`
	Pipeline      string   `json:"pipeline,omitempty"`
	Flow          string   `json:"flow,omitempty"`
	Mode          string   `json:"mode"`
	Worktree      string   `json:"worktree,omitempty"`
	NoWorktree    bool     `json:"no_worktree,omitempty"`
	MCPAllow      []string `json:"mcp_allow,omitempty"`
	TaskSHA256    string   `json:"task_sha256,omitempty"`
}

// Stored in launches/<launch_id>.json.
type Receipt struct {
	CancelRequestedRunID string       `json:"cancel_requested_run_id,omitempty"`
	OutcomeRunID         string       `json:"outcome_run_id,omitempty"`
	Outcome              string       `json:"outcome,omitempty"`
	SchemaVersion        int          `json:"schema_version"`
	LaunchID             string       `json:"launch_id"`
	RequestID            string       `json:"request_id"`
	ParamsHash           string       `json:"params_hash"`
	Params               LaunchParams `json:"params"`
	// What admission compared at accept time; never follows later config edits.
	Identity LaunchIdentity `json:"identity,omitzero"`
	State    string         `json:"state"`
	// Until proven, a failed launch still holds its running slot and identity.
	ProcessGone  bool   `json:"process_gone,omitempty"`
	PID          int    `json:"pid,omitempty"`
	ProcessStart string `json:"process_start,omitempty"`
	InstanceID   string `json:"instance_id,omitempty"`
	RunID        string `json:"run_id,omitempty"`
	// Kept so reports of earlier repeat cycles resolve after the process exits.
	PreviousRunIDs []string  `json:"previous_run_ids,omitempty"`
	RunsDir        string    `json:"runs_dir,omitempty"`
	ExitCode       *int      `json:"exit_code,omitempty"`
	Error          string    `json:"error,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	// Zero before the proof and in receipts written before it was kept.
	EndedAt time.Time `json:"ended_at,omitzero"`
}

func (r Receipt) outcomeFor(runID string) string {
	switch {
	case r.Outcome != "" && r.OutcomeRunID == runID:
		return r.Outcome
	case r.State == StateLost:
		return outcomeUnknown
	case r.State == StateFailed && r.PID == 0:
		return outcomeLaunchFailed
	default:
		return ""
	}
}

// Checkout and run directory name: equal identities would run a flow over each other. Zero means unknown.
type LaunchIdentity struct {
	Checkout string `json:"checkout"`
	RunName  string `json:"run_name"`
}

func (r Receipt) startingSlot() bool {
	return r.State == StateAccepted || r.State == StateStarting || r.State == StateUncertain
}

// Holds max_running and the identity until exit is proven, even after a failed start.
func (r Receipt) holdsRuntime() bool {
	switch r.State {
	case StateAccepted, StateStarting, StateUncertain, StateReady:
		return true
	case StateFailed:
		return r.PID != 0 && !r.ProcessGone
	default:
		return false
	}
}

// A Docker run whose container answered at afm's exit is not proven gone, nor is a lost or pid-less launch.
func (r Receipt) forgettable(now time.Time) bool {
	provenGone := r.ProcessGone && r.PID != 0 && (r.State == StateExited || r.State == StateFailed)
	return provenGone && now.Sub(r.endedAt()) > endedLaunchKept
}

// Older receipts have no EndedAt: their last update ends them.
func (r Receipt) endedAt() time.Time {
	if r.EndedAt.IsZero() {
		return r.UpdatedAt
	}
	return r.EndedAt
}

// A request_id reused after its launch was forgotten is a new launch under the same id.
func (r Receipt) sameLaunch(other Receipt) bool {
	return r.LaunchID == other.LaunchID && r.CreatedAt.Equal(other.CreatedAt)
}

// Lets the child be recognised before it reports anything; a re-accepted launch is another process.
func instanceIDFor(launchID string, acceptedAt time.Time) string {
	sum := sha256.Sum256([]byte(launchID + " " + acceptedAt.UTC().Format(time.RFC3339Nano)))
	return hex.EncodeToString(sum[:16])
}

// Hosts that did not save it gave each launch the start of its launch id.
func (r Receipt) childInstanceID() string {
	if r.InstanceID == "" {
		return r.LaunchID[:32]
	}
	return r.InstanceID
}

func LaunchID(requestID string) string {
	sum := sha256.Sum256([]byte(requestID))
	return hex.EncodeToString(sum[:])
}

func TaskDigest(task string) string {
	if task == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(task))
	return hex.EncodeToString(sum[:])
}

// The order of MCPAllow does not matter.
func ParamsHash(p LaunchParams) string {
	p.MCPAllow = slices.Sorted(slices.Values(p.MCPAllow))
	data, _ := json.Marshal(p)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Atomic (temp, fsync, link). The identity is not compared on a repeat: it may resolve differently later.
func (h *Host) CreateReceipt(requestID string, params LaunchParams, identity LaunchIdentity, now time.Time) (r Receipt, created bool, err error) {
	if err := h.lockWriter(); err != nil {
		return Receipt{}, false, err
	}
	defer h.mu.Unlock()
	launchID := LaunchID(requestID)
	r = Receipt{
		SchemaVersion: stateSchemaVer,
		LaunchID:      launchID,
		RequestID:     requestID,
		ParamsHash:    ParamsHash(params),
		Params:        params,
		Identity:      identity,
		InstanceID:    instanceIDFor(launchID, now),
		State:         StateAccepted,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	created, err = h.linkReceipt(r)
	if err != nil {
		return Receipt{}, false, err
	}
	if created {
		return r, true, nil
	}
	existing, err := h.readReceipt(launchID)
	if err != nil {
		return Receipt{}, false, err
	}
	if existing.ParamsHash != r.ParamsHash {
		return existing, false, ErrRequestConflict
	}
	return existing, false, nil
}

// Keeps EndedAt: later changes do not move it.
func (h *Host) UpdateReceipt(launchID string, now time.Time, fn func(*Receipt)) (Receipt, error) {
	if err := h.lockWriter(); err != nil {
		return Receipt{}, err
	}
	defer h.mu.Unlock()
	r, err := h.readReceipt(launchID)
	if err != nil {
		return Receipt{}, err
	}
	before := r
	fn(&r)
	if reflect.DeepEqual(before, r) {
		return r, nil
	}
	r.UpdatedAt = now
	switch {
	case before.ProcessGone:
		r.EndedAt = before.endedAt()
	case r.ProcessGone:
		r.EndedAt = now
	default:
	}
	if err := writeJSON(h.receiptPath(launchID), r); err != nil {
		return Receipt{}, err
	}
	return r, nil
}

func (h *Host) Receipt(launchID string) (Receipt, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.readReceipt(launchID)
}

func (h *Host) Receipts() ([]Receipt, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ids, err := h.receiptIDs()
	if err != nil {
		return nil, err
	}
	var out []Receipt
	for _, id := range ids {
		r, err := h.readReceipt(id)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b Receipt) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}

// After this the request_id starts anew.
const endedLaunchKept = 7 * 24 * time.Hour

// An unreadable receipt stops the pass before anything is removed.
func (h *Host) pruneEndedLaunches(now time.Time) (pruned []string, err error) {
	if err := h.lockWriter(); err != nil {
		return nil, err
	}
	defer h.mu.Unlock()
	ids, err := h.receiptIDs()
	if err != nil {
		return nil, err
	}
	var forgettable []string
	for _, id := range ids {
		r, err := h.readReceipt(id)
		if err != nil {
			return nil, err
		}
		if r.forgettable(now) {
			forgettable = append(forgettable, id)
		}
	}
	var errs []error
	for _, id := range forgettable {
		// The log goes first: after a crash in between, the receipt leads the next sweep to it.
		if err := os.Remove(h.LogPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		if err := os.Remove(h.receiptPath(id)); err != nil {
			errs = append(errs, err)
			continue
		}
		pruned = append(pruned, id)
	}
	return pruned, errors.Join(errs...)
}

func (h *Host) receiptIDs() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(h.dir, launchesDirName))
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && !strings.HasPrefix(e.Name(), ".") {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (h *Host) receiptPath(launchID string) string {
	return filepath.Join(h.dir, launchesDirName, launchID+".json")
}

func (h *Host) readReceipt(launchID string) (Receipt, error) {
	var r Receipt
	if err := readJSON(h.receiptPath(launchID), &r); err != nil {
		return Receipt{}, err
	}
	return r, nil
}

func (h *Host) linkReceipt(r Receipt) (bool, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Join(h.dir, launchesDirName), "."+r.LaunchID+".tmp-*")
	if err != nil {
		return false, fmt.Errorf("create receipt temp: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone already after a successful link
	_, err = tmp.Write(append(data, '\n'))
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return false, fmt.Errorf("write receipt temp: %w", err)
	}
	err = os.Link(tmp.Name(), h.receiptPath(r.LaunchID))
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("publish receipt: %w", err)
	}
	return true, syncDir(filepath.Join(h.dir, launchesDirName))
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

const maxRunHistory = 64

type runBinding struct {
	RunID          string
	PreviousRunIDs []string
	RunsDir        string
	// RunID is what the process answered after the caller read the saved binding.
	Live bool
}

func (b runBinding) names(runID string) bool {
	return b.RunID == runID || slices.Contains(b.PreviousRunIDs, runID)
}

// History only grows; based is the saved run read before observing. A run is current only if provably newer;
// a raced one stays in history, and only a live answer given after the last commit takes it back out.
func mergeRunBinding(saved runBinding, based string, observed runBinding) runBinding {
	out := runBinding{RunID: saved.RunID, RunsDir: saved.RunsDir}
	if observed.RunsDir != "" {
		out.RunsDir = observed.RunsDir
	}
	history := append(slices.Clone(saved.PreviousRunIDs), observed.PreviousRunIDs...)
	switch {
	case observed.RunID == "" || observed.RunID == saved.RunID:
		// Nothing new about the current run.
	case saved.RunID == "" || slices.Contains(observed.PreviousRunIDs, saved.RunID),
		saved.RunID == based && (observed.Live || !slices.Contains(saved.PreviousRunIDs, observed.RunID)):
		history = append(history, saved.RunID)
		out.RunID = observed.RunID
	default:
		history = append(history, observed.RunID)
	}
	for _, id := range history {
		if id != "" && id != out.RunID && !slices.Contains(out.PreviousRunIDs, id) {
			out.PreviousRunIDs = append(out.PreviousRunIDs, id)
		}
	}
	if len(out.PreviousRunIDs) > maxRunHistory {
		out.PreviousRunIDs = out.PreviousRunIDs[len(out.PreviousRunIDs)-maxRunHistory:]
	}
	return out
}

func (r *Receipt) binding() runBinding {
	return runBinding{RunID: r.RunID, PreviousRunIDs: r.PreviousRunIDs, RunsDir: r.RunsDir}
}

func (r *Receipt) setBinding(b runBinding) {
	r.RunID, r.PreviousRunIDs, r.RunsDir = b.RunID, b.PreviousRunIDs, b.RunsDir
}

// runtime is fresher than the record about the current run.
func recordBinding(rec runregistry.Record, runtime *Runtime) runBinding {
	b := runBinding{RunID: rec.RunID, PreviousRunIDs: rec.PreviousRunIDs, RunsDir: rec.RunsDir}
	if runtime == nil || runtime.RunID == "" {
		return b
	}
	b.Live = true
	if runtime.RunID != rec.RunID {
		b.PreviousRunIDs = append(slices.Clone(rec.PreviousRunIDs), rec.RunID)
		b.RunID = runtime.RunID
	}
	return b
}

// The process must match too once the receipt knows it.
func recordOfLaunch(r Receipt, rec runregistry.Record) bool {
	if rec.LaunchID != r.LaunchID || rec.InstanceID != r.childInstanceID() {
		return false
	}
	return r.PID == 0 || (rec.PID == r.PID && (r.ProcessStart == "" || rec.ProcessStart == r.ProcessStart))
}

// Leaves the state alone and ignores a record of another process.
func (r *Receipt) mergeObserved(rec runregistry.Record, runtime *Runtime, based string) {
	if recordOfLaunch(*r, rec) {
		r.setBinding(mergeRunBinding(r.binding(), based, recordBinding(rec, runtime)))
	}
}

// based is the receipt's current run as seen before observing.
func (r *Receipt) bindRecord(rec runregistry.Record, runtime *Runtime, based string) {
	if r.PID == 0 {
		r.PID, r.ProcessStart = rec.PID, rec.ProcessStart
	}
	r.InstanceID = rec.InstanceID
	r.setBinding(mergeRunBinding(r.binding(), based, recordBinding(rec, runtime)))
}
