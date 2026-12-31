package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

const (
	runtimeProtocol     = 1
	probeTimeout        = 3 * time.Second
	maxRuntimeBodyBytes = 64 << 10
	probeOp             = "runtime probe"
)

// Loopback http only: endpoints have no authentication, so nothing may leave the machine.
func ParseLoopbackURL(raw string) (*url.URL, error) {
	// Errors never carry the URL: it may hold credentials, and url.Parse echoes its input.
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return nil, errors.New("want a loopback http URL such as http://127.0.0.1:8080")
	}
	if u.User != nil {
		return nil, errors.New("URL credentials are not allowed")
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("only loopback hosts (127.0.0.1, localhost, [::1]) are allowed, not %q", host)
	}
	return u, nil
}

type Runtime struct {
	ProtocolVersion int    `json:"protocol_version"`
	Mode            string `json:"mode"`
	RunID           string `json:"run_id"`
	Ready           bool   `json:"ready"`
	// Empty for an afm that predates it.
	InstanceID string `json:"instance_id"`
}

// A redirect would carry the request off the validated loopback endpoint.
var noRedirectClient = &http.Client{
	Timeout:       probeTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Transport failures come back as *RemoteError.
func ProbeRuntime(ctx context.Context, endpoint string) (Runtime, error) {
	u, err := ParseLoopbackURL(endpoint)
	if err != nil {
		return Runtime{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.Scheme+"://"+u.Host+"/api/runtime", nil)
	if err != nil {
		return Runtime{}, remoteFailure(probeOp, err)
	}
	resp, err := noRedirectClient.Do(req)
	if err != nil {
		return Runtime{}, remoteFailure(probeOp, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Runtime{}, fmt.Errorf("%s: HTTP %d", probeOp, resp.StatusCode)
	}
	var rt Runtime
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxRuntimeBodyBytes)).Decode(&rt); err != nil {
		return Runtime{}, remoteFailure(probeOp, err)
	}
	if rt.ProtocolVersion != runtimeProtocol {
		return Runtime{}, fmt.Errorf("%s: protocol version %d, want %d", probeOp, rt.ProtocolVersion, runtimeProtocol)
	}
	return rt, nil
}
