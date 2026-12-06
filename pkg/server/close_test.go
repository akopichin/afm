package server

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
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
