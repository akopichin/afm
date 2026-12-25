package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLimitReset(t *testing.T) {
	for name, tc := range map[string]struct {
		body   string
		woken  int
		status int
		want   string
	}{
		"wakes the provider's waits": {body: `{"provider":"claude/balian-key"}`, woken: 2, status: http.StatusOK, want: `"woken":2`},
		"no provider":                {body: `{}`, status: http.StatusBadRequest, want: codeInvalidRequestBody},
		"broken body":                {body: `{`, status: http.StatusBadRequest, want: codeInvalidRequestBody},
		"nothing waits": {
			body: `{"provider":"claude/balian-key"}`, woken: 0,
			status: http.StatusConflict, want: "nothing waits for the usage limit",
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := setupTestServer(t)
			srv.useFakes(fakeStageActions{resetLimit: func(_ context.Context, provider string) (int, error) {
				if provider != "claude/balian-key" {
					t.Errorf("provider = %q", provider)
				}
				return tc.woken, nil
			}}, nil)
			w := httptest.NewRecorder()
			srv.handleLimitReset(w, httptest.NewRequest(http.MethodPost, "/api/usage-limit/reset", strings.NewReader(tc.body)))
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
				t.Errorf("answer = %d %s, want %d with %q", w.Code, w.Body, tc.status, tc.want)
			}
		})
	}
}
