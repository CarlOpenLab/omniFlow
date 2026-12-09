// Package mcp implements a small Model Context Protocol server over
// stdio. It speaks JSON-RPC 2.0 with newline-delimited messages and exposes
// OmniFlow's collections and capture to an AI agent as tools. The transport
// is plain Go, so it can run without the desktop window.
package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Backend is what the tools read and do. The app supplies it, so the MCP
// package has no dependency on the store or the proxy.
type Backend interface {
	ListCollections() ([]Collection, error)
	GetRequest(ref string) (*Request, error)
	SendRequest(ref string, overrides map[string]string) (*Result, error)
	GetCurl(ref string) (string, error)
	ListFlows() ([]Flow, error)
	RunTests(ref string) (*TestReport, error)
}

// TestReport is the outcome of running a collection's assertion scripts.
type TestReport struct {
	Passed    int        `json:"passed"`
	Failed    int        `json:"failed"`
	Total     int        `json:"total"`
	WithTests int        `json:"withTests"`
	Steps     []TestStep `json:"steps"`
}

// TestStep is one request's result in a test run.
type TestStep struct {
	Name   string   `json:"name"`
	Status int      `json:"status"`
	Err    string   `json:"error,omitempty"`
	Passed bool     `json:"passed"`
	Checks []string `json:"checks,omitempty"`
}

// Collection is a saved collection as an agent sees it.
type Collection struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Requests []Request `json:"requests"`
}

// Request is one saved request.
type Request struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Method   string `json:"method"`
	URL      string `json:"url"`
	AuthType string `json:"authType,omitempty"`
}

// Result is what a send returns.
type Result struct {
	Status     int    `json:"status"`
	StatusText string `json:"statusText,omitempty"`
	Body       string `json:"body,omitempty"`
	Duration   string `json:"duration,omitempty"`
	Err        string `json:"error,omitempty"`
}

// Flow is one captured exchange.
type Flow struct {
	ID       uint64 `json:"id"`
	Method   string `json:"method"`
	URL      string `json:"url"`
	Status   int    `json:"status"`
	Duration string `json:"duration,omitempty"`
	WS       bool   `json:"ws,omitempty"`
}

// Tool is one exposed capability, with a JSON Schema for its arguments.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

var tools = []Tool{
	{
		Name:        "omniflow_list_collections",
		Description: "List the API collections and the saved requests in each.",
		InputSchema: objectSchema(nil),
	},
	{
		Name:        "omniflow_get_request",
		Description: "Get one saved request by its name or id.",
		InputSchema: objectSchema(map[string]any{
			"ref": map[string]any{"type": "string", "description": "Request name or id"},
		}, "ref"),
	},
	{
		Name:        "omniflow_send_request",
		Description: "Send a saved request and return its status and body. Optional overrides change the method, URL or body, or set a header with header_Name.",
		InputSchema: objectSchema(map[string]any{
			"ref":    map[string]any{"type": "string", "description": "Request name or id"},
			"method": map[string]any{"type": "string", "description": "Override the HTTP method"},
			"url":    map[string]any{"type": "string", "description": "Override the URL"},
			"body":   map[string]any{"type": "string", "description": "Override the body"},
			"header": map[string]any{"type": "string", "description": "Add a header as Name: value; repeat by passing header_1, header_2, ..."},
		}, "ref"),
	},
	{
		Name:        "omniflow_get_curl",
		Description: "Return a saved request as a curl command.",
		InputSchema: objectSchema(map[string]any{
			"ref": map[string]any{"type": "string", "description": "Request name or id"},
		}, "ref"),
	},
	{
		Name:        "omniflow_list_captures",
		Description: "List the exchanges the desktop app has captured, if it is running.",
		InputSchema: objectSchema(nil),
	},
	{
		Name:        "omniflow_run_tests",
		Description: "Run the assertion scripts of a collection (or all saved requests when no name is given) and return a pass/fail report.",
		InputSchema: objectSchema(map[string]any{
			"collection": map[string]any{"type": "string", "description": "Optional collection name; omit to run all requests"},
		}),
	},
}

func objectSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if props == nil {
		s["properties"] = map[string]any{}
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

// rpcRequest is the incoming JSON-RPC message.
type rpcRequest struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      any            `json:"id,omitempty"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params,omitempty"`
}

// rpcResponse is the reply. A notification has no id and no reply.
type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server handles one JSON-RPC message at a time against a backend.
type Server struct {
	backend Backend
}

func New(b Backend) *Server { return &Server{backend: b} }

// Handle processes one newline-delimited message and returns the reply to
// write back, or nil when the message is a notification.
func (s *Server) Handle(line []byte) []byte {
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return encode(rpcResponse{JSONRPC: "2.0", ID: nil, Error: &rpcError{Code: -32700, Message: "parse error"}})
	}
	// Notifications carry no id and get no answer.
	if req.ID == nil {
		return nil
	}
	result, rpcErr := s.dispatch(req)
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	if rpcErr != nil {
		resp.Error = rpcErr
	} else {
		resp.Result = result
	}
	return encode(resp)
}

func encode(resp rpcResponse) []byte {
	b, _ := json.Marshal(resp)
	return append(b, '\n')
}

func (s *Server) dispatch(req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": "2024-11-05",
			"serverInfo":      map[string]any{"name": "omniflow", "version": "0.1.2"},
			"capabilities":    map[string]any{"tools": map[string]any{}},
		}, nil
	case "tools/list":
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		name, _ := req.Params["name"].(string)
		args, _ := req.Params["arguments"].(map[string]any)
		if args == nil {
			args = map[string]any{}
		}
		text, isErr := s.callTool(name, args)
		return toolResult(text, isErr), nil
	case "ping":
		return map[string]any{}, nil
	default:
		return nil, &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
}

func toolResult(text string, isErr bool) map[string]any {
	m := map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}
	if isErr {
		m["isError"] = true
	}
	return m
}

// callTool runs a named tool and returns its text and whether it failed.
func (s *Server) callTool(name string, args map[string]any) (string, bool) {
	str := func(k string) string {
		v, _ := args[k].(string)
		return v
	}
	switch name {
	case "omniflow_list_collections":
		cols, err := s.backend.ListCollections()
		if err != nil {
			return err.Error(), true
		}
		var b strings.Builder
		for _, col := range cols {
			fmt.Fprintf(&b, "%s (%d requests)\n", col.Name, len(col.Requests))
			for _, r := range col.Requests {
				fmt.Fprintf(&b, "  %s %s — %s\n", r.Method, r.URL, r.Name)
			}
		}
		if b.Len() == 0 {
			return "No saved requests", false
		}
		return b.String(), false

	case "omniflow_get_request", "omniflow_get_curl":
		r, err := s.backend.GetRequest(str("ref"))
		if err != nil {
			return err.Error(), true
		}
		if name == "omniflow_get_curl" {
			cmd, err := s.backend.GetCurl(str("ref"))
			if err != nil {
				return err.Error(), true
			}
			return cmd, false
		}
		b, _ := json.MarshalIndent(r, "", "  ")
		return string(b), false

	case "omniflow_send_request":
		overrides := map[string]string{}
		for k, v := range args {
			if s, ok := v.(string); ok {
				overrides[k] = s
			}
		}
		res, err := s.backend.SendRequest(str("ref"), overrides)
		if err != nil {
			return err.Error(), true
		}
		b, _ := json.MarshalIndent(res, "", "  ")
		return string(b), res.Err != ""

	case "omniflow_list_captures":
		flows, err := s.backend.ListFlows()
		if err != nil {
			return err.Error(), true
		}
		b, _ := json.MarshalIndent(flows, "", "  ")
		return string(b), false

	case "omniflow_run_tests":
		rep, err := s.backend.RunTests(str("collection"))
		if err != nil {
			return err.Error(), true
		}
		b, _ := json.MarshalIndent(rep, "", "  ")
		return string(b), rep.Failed > 0

	default:
		return "unknown tool: " + name, true
	}
}
