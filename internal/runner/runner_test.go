package runner

import (
	"strings"
	"testing"

	"github.com/CarlOpenLab/omniflow/internal/httpx"
	"github.com/CarlOpenLab/omniflow/internal/model"
)

func TestParse(t *testing.T) {
	script := "# a comment\nstatus equals 200\nbody contains hello world\nheader X-Token exists\nbody matches ^ok$\nstatus between 200 299"
	got, errs := Parse(script)
	if len(errs) != 0 {
		t.Fatalf("parse errors: %v", errs)
	}
	if len(got) != 5 {
		t.Fatalf("want 5 assertions, got %d: %+v", len(got), got)
	}
	if got[0].Target != "status" || got[0].Op != "equals" || got[0].Value != "200" {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].Target != "body" || got[1].Value != "hello world" {
		t.Errorf("second = %+v", got[1])
	}
	if got[2].Target != "header" || got[2].Name != "X-Token" || got[2].Op != "exists" {
		t.Errorf("third = %+v", got[2])
	}
}

func TestParseErrors(t *testing.T) {
	_, errs := Parse("bogus equals x\nstatus frobnicate 1\nbody contains")
	if len(errs) != 3 {
		t.Errorf("want 3 errors, got %v", errs)
	}
}

func TestCheckStatus(t *testing.T) {
	res := httpx.Result{Status: 201}
	for _, tc := range []struct {
		a    Assertion
		want bool
	}{
		{Assertion{Target: "status", Op: "equals", Value: "201"}, true},
		{Assertion{Target: "status", Op: "equals", Value: "200"}, false},
		{Assertion{Target: "status", Op: "not_equals", Value: "200"}, true},
		{Assertion{Target: "status", Op: "between", Value: "200 299"}, true},
		{Assertion{Target: "status", Op: "between", Value: "300 399"}, false},
		{Assertion{Target: "status", Op: "less", Value: "300"}, true},
		{Assertion{Target: "status", Op: "greater", Value: "300"}, false},
	} {
		ok, _ := Check(tc.a, res)
		if ok != tc.want {
			t.Errorf("Check(%s) = %v, want %v", tc.a.Raw, ok, tc.want)
		}
	}
}

func TestCheckBody(t *testing.T) {
	res := httpx.Result{Status: 200, Body: []byte(`{"ok":true,"name":"Ada"}`)}
	for _, tc := range []struct {
		a    Assertion
		want bool
	}{
		{Assertion{Target: "body", Op: "contains", Value: "Ada"}, true},
		{Assertion{Target: "body", Op: "not_contains", Value: "Bob"}, true},
		{Assertion{Target: "body", Op: "matches", Value: `^\{"ok":true`}, true},
		{Assertion{Target: "body", Op: "not_empty"}, true},
		{Assertion{Target: "body", Op: "empty"}, false},
	} {
		ok, _ := Check(tc.a, res)
		if ok != tc.want {
			t.Errorf("Check(%s) = %v, want %v", tc.a.Raw, ok, tc.want)
		}
	}
}

func TestCheckHeader(t *testing.T) {
	res := httpx.Result{Status: 200, Headers: []httpx.Header{{Key: "Content-Type", Value: "application/json"}}}
	ok, _ := Check(Assertion{Target: "header", Name: "content-type", Op: "contains", Value: "json"}, res)
	if !ok {
		t.Error("case-insensitive header lookup failed")
	}
	ok, _ = Check(Assertion{Target: "header", Name: "X-None", Op: "not_exists"}, res)
	if !ok {
		t.Error("missing header should satisfy not_exists")
	}
}

func TestRunReport(t *testing.T) {
	reqs := []model.Request{
		{Name: "ok", Tests: "status equals 200\nbody contains hello"},
		{Name: "bad", Tests: "status equals 500"},
	}
	rep := Run(reqs, func(r model.Request) httpx.Result {
		if r.Name == "ok" {
			return httpx.Result{Status: 200, Body: []byte("hello")}
		}
		return httpx.Result{Status: 200, Body: []byte("x")}
	})
	if rep.Passed != 1 || rep.Failed != 1 || rep.Total != 2 {
		t.Errorf("report counts = %+v", rep)
	}
	if !strings.Contains(rep.Text(), "1 passed, 1 failed") {
		t.Errorf("report text = %q", rep.Text())
	}
}

func TestRunRequestErrorFails(t *testing.T) {
	reqs := []model.Request{{Name: "err", Tests: ""}}
	rep := Run(reqs, func(r model.Request) httpx.Result {
		return httpx.Result{Err: "connection refused"}
	})
	if rep.Failed != 1 || rep.Steps[0].Passed {
		t.Errorf("a request error should fail the step: %+v", rep)
	}
}
