package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/akopichin/afm-engine/host"
	"github.com/akopichin/afm/pkg/mcpserver"
	"github.com/akopichin/afm/pkg/serve"
)

const (
	mcpRefusalGrace   = 2 * time.Second
	mcpTransportStdio = "stdio"
	mcpDefaultPath    = "/mcp"
	// Newer protocol versions have no standalone GET stream, so the bridge must not open one.
	mcpNoStandaloneStreamFrom = "2026-07-28"
	mcpMaxEventBytes          = 1 << 20
	mcpErrorBodyBytes         = 1 << 10
	mcpMethodCancelled        = "notifications/cancelled"
	// A cancelled call may never be answered, so only the latest keep their IDs (MCP forbids reusing an ID).
	mcpCancelledCallsKept = 256
	// A client ID with this prefix gets it once more on the endpoint side, so it never takes a ping's ID.
	mcpBridgeIDPrefix = "afm-bridge-"
)

// Inside the endpoint's idle timeout; tests shorten it.
var mcpKeepAliveEvery = mcpserver.KeepAliveEvery

func newMCPCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "MCP integration for a running afm run",
	}
	cmd.AddCommand(newMCPServeCmd())
	return cmd
}

func newMCPServeCmd() *cobra.Command {
	var transport, connect string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Bridge stdio MCP to the /mcp endpoint of a running afm run or afm serve",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if transport != mcpTransportStdio {
				return fmt.Errorf("--transport %q: only %s is supported", transport, mcpTransportStdio)
			}
			endpoint, err := parseMCPConnect(connect)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(commandContext(cmd), os.Interrupt)
			defer stop()
			// stdout carries protocol messages only.
			if err := serveMCPBridge(ctx, endpoint, http.DefaultTransport, os.Stdin, os.Stdout, os.Stderr); err != nil {
				fmt.Fprintf(os.Stderr, "afm mcp: %v\n", err)
				return &host.ExitError{Code: 1, Silent: true}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&transport, "transport", mcpTransportStdio, "client-side transport (only stdio)")
	cmd.Flags().StringVar(&connect, "connect", "", "loopback URL of the HTTP API of afm run (e.g. http://127.0.0.1:8080) or of afm serve (http://127.0.0.1:8100)")
	_ = cmd.MarkFlagRequired("connect")
	return cmd
}

// The endpoint has no authentication, so only loopback http is accepted; bare host:port means /mcp.
func parseMCPConnect(raw string) (string, error) {
	u, err := serve.ParseLoopbackURL(raw)
	if err != nil {
		return "", fmt.Errorf("--connect: %w", err)
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = mcpDefaultPath
	}
	return u.String(), nil
}

// Returns nil when stdin ends (session deleted), an error when the session breaks.
func serveMCPBridge(ctx context.Context, endpoint string, base http.RoundTripper, stdin io.ReadCloser, stdout io.WriteCloser, stderr io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	b := &mcpBridge{endpoint: endpoint, stderr: stderr, keepAliveEvery: mcpKeepAliveEvery}
	// A redirect would carry the body and session headers off the validated loopback endpoint.
	b.client = &http.Client{
		Transport:     &bridgeRoundTripper{bridge: b, base: base},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	stdio, err := (&sdkmcp.IOTransport{Reader: stdin, Writer: stdout}).Connect(ctx)
	if err != nil {
		return err
	}
	remote, err := (&sdkmcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: b.client, DisableStandaloneSSE: true}).Connect(ctx)
	if err != nil {
		return err
	}

	// Only the first report ends the bridge; later ones are dropped instead of blocking their sender.
	errs := make(chan error, 1)
	b.fail = func(err error) {
		select {
		case errs <- err:
		default:
		}
	}
	b.stdio, b.remote = stdio, remote
	var wg sync.WaitGroup
	wg.Go(func() { b.fail(b.toServer(ctx)) })
	wg.Go(func() { b.fail(b.fromServer(ctx)) })

	result := <-errs
	if result != nil && !errors.Is(result, io.EOF) {
		b.awaitForwards()
	}
	// A parked request must not delay the session cleanup.
	cancel()
	// Closing remote deletes the session; closing stdio unblocks its reader.
	_ = remote.Close()
	_ = stdio.Close()
	wg.Wait()
	b.forwards.Wait()
	if b.disabled() {
		return b.describe(result)
	}
	if result == nil || errors.Is(result, io.EOF) || errors.Is(result, context.Canceled) {
		return nil
	}
	return b.describe(result)
}

