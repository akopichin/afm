package browser

import (
	"sync"

	"github.com/gorilla/websocket"
)

// session is one stage's Chrome and its clients; reconnects reuse it.
type session struct {
	key        string
	profileDir string
	mgr        *Manager

	once     sync.Once
	launched chan struct{} // closed when the launch attempt completes
	err      error

	// guards conn and closed: handoff between the launch goroutine and close
	mu     sync.Mutex
	conn   *chromeConn
	closed bool

	proxy   *proxy
	writeCh chan []byte // bounded, serialized

	clientsMu     sync.Mutex
	clients       map[*wsClient]struct{}
	clientsClosed bool // set by close() under clientsMu; rejects late registrations

	closeOnce sync.Once
	done      chan struct{}
}

// wsClient serializes sends with close.
type wsClient struct {
	ws   *websocket.Conn
	send chan []byte
	done chan struct{} // closed by serveClient cleanup; gates the writer and deliver
}

// blocks until the client disconnects
func (s *session) serveClient(ws *websocket.Conn) {
	c := &wsClient{ws: ws, send: make(chan []byte, writeQueueSize), done: make(chan struct{})}
	s.clientsMu.Lock()
	if s.clientsClosed {
		// torn down meanwhile: close the socket so the client does not hang
		s.clientsMu.Unlock()
		_ = ws.Close()
		return
	}
	s.clients[c] = struct{}{}
	s.clientsMu.Unlock()

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case msg := <-c.send:
				if err := ws.WriteMessage(websocket.TextMessage, msg); err != nil {
					return
				}
			case <-c.done:
				return
			case <-s.done:
				return
			}
		}
	}()

	for {
		_, msg, err := ws.ReadMessage()
		if err != nil {
			break
		}
		out := s.proxy.fromClient(c, msg)
		// backpressure: block until Chrome's queue accepts
		select {
		case s.writeCh <- out:
		case <-s.done:
			goto cleanup
		}
	}

cleanup:
	s.clientsMu.Lock()
	delete(s.clients, c)
	s.clientsMu.Unlock()
	s.proxy.disconnect(c)
	close(c.done) // signal the writer and any in-flight deliver; send is never closed
	_ = ws.Close()
	<-writerDone
}

func (s *session) writeLoop() {
	for {
		select {
		case msg, ok := <-s.writeCh:
			if !ok {
				return
			}
			if _, err := s.conn.toChrome.Write(encodeFrame(msg)); err != nil {
				logf("session %s write to chrome failed: %v", s.key, err)
				s.close() // Chrome pipe is gone → tear down so a reconnect relaunches
				return
			}
		case <-s.done:
			return
		}
	}
}

func (s *session) readFromChrome() {
	fr := newPipeFramer()
	buf := make([]byte, 64*1024)
	for {
		n, err := s.conn.fromChrome.Read(buf)
		if n > 0 {
			msgs, ferr := fr.feedChecked(buf[:n])
			for _, msg := range msgs {
				s.route(msg)
			}
			if ferr != nil {
				logf("session %s framing error: %v", s.key, ferr)
				s.close()
				return
			}
		}
		if err != nil {
			// Chrome exited: tear down and evict so a reconnect relaunches.
			s.close()
			return
		}
	}
}

func (s *session) route(msg []byte) {
	r := s.proxy.fromChrome(msg)
	if r == nil {
		return // unknown-id response: drop
	}
	if r.conn != nil {
		// A dropped response would hang the tool call, so close the slow client instead.
		s.deliver(r.conn, r.payload, true)
		return
	}
	s.clientsMu.Lock()
	clients := make([]*wsClient, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	s.clientsMu.Unlock()
	for _, c := range clients {
		s.deliver(c, r.payload, false) // broadcast event: best-effort
	}
}

// never blocks on a slow client; best-effort events drop when full
func (s *session) deliver(c *wsClient, msg []byte, mustDeliver bool) {
	select {
	case c.send <- msg:
	case <-c.done: // this client is gone: nothing to deliver
	case <-s.done:
	default:
		if mustDeliver {
			logf("session %s client queue full, closing slow client", s.key)
			_ = c.ws.Close()
		} else {
			logf("session %s client queue full, dropping event", s.key)
		}
	}
}

func (s *session) close() {
	s.closeOnce.Do(func() {
		// If conn is not stored yet, the launch goroutine sees closed and kills its own Chrome.
		s.mu.Lock()
		s.closed = true
		c := s.conn
		s.mu.Unlock()

		close(s.done)
		// Evict first so a reconnect during reaping does not bind to the dead session.
		if s.mgr != nil {
			s.mgr.evictSession(s.key, s)
		}
		s.clientsMu.Lock()
		s.clientsClosed = true // any registration after this point is rejected
		for cl := range s.clients {
			_ = cl.ws.Close()
		}
		s.clientsMu.Unlock()
		if c != nil {
			c.close()
		}
	})
}
