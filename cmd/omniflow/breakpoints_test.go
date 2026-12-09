package main

import (
	"strings"
	"testing"

	"github.com/CarlOpenLab/omniflow/internal/proxy"
)

func requestBreakpoint() proxy.Breakpoint {
	return proxy.Breakpoint{
		Kind: proxy.BreakpointRequest,
		Flow: proxy.Flow{
			Method: "GET", Host: "api.test", Path: "/a", URL: "https://api.test/a",
			ReqHeaders: []proxy.HeaderPair{{Key: "Accept", Value: "*/*"}},
			ReqBody:    []byte("hi"),
		},
	}
}

func responseBreakpoint() proxy.Breakpoint {
	return proxy.Breakpoint{
		Kind: proxy.BreakpointResponse,
		Flow: proxy.Flow{
			Method: "GET", Host: "api.test", Path: "/a", URL: "https://api.test/a", Status: 200,
			RespHeaders: []proxy.HeaderPair{{Key: "Content-Type", Value: "text/plain"}},
			RespBody:    []byte("answer"),
		},
	}
}

func TestBreakpointDialogEditsThenContinues(t *testing.T) {
	a := newStoredTestApp(t)
	wait := make(chan proxy.Decision, 1)
	a.enqueueBreakpoint(requestBreakpoint(), wait)

	if !a.bpOpen || a.bpKind != proxy.BreakpointRequest {
		t.Fatalf("the breakpoint did not open: %+v", a.bpKind)
	}
	if a.bpMethod != "GET" || a.bpURL != "https://api.test/a" {
		t.Errorf("the dialog filled %s %s", a.bpMethod, a.bpURL)
	}
	if a.bpHeaders != "Accept: */*" || a.bpBody != "hi" {
		t.Errorf("the dialog filled headers %q body %q", a.bpHeaders, a.bpBody)
	}

	a.bpURL = "https://api.test/b"
	a.bpHeaders = "Accept: application/json\nX-New: 1"
	a.bpBody = "changed"
	a.bpMethod = "POST"
	a.decideBreakpoint(false)

	select {
	case d := <-wait:
		if d.Abort || d.Method != "POST" || d.URL != "https://api.test/b" {
			t.Errorf("the decision is %+v", d)
		}
		if len(d.Headers) != 2 || d.Headers[1].Key != "X-New" || string(d.Body) != "changed" {
			t.Errorf("the decision's parts are %+v %q", d.Headers, d.Body)
		}
	default:
		t.Fatal("the proxy's goroutine was never answered")
	}
	if a.bpOpen {
		t.Error("the dialog stayed open")
	}
}

func TestBreakpointAbort(t *testing.T) {
	a := newStoredTestApp(t)
	wait := make(chan proxy.Decision, 1)
	a.enqueueBreakpoint(requestBreakpoint(), wait)
	a.decideBreakpoint(true)
	if d := <-wait; !d.Abort {
		t.Errorf("abort sent %+v", d)
	}
}

// A status the person typed by mistake keeps the exchange paused with the
// reason, rather than answering with it.
func TestBreakpointRefusesABadStatus(t *testing.T) {
	a := newStoredTestApp(t)
	wait := make(chan proxy.Decision, 1)
	a.enqueueBreakpoint(responseBreakpoint(), wait)
	a.bpStatus = "9"
	a.decideBreakpoint(false)
	if !a.bpOpen || a.bpErr == "" {
		t.Errorf("a bad status closed the dialog: open=%v err=%q", a.bpOpen, a.bpErr)
	}
	a.bpStatus = "418"
	a.decideBreakpoint(false)
	select {
	case d := <-wait:
		if d.Status != 418 {
			t.Errorf("status %d", d.Status)
		}
	default:
		t.Fatal("the exchange was never answered")
	}
}

// Two exchanges paused at once are answered in turn.
func TestBreakpointsQueue(t *testing.T) {
	a := newStoredTestApp(t)
	first, second := make(chan proxy.Decision, 1), make(chan proxy.Decision, 1)
	a.enqueueBreakpoint(requestBreakpoint(), first)
	a.enqueueBreakpoint(responseBreakpoint(), second)
	if !a.bpOpen || a.bpKind != proxy.BreakpointRequest || len(a.bpQueue) != 1 {
		t.Fatalf("the queue holds %d, kind %q", len(a.bpQueue), a.bpKind)
	}
	a.decideBreakpoint(false)
	select {
	case <-first:
	default:
		t.Fatal("the first was not answered")
	}
	if !a.bpOpen || a.bpKind != proxy.BreakpointResponse {
		t.Fatal("the second exchange was not shown")
	}
	a.decideBreakpoint(false)
	select {
	case <-second:
	default:
		t.Fatal("the second was not answered")
	}
}

// The dialog draws what it will send and both ways out.
func TestBreakpointDialogRenders(t *testing.T) {
	a := newTestApp(t)
	a.enqueueBreakpoint(requestBreakpoint(), make(chan proxy.Decision, 1))
	a.bpHeaders = "Accept: */*\nX-Edited: yes"
	tt := newTester(t, a)
	tt.Frame()
	for _, want := range []string{"Breakpoint", "REQUEST", "Continue", "Abort", "Method", "URL", "GET"} {
		if !tt.HasText(want) && !strings.Contains(strings.Join(tt.Texts(), " "), want) {
			t.Errorf("the dialog is missing %q: %q", want, tt.Texts())
		}
	}
}