type mcpBridge struct {
	endpoint       string
	stderr         io.Writer
	client         *http.Client
	stdio          sdkmcp.Connection
	remote         sdkmcp.Connection
	fail           func(error)
	keepAliveEvery time.Duration

	// Each send has its own goroutine so a parked call blocks nothing.
	forwards sync.WaitGroup

	mu          sync.Mutex
	initID      jsonrpc.ID
	version     string
	rejected    string // last non-2xx answer of the endpoint, for the exit message
	initialized sync.Once
	// Unanswered calls and pings by endpoint-side ID; cancelled ones stay, as a late answer carries only the ID.
	calls map[jsonrpc.ID]*bridgeCall
	// Oldest first; the oldest gives up its ID first.
	cancelled []*bridgeCall
}

// Cancelling its context stops this call's send or SSE read without touching other calls.
type bridgeCall struct {
	id        jsonrpc.ID // see endpointID
	ctx       context.Context
	cancel    context.CancelFunc
	cancelled bool // guarded by mcpBridge.mu
}

// The SDK also reports the failed request from Read, which could close stdio before the refusal is written.
func (b *mcpBridge) awaitForwards() {
	settled := make(chan struct{})
	go func() {
		b.forwards.Wait()
		close(settled)
	}()
	select {
	case <-settled:
	case <-time.After(mcpRefusalGrace):
	}
}

// On mcp_disabled stdout stays empty, so the client sees EOF and the reason goes to stderr.
func (b *mcpBridge) disabled() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rejected == "mcp_disabled"
}

func (b *mcpBridge) protocolVersion() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.version
}

// Not waiting for answers: EOF and cancels are seen while a call is parked. Registered before its goroutine starts.
func (b *mcpBridge) toServer(ctx context.Context) error {
	for {
		msg, err := b.stdio.Read(ctx)
		if err != nil {
			return err
		}
		req, isRequest := msg.(*jsonrpc.Request)
		var call *bridgeCall
		switch {
		case isRequest && req.IsCall():
			sent := *req
			sent.ID = endpointID(req.ID)
			if call = b.register(ctx, &sent); call == nil {
				b.forwards.Go(func() {
					b.answerLocally(ctx, req.ID, jsonrpc.CodeInvalidRequest, "the request id is in use by an earlier call that has not been answered yet")
				})
				continue
			}
			msg = &sent
		case isRequest && req.Method == mcpMethodCancelled:
			msg = b.cancelCall(req)
		default:
		}
		b.forwards.Go(func() { b.forward(ctx, msg, call) })
	}
}

// nil means an earlier pending or cancelled call still owns the ID; MCP forbids reusing IDs.
func (b *mcpBridge) register(ctx context.Context, req *jsonrpc.Request) *bridgeCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, taken := b.calls[req.ID]; taken {
		return nil
	}
	callCtx, cancel := context.WithCancel(ctx) //nolint:gosec // retire and cancelCall call cancel
	call := &bridgeCall{id: req.ID, ctx: callCtx, cancel: cancel}
	if b.calls == nil {
		b.calls = map[jsonrpc.ID]*bridgeCall{}
	}
	b.calls[req.ID] = call
	if req.Method == "initialize" {
		b.initID = req.ID
	}
	return call
}

// A later call that reused the ID is left alone.
func (b *mcpBridge) retire(call *bridgeCall) {
	b.mu.Lock()
	if b.calls[call.id] == call {
		delete(b.calls, call.id)
	}
	b.mu.Unlock()
	call.cancel()
}

func (b *mcpBridge) callFor(id jsonrpc.ID) *bridgeCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls[id]
}

// A queued call is never sent; returns the notification for one the server already runs. The call keeps its ID.
func (b *mcpBridge) cancelCall(req *jsonrpc.Request) *jsonrpc.Request {
	var p sdkmcp.CancelledParams
	if json.Unmarshal(req.Params, &p) != nil {
		return req
	}
	id, err := jsonrpc.MakeID(p.RequestID)
	if err != nil {
		return req
	}
	sentID := endpointID(id)
	if call := b.markCancelled(sentID); call != nil {
		call.cancel()
	}
	if sentID == id {
		return req
	}
	p.RequestID = sentID.Raw()
	params, err := json.Marshal(p)
	if err != nil {
		return req
	}
	sent := *req
	sent.Params = params
	return &sent
}

