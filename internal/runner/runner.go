// Package runner runs the lightweight assertion scripts attached to saved
// requests. There is no scripting engine: each line is a small assertion,
// which keeps the app a single binary with no embedded interpreter. Scripts
// are resolved with the same {{variables}} as the composer before running.
package runner

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/CarlOpenLab/omniflow/internal/httpx"
	"github.com/CarlOpenLab/omniflow/internal/model"
)

// Assertion is one line of a test script.
type Assertion struct {
	Target string // status, body, header
	Name   string // header name when Target is header
	Op     string // equals, contains, matches, exists, ...
	Value  string
	Raw    string
}

// Parse reads a script into assertions. Blank lines and lines starting with
// # are ignored. Bad lines are returned separately so a script can still run
// its valid checks.
func Parse(script string) ([]Assertion, []string) {
	var out []Assertion
	var errs []string
	for i, line := range strings.Split(script, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		a, err := parseLine(line)
		if err != nil {
			errs = append(errs, fmt.Sprintf("line %d: %v", i+1, err))
			continue
		}
		out = append(out, a)
	}
	return out, errs
}

func parseLine(line string) (Assertion, error) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return Assertion{}, fmt.Errorf("expected '<target> <op> [value]', got %q", line)
	}
	a := Assertion{Target: strings.ToLower(fields[0]), Raw: line}
	switch a.Target {
	case "status":
		a.Op = strings.ToLower(fields[1])
		a.Value = strings.Join(fields[2:], " ")
	case "body":
		a.Op = strings.ToLower(fields[1])
		a.Value = strings.Join(fields[2:], " ")
	case "header":
		if len(fields) < 3 {
			return Assertion{}, fmt.Errorf("header needs a name: %q", line)
		}
		a.Name = fields[1]
		a.Op = strings.ToLower(fields[2])
		a.Value = strings.Join(fields[3:], " ")
	default:
		return Assertion{}, fmt.Errorf("unknown target %q (want status, body or header)", fields[0])
	}
	if !validOp(a.Target, a.Op) {
		return Assertion{}, fmt.Errorf("unknown operator %q for %s", a.Op, a.Target)
	}
	if needsValue(a.Op) && a.Value == "" {
		return Assertion{}, fmt.Errorf("operator %q needs a value", a.Op)
	}
	return a, nil
}

func validOp(target, op string) bool {
	switch target {
	case "status":
		switch op {
		case "equals", "not_equals", "between", "less", "greater":
			return true
		}
	case "body":
		switch op {
		case "contains", "not_contains", "equals", "matches", "empty", "not_empty":
			return true
		}
	case "header":
		switch op {
		case "equals", "contains", "exists", "not_exists":
			return true
		}
	}
	return false
}

func needsValue(op string) bool {
	switch op {
	case "empty", "not_empty", "exists", "not_exists":
		return false
	}
	return true
}

// HeaderValue finds a header by name, case-insensitively.
func headerValue(res httpx.Result, name string) string {
	for _, h := range res.Headers {
		if strings.EqualFold(h.Key, name) {
			return h.Value
		}
	}
	return ""
}

