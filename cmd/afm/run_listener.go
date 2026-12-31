package main

import (
	"net"
	"sync/atomic"
	"time"

	"github.com/akopichin/afm/pkg/server"
)

func serveOn(srv *server.Server, ln *net.TCPListener) (string, error) {
	if ln == nil {
		return srv.Start()
	}
	// The previous cycle's server left a past deadline on the socket to end its Accept.
	if err := ln.SetDeadline(time.Time{}); err != nil {
		return "", err
	}
	return srv.StartOn(&cycleListener{TCPListener: ln})
}

// Close ends only its Accept: the port stays bound between cycles and connections wait in the backlog.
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

// A past deadline wakes Accept without closing the socket.
func (l *cycleListener) Close() error {
	l.closed.Store(true)
	return l.SetDeadline(time.Now())
}
