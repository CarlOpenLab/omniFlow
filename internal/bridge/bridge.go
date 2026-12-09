// Package bridge is the local control channel between the desktop app and
// the omniflow CLI/MCP server. The app writes a small control file into its
// user-data directory naming a loopback address; clients read it to reach a
// running app. Nothing leaves the machine and no account is involved.
package bridge

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ControlFile is the name of the file written beside the app's data.
const ControlFile = "control.json"

// Control is the content of that file.
type Control struct {
	Addr  string `json:"addr"`
	Token string `json:"token"`
}

// Server is the app side of the channel. It listens on a random loopback
// port and writes the control file so clients can find it.
type Server struct {
	mu     sync.Mutex
	ln     net.Listener
	srv    *http.Server
	dir    string
	token  string
	flows  func() []Flow
	closed bool
}

// Flow is the part of a capture a client sees.
type Flow struct {
	ID       uint64 `json:"id"`
	Method   string `json:"method"`
	URL      string `json:"url"`
	Status   int    `json:"status"`
	Duration string `json:"duration,omitempty"`
	WS       bool   `json:"ws,omitempty"`
}

// New creates a server that will serve the flows the callback returns.
func New(dir string, flows func() []Flow) (*Server, error) {
	tokenBytes := make([]byte, 16)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{ln: ln, dir: dir, token: hex.EncodeToString(tokenBytes), flows: flows}
	mux := http.NewServeMux()
	mux.HandleFunc("/flows", s.handleFlows)
	s.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	return s, nil
}

// Start begins serving and writes the control file.
func (s *Server) Start() error {
	go func() { _ = s.srv.Serve(s.ln) }()
	return s.write()
}

func (s *Server) write() error {
	data, err := json.Marshal(Control{Addr: s.ln.Addr().String(), Token: s.token})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, ControlFile), data, 0o600)
}

func (s *Server) handleFlows(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-OmniFlow-Token") != s.token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	fn := s.flows
	s.mu.Unlock()
	flows := []Flow{}
	if fn != nil {
		flows = fn()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(flows)
}

// Close stops the server and removes the control file.
func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()
	_ = s.srv.Close()
	_ = os.Remove(filepath.Join(s.dir, ControlFile))
}

// ReadControl loads the control file from dir.
func ReadControl(dir string) (Control, error) {
	raw, err := os.ReadFile(filepath.Join(dir, ControlFile))
	if err != nil {
		return Control{}, err
	}
	var c Control
	if err := json.Unmarshal(raw, &c); err != nil {
		return Control{}, err
	}
	if c.Addr == "" || c.Token == "" {
		return Control{}, errors.New("the control file is incomplete")
	}
	return c, nil
}

// FetchFlows asks a running app for its capture. It returns an error when no
// app is running (no control file, or the address is stale).
func FetchFlows(dir string) ([]Flow, error) {
	c, err := ReadControl(dir)
	if err != nil {
		return nil, fmt.Errorf("the desktop app is not running: %w", err)
	}
	req, err := http.NewRequest(http.MethodGet, "http://"+c.Addr+"/flows", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-OmniFlow-Token", c.Token)
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the desktop app is not reachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the desktop app answered %d", resp.StatusCode)
	}
	var flows []Flow
	if err := json.NewDecoder(resp.Body).Decode(&flows); err != nil {
		return nil, err
	}
	return flows, nil
}