func (b *mcpBridge) markCancelled(id jsonrpc.ID) *bridgeCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	call := b.calls[id]
	if call == nil || call.cancelled {
		return call
	}
	call.cancelled = true
	b.cancelled = append(b.cancelled, call)
	if len(b.cancelled) > mcpCancelledCallsKept {
		oldest := b.cancelled[0]
		b.cancelled = b.cancelled[1:]
		if b.calls[oldest.id] == oldest {
			delete(b.calls, oldest.id)
		}
	}
	return call
}

// A failed send of a call is answered on stdio unless cancelled; other failures end the bridge.
func (b *mcpBridge) forward(ctx context.Context, msg jsonrpc.Message, call *bridgeCall) {
	sendCtx := ctx
	if call != nil {
		sendCtx = call.ctx
	}
	err := b.remote.Write(sendCtx, msg)
	if err == nil {
		// Write returns with the answer's headers: the call stays registered until fromServer sees the answer.
		if req, ok := msg.(*jsonrpc.Request); ok && req.Method == "notifications/initialized" {
			b.initialized.Do(func() {
				go b.listen(ctx)
				go b.keepAlive(ctx)
			})
		}
		return
	}
	// A failed write reads no answer, so even a cancelled call can give up its ID.
	if call != nil {
		cancelled := call.ctx.Err() != nil
		b.retire(call)
		if cancelled {
			return
		}
	}
	if call == nil || b.disabled() {
		b.fail(err)
		return
	}
	id, _ := clientID(call.id)
	b.answerLocally(ctx, id, jsonrpc.CodeInternalError, b.describe(err).Error())
}

// So the client does not wait forever.
func (b *mcpBridge) answerLocally(ctx context.Context, id jsonrpc.ID, code int64, message string) {
	if err := b.stdio.Write(ctx, &jsonrpc.Response{ID: id, Error: &jsonrpc.Error{Code: code, Message: message}}); err != nil {
		b.fail(err)
	}
}

// The protocol version is read here: the SDK connection knows it only when driven by its own client.
func (b *mcpBridge) fromServer(ctx context.Context) error {
	for {
		msg, err := b.remote.Read(ctx)
		if err != nil {
			return err
		}
		if resp, ok := msg.(*jsonrpc.Response); ok {
			b.noteInitializeResult(resp)
			if call := b.callFor(resp.ID); call != nil {
				b.retire(call)
			}
			id, forClient := clientID(resp.ID)
			if !forClient {
				continue
			}
			if id != resp.ID {
				answer := *resp
				answer.ID = id
				msg = &answer
			}
		}
		if err := b.stdio.Write(ctx, msg); err != nil {
			return err
		}
	}
}

func (b *mcpBridge) noteInitializeResult(resp *jsonrpc.Response) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if resp.ID != b.initID || resp.Error != nil {
		return
	}
	var result struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(resp.Result, &result) == nil {
		b.version = result.ProtocolVersion
	}
}

// The endpoint closes a session after 30 minutes without POST; the notification stream does not count.
func (b *mcpBridge) keepAlive(ctx context.Context) {
	if b.remote.SessionID() == "" {
		return
	}
	ticker := time.NewTicker(b.keepAliveEvery)
	defer ticker.Stop()
	var last *bridgeCall
	for n := 1; ; n++ {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if last != nil && b.callFor(last.id) == last {
			continue
		}
		last = b.ping(ctx, n)
	}
}

// nil when not sent. A send that broke the connection ends the bridge through fromServer.
func (b *mcpBridge) ping(ctx context.Context, n int) *bridgeCall {
	req := &jsonrpc.Request{ID: stringID(mcpBridgeIDPrefix + "keepalive-" + strconv.Itoa(n)), Method: "ping"}
	call := b.register(ctx, req)
	if call == nil {
		return nil
	}
	if err := b.remote.Write(call.ctx, req); err != nil {
		b.retire(call)
		return nil
	}
	return call
}

// Its own ID unless it lies in the bridge's namespace.
func endpointID(id jsonrpc.ID) jsonrpc.ID {
	if s, ok := id.Raw().(string); ok && strings.HasPrefix(s, mcpBridgeIDPrefix) {
		return stringID(mcpBridgeIDPrefix + s)
	}
	return id
}

