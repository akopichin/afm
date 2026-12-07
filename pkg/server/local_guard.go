package server

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/gorilla/websocket"
)

// maxBodyBytes caps a request body; API bodies are small JSON commands, only the attachment upload is larger.
const maxBodyBytes = 1 << 20

// browserGuard wraps the whole API: a web page the user has open can reach a loopback port with a simple
// request (no preflight) or a WebSocket (no CORS), so a mutation or upgrade from a foreign Origin is refused.
func browserGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (mutates(r.Method) || websocket.IsWebSocketUpgrade(r)) && !originAllowed(r.Header.Get("Origin"), r.Host) {
			writeErrorCode(w, http.StatusForbidden, "forbidden_origin")
			return
		}
		// The upload caps its own body with the larger engine.MaxAttachmentBytes.
		if !isAttachmentUpload(r) && !limitBody(w, r, maxBodyBytes) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

func mutates(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// LocalGuard admits only requests a local client could make: loopback Host, absent or same-origin Origin, and
// the methods guarded routes use. A container binds all interfaces, so the bind address proves nothing.
func LocalGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodPost, http.MethodDelete:
		default:
			w.Header().Set("Allow", "GET, POST, DELETE")
			writeErrorCode(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		if !isLoopbackHost(r.Host) {
			writeErrorCode(w, http.StatusForbidden, "forbidden_host")
			return
		}
		if !originAllowed(r.Header.Get("Origin"), r.Host) {
			writeErrorCode(w, http.StatusForbidden, "forbidden_origin")
			return
		}
		if !limitBody(w, r, maxBodyBytes) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// limitBody refuses a declared body above limit and cuts an undeclared one there; false means the refusal is written.
func limitBody(w http.ResponseWriter, r *http.Request, limit int64) bool {
	if r.ContentLength > limit {
		writeErrorCode(w, http.StatusRequestEntityTooLarge, codeBodyTooLarge)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	return true
}

// isLoopbackHost accepts 127.0.0.1, localhost and [::1], with or without a port.
func isLoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	switch strings.ToLower(strings.Trim(host, "[]")) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

// originAllowed accepts a missing Origin (non-browser clients) or an http(s) Origin naming exactly the
// request's own Host.
func originAllowed(origin, host string) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return strings.EqualFold(u.Host, host)
}
