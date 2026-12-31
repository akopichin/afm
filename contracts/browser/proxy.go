package browser

import (
	"bytes"
	"encoding/json"
	"errors"
	"sync"
)

// Bounds one CDP message so a stalled Chrome cannot grow memory; also the WebSocket read limit.
const maxFrameBytes = 8 << 20

// ErrFrameTooLarge: an unterminated CDP frame exceeded maxFrameBytes.
var ErrFrameTooLarge = errors.New("browser: CDP frame exceeds max size")

type pipeFramer struct {
	buf []byte
}

func newPipeFramer() *pipeFramer { return &pipeFramer{} }

func (f *pipeFramer) feed(data []byte) [][]byte {
	msgs, _ := f.feedChecked(data)
	return msgs
}

// returns ErrFrameTooLarge instead of buffering forever
func (f *pipeFramer) feedChecked(data []byte) ([][]byte, error) {
	f.buf = append(f.buf, data...)
	var out [][]byte
	for {
		i := bytes.IndexByte(f.buf, 0)
		if i < 0 {
			if len(f.buf) > maxFrameBytes {
				return out, ErrFrameTooLarge
			}
			break
		}
		msg := make([]byte, i)
		copy(msg, f.buf[:i])
		out = append(out, msg)
		f.buf = f.buf[i+1:]
	}
	if len(f.buf) == 0 {
		f.buf = f.buf[:0]
	}
	return out, nil
}

func encodeFrame(msg []byte) []byte {
	out := make([]byte, len(msg)+1)
	copy(out, msg)
	out[len(msg)] = 0
	return out
}

type pendingReq struct {
	conn    *wsClient
	localID json.RawMessage
}

// conn nil means broadcast (a CDP event)
type routed struct {
	conn    *wsClient
	payload []byte
}

// Remaps ids so reconnecting clients never collide with a previous connection's in-flight ids.
type proxy struct {
	mu      sync.Mutex
	nextID  int64
	pending map[int64]pendingReq
}

func newProxy() *proxy { return &proxy{pending: map[int64]pendingReq{}} }

func (p *proxy) fromClient(conn *wsClient, msg []byte) []byte {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(msg, &m); err != nil {
		return msg // not an object we understand; forward verbatim
	}
	raw, ok := m["id"]
	if !ok {
		return msg
	}
	p.mu.Lock()
	p.nextID++
	gid := p.nextID
	p.pending[gid] = pendingReq{conn: conn, localID: raw}
	p.mu.Unlock()
	m["id"], _ = json.Marshal(gid)
	out, err := json.Marshal(m)
	if err != nil {
		return msg
	}
	return out
}

// restores the local id; an event without id is broadcast
func (p *proxy) fromChrome(msg []byte) *routed {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(msg, &m); err != nil {
		return &routed{conn: nil, payload: msg}
	}
	raw, ok := m["id"]
	if !ok {
		return &routed{conn: nil, payload: msg}
	}
	var gid int64
	if err := json.Unmarshal(raw, &gid); err != nil {
		return &routed{conn: nil, payload: msg}
	}
	p.mu.Lock()
	req, found := p.pending[gid]
	if found {
		delete(p.pending, gid)
	}
	p.mu.Unlock()
	if !found {
		return nil // stale or duplicate response: drop, never broadcast
	}
	m["id"] = req.localID
	out, err := json.Marshal(m)
	if err != nil {
		out = msg
	}
	return &routed{conn: req.conn, payload: out}
}

// late Chrome responses must not reach a reused connection
func (p *proxy) disconnect(conn *wsClient) {
	p.mu.Lock()
	for gid, req := range p.pending {
		if req.conn == conn {
			delete(p.pending, gid)
		}
	}
	p.mu.Unlock()
}
