//go:build unix

package service

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Control operations.
const (
	opStatus   = "status"
	opShutdown = "shutdown"
)

// maxSocketPath is the shortest sun_path limit of the supported systems.
const maxSocketPath = 103

type controlRequest struct {
	Secret string `json:"secret"`
	Op     string `json:"op"`
}

type controlResponse struct {
	OK       bool      `json:"ok"`
	Error    string    `json:"error,omitempty"`
	Metadata *Metadata `json:"metadata,omitempty"`
}

// controlServer answers status and shutdown requests from the owner, over a
// Unix socket only the owner can open, checking the instance's secret.
type controlServer struct {
	listener net.Listener
	secret   string
	metadata func() Metadata
	shutdown func()
	wg       sync.WaitGroup
}

// listenControl writes a new secret and listens on the control socket in
// dir. The caller holds the service lock, so a socket left there is stale.
func listenControl(dir string, metadata func() Metadata, shutdown func()) (*controlServer, error) {
	path := filepath.Join(dir, socketFile)
	if len(path) > maxSocketPath {
		return nil, fmt.Errorf("control socket path %s is too long; set %s to a shorter directory", path, EnvStateDir)
	}
	secret, err := randomID()
	if err != nil {
		return nil, err
	}
	secretPath := filepath.Join(dir, secretFile)
	os.Remove(secretPath)
	if err := os.WriteFile(secretPath, []byte(secret), 0o600); err != nil {
		return nil, err
	}
	os.Remove(path)
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		listener.Close()
		return nil, err
	}
	server := &controlServer{listener: listener, secret: secret, metadata: metadata, shutdown: shutdown}
	server.wg.Add(1)
	go server.serve()
	return server, nil
}

func (s *controlServer) serve() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(conn)
		}()
	}
}

func (s *controlServer) handle(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	var request controlRequest
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || json.Unmarshal([]byte(line), &request) != nil {
		json.NewEncoder(conn).Encode(controlResponse{Error: "invalid request"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(request.Secret), []byte(s.secret)) != 1 {
		json.NewEncoder(conn).Encode(controlResponse{Error: "unauthorized"})
		return
	}
	meta := s.metadata()
	switch request.Op {
	case opStatus:
		json.NewEncoder(conn).Encode(controlResponse{OK: true, Metadata: &meta})
	case opShutdown:
		json.NewEncoder(conn).Encode(controlResponse{OK: true, Metadata: &meta})
		s.shutdown()
	default:
		json.NewEncoder(conn).Encode(controlResponse{Error: "unknown operation"})
	}
}

// Close stops listening and removes the socket and secret.
func (s *controlServer) Close() {
	s.listener.Close()
	s.wg.Wait()
	dir := filepath.Dir(s.listener.Addr().String())
	os.Remove(filepath.Join(dir, socketFile))
	os.Remove(filepath.Join(dir, secretFile))
}

// callControl sends op to the instance whose state directory is dir.
func callControl(ctx context.Context, dir, op string) (controlResponse, error) {
	secret, err := os.ReadFile(filepath.Join(dir, secretFile))
	if err != nil {
		return controlResponse{}, fmt.Errorf("read control secret: %w", err)
	}
	return callControlWith(ctx, filepath.Join(dir, socketFile), strings.TrimSpace(string(secret)), op)
}

func callControlWith(ctx context.Context, path, secret, op string) (controlResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return controlResponse{}, err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	if err := json.NewEncoder(conn).Encode(controlRequest{Secret: secret, Op: op}); err != nil {
		return controlResponse{}, err
	}
	var response controlResponse
	if err := json.NewDecoder(conn).Decode(&response); err != nil {
		return controlResponse{}, err
	}
	if !response.OK {
		return response, errors.New(response.Error)
	}
	return response, nil
}
