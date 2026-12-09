package httpx

import (
	"strings"
	"testing"
	"time"

	"github.com/CarlOpenLab/omniflow/internal/model"
)

func cookieNamed(cookies []Cookie, name string) (Cookie, bool) {
	for _, c := range cookies {
		if c.Name == name {
			return c, true
		}
	}
	return Cookie{}, false
}

func TestJarReadsSetCookie(t *testing.T) {
	j := NewJar()
	j.Add("https://api.example.com/v1/login", []string{
		"sid=abc; Path=/; Domain=.example.com; Secure; HttpOnly; Max-Age=3600",
		"theme=dark; Path=/",
	})
	all := j.All()
	if len(all) != 2 {
		t.Fatalf("jar holds %+v", all)
	}
	sid, ok := cookieNamed(all, "sid")
	if !ok || sid.Value != "abc" || sid.Domain != "example.com" || !sid.Secure || !sid.HTTPOnly {
		t.Errorf("sid is %+v", sid)
	}
	if sid.Expires.IsZero() || !sid.Expires.After(time.Now()) {
		t.Errorf("Max-Age did not set an expiry: %v", sid.Expires)
	}
	theme, ok := cookieNamed(all, "theme")
	if !ok || !theme.HostOnly || theme.Domain != "api.example.com" || theme.Path != "/" {
		t.Errorf("theme is %+v", theme)
	}
}

func TestJarMatchesHostPathAndScheme(t *testing.T) {
	j := NewJar()
	j.Add("https://api.example.com/v1/login", []string{
		"sid=abc; Path=/; Domain=example.com; Secure",
		"theme=dark; Path=/",
		"scoped=1; Path=/v1",
	})

	// The secure domain cookie goes to a subdomain over https only.
	if got, _ := cookieNamed(j.For("https://other.example.com/x"), "sid"); got.Value != "abc" {
		t.Errorf("the domain cookie did not go to the subdomain: %+v", j.For("https://other.example.com/x"))
	}
	if _, ok := cookieNamed(j.For("http://other.example.com/x"), "sid"); ok {
		t.Error("a secure cookie was sent over http")
	}
	// The host-only cookie stays on the host that set it.
	if _, ok := cookieNamed(j.For("https://other.example.com/x"), "theme"); ok {
		t.Error("a host-only cookie went to a subdomain")
	}
	// A path covers its own segment and below, not a longer name.
	if _, ok := cookieNamed(j.For("https://api.example.com/v1/users"), "scoped"); !ok {
		t.Error("the path cookie did not cover /v1/users")
	}
	if _, ok := cookieNamed(j.For("https://api.example.com/v2/users"), "scoped"); ok {
		t.Error("the path cookie covered another path")
	}
	if _, ok := cookieNamed(j.For("https://api.example.com/v1x"), "scoped"); ok {
		t.Error("the path cookie covered a longer segment")
	}
}

func TestJarReplacesAndForgets(t *testing.T) {
	j := NewJar()
	j.Add("https://x.test/", []string{"a=1; Path=/"})
	j.Add("https://x.test/", []string{"a=2; Path=/"})
	all := j.All()
	if len(all) != 1 || all[0].Value != "2" {
		t.Fatalf("a second value did not replace the first: %+v", all)
	}
	// A cookie given a past expiry is a request to forget it.
	j.Add("https://x.test/", []string{"a=gone; Path=/; Max-Age=-1"})
	if got := j.Count(); got != 0 {
		t.Errorf("the jar still holds %d cookies", got)
	}
	// The same name on another path is another cookie.
	j.Add("https://x.test/v1", []string{"a=1; Path=/v1"})
	j.Add("https://x.test/", []string{"a=2; Path=/"})
	if got := j.Count(); got != 2 {
		t.Errorf("the jar holds %d cookies, want 2", got)
	}
	j.Remove("a", "x.test", "/v1")
	if _, ok := cookieNamed(j.For("https://x.test/v1/x"), "a"); !ok {
		t.Error("removing one path's cookie removed both")
	}
	j.Clear()
	if j.Count() != 0 {
		t.Error("clear left cookies behind")
	}
}

func TestJarDropsExpiredCookies(t *testing.T) {
	j := NewJar()
	j.Add("https://x.test/", []string{"old=1; Path=/; Expires=Thu, 01 Jan 1970 00:00:01 GMT"})
	if got := len(j.For("https://x.test/")); got != 0 {
		t.Errorf("an expired cookie was sent: %d", got)
	}
	if j.Count() != 0 {
		t.Errorf("the expired cookie stayed in the jar: %+v", j.All())
	}
}

func TestCookieHeaderOrder(t *testing.T) {
	cookies := []Cookie{
		{Name: "root", Value: "1", Path: "/"},
		{Name: "deep", Value: "2", Path: "/v1/users"},
	}
	if got := CookieHeader(cookies); got != "root=1; deep=2" {
		t.Errorf("header %q", got)
	}
	if got := CookieHeader(nil); got != "" {
		t.Errorf("empty header %q", got)
	}
}

// The composer sends the jar's cookies unless the request writes a Cookie
// header of its own.
func TestCookiesGoOutInTheRequest(t *testing.T) {
	spec := Spec{
		Method: "GET", URL: "https://x.test/a",
		Cookies: []Cookie{{Name: "sid", Value: "abc", Domain: "x.test", Path: "/"}},
	}
	cmd, err := Curl(spec)
	if err != nil {
		t.Fatalf("Curl: %v", err)
	}
	if !strings.Contains(cmd, "-H 'Cookie: sid=abc'") {
		t.Errorf("the cookie is not in the command:\n%s", cmd)
	}

	spec.Headers = []model.KV{{ID: "h", Enabled: true, Key: "Cookie", Value: "mine=1"}}
	cmd, err = Curl(spec)
	if err != nil {
		t.Fatalf("Curl: %v", err)
	}
	if strings.Contains(cmd, "sid=abc") || !strings.Contains(cmd, "Cookie: mine=1") {
		t.Errorf("the request's own Cookie header did not win:\n%s", cmd)
	}
}
