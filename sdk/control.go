package afmsdk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// Approve approves a stage plan awaiting approval.
func (r *Run) Approve(ctx context.Context, stageID string) error {
	return r.post(ctx, "/api/stages/"+url.PathEscape(stageID)+"/approve", nil)
}

// Retry retries a failed stage.
func (r *Run) Retry(ctx context.Context, stageID string) error {
	return r.post(ctx, "/api/stages/"+url.PathEscape(stageID)+"/retry", nil)
}

// Revise sends feedback for plan revision.
func (r *Run) Revise(ctx context.Context, stageID, feedback string) error {
	body, err := json.Marshal(map[string]string{"feedback": feedback})
	if err != nil {
		return fmt.Errorf("afmsdk: revise: encode request: %w", err)
	}
	return r.post(ctx, "/api/stages/"+url.PathEscape(stageID)+"/revise", body)
}

func (r *Run) post(ctx context.Context, path string, body []byte) error {
	var payload any
	if body != nil {
		payload = json.RawMessage(body)
	}
	_, err := r.request(ctx, http.MethodPost, path, payload, maxJSONBytes)
	return err
}

// Pause and Continue do not check an expected stage sequence, so read the status first.
func (r *Run) Pause(ctx context.Context, stageID string) error {
	return r.post(ctx, stagePath(stageID, "/pause"), nil)
}

func (r *Run) Continue(ctx context.Context, stageID string) error {
	return r.post(ctx, stagePath(stageID, "/continue"), nil)
}

// ResetLimit continues every stage and helper waiting for provider's usage limit (QuotaView.Provider).
// What a person paused stays paused; nothing waiting is an HTTP 409.
func (r *Run) ResetLimit(ctx context.Context, provider string) error {
	body, err := json.Marshal(map[string]string{"provider": provider})
	if err != nil {
		return err
	}
	return r.post(ctx, "/api/usage-limit/reset", body)
}
