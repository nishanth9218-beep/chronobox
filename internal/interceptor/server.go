package interceptor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// CheckRequest is sent by chronobox-shim over the Unix socket before executing a command.
type CheckRequest struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Cwd     string   `json:"cwd"`
}

// FullCommand returns the reconstructed command string for policy matching and display.
func (r CheckRequest) FullCommand() string {
	if len(r.Args) == 0 {
		return r.Command
	}
	return strings.TrimSpace(r.Command + " " + strings.Join(r.Args, " "))
}

// CheckResponse is returned by the interceptor server to chronobox-shim.
type CheckResponse struct {
	Decision     Action `json:"decision"`
	Reason       string `json:"reason"`
	SnapshotHash string `json:"snapshot_hash,omitempty"`
}

// ApprovalRequest is sent to the TUI/caller when a command matches an ASK rule.
type ApprovalRequest struct {
	Request     CheckRequest
	FullCommand string
	Reason      string
	ResponseCh  chan Action
}

// Server listens on a Unix domain socket and enforces Policy rules on incoming
// command check requests.
type Server struct {
	SocketPath  string
	Policy      *Policy
	AskCh       chan ApprovalRequest
	BeforeAllow func(req CheckRequest) (snapshotHash string, err error)
	OnDecision  func(req CheckRequest, resp CheckResponse)

	mu       sync.Mutex
	listener net.Listener
	closed   bool
}

// NewServer creates a Server listening at ~/.chronobox/sock/<session-id>.sock.
func NewServer(sessionID string, policy *Policy) (*Server, error) {
	if sessionID == "" {
		return nil, errors.New("sessionID is required")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve home dir: %w", err)
	}
	sockPath := filepath.Join(home, ".chronobox", "sock", sessionID+".sock")
	return NewServerWithSocket(sockPath, policy), nil
}

// NewServerWithSocket creates a Server listening at an explicit Unix socket path.
func NewServerWithSocket(sockPath string, policy *Policy) *Server {
	return &Server{
		SocketPath: sockPath,
		Policy:     policy,
		AskCh:      make(chan ApprovalRequest, 8),
	}
}

// Start binds the Unix domain socket and serves requests until ctx is cancelled
// or Close is called.
func (s *Server) Start(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(s.SocketPath), 0o755); err != nil {
		return fmt.Errorf("create socket dir: %w", err)
	}
	_ = os.Remove(s.SocketPath)

	ln, err := net.Listen("unix", s.SocketPath)
	if err != nil {
		return fmt.Errorf("listen unix %s: %w", s.SocketPath, err)
	}

	s.mu.Lock()
	s.listener = ln
	s.mu.Unlock()

	go func() {
		<-ctx.Done()
		_ = s.Close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return fmt.Errorf("accept unix conn: %w", err)
		}
		go s.handleConn(ctx, conn)
	}
}

// Close shuts down the Unix socket listener and removes the socket file.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln := s.listener
	s.mu.Unlock()

	var err error
	if ln != nil {
		err = ln.Close()
	}
	_ = os.Remove(s.SocketPath)
	return err
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()

	var req CheckRequest
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		_ = json.NewEncoder(conn).Encode(CheckResponse{
			Decision: ActionDeny,
			Reason:   fmt.Sprintf("invalid request: %v", err),
		})
		return
	}

	resp := s.evaluateAndEnforce(ctx, req)
	if s.OnDecision != nil {
		s.OnDecision(req, resp)
	}
	_ = json.NewEncoder(conn).Encode(resp)
}

func (s *Server) evaluateAndEnforce(ctx context.Context, req CheckRequest) CheckResponse {
	fullCmd := req.FullCommand()
	action, reason := s.Policy.Evaluate(fullCmd)

	switch action {
	case ActionDeny:
		return CheckResponse{Decision: ActionDeny, Reason: reason}
	case ActionAsk:
		if s.AskCh == nil {
			return CheckResponse{Decision: ActionDeny, Reason: "no approval handler available"}
		}
		respCh := make(chan Action, 1)
		approval := ApprovalRequest{
			Request:     req,
			FullCommand: fullCmd,
			Reason:      reason,
			ResponseCh:  respCh,
		}
		select {
		case s.AskCh <- approval:
		case <-ctx.Done():
			return CheckResponse{Decision: ActionDeny, Reason: "session cancelled"}
		}

		var decision Action
		select {
		case decision = <-respCh:
		case <-ctx.Done():
			return CheckResponse{Decision: ActionDeny, Reason: "session cancelled"}
		}

		if decision != ActionAllow {
			if decision == "" {
				decision = ActionDeny
			}
			return CheckResponse{Decision: decision, Reason: reason}
		}
	case ActionAllow:
		// proceed to auto-snapshot + allow
	default:
		return CheckResponse{Decision: ActionDeny, Reason: fmt.Sprintf("unknown action %q", action)}
	}

	var snapHash string
	if s.BeforeAllow != nil {
		hash, err := s.BeforeAllow(req)
		if err != nil {
			return CheckResponse{
				Decision: ActionDeny,
				Reason:   fmt.Sprintf("auto-snapshot failed: %v", err),
			}
		}
		snapHash = hash
	}

	return CheckResponse{
		Decision:     ActionAllow,
		Reason:       reason,
		SnapshotHash: snapHash,
	}
}

// Check connects to the Unix domain socket at sockPath and requests a policy
// decision for req.
func Check(sockPath string, req CheckRequest) (CheckResponse, error) {
	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		return CheckResponse{}, fmt.Errorf("dial interceptor socket %s: %w", sockPath, err)
	}
	defer conn.Close()

	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return CheckResponse{}, fmt.Errorf("encode check request: %w", err)
	}

	var resp CheckResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return CheckResponse{}, fmt.Errorf("decode check response: %w", err)
	}
	return resp, nil
}
