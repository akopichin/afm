//go:build unix

package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// /mcp is mounted by default in both modes with every permission group.
func TestRunMCPMountsByDefault(t *testing.T) {
	for _, mode := range bothModes {
		t.Run(mode, func(t *testing.T) {
			fx := newModeFixture(t, mode, "auto.yaml", "")
			child := fx.start()
			fx.waitReady(child)
			child.waitOutput(t, "mcp: "+fx.base()+"/mcp")

			names := mcpToolNames(t, fx.base()+"/mcp")
			for _, write := range []string{"afm_interaction_reply", "afm_stage_decide", "afm_stage_pause", "afm_budget_adjust"} {
				if !slices.Contains(names, write) {
					t.Errorf("tool %s missing by default: %v", write, names)
				}
			}
		})
	}
}

func TestRunMCPReadOnlyKeyword(t *testing.T) {
	fx := newModeFixture(t, modeCore, "auto.yaml", "")
	child := fx.start("--mcp-allow", "read")
	fx.waitReady(child)

	names := mcpToolNames(t, fx.base()+"/mcp")
	for _, write := range []string{"afm_interaction_reply", "afm_stage_decide", "afm_stage_pause", "afm_budget_adjust"} {
		if slices.Contains(names, write) {
			t.Errorf("tool %s listed with --mcp-allow read: %v", write, names)
		}
	}
}

func TestRunMCPAcceptsNamedGroups(t *testing.T) {
	fx := newModeFixture(t, modeCore, "auto.yaml", "")
	child := fx.start("--mcp", "--mcp-allow", "reply,stages,approve,budget")
	fx.waitReady(child)
	mcpToolNames(t, fx.base()+"/mcp")
}

// With --mcp-off the route answers JSON, not the SPA fallback.
func TestRunMCPOff(t *testing.T) {
	for _, mode := range bothModes {
		t.Run(mode, func(t *testing.T) {
			fx := newModeFixture(t, mode, "auto.yaml", "")
			child := fx.start("--mcp-off")
			fx.waitReady(child)

			code, body, header := fx.call(http.MethodPost, "/mcp", "{}", nil)
			if code != http.StatusNotFound || !strings.Contains(body, "mcp_disabled") || !strings.Contains(header.Get("Content-Type"), "json") {
				t.Errorf("POST /mcp = %d %q (%s), want 404 JSON mcp_disabled", code, body, header.Get("Content-Type"))
			}
			if strings.Contains(child.out.String(), "mcp:") {
				t.Errorf("mcp line announced with --mcp-off:\n%s", child.out.String())
			}
		})
	}
}
