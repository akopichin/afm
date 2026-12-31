// Package browser manages per-stage Chrome instances and proxies CDP through an authenticated WebSocket.
package browser

import "fmt"

// BrowserMode selects where the MCP and the tested-app URL come from.
type BrowserMode int

const (
	// Host run: pinned MCP already installed, app on the host port.
	BrowserModeNative BrowserMode = iota
	// In the afm container: MCP from the image, app URL is a host loopback publish.
	BrowserModeDocker
)

// Bump only on a breaking host/container transport change.
const TransportProtocolVersion = 1

// Descriptor tells `afm browser mcp` how to reach the manager and the app.
type Descriptor struct {
	Version  int    `json:"version"`
	Endpoint string `json:"endpoint"` // host:port of the WS listener (loopback native, host.docker.internal in Docker)
	Token    string `json:"token"`
	AppURL   string `json:"app_url"`
	Epoch    string `json:"epoch"`
	// Docker: the agent runs inside the afm container.
	Docker bool `json:"docker"`
}

// StageEndpoint is the per-stage WebSocket URL.
func (d *Descriptor) StageEndpoint(stageID string) string {
	// Plain ws is fine: loopback or host.docker.internal, authenticated by a bearer token.
	return fmt.Sprintf("ws://%s/session/%s/%s", d.Endpoint, d.Epoch, stageID) //nolint:revive // loopback transport, token-authenticated, no TLS
}
