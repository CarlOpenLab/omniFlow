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

// proxiedClient is a client that sends everything through the test proxy and
// does not follow redirects, so the answer a rule gives is what is seen.
func proxiedClient(t *testing.T, addr string) *http.Client {
	t.Helper()
	proxyURL, err := url.Parse("http://" + addr)
	if err != nil {
		t.Fatalf("parse proxy: %v", err)
	}
	return &http.Client{
		Transport:     &http.Transport{Proxy: http.ProxyURL(proxyURL)},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func TestBlockRuleRefusesTheRequest(t *testing.T) {
	var hit atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit.Store(true)
		_, _ = io.WriteString(w, "should not be reached")
	}))
	defer upstream.Close()

	p, addr := newTestProxy(t)
	p.SetRules([]Rule{{Kind: RuleBlock, Host: "blocked.example", PathPrefix: "/"}})
	flows := make(chan Flow, 2)
	p.SetOnFlow(func(f Flow) { flows <- f })

	resp, err := proxiedClient(t, addr).Get("http://blocked.example/secret")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status %d, want 403", resp.StatusCode)
	}
	if !strings.Contains(string(body), "Blocked") {
		t.Errorf("body %q", body)
	}
	if hit.Load() {
		t.Error("the blocked request reached the upstream")
	}
	f := waitFlow(t, flows)
	if f.Status != http.StatusForbidden || !strings.Contains(f.Err, "Blocked") {
		t.Errorf("flow is %d %q", f.Status, f.Err)
	}
}

func TestBlockRuleTakesTheStatusItNames(t *testing.T) {
	p, addr := newTestProxy(t)
	p.SetRules([]Rule{{Kind: RuleBlock, Host: "gone.example", Status: http.StatusGone}})
	resp, err := proxiedClient(t, addr).Get("http://gone.example/x")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusGone {
		t.Errorf("status %d, want 410", resp.StatusCode)
	}
}

func TestRedirectRuleAnswersWithALocation(t *testing.T) {
	p, addr := newTestProxy(t)
	p.SetRules([]Rule{{
		Kind: RuleRedirect, Host: "old.example", PathPrefix: "/app",
		Target: "https://new.example/home", Status: http.StatusMovedPermanently,
	}})
	flows := make(chan Flow, 2)
	p.SetOnFlow(func(f Flow) { flows <- f })

	resp, err := proxiedClient(t, addr).Get("http://old.example/app/x")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMovedPermanently {
		t.Errorf("status %d, want 301", resp.StatusCode)
	}
	if got := resp.Header.Get("Location"); got != "https://new.example/home" {
		t.Errorf("Location %q", got)
	}
	f := waitFlow(t, flows)
	if f.Status != http.StatusMovedPermanently || !strings.Contains(f.Err, "Redirected") {
		t.Errorf("flow is %d %q", f.Status, f.Err)
	}
}

func TestBodyRulesRewriteRequestAndResponse(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if string(body) != "a dog sat" {
			t.Errorf("the upstream saw %q", body)
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Length", "11")
		_, _ = io.WriteString(w, "hello world")
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("parse upstream: %v", err)
	}
	host := target.Hostname()

	p, addr := newTestProxy(t)
	p.SetRules([]Rule{
		{Kind: RuleRequestBody, Host: host, Match: "cat", Replace: "dog"},
		{Kind: RuleResponseBody, Host: host, Match: `w(or)ld`, Replace: "W${1}ld", Regex: true},
	})
	flows := make(chan Flow, 2)
	p.SetOnFlow(func(f Flow) { flows <- f })

	client := proxiedClient(t, addr)
	resp, err := client.Post(upstream.URL+"/echo", "text/plain", strings.NewReader("a cat sat"))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "hello World" {
		t.Errorf("client body %q", body)
	}
	if got := resp.Header.Get("Content-Length"); got != "11" {
		t.Errorf("Content-Length %q", got)
	}

	f := waitFlow(t, flows)
	if string(f.ReqBody) != "a dog sat" {
		t.Errorf("the captured request body is %q", f.ReqBody)
	}
	if f.ReqSize != 9 {
		t.Errorf("the captured request size is %d", f.ReqSize)
	}
}
