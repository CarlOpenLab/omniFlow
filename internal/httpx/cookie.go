package httpx

import (
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Cookie is one cookie the app knows: what a response set, or what a
// captured exchange carried. It is kept with the attributes that decide
// where it goes, not just its name and value.
type Cookie struct {
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Domain   string    `json:"domain"`
	Path     string    `json:"path"`
	Expires  time.Time `json:"expires,omitempty"`
	Secure   bool      `json:"secure,omitempty"`
	HTTPOnly bool      `json:"httpOnly,omitempty"`
	// HostOnly says the cookie came without a Domain attribute, so it
	// belongs to the one host that set it and no subdomain of it.
	HostOnly bool `json:"hostOnly,omitempty"`
}

// Expired reports whether the cookie is past its time. A session cookie,
// with no expiry, is not.
func (c Cookie) Expired(now time.Time) bool {
	return !c.Expires.IsZero() && !c.Expires.After(now)
}

// String is the cookie as a Cookie header writes it: name=value.
func (c Cookie) String() string { return c.Name + "=" + c.Value }

// Jar is the app's cookies: what the composer's answers and the capture set,
// kept in memory for the session. Nothing is written to disk.
type Jar struct {
	mu      sync.Mutex
	cookies []Cookie
}

// NewJar returns an empty jar.
func NewJar() *Jar { return &Jar{} }

// Add records the Set-Cookie headers a response gave for a URL. A cookie
// that names the same domain, path and name replaces the one held; one that
// has already expired removes it.
func (j *Jar) Add(rawURL string, setCookies []string) {
	if len(setCookies) == 0 {
		return
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return
	}
	now := time.Now()
	for _, line := range setCookies {
		c, ok := parseSetCookie(line, u)
		if !ok {
			continue
		}
		j.mu.Lock()
		j.put(c, now)
		j.mu.Unlock()
	}
}

// AddCookies records cookies a response gave, already parsed.
func (j *Jar) AddCookies(u *url.URL, cookies []*http.Cookie) {
	if u == nil || u.Hostname() == "" {
		return
	}
	now := time.Now()
	for _, c := range cookies {
		j.mu.Lock()
		j.put(fromHTTPCookie(c, u), now)
		j.mu.Unlock()
	}
}

// put replaces or adds one cookie. The caller holds the lock.
func (j *Jar) put(c Cookie, now time.Time) {
	for i := range j.cookies {
		if j.cookies[i].Name != c.Name || j.cookies[i].Domain != c.Domain || j.cookies[i].Path != c.Path {
			continue
		}
		if c.Expired(now) {
			j.cookies = append(j.cookies[:i], j.cookies[i+1:]...)
			return
		}
		j.cookies[i] = c
		return
	}
	if c.Expired(now) {
		return
	}
	j.cookies = append(j.cookies, c)
}

// For lists the cookies a request to a URL carries, longest path first, as
// the Cookie header writes them.
func (j *Jar) For(rawURL string) []Cookie {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	now := time.Now()
	host := strings.ToLower(u.Hostname())
	https := u.Scheme == "https"
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	j.mu.Lock()
	out := make([]Cookie, 0, len(j.cookies))
	dropped := false
	for _, c := range j.cookies {
		if c.Expired(now) {
			dropped = true
			continue
		}
		if c.Secure && !https {
			continue
		}
		if !domainMatches(c, host) || !pathMatches(c.Path, path) {
			continue
		}
		out = append(out, c)
	}
	if dropped {
		j.dropExpired(now)
	}
	j.mu.Unlock()
	sort.SliceStable(out, func(a, b int) bool { return len(out[a].Path) > len(out[b].Path) })
	return out
}

func (j *Jar) dropExpired(now time.Time) {
	kept := j.cookies[:0]
	for _, c := range j.cookies {
		if !c.Expired(now) {
			kept = append(kept, c)
		}
	}
	j.cookies = kept
}

// All lists every cookie held, newest first.
func (j *Jar) All() []Cookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := append([]Cookie(nil), j.cookies...)
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Domain != out[b].Domain {
			return out[a].Domain < out[b].Domain
		}
		if out[a].Path != out[b].Path {
			return out[a].Path < out[b].Path
		}
		return out[a].Name < out[b].Name
	})
	return out
}

