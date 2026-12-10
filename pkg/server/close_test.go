package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	bus "github.com/akopichin/afm/contracts/events"
	"github.com/akopichin/afm/internal/testenv"
	"github.com/akopichin/afm/pkg/server/workspace"
	"github.com/gorilla/websocket"
)

// Close рвёт соединение, чей запрос ещё читается: обработчик получает ошибку чтения тела и не продолжает работу после
// остановки сервера, а клиент видит закрытое соединение.
func TestCloseDropsARequestStillBeingRead(t *testing.T) {
	reading := make(chan struct{})
	readErr := make(chan error, 1)
	srv := newTestServer(t, Config{UI: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(reading)
		_, err := io.ReadAll(r.Body)
		readErr <- err
	})})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr, err := srv.StartOn(ln)
	if err != nil {
		t.Fatalf("StartOn: %v", err)
	}
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	// The body is announced longer than sent, so the handler keeps reading it.
	if _, err := fmt.Fprintf(conn, "POST / HTTP/1.1\r\nHost: %s\r\nContent-Length: 100\r\n\r\npartial", addr); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reading:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler did not start")
	}

	if err := srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	select {
	case err := <-readErr:
		if err == nil {
			t.Fatal("the handler read a whole body after Close")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the request is still being read after Close: its connection was not dropped")
	}
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, err = conn.Read(make([]byte, 1))
	var netErr net.Error
	if err == nil || errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatalf("client read after Close = %v, want the connection closed", err)
	}
}

// Close рвёт WebSocket, чья запись застряла на клиенте, который не читает: http.Server таких соединений не знает, а
// писатель не видит сигнала остановки. К возврату Close обработчик уже отписался от событий рана.
func TestCloseEndsAWebSocketWhoseWriteIsBlocked(t *testing.T) {
	events := &pushedEvents{events: make(chan bus.Event), unsubscribed: make(chan struct{})}
	srv := New(Config{RedactSecrets: testenv.RedactSecrets, UIBus: events, WSWriteWait: time.Minute})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr, err := srv.StartOn(ln)
	if err != nil {
		t.Fatalf("StartOn: %v", err)
	}
	ws, resp, err := websocket.DefaultDialer.Dial("ws://"+addr+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	defer func() { _ = ws.Close() }()
	big := bus.Event{Type: "test", Data: strings.Repeat("x", 1<<20)}
	select {
	case events.events <- big:
	case <-time.After(5 * time.Second):
		t.Fatal("the WebSocket writer did not start")
	}
	blocked := false
	for range 256 {
		select {
		case events.events <- big:
			continue
		case <-time.After(500 * time.Millisecond):
			blocked = true
		}
		break
	}
	if !blocked {
		t.Fatal("the server wrote 256 MiB to a client that does not read")
	}

	if err := srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	select {
	case <-events.unsubscribed:
	default:
		t.Fatal("the WebSocket handler still runs after Close")
	}
	if n := srv.ConnectedClients(); n != 0 {
		t.Fatalf("ConnectedClients after Close = %d, want 0", n)
	}
}

// pushedEvents — поток событий UI, который наполняет сам тест. Канал без буфера: отправка проходит, только когда
// писатель WebSocket свободен. dropped — сколько событий подписчик якобы потерял.
type pushedEvents struct {
	events       chan bus.Event
	unsubscribed chan struct{}
	dropped      uint64
}

func (p *pushedEvents) Subscribe(int) (uint64, <-chan bus.Event) { return 1, p.events }
func (p *pushedEvents) Unsubscribe(uint64)                       { close(p.unsubscribed) }
func (p *pushedEvents) SubscriberDroppedCount(uint64) uint64     { return p.dropped }

// countingWorkspace counts Close calls; the server reaches no other method in these tests.
type countingWorkspace struct {
	workspace.FS
	closes int
}

func (w *countingWorkspace) Close() error {
	w.closes++
	return nil
}

// Workspace принадлежит тому, кто его открыл: остановка сервера — Shutdown, затем Close, как при сроке остановки, —
// не закрывает его ни разу, поэтому его дескрипторы не закрываются дважды и живут, пока ран ими пользуется.
func TestServerStopLeavesTheWorkspaceToItsOwner(t *testing.T) {
	ws := &countingWorkspace{}
	srv := New(Config{RedactSecrets: testenv.RedactSecrets, Workspace: ws})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.StartOn(ln); err != nil {
		t.Fatal(err)
	}

	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	_ = srv.Close()

	if ws.closes != 0 {
		t.Fatalf("the server closed the workspace %d times, want 0: it does not own it", ws.closes)
	}
}