// Check evaluates one assertion against a result, returning whether it
// passed and a short reason for the report.
func Check(a Assertion, res httpx.Result) (bool, string) {
	switch a.Target {
	case "status":
		switch a.Op {
		case "equals", "not_equals", "less", "greater":
			got, err := strconv.Atoi(strings.TrimSpace(a.Value))
			if err != nil {
				return false, "value " + a.Value + " is not a number"
			}
			switch a.Op {
			case "equals":
				return res.Status == got, fmt.Sprintf("status is %d, wanted %d", res.Status, got)
			case "not_equals":
				return res.Status != got, fmt.Sprintf("status is %d, wanted not %d", res.Status, got)
			case "less":
				return res.Status < got, fmt.Sprintf("status is %d, wanted less than %d", res.Status, got)
			case "greater":
				return res.Status > got, fmt.Sprintf("status is %d, wanted greater than %d", res.Status, got)
			}
		case "between":
			parts := strings.Fields(a.Value)
			if len(parts) != 2 {
				return false, "between needs two numbers"
			}
			lo, e1 := strconv.Atoi(parts[0])
			hi, e2 := strconv.Atoi(parts[1])
			if e1 != nil || e2 != nil {
				return false, "between needs two numbers"
			}
			ok := res.Status >= lo && res.Status <= hi
			return ok, fmt.Sprintf("status is %d, wanted between %d and %d", res.Status, lo, hi)
		}
	case "body":
		body := string(res.Body)
		switch a.Op {
		case "contains":
			return strings.Contains(body, a.Value), "body does not contain " + a.Value
		case "not_contains":
			return !strings.Contains(body, a.Value), "body contains " + a.Value
		case "equals":
			return strings.TrimSpace(body) == strings.TrimSpace(a.Value), "body differs"
		case "matches":
			re, err := regexp.Compile(a.Value)
			if err != nil {
				return false, "bad pattern: " + err.Error()
			}
			return re.MatchString(body), "body does not match " + a.Value
		case "empty":
			return strings.TrimSpace(body) == "", "body is not empty"
		case "not_empty":
			return strings.TrimSpace(body) != "", "body is empty"
		}
	case "header":
		got := headerValue(res, a.Name)
		switch a.Op {
		case "exists":
			return got != "", "header " + a.Name + " is missing"
		case "not_exists":
			return got == "", "header " + a.Name + " is present"
		case "equals":
			return got == a.Value, fmt.Sprintf("header %s is %q, wanted %q", a.Name, got, a.Value)
		case "contains":
			return strings.Contains(got, a.Value), fmt.Sprintf("header %s is %q, wanted it to contain %q", a.Name, got, a.Value)
		}
	}
	return false, "unsupported assertion"
}

// CheckResult is one assertion's outcome.
type CheckResult struct {
	Assertion Assertion
	Passed    bool
	Detail    string
}

// StepResult is one request's run: its response and every check on it.
type StepResult struct {
	Name    string
	Request model.Request
	Status  int
	Err     string
	Checks  []CheckResult
	Passed  bool
}

// Report is the whole collection run.
type Report struct {
	Steps     []StepResult
	Passed    int
	Failed    int
	Total     int
	WithTests int
}

// Sender sends one request and returns its result. Injecting it keeps the
// runner testable without a network.
type Sender func(model.Request) httpx.Result

// Run sends each request in order and evaluates its script. A request with
// no script still runs, and passes when it has no error.
func Run(requests []model.Request, send Sender) Report {
	rep := Report{Steps: []StepResult{}}
	for _, r := range requests {
		step := StepResult{Name: r.DisplayName(), Request: r, Passed: true}
		res := send(r)
		step.Status, step.Err = res.Status, res.Err
		assertions, errs := Parse(r.Tests)
		for _, e := range errs {
			step.Checks = append(step.Checks, CheckResult{
				Assertion: Assertion{Raw: e}, Passed: false, Detail: e,
			})
		}
		if len(assertions) > 0 {
			rep.WithTests++
		}
		for _, a := range assertions {
			ok, detail := Check(a, res)
			step.Checks = append(step.Checks, CheckResult{Assertion: a, Passed: ok, Detail: detail})
		}
		if res.Err != "" {
			step.Passed = false
		}
		for _, c := range step.Checks {
			if !c.Passed {
				step.Passed = false
			}
		}
		rep.Total++
		if step.Passed {
			rep.Passed++
		} else {
			rep.Failed++
		}
		rep.Steps = append(rep.Steps, step)
	}
	return rep
}

// Text renders a report as the CLI prints it.
func (r Report) Text() string {
	var b strings.Builder
	for _, s := range r.Steps {
		mark := "PASS"
		if !s.Passed {
			mark = "FAIL"
		}
		fmt.Fprintf(&b, "[%s] %s — status %d", mark, s.Name, s.Status)
		if s.Err != "" {
			fmt.Fprintf(&b, " (%s)", s.Err)
		}
		b.WriteByte('\n')
		for _, c := range s.Checks {
			if c.Passed {
				continue
			}
			fmt.Fprintf(&b, "       %s: %s\n", c.Assertion.Raw, c.Detail)
		}
	}
	fmt.Fprintf(&b, "\n%d passed, %d failed (%d requests, %d with tests)\n",
		r.Passed, r.Failed, r.Total, r.WithTests)
	return b.String()
}
