package server

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	bus "github.com/akopichin/afm/contracts/events"
	"github.com/gorilla/websocket"
)

// browserGuard refuses a foreign Origin before the upgrade, so the Origin rule lives in one place.
var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

// maxClientFrameBytes caps what the server reads from a client: the dashboard sends no data frames, only control ones.
const maxClientFrameBytes = 4 << 10

// Дефолтные keepalive-таймауты (применяются в New, если Config не задаёт).
// pingPeriod < pongWait, иначе сервер порвёт живых клиентов.
const (
	defaultWSPongWait   = 60 * time.Second
	defaultWSPingPeriod = 30 * time.Second
	defaultWSWriteWait  = 10 * time.Second
)

// handleWebSocket апгрейдит соединение и стримит UIBus-события клиенту.
func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("websocket upgrade: %v", err)
		return
	}
	if !s.webSockets.add(conn) {
		_ = conn.Close()
		return
	}
	defer s.webSockets.remove(conn) // last: Close waits until the handler has let go of the run's bus
	defer conn.Close()

	id, ch := s.uiBus.Subscribe(64)
	defer s.uiBus.Unsubscribe(id)

	done := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		s.writePump(conn, id, ch, done)
		// Nothing reaches this client any more; closing ends readPump now, not at the pong deadline.
		_ = conn.Close()
	}()
	s.readPump(conn)
	close(done)
	<-writerDone
}

// readPump дренирует входящие фреймы. Нужны сами read-вызовы, чтобы gorilla обрабатывала pong/close.
func (s *Server) readPump(conn *websocket.Conn) {
	conn.SetReadLimit(maxClientFrameBytes)
	_ = conn.SetReadDeadline(time.Now().Add(s.wsPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(s.wsPongWait))
	})
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

// writePump — единственный писатель в conn. Select по событиям / тикеру / done / shutdown сервера.
func (s *Server) writePump(conn *websocket.Conn, id uint64, ch <-chan bus.Event, done <-chan struct{}) {
	ticker := time.NewTicker(s.wsPingPeriod)
	defer ticker.Stop()

	prevDrops := uint64(0)
	heartbeat, _ := json.Marshal(map[string]string{"type": "heartbeat"})

	for {
		select {
		case <-done:
			return
		case <-s.done:
			// Shutdown: http.Server не трогает hijacked-соединения, поэтому close frame шлём сами.
			_ = conn.WriteControl(
				websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseGoingAway, "server shutting down"),
				time.Now().Add(s.wsWriteWait),
			)
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if drops := s.uiBus.SubscriberDroppedCount(id); drops > prevDrops {
				prevDrops = drops
				if drops > 10 {
					_ = conn.SetWriteDeadline(time.Now().Add(s.wsWriteWait))
					_ = conn.WriteMessage(
						websocket.CloseMessage,
						websocket.FormatCloseMessage(1008, "event queue overflow"),
					)
					return
				}
			}
			ev.Data = presentVerifyData(string(ev.Type), ev.Data, s.commandName)
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_ = conn.SetWriteDeadline(time.Now().Add(s.wsWriteWait))
			if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		case <-ticker.C:
			// ping — control-фрейм (клиент auto-pong); heartbeat — text (виден в JS).
			if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(s.wsWriteWait)); err != nil {
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(s.wsWriteWait))
			if err := conn.WriteMessage(websocket.TextMessage, heartbeat); err != nil {
				return
			}
		}
	}
}

// webSocketSet holds the open /ws connections, so Close can drop them: a writePump blocked on a slow client sees no
// shutdown signal, and readPump waits for the client until its read deadline.
type webSocketSet struct {
	mu       sync.Mutex
	conns    map[*websocket.Conn]struct{}
	closed   bool           // closeAll ran: no connection is added any more
	handlers sync.WaitGroup // handlers of the connections in conns
}

// add registers conn and its handler; false once closeAll ran, and the handler must not serve conn.
func (w *webSocketSet) add(conn *websocket.Conn) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return false
	}
	if w.conns == nil {
		w.conns = make(map[*websocket.Conn]struct{})
	}
	w.conns[conn] = struct{}{}
	w.handlers.Add(1)
	return true
}

// count is the number of open connections.
func (w *webSocketSet) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.conns)
}

// remove ends the handler of conn.
func (w *webSocketSet) remove(conn *websocket.Conn) {
	w.mu.Lock()
	delete(w.conns, conn)
	w.mu.Unlock()
	w.handlers.Done()
}

// closeAll drops every connection without a close frame and waits for their handlers: a dropped connection fails the
// write and the read that block them.
func (w *webSocketSet) closeAll() {
	w.mu.Lock()
	w.closed = true
	for conn := range w.conns {
		_ = conn.Close()
	}
	w.mu.Unlock()
	w.handlers.Wait()
}
