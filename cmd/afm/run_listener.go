package main

import (
	"net"
	"sync/atomic"
	"time"

	"github.com/akopichin/afm/pkg/server"
)

// serveOn starts srv on the process's socket from --listen-any-port, or on the port from its config when there is none.
func serveOn(srv *server.Server, ln *net.TCPListener) (string, error) {
	if ln == nil {
		return srv.Start()
	}
	// The previous cycle's server, now stopped, left a past deadline on the socket to end its Accept.
	if err := ln.SetDeadline(time.Time{}); err != nil {
		return "", err
	}
	return srv.StartOn(&cycleListener{TCPListener: ln})
}

// cycleListener is the process's socket as one cycle's server sees it: closing it ends only that server's Accept and
// keeps the port bound, so no other process can take it between cycles. Connections arriving in between wait in the
// socket's backlog for the next server.
type cycleListener struct {
	*net.TCPListener
	closed atomic.Bool
}

func (l *cycleListener) Accept() (net.Conn, error) {
	conn, err := l.TCPListener.Accept()
	if l.closed.Load() {
		if conn != nil {
			_ = conn.Close()
		}
		return nil, net.ErrClosed
	}
	return conn, err
}

// Close wakes an Accept in progress through a past deadline instead of closing the socket.
func (l *cycleListener) Close() error {
	l.closed.Store(true)
	return l.SetDeadline(time.Now())
}
