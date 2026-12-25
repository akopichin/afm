package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLimitResetButton(t *testing.T) {
	for name, tc := range map[string]struct {
		status string
		quota  string
		offers bool
	}{
		"waits for the limit":         {status: "awaiting_quota", quota: `{"provider":"codex","until":"2026-10-20T08:00:00Z"}`, offers: true},
		"paused because of the limit": {status: "paused", quota: `{"provider":"codex","pause_reason":"no_reset"}`, offers: true},
		"paused by a person":          {status: "paused", quota: `{"provider":"codex"}`},
		"running":                     {status: "running", quota: "null"},
	} {
		t.Run(name, func(t *testing.T) {
			var posted []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/status":
					_, _ = fmt.Fprintf(w, `{"flow_name":"demo","started_at":"2026-10-20T06:00:00Z","run_status":"running","stages":[{"id":"impl","name":"Code","status":%q,"updated_at":"%s","quota":%s}]}`, tc.status, correctionStamp, tc.quota)
				case "/api/usage-limit/reset":
					body, _ := io.ReadAll(r.Body)
					posted = append(posted, string(body))
					_, _ = w.Write([]byte(`{"woken":1}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			service, store, _ := testService(t, srv.Listener.Addr().(*net.TCPAddr).Port)
			if err := service.showPlan(context.Background(), 17, service.selected(17), "impl", "", false); err != nil {
				t.Fatal(err)
			}
			var action Intent
			for _, callback := range store.Snapshot().Callbacks {
				if callback.Intent.Kind == IntentResetLimit {
					action = callback.Intent
				}
			}
			if offered := action.Kind == IntentResetLimit; offered != tc.offers {
				t.Fatalf("button offered = %v, want %v", offered, tc.offers)
			}
			if !tc.offers {
				return
			}
			if err := service.HandleIntent(context.Background(), 17, action); err != nil {
				t.Fatal(err)
			}
			if len(posted) != 1 || posted[0] != `{"provider":"codex"}` {
				t.Fatalf("posted %v, want one reset of codex", posted)
			}
		})
	}
}
