package server

import (
	orchestrator "github.com/akopichin/afm/contracts/control"

	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/akopichin/afm/contracts/graph"
	"github.com/akopichin/afm/contracts/state"
	"github.com/akopichin/afm/internal/stagestatus"
)

// GraphActions is the write/read service for Этап 9's dynamic-stage API — a SEPARATE, narrow interface, same
// convention as AssistantActions: nil = capability off, every route 404s.
type GraphActions interface {
	// PreviewAddStage validates req against the CURRENT registry and returns the resolved dependency diff
	// WITHOUT mutating anything.
	PreviewAddStage(req orchestrator.AddStageDraft) (orchestrator.AddStagePreview, error)
	// CommitAddStage durably adds the stage and wakes the scheduler.
	CommitAddStage(ctx context.Context, req orchestrator.AddStageDraft) (orchestrator.AddStageResult, error)
	// GraphRevision returns the registry's current revision — surfaced in GET /api/status for the dashboard
	// to detect a stale dialog without a round trip to preview.
	GraphRevision() int64
}

const maxAddStageBodyBytes = 16 << 10

// addStageRequest is the shared wire shape for POST /api/run/graph/preview and /api/run/graph/commit.
type addStageRequest struct {
	Kind             string   `json:"kind"`
	ID               string   `json:"id"`
	Name             string   `json:"name,omitempty"`
	Command          string   `json:"command"`
	Prompt           string   `json:"prompt"`
	TargetID         string   `json:"target_id,omitempty"`
	DependsOn        []string `json:"depends_on,omitempty"`
	ExpectedRevision int64    `json:"expected_revision,omitempty"`
	// RequestID is required for /commit (idempotency key), ignored for /preview.
	RequestID string `json:"request_id,omitempty"`
}

func (req addStageRequest) toDraft() orchestrator.AddStageDraft {
	return orchestrator.AddStageDraft{
		Kind:             req.Kind,
		TargetID:         req.TargetID,
		ExplicitDeps:     req.DependsOn,
		ExpectedRevision: req.ExpectedRevision,
		RequestID:        req.RequestID,
		Stage: graph.StageDraft{
			ID: req.ID, Name: req.Name, Command: req.Command, Prompt: req.Prompt,
		},
	}
}

// stagePreviewView is the JSON-facing projection of a graph.InsertionPlan — T9.6's dialog reads DependsOn/
// ExtraDeps/Order/Warnings to render the actual dependency diff, not just "a new row will appear."
type stagePreviewView struct {
	ID          string   `json:"id"`
	Name        string   `json:"name,omitempty"`
	Command     string   `json:"command"`
	CommandName string   `json:"command_name,omitempty"`
	Prompt      string   `json:"prompt"`
	DependsOn   []string `json:"depends_on"`
	// PlannedIn gives every hidden insertion point of DependsOn the plan file whose stages it still has to add; "" once
	// it has added them, because they are in DependsOn themselves.
	PlannedIn map[string]string   `json:"planned_in,omitempty"`
	ExtraDeps map[string][]string `json:"extra_deps,omitempty"`
	Order     []string            `json:"order"`
	Warnings  []string            `json:"warnings,omitempty"`
}

func (s *Server) stagePreviewFromPlan(plan graph.InsertionPlan) stagePreviewView {
	return stagePreviewView{
		ID: plan.Stage.ID, Name: plan.Stage.Name, Command: plan.Stage.Command, CommandName: s.commandName(plan.Stage.Command),
		Prompt: plan.Stage.Prompt, DependsOn: plan.Stage.DependsOn, ExtraDeps: plan.ExtraDeps, Order: plan.Order,
		Warnings: plan.Warnings,
	}
}

func plannedIn(dependsOn []string, rs state.RunState, configs map[string]StageConfig) map[string]string {
	planned := map[string]string{}
	for _, id := range dependsOn {
		file, status := configs[id].StagesFrom, rs.Stages[id].Status
		if !stagestatus.HidesPoint(file, status) {
			continue
		}
		if status == state.StatusDone {
			file = ""
		}
		planned[id] = file
	}
	return planned
}

// routeRunGraph handles POST /api/run/graph/{preview|commit}.
func (s *Server) routeRunGraph(w http.ResponseWriter, r *http.Request) {
	if s.graphActions == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeErrorCode(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	switch r.URL.Path {
	case "/api/run/graph/preview":
		s.handleGraphPreview(w, r)
	case "/api/run/graph/commit":
		s.handleGraphCommit(w, r)
	default:
		http.NotFound(w, r)
	}
}

func decodeAddStageRequest(w http.ResponseWriter, r *http.Request) (addStageRequest, bool) {
	var req addStageRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAddStageBodyBytes)).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeErrorCode(w, http.StatusRequestEntityTooLarge, "request_too_large")
			return addStageRequest{}, false
		}
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequestBody)
		return addStageRequest{}, false
	}
	return req, true
}

func (s *Server) handleGraphPreview(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeAddStageRequest(w, r)
	if !ok {
		return
	}
	rs := s.store.Snapshot() // before the preview: a point done by now has its stages in the graph of the preview
	preview, err := s.graphActions.PreviewAddStage(req.toDraft())
	if err != nil {
		s.writeError(w, err)
		return
	}
	stage := s.stagePreviewFromPlan(preview.Plan)
	stage.PlannedIn = plannedIn(stage.DependsOn, rs, s.stageConfigs())
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"stage":          stage,
		"graph_revision": preview.GraphRevision,
	})
}

func (s *Server) handleGraphCommit(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeAddStageRequest(w, r)
	if !ok {
		return
	}
	res, err := s.graphActions.CommitAddStage(r.Context(), req.toDraft())
	if err != nil {
		s.writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"stage": stagePreviewView{
			ID: res.Stage.ID, Name: res.Stage.Name, Command: res.Stage.Command, CommandName: s.commandName(res.Stage.Command),
			Prompt: res.Stage.Prompt, DependsOn: res.Stage.DependsOn,
		},
		"graph_revision": res.GraphRevision,
	})
}
