package main

import (
	"testing"

	"github.com/CarlOpenLab/omniflow/internal/httpx"
	"github.com/CarlOpenLab/omniflow/internal/proxy"
)

// A response the proxy captured hands its cookies to the composer, which
// sends them to the same host and path.
func TestCapturedCookiesFeedTheComposer(t *testing.T) {
	a := newStoredTestApp(t)
	a.req.URL = "https://api.test/v1/me"
	a.addFlow(proxy.Flow{
		ID: 1, Method: "GET", Scheme: "https", Host: "api.test", Path: "/login",
		URL: "https://api.test/login", Status: 200,
		RespHeaders: []proxy.HeaderPair{
			{Key: "Set-Cookie", Value: "sid=abc; Path=/; HttpOnly"},
			{Key: "Set-Cookie", Value: "theme=dark; Path=/"},
		},
	})
	if got := a.jar.Count(); got != 2 {
		t.Fatalf("the capture left %d cookies", got)
	}
	if got := a.cookiesForRequest(); len(got) != 2 {
		t.Fatalf("the request would send %+v", got)
	}

	// Another host gets none of them.
	a.req.URL = "https://other.test/"
	if got := a.cookiesForRequest(); len(got) != 0 {
		t.Errorf("cookies went to another host: %+v", got)
	}

	// The Cookies tab shows the jar and takes it away.
	a.req.URL = "https://api.test/v1/me"
	a.reqTab = 4
	tt := newTester(t, a)
	tt.Frame()
	for _, want := range []string{"sid", "theme", "SENT"} {
		if !tt.HasText(want) {
			t.Errorf("the Cookies tab is missing %q: %q", want, tt.Texts())
		}
	}
	a.jar.Clear()
	tt.Frame()
	if !tt.HasText("No cookies yet") {
		t.Errorf("the empty Cookies tab says %q", tt.Texts())
	}
}

// A composer answer sets cookies too, on the URL it came from.
func TestAnAnswersCookiesAreKept(t *testing.T) {
	a := newStoredTestApp(t)
	a.req.URL = "https://api.test/v1/me"
	a.sending, a.sendSeq = true, 1
	a.finishSend(1, a.req.Clone(), "https://api.test/v1/me", resultWithCookies())
	if got := a.jar.Count(); got != 1 {
		t.Fatalf("the answer left %d cookies", got)
	}
	cookies := a.jar.For("https://api.test/v1/other")
	if len(cookies) != 1 || cookies[0].Name != "sid" {
		t.Fatalf("the cookie is not sent on the same host: %+v", cookies)
	}
}

// resultWithCookies is an answer that sets one cookie.
func resultWithCookies() httpx.Result {
	return httpx.Result{
		Status: 200, URL: "https://api.test/v1/me",
		Headers: []httpx.Header{{Key: "Set-Cookie", Value: "sid=abc; Path=/"}},
	}
}
