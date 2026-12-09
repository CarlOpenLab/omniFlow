package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/CarlOpenLab/omniflow/internal/bridge"
	"github.com/CarlOpenLab/omniflow/internal/httpx"
	"github.com/CarlOpenLab/omniflow/internal/mcp"
	"github.com/CarlOpenLab/omniflow/internal/model"
	"github.com/CarlOpenLab/omniflow/internal/runner"
	"github.com/CarlOpenLab/omniflow/internal/store"
)

// mcpBackend implements the MCP tools against the app's saved data and, for
// captures, the desktop app's local control channel. It works without the
// GUI running: collections are read straight from the store file and sent
// with the same httpx client the composer uses.
type mcpBackend struct {
	dir    string
	client *httpx.Client
}

func newMCPBackend() (*mcpBackend, error) {
	dir, err := appDataDir()
	if err != nil {
		return nil, err
	}
	return &mcpBackend{dir: dir, client: httpx.New()}, nil
}

// appDataDir is where the app keeps omniflow.json and the control file. It
// uses MyGo's user-data directory and falls back to the OS config directory
// when the GUI has not set the app name yet.
func appDataDir() (string, error) {
	if dir, err := mygo.App.Path(mygo.PathUserData); err == nil && dir != "" {
		return dir, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "OmniFlow"), nil
}

// openStore loads the saved data, seeding an empty set when there is none.
func (b *mcpBackend) openStore() (*store.Store, error) {
	st, err := store.Open(filepath.Join(b.dir, "omniflow.json"))
	if err != nil {
		return nil, err
	}
	return st, nil
}

func (b *mcpBackend) ListCollections() ([]mcp.Collection, error) {
	st, err := b.openStore()
	if err != nil {
		return nil, err
	}
	data := st.Data()
	out := make([]mcp.Collection, 0, len(data.Collections))
	for _, col := range data.Collections {
		c := mcp.Collection{ID: col.ID, Name: col.Name, Requests: []mcp.Request{}}
		for _, r := range col.Requests {
			c.Requests = append(c.Requests, toMCPRequest(r))
		}
		out = append(out, c)
	}
	return out, nil
}

func toMCPRequest(r model.Request) mcp.Request {
	return mcp.Request{ID: r.ID, Name: r.Name, Method: r.Method, URL: r.URL, AuthType: r.AuthType}
}

// findRequest locates a request by id or by name, case-insensitively.
func (b *mcpBackend) findRequest(ref string) (model.Request, error) {
	st, err := b.openStore()
	if err != nil {
		return model.Request{}, err
	}
	ref = strings.TrimSpace(ref)
	for _, col := range st.Data().Collections {
		for _, r := range col.Requests {
			if r.ID == ref || strings.EqualFold(r.Name, ref) {
				return r, nil
			}
		}
	}
	return model.Request{}, fmt.Errorf("no saved request matches %q", ref)
}

func (b *mcpBackend) GetRequest(ref string) (*mcp.Request, error) {
	r, err := b.findRequest(ref)
	if err != nil {
		return nil, err
	}
	out := toMCPRequest(r)
	return &out, nil
}

func (b *mcpBackend) GetCurl(ref string) (string, error) {
	r, err := b.findRequest(ref)
	if err != nil {
		return "", err
	}
	resolved := b.resolve(r)
	return httpx.Curl(specOf(resolved))
}

// resolve fills a request's variables from the environment the app last had
// selected, so a CLI send behaves like a composer send.
func (b *mcpBackend) resolve(r model.Request) model.Request {
	st, err := b.openStore()
	if err != nil || st == nil {
		return r
	}
	data := st.Data()
	var values map[string]string
	for _, e := range data.Environments {
		if e.ID == data.Prefs.Environment {
			values = e.Values()
			break
		}
	}
	res := model.Resolver{Values: values}
	return r.Resolved(&res)
}

// SendRequest sends a saved request with optional overrides. Overrides use
// plain keys (method, url, body) and header_ keys (header_Authorization, or
// header_1 = "Name: value" for repeated headers).
func (b *mcpBackend) SendRequest(ref string, overrides map[string]string) (*mcp.Result, error) {
	r, err := b.findRequest(ref)
	if err != nil {
		return nil, err
	}
	if v := overrides["method"]; v != "" {
		r.Method = v
	}
	if v := overrides["url"]; v != "" {
		r.URL = v
	}
	if v := overrides["body"]; v != "" {
		r.Body = v
		r.BodyKind = model.BodyText
	}
	for k, v := range overrides {
		if !strings.HasPrefix(k, "header") || v == "" {
			continue
		}
		name := strings.TrimPrefix(k, "header")
		name = strings.TrimPrefix(name, "_")
		if name == "" {
			continue
		}
		h, val, ok := strings.Cut(v, ":")
		if !ok {
			continue
		}
		r.Headers = append(r.Headers, model.KV{ID: model.NewID("kv"), Enabled: true,
			Key: strings.TrimSpace(h), Value: strings.TrimSpace(val)})
	}
	resolved := b.resolve(r)
	spec := specOf(resolved)
	spec.Timeout = 30 * time.Second
	// A code-grant token obtained in the UI is stored with the request and
	// used here; client credentials obtains its own on send.
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	res := b.client.Do(ctx, spec)
	return &mcp.Result{
		Status:     res.Status,
		StatusText: res.StatusText,
		Body:       string(res.Body),
		Duration:   httpx.FormatDuration(res.Duration),
		Err:        res.Err,
	}, nil
}

func (b *mcpBackend) ListFlows() ([]mcp.Flow, error) {
	flows, err := bridge.FetchFlows(b.dir)
	if err != nil {
		return nil, err
	}
	if flows == nil {
		flows = []bridge.Flow{}
	}
	out := make([]mcp.Flow, 0, len(flows))
	for _, f := range flows {
		out = append(out, mcp.Flow{ID: f.ID, Method: f.Method, URL: f.URL,
			Status: f.Status, Duration: f.Duration, WS: f.WS})
	}
	return out, nil
}

// RunTests runs the assertion scripts of the named collection, or of every
// saved request when ref is empty. Requests are resolved and sent with the
// same client and settings as the composer.
func (b *mcpBackend) RunTests(ref string) (*mcp.TestReport, error) {
	st, err := b.openStore()
	if err != nil {
		return nil, err
	}
	var requests []model.Request
	for _, col := range st.Data().Collections {
		if ref != "" && !strings.EqualFold(col.Name, ref) && col.ID != ref {
			continue
		}
		requests = append(requests, col.Requests...)
	}
	send := func(r model.Request) httpx.Result {
		resolved := b.resolve(r)
		spec := specOf(resolved)
		spec.Timeout = 30 * time.Second
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		return b.client.Do(ctx, spec)
	}
	rep := runner.Run(requests, send)
	out := &mcp.TestReport{
		Passed: rep.Passed, Failed: rep.Failed, Total: rep.Total, WithTests: rep.WithTests,
		Steps: []mcp.TestStep{},
	}
	for _, s := range rep.Steps {
		step := mcp.TestStep{Name: s.Name, Status: s.Status, Err: s.Err, Passed: s.Passed}
		for _, c := range s.Checks {
			mark := "ok"
			if !c.Passed {
				mark = "FAIL"
			}
			step.Checks = append(step.Checks, "["+mark+"] "+c.Assertion.Raw+": "+c.Detail)
		}
		out.Steps = append(out.Steps, step)
	}
	return out, nil
}