// false means the bridge's own ping.
func clientID(id jsonrpc.ID) (jsonrpc.ID, bool) {
	s, _ := id.Raw().(string)
	rest, inBridgeNamespace := strings.CutPrefix(s, mcpBridgeIDPrefix)
	switch {
	case !inBridgeNamespace:
		return id, true
	case strings.HasPrefix(rest, mcpBridgeIDPrefix):
		return stringID(rest), true
	default:
		return id, false
	}
}

func stringID(s string) jsonrpc.ID {
	id, _ := jsonrpc.MakeID(s) // a string is always a valid ID
	return id
}

// The SDK opens the standalone GET stream (resources/updated etc.) only for its own client.
func (b *mcpBridge) listen(ctx context.Context) {
	sessionID := b.remote.SessionID()
	version := b.protocolVersion()
	if sessionID == "" || version >= mcpNoStandaloneStreamFrom {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.endpoint, nil)
	if err != nil {
		return
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Mcp-Session-Id", sessionID)
	resp, err := b.client.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			_, _ = fmt.Fprintf(b.stderr, "afm mcp: notification stream: %v\n", err)
		}
		return
	}
	defer resp.Body.Close() //nolint:errcheck
	switch {
	case resp.StatusCode == http.StatusNotFound:
		b.fail(sdkmcp.ErrSessionMissing)
		return
	case resp.StatusCode != http.StatusOK:
		_, _ = fmt.Fprintf(b.stderr, "afm mcp: notification stream refused (HTTP %d): notifications will not arrive\n", resp.StatusCode)
		return
	}
	b.forwardEvents(ctx, resp.Body)
}

func (b *mcpBridge) forwardEvents(ctx context.Context, body io.Reader) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64<<10), mcpMaxEventBytes)
	var data []string
	flush := func() {
		if len(data) == 0 {
			return
		}
		payload := strings.Join(data, "\n")
		data = nil
		msg, err := jsonrpc.DecodeMessage([]byte(payload))
		if err != nil {
			_, _ = fmt.Fprintf(b.stderr, "afm mcp: dropped an undecodable notification: %v\n", err)
			return
		}
		if err := b.stdio.Write(ctx, msg); err != nil {
			b.fail(err)
		}
	}
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		default:
		}
	}
	flush()
	if ctx.Err() == nil {
		_, _ = fmt.Fprintln(b.stderr, "afm mcp: notification stream ended")
	}
}

func (b *mcpBridge) describe(err error) error {
	if errors.Is(err, sdkmcp.ErrSessionMissing) {
		return errors.New("the MCP session is gone: the run ended, moved to a new repeat cycle, or afm restarted; start the bridge again")
	}
	if b.disabled() {
		return errors.New("the process serves no MCP endpoint: the run was started with --mcp-off")
	}
	b.mu.Lock()
	rejected := b.rejected
	b.mu.Unlock()
	if rejected != "" {
		return fmt.Errorf("%w (endpoint answered %s)", err, rejected)
	}
	return err
}

// Adds MCP-Protocol-Version where the SDK omits it, and remembers why the endpoint refused a request.
type bridgeRoundTripper struct {
	bridge *mcpBridge
	base   http.RoundTripper
}

func (t *bridgeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("MCP-Protocol-Version") == "" {
		if version := t.bridge.protocolVersion(); version != "" {
			req = req.Clone(req.Context())
			req.Header.Set("MCP-Protocol-Version", version)
		}
	}
	resp, err := t.base.RoundTrip(req)
	if err != nil || resp.StatusCode < http.StatusBadRequest {
		return resp, err
	}
	head, _ := io.ReadAll(io.LimitReader(resp.Body, mcpErrorBodyBytes))
	resp.Body = readCloser{Reader: io.MultiReader(bytes.NewReader(head), resp.Body), Closer: resp.Body}
	var body struct {
		Error string `json:"error"`
	}
	reason := fmt.Sprintf("HTTP %d", resp.StatusCode)
	if json.Unmarshal(head, &body) == nil && body.Error != "" {
		reason = body.Error
	}
	t.bridge.mu.Lock()
	t.bridge.rejected = reason
	t.bridge.mu.Unlock()
	return resp, nil
}

type readCloser struct {
	io.Reader
	io.Closer
}
