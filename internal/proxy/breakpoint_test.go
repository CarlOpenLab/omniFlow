package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

// breakpointTarget is an upstream that reports what it saw and answers with
// the body it read.
func breakpointTarget(t *testing.T, seen *string, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		*seen = r.Method + " " + r.URL.RequestURI() + " " + r.Header.Get("X-Edited") + " " + string(body)
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Set-Cookie", "from=upstream; Path=/")
		_, _ = io.WriteString(w, "upstream answer")
	}))
}

func targetHost(t *testing.T, server *httptest.Server) string {
	t.Helper()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse target: %v", err)
	}
	return u.Hostname()
}

func TestRequestBreakpointEditsWhatLeaves(t *testing.T) {
	var seen string
	var hits atomic.Int32
	upstream := breakpointTarget(t, &seen, &hits)
	defer upstream.Close()
	host := targetHost(t, upstream)

	p, addr := newTestProxy(t)
	p.SetRules([]Rule{{Kind: RuleBreakpointReq, Host: host}})
	p.SetOnBreakpoint(func(bp Breakpoint) Decision {
		if bp.Kind != BreakpointRequest {
			t.Errorf("a request rule paused a %s breakpoint", bp.Kind)
		}
		return Decision{
			Method:  "POST",
			URL:     upstream.URL + "/rewritten?x=1",
			Headers: []HeaderPair{{Key: "X-Edited", Value: "yes"}},
			Body:    []byte("edited body"),
		}
	})
	flows := make(chan Flow, 2)
	p.SetOnFlow(func(f Flow) { flows <- f })

	resp, err := proxiedClient(t, addr).Post(upstream.URL+"/original", "text/plain", strings.NewReader("original"))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "upstream answer" {
		t.Errorf("client body %q", body)
	}
	if want := "POST /rewritten?x=1 yes edited body"; seen != want {
		t.Errorf("the upstream saw %q, want %q", seen, want)
	}
	f := waitFlow(t, flows)
	if f.Method != "POST" || f.Path != "/rewritten?x=1" {
		t.Errorf("the flow kept %s %s", f.Method, f.Path)
	}
	if string(f.ReqBody) != "edited body" || f.ReqSize != 11 {
		t.Errorf("the flow's request body is %q (%d)", f.ReqBody, f.ReqSize)
	}
}

func TestResponseBreakpointEditsWhatComesBack(t *testing.T) {
	var seen string
	var hits atomic.Int32
	upstream := breakpointTarget(t, &seen, &hits)
	defer upstream.Close()
	host := targetHost(t, upstream)

	p, addr := newTestProxy(t)
	p.SetRules([]Rule{{Kind: RuleBreakpointResp, Host: host}})
	p.SetOnBreakpoint(func(bp Breakpoint) Decision {
		if bp.Kind != BreakpointResponse {
			t.Errorf("a response rule paused a %s breakpoint", bp.Kind)
		}
		if bp.Flow.Status != http.StatusOK {
			t.Errorf("the paused flow has status %d", bp.Flow.Status)
		}
		return Decision{
			Status:  http.StatusTeapot,
			Headers: []HeaderPair{{Key: "Content-Type", Value: "text/plain"}},
			Body:    []byte("edited answer"),
		}
	})
	flows := make(chan Flow, 2)
	p.SetOnFlow(func(f Flow) { flows <- f })

	resp, err := proxiedClient(t, addr).Get(upstream.URL + "/thing")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusTeapot || string(body) != "edited answer" {
		t.Errorf("the client saw %d %q", resp.StatusCode, body)
	}
	f := waitFlow(t, flows)
	if f.Status != http.StatusTeapot || f.ContentType != "text/plain" {
		t.Errorf("the flow says %d %q", f.Status, f.ContentType)
	}
}

func TestBreakpointAbortsTheExchange(t *testing.T) {
	var seen string
	var hits atomic.Int32
	upstream := breakpointTarget(t, &seen, &hits)
	defer upstream.Close()
	host := targetHost(t, upstream)

	p, addr := newTestProxy(t)
	p.SetRules([]Rule{{Kind: RuleBreakpointReq, Host: host}})
	p.SetOnBreakpoint(func(Breakpoint) Decision { return Decision{Abort: true} })
	flows := make(chan Flow, 2)
	p.SetOnFlow(func(f Flow) { flows <- f })

	resp, err := proxiedClient(t, addr).Get(upstream.URL + "/never")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status %d, want 502", resp.StatusCode)
	}
	if hits.Load() != 0 {
		t.Error("an aborted request reached the upstream")
	}
	f := waitFlow(t, flows)
	if !strings.Contains(f.Err, "breakpoint") || f.Status != http.StatusBadGateway {
		t.Errorf("the flow is %d %q", f.Status, f.Err)
	}
}

// A breakpoint rule of the other side does not pause the wrong half, and no
// rule pauses nothing.
func TestBreakpointOnlyPausesItsOwnSide(t *testing.T) {
	var seen string
	var hits atomic.Int32
	upstream := breakpointTarget(t, &seen, &hits)
	defer upstream.Close()
	host := targetHost(t, upstream)

	p, addr := newTestProxy(t)
	var paused atomic.Int32
	p.SetOnBreakpoint(func(Breakpoint) Decision {
		paused.Add(1)
		return Decision{}
	})

	// No rule at all: nothing pauses.
	resp, err := proxiedClient(t, addr).Get(upstream.URL + "/a")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp.Body.Close()
	if paused.Load() != 0 {
		t.Errorf("nothing was matched but the proxy paused %d times", paused.Load())
	}

	// A response rule pauses only the answer.
	p.SetRules([]Rule{{Kind: RuleBreakpointResp, Host: host}})
	resp, err = proxiedClient(t, addr).Get(upstream.URL + "/b")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp.Body.Close()
	if got := paused.Load(); got != 1 {
		t.Errorf("one answer paused %d times", got)
	}
}
