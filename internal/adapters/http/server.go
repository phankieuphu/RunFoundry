package http

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"ai-workflow-runner/internal/adapters/http/handler"
	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

type Server struct {
	httpServer *http.Server
	listener   net.Listener
}

// NewServer binds to IPv4 loopback. Port 0 picks a free port.
func NewServer(port int, service ports.RunService, definitions map[string]entity.Definition, live bool) (*Server, error) {
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	return &Server{
		listener: listener,
		httpServer: &http.Server{
			Handler:           handler.New(service, definitions, listener.Addr().String(), live),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       time.Minute,
		},
	}, nil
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
