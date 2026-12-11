package http

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"ai-workflow-runner/internal/adapters/http/handler"
)

type Server struct {
	httpServer *http.Server
	listener   net.Listener
}

// NewServer binds to IPv4 loopback. Port 0 picks a free port.
func NewServer(port int, options handler.Options) (*Server, error) {
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	// Shutdown waits for open requests, and event streams never finish on
	// their own, so it cancels every request context instead.
	base, cancel := context.WithCancel(context.Background())
	httpServer := &http.Server{
		Handler:           handler.New(listener.Addr().String(), options),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
		BaseContext:       func(net.Listener) context.Context { return base },
	}
	httpServer.RegisterOnShutdown(cancel)
	return &Server{listener: listener, httpServer: httpServer}, nil
}

// Addr is the host:port the server accepts requests for.
func (s *Server) Addr() string { return s.listener.Addr().String() }

// Start blocks serving requests until Shutdown is called (returning nil)
// or the listener fails (returning the error).
func (s *Server) Start() error {
	if err := s.httpServer.Serve(s.listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Shutdown stops accepting new connections and waits for in-flight requests
// to finish, or for ctx to expire. It force-closes if the wait fails.
func (s *Server) Shutdown(ctx context.Context) error {
	if err := s.httpServer.Shutdown(ctx); err != nil {
		return errors.Join(err, s.httpServer.Close())
	}
	return nil
}