// Hosts lists the hosts the jar holds cookies for.
func (j *Jar) Hosts() []string {
	seen := map[string]bool{}
	j.mu.Lock()
	for _, c := range j.cookies {
		seen[c.Domain] = true
	}
	j.mu.Unlock()
	out := make([]string, 0, len(seen))
	for host := range seen {
		out = append(out, host)
	}
	sort.Strings(out)
	return out
}

// Remove takes one cookie out of the jar.
func (j *Jar) Remove(name, domain, path string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for i := range j.cookies {
		if j.cookies[i].Name == name && j.cookies[i].Domain == domain && j.cookies[i].Path == path {
			j.cookies = append(j.cookies[:i], j.cookies[i+1:]...)
			return
		}
	}
}

// Clear empties the jar.
func (j *Jar) Clear() {
	j.mu.Lock()
	j.cookies = nil
	j.mu.Unlock()
}

// Count is how many cookies the jar holds.
func (j *Jar) Count() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.cookies)
}

// CookieHeader writes cookies as the Cookie header does: name=value pairs,
// in the order given, joined by "; ".
func CookieHeader(cookies []Cookie) string {
	if len(cookies) == 0 {
		return ""
	}
	parts := make([]string, 0, len(cookies))
	for _, c := range cookies {
		parts = append(parts, c.String())
	}
	return strings.Join(parts, "; ")
}

// parseSetCookie reads one Set-Cookie line against the URL that sent it.
func parseSetCookie(line string, u *url.URL) (Cookie, bool) {
	res := &http.Response{Header: http.Header{"Set-Cookie": []string{line}}}
	parsed := res.Cookies()
	if len(parsed) == 0 || parsed[0].Name == "" {
		return Cookie{}, false
	}
	return fromHTTPCookie(parsed[0], u), true
}

// fromHTTPCookie fills in what a Set-Cookie line leaves to the request: the
// host when it names no domain, and the directory when it names no path.
func fromHTTPCookie(c *http.Cookie, u *url.URL) Cookie {
	out := Cookie{
		Name:     c.Name,
		Value:    c.Value,
		Domain:   strings.ToLower(strings.TrimPrefix(c.Domain, ".")),
		Path:     c.Path,
		Expires:  c.Expires,
		Secure:   c.Secure,
		HTTPOnly: c.HttpOnly,
	}
	if out.Domain == "" {
		out.Domain, out.HostOnly = strings.ToLower(u.Hostname()), true
	}
	if out.Path == "" {
		out.Path = directoryOf(u.EscapedPath())
	}
	if !strings.HasPrefix(out.Path, "/") {
		out.Path = "/"
	}
	if c.MaxAge < 0 {
		out.Expires = time.Unix(1, 0)
	} else if c.MaxAge > 0 && c.Expires.IsZero() {
		out.Expires = time.Now().Add(time.Duration(c.MaxAge) * time.Second)
	}
	return out
}

// directoryOf is the path a cookie without a Path attribute belongs to:
// everything up to, not including, the last segment.
func directoryOf(path string) string {
	if path == "" || path[0] != '/' {
		return "/"
	}
	if i := strings.LastIndexByte(path, '/'); i > 0 {
		return path[:i]
	}
	return "/"
}

// domainMatches reports whether a cookie's domain covers a host. A host-only
// cookie covers exactly its host; one with a domain covers that domain and
// every subdomain of it.
func domainMatches(c Cookie, host string) bool {
	domain := strings.ToLower(c.Domain)
	if c.HostOnly {
		return host == domain
	}
	return host == domain || strings.HasSuffix(host, "."+domain)
}

// pathMatches reports whether a cookie's path covers a request path, as
// RFC 6265 has it: the same path, or a prefix that ends on a segment.
func pathMatches(cookiePath, path string) bool {
	if cookiePath == "" || cookiePath == "/" {
		return true
	}
	if path == cookiePath {
		return true
	}
	if !strings.HasPrefix(path, cookiePath) {
		return false
	}
	return strings.HasPrefix(path[len(cookiePath):], "/") || strings.HasSuffix(cookiePath, "/")
}
