package mcp

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type stubBackend struct {
	cols    []Collection
	flow    []Flow
	sent    *Result
	sendErr error
	ref     string
}

func (b *stubBackend) ListCollections() ([]Collection, error) { return b.cols, nil }
func (b *stubBackend) GetRequest(ref string) (*Request, error) {
	for _, c := range b.cols {
		for _, r := range c.Requests {
			if r.ID == ref || r.Name == ref {
				cp := r
				return &cp, nil
			}
		}
	}
	return nil, errors.New("no such request")
}
func (b *stubBackend) SendRequest(ref string, o map[string]string) (*Result, error) {
	b.ref = ref
	if b.sendErr != nil {
		return nil, b.sendErr
	}
	return b.sent, nil
}
func (b *stubBackend) GetCurl(ref string) (string, error) { return "curl https://example.com", nil }
func (b *stubBackend) ListFlows() ([]Flow, error)         { return b.flow, nil }
func (b *stubBackend) RunTests(ref string) (*TestReport, error) {
	return &TestReport{Passed: 2, Failed: 0, Total: 2}, nil
}

func parse(t *testing.T, line []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(line, &m); err != nil {
		t.Fatalf("bad json %s: %v", line, err)
	}
	return m
}

func TestInitialize(t *testing.T) {
	s := New(&stubBackend{})
	out := s.Handle([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	m := parse(t, out)
	res := m["result"].(map[string]any)
	if res["protocolVersion"] != "2024-11-05" {
		t.Errorf("protocolVersion = %v", res["protocolVersion"])
	}
	if res["serverInfo"].(map[string]any)["name"] != "omniflow" {
		t.Errorf("serverInfo = %v", res["serverInfo"])
	}
}

func TestToolsList(t *testing.T) {
	s := New(&stubBackend{})
	out := s.Handle([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	m := parse(t, out)
	list := m["result"].(map[string]any)["tools"].([]any)
	if len(list) < 5 {
		t.Errorf("want at least 5 tools, got %d", len(list))
	}
}

func TestNotificationGetsNoReply(t *testing.T) {
	s := New(&stubBackend{})
	out := s.Handle([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if out != nil {
		t.Errorf("notification should get no reply, got %s", out)
	}
}

func TestParseError(t *testing.T) {
	s := New(&stubBackend{})
	out := s.Handle([]byte(`not json`))
	m := parse(t, out)
	if m["error"].(map[string]any)["code"] != float64(-32700) {
		t.Errorf("error = %v", m["error"])
	}
}

func TestListCollectionsTool(t *testing.T) {
	b := &stubBackend{cols: []Collection{{
		Name:     "APIs",
		Requests: []Request{{ID: "r1", Name: "Get user", Method: "GET", URL: "https://x.test/u"}},
	}}}
	s := New(b)
	out := s.Handle([]byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"omniflow_list_collections","arguments":{}}}`))
	m := parse(t, out)
	res := m["result"].(map[string]any)
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "Get user") || !strings.Contains(text, "https://x.test/u") {
		t.Errorf("list text = %q", text)
	}
}

func TestSendRequestTool(t *testing.T) {
	b := &stubBackend{sent: &Result{Status: 200, Body: "ok", Duration: "12 ms"}}
	s := New(b)
	out := s.Handle([]byte(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"omniflow_send_request","arguments":{"ref":"Get user"}}}`))
	m := parse(t, out)
	res := m["result"].(map[string]any)
	if _, ok := res["isError"]; ok {
		t.Errorf("unexpected error: %v", res)
	}
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, `"status": 200`) || !strings.Contains(text, "ok") {
		t.Errorf("send text = %q", text)
	}
	if b.ref != "Get user" {
		t.Errorf("ref = %q", b.ref)
	}
}

func TestGetCurlTool(t *testing.T) {
	s := New(&stubBackend{cols: []Collection{{Requests: []Request{{ID: "r1"}}}}})
	out := s.Handle([]byte(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"omniflow_get_curl","arguments":{"ref":"r1"}}}`))
	m := parse(t, out)
	text := m["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "curl") {
		t.Errorf("curl text = %q", text)
	}
}

func TestRunTestsTool(t *testing.T) {
	s := New(&stubBackend{})
	out := s.Handle([]byte(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"omniflow_run_tests","arguments":{}}}`))
	m := parse(t, out)
	res := m["result"].(map[string]any)
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, `"passed": 2`) {
		t.Errorf("test report text = %q", text)
	}
}

func TestUnknownMethod(t *testing.T) {
	s := New(&stubBackend{})
	out := s.Handle([]byte(`{"jsonrpc":"2.0","id":6,"method":"bogus"}`))
	m := parse(t, out)
	if m["error"].(map[string]any)["code"] != float64(-32601) {
		t.Errorf("error = %v", m["error"])
	}
}
