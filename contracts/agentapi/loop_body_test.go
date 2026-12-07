package agentapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeLoopBody_AcceptsEveryStageIDAFlowAllows(t *testing.T) {
	for _, field := range []string{"until_stage", "origin_stage"} {
		body := `{"request_id":"r1","action":"add","every":"5m","prompt":"p","` + field + `":"impl.v2"}`
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		_, cmd, ok := DecodeLoopBody(w, r)
		if !ok {
			t.Fatalf("%s impl.v2: refused with %d %s", field, w.Code, w.Body.String())
		}
		if cmd.UntilStage+cmd.OriginStage != "impl.v2" {
			t.Fatalf("%s: command = %+v", field, cmd)
		}
	}
}

func TestDecodeLoopBody_RefusesAnUnsafeStageID(t *testing.T) {
	for _, id := range []string{"..", "a/b", "a b"} {
		body := `{"request_id":"r1","action":"add","every":"5m","prompt":"p","until_stage":"` + id + `"}`
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		if _, _, ok := DecodeLoopBody(w, r); ok || w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_stage_id") {
			t.Fatalf("until_stage %q: ok=%v %d %s", id, ok, w.Code, w.Body.String())
		}
	}
}
