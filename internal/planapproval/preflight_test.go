package planapproval_test

import (
	"context"
	"errors"
	"testing"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/contracts/control"
	"github.com/akopichin/afm/internal/planapproval"
)

type fakeReader struct {
	snap control.ApprovalSnapshot
	err  error
}

func (f fakeReader) ApprovalSnapshot(context.Context, string) (control.ApprovalSnapshot, error) {
	return f.snap, f.err
}

func TestPreflight(t *testing.T) {
	good := control.ApprovalSnapshot{RunID: "run", StageID: "plan", PlanMarkdown: "# plan", Revision: "rev1"}
	req := control.ApproveExpectedRequest{RunID: "run", StageID: "plan", ExpectedRevision: "rev1"}
	other := errors.New("store down")

	tests := []struct {
		name     string
		reader   fakeReader
		req      control.ApproveExpectedRequest
		wantCode string // empty: success or passthrough error
		wantErr  error
		wantMsg  string
	}{
		{name: "matching snapshot", reader: fakeReader{snap: good}, req: req},
		{
			name:     "stage no longer waits",
			reader:   fakeReader{err: &engine.Error{Kind: engine.KindInvalid, Message: "x"}},
			req:      req,
			wantCode: control.CodeApprovalStale,
			wantMsg:  "the stage is no longer waiting for approval",
		},
		{name: "other read error passes through", reader: fakeReader{err: other}, req: req, wantErr: other},
		{
			name:     "run changed",
			reader:   fakeReader{snap: good},
			req:      control.ApproveExpectedRequest{RunID: "other", StageID: "plan", ExpectedRevision: "rev1"},
			wantCode: control.CodeApprovalRunChanged,
			wantMsg:  "run_id does not match the run served here",
		},
		{
			name:     "stage differs",
			reader:   fakeReader{snap: control.ApprovalSnapshot{RunID: "run", StageID: "x", PlanMarkdown: "p", Revision: "rev1"}},
			req:      req,
			wantCode: control.CodeApprovalUnavailable,
			wantMsg:  "the plan cannot be shown unchanged",
		},
		{
			name:     "plan is not utf-8",
			reader:   fakeReader{snap: control.ApprovalSnapshot{RunID: "run", StageID: "plan", PlanMarkdown: "\xff", Revision: "rev1"}},
			req:      req,
			wantCode: control.CodeApprovalUnavailable,
			wantMsg:  "the plan cannot be shown unchanged",
		},
		{
			name:     "revision differs",
			reader:   fakeReader{snap: good},
			req:      control.ApproveExpectedRequest{RunID: "run", StageID: "plan", ExpectedRevision: "rev0"},
			wantCode: control.CodeApprovalStale,
			wantMsg:  "the plan changed since it was read",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snap, err := planapproval.Preflight(context.Background(), tt.reader, tt.req)
			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			case tt.wantCode != "":
				var ee *engine.Error
				if !errors.As(err, &ee) || ee.Kind != engine.KindConflict || ee.Code != tt.wantCode || ee.Message != tt.wantMsg {
					t.Fatalf("err = %#v, want conflict %s %q", err, tt.wantCode, tt.wantMsg)
				}
				if snap != (control.ApprovalSnapshot{}) {
					t.Fatalf("snapshot must be empty on rejection, got %+v", snap)
				}
			default:
				if err != nil || snap != good {
					t.Fatalf("snap, err = %+v, %v; want the snapshot", snap, err)
				}
			}
		})
	}
}
