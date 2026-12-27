package api

import (
	"net/http"
	"time"
)

// Bounds of the loopback server, so that a request that is never finished and a
// connection that is left idle both end. There is deliberately no write
// timeout: event streams and waiting starts last as long as their run.
const (
	readHeaderTimeout  = 5 * time.Second
	defaultReadTimeout = 30 * time.Second
	defaultIdleTimeout = time.Minute
)

func (s *Server) httpServer() *http.Server {
	read, idle := s.readTimeout, s.idleTimeout
	if read <= 0 {
		read = defaultReadTimeout
	}
	if idle <= 0 {
		idle = defaultIdleTimeout
	}
	return &http.Server{Handler: s.Handler(), ReadHeaderTimeout: readHeaderTimeout, ReadTimeout: read, IdleTimeout: idle}
}
