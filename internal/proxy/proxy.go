// Package proxy is OmniFlow's capture proxy: a local HTTP proxy that logs
// every request passing through it, and decrypts HTTPS with a certificate
// authority of its own when the person has installed it.
package proxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// MaxBody is how much of a body is kept for the inspector. The full body
// still reaches the client; only the copy on screen is cut.
const MaxBody = 4 << 20

// Kinds of rule. They are the values model.ProxyRule.Kind holds.
const (
	RuleMapRemote      = "mapRemote"
	RuleRequestHeader  = "requestHeader"
	RuleResponseHeader = "responseHeader"
	RuleRequestBody    = "requestBody"
	RuleResponseBody   = "responseBody"
	RuleBlock          = "block"
	RuleRedirect       = "redirect"
	RuleBreakpointReq  = "breakpointRequest"
	RuleBreakpointResp = "breakpointResponse"
)

// Kinds of breakpoint: the side of the exchange that paused.
const (
	BreakpointRequest  = "request"
	BreakpointResponse = "response"
)

// Breakpoint is an exchange paused for the person to look at. The proxy's
// goroutine waits for the decision the callback returns.
type Breakpoint struct {
	Kind string
	Flow Flow
}

// Decision is what the person did with a paused exchange: let it go as it
// is, let it go changed, or stop it. A nil field means "as it was", so a
// caller that only edits the body leaves the rest alone.
type Decision struct {
	Abort   bool
	Method  string
	URL     string
	Status  int
	Headers []HeaderPair
	Body    []byte
}

// SetOnBreakpoint sets what happens when a breakpoint rule matches. It is
// called on the proxy's own goroutine, which waits for the decision, so it
// must block until the person answers. A nil callback disables pausing.
func (p *Proxy) SetOnBreakpoint(fn func(Breakpoint) Decision) {
	p.mu.Lock()
	p.onBreakpoint = fn
	p.mu.Unlock()
}

// Mock replaces a matching request's response with a file from disk. Path is
// the URL's path only, so a mock keeps working while the query changes.
type Mock struct {
	Method      string
	Host        string
	Path        string
	Status      int
	ContentType string
	File        string
	// Headers are the captured response's headers, replayed with the file so
	// CORS and the rest of the server's contract still hold.
	Headers []HeaderPair
}

// Rule changes matching traffic as it passes through the proxy. Method, Host
// and PathPrefix narrow the match; an empty one matches everything. Host
// accepts a leading "*." for a subdomain wildcard.
type Rule struct {
	Kind       string
	Method     string
	Host       string
	PathPrefix string
	// Target is the new origin for a Map Remote, the location of a Redirect,
	// or the header value for a header rule.
	Target string
	Header string
	Remove bool
	// Match and Replace rewrite a body: Match is the text to find, Replace
	// what to put in its place, and Regex says Match is a pattern.
	Match   string
	Replace string
	Regex   bool
	// Status is the answer a Block or a Redirect gives; 0 for the kind's
	// own default.
	Status int
	// pattern is Match compiled once when the rule was set.
	pattern *regexp.Regexp
}

// Throttle simulates a slower network: latency before the answer, then a cap
// on how fast its body reaches the client.
type Throttle struct {
	Latency     time.Duration
	BytesPerSec int64
}

// Proxy is a capturing HTTP proxy listening on loopback.
type Proxy struct {
	ca *CA

	mu        sync.Mutex
	srv       *http.Server
	ln        net.Listener
	addr      string
	mitm      bool
	onFlow    func(Flow)
	conns     map[net.Conn]struct{}
	transport *http.Transport
	nextID    atomic.Uint64
	mocks     []Mock
	rules     []Rule
	throttle  Throttle
	// onBreakpoint answers a paused exchange; nil pauses nothing.
	onBreakpoint func(Breakpoint) Decision
}

// New returns a proxy that signs with ca. Call Start before using it, and
// SetOnFlow to receive what it captures.
func New(ca *CA) *Proxy {
	return &Proxy{
		ca:    ca,
		mitm:  true,
		conns: map[net.Conn]struct{}{},
		transport: &http.Transport{
			Proxy:               nil,
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        128,
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		},
	}
}

// SetOnFlow sets the callback run once for each exchange, from the proxy's
// goroutine. The window hands these to Window.Update.
func (p *Proxy) SetOnFlow(fn func(Flow)) {
	p.mu.Lock()
	p.onFlow = fn
	p.mu.Unlock()
}

// SetMITM turns HTTPS decryption on or off. Off, CONNECT is a plain tunnel:
// it still works, but the inspector shows nothing inside it.
func (p *Proxy) SetMITM(on bool) {
	p.mu.Lock()
	p.mitm = on
	p.mu.Unlock()
}

// MITM reports whether HTTPS is decrypted.
func (p *Proxy) MITM() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mitm
}

// SetMocks replaces the rules that answer requests with a local file. A rule
// whose file cannot be read falls through to the network.
func (p *Proxy) SetMocks(mocks []Mock) {
	p.mu.Lock()
	p.mocks = append([]Mock(nil), mocks...)
	p.mu.Unlock()
}

// SetRules replaces the rules that map origins, rewrite headers and bodies,
// and answer or refuse a request. A body rule whose pattern does not compile
// keeps the text and matches it as plain text instead.
func (p *Proxy) SetRules(rules []Rule) {
	copied := make([]Rule, len(rules))
	for i, r := range rules {
		if r.Regex && r.Match != "" {
			if re, err := regexp.Compile(r.Match); err == nil {
				r.pattern = re
			}
		}
		copied[i] = r
	}
	p.mu.Lock()
	p.rules = copied
	p.mu.Unlock()
}

// SetThrottle sets the simulated network conditions.
func (p *Proxy) SetThrottle(t Throttle) {
	p.mu.Lock()
	p.throttle = t
	p.mu.Unlock()
}

// Start listens on 127.0.0.1:port. It is safe to call when running.
func (p *Proxy) Start(port string) (string, error) {
	return p.StartOn("127.0.0.1", port)
}

// StartOn listens on host:port, so a device on the local network can use the
// proxy. It is safe to call when running.
func (p *Proxy) StartOn(host, port string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.srv != nil {
		return p.addr, nil
	}
	if strings.TrimSpace(port) == "" {
		port = "9090"
	}
	if strings.TrimSpace(host) == "" {
		host = "127.0.0.1"
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return "", fmt.Errorf("the proxy could not listen on %s:%s: %w", host, port, err)
	}
	srv := &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 15 * time.Second,
		// Idle connections from a browser stay open; the proxy is a daemon
		// for as long as the window says so.
		IdleTimeout: 5 * time.Minute,
	}
	p.srv = srv
	p.ln = ln
	p.addr = ln.Addr().String()
	go func() {
		_ = srv.Serve(ln)
	}()
	return p.addr, nil
}

// Stop closes the listener and every connection that passed through it,
// including the hijacked ones the HTTP server no longer tracks.
func (p *Proxy) Stop() {
	p.mu.Lock()
	srv := p.srv
	conns := make([]net.Conn, 0, len(p.conns))
	for c := range p.conns {
		conns = append(conns, c)
	}
	p.conns = map[net.Conn]struct{}{}
	p.srv = nil
	p.ln = nil
	p.addr = ""
	p.mu.Unlock()

	for _, c := range conns {
		_ = c.Close()
	}
	if srv != nil {
		_ = srv.Close()
	}
}

// Addr is the address it listens on, "" when stopped.
func (p *Proxy) Addr() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.addr
}

// Running reports whether it is listening.
func (p *Proxy) Running() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.srv != nil
}

// ServeHTTP is the proxy's handler: absolute-form requests are forwarded,
// CONNECT is either decrypted or tunneled.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	p.handleHTTP(w, r)
}

func (p *Proxy) handleHTTP(w http.ResponseWriter, r *http.Request) {
	// A WebSocket handshake is an HTTP request until the 101; from there
	// the bytes are frames, so it needs a hijacked connection and its own
	// parser instead of the ordinary request/response path.
	if isWSUpgrade(r) {
		p.handleWS(w, r)
		return
	}
	scheme := r.URL.Scheme
	if scheme == "" {
		scheme = "http"
	}
	resp, flow, body, err := p.forward(r, scheme, r.URL.Host, false)
	if err != nil {
		http.Error(w, "OmniFlow proxy: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	removeHopHeaders(resp.Header)
	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if _, copyErr := io.Copy(w, body); copyErr != nil {
		flow.Err = copyErr.Error()
	}
	p.finishFlow(flow, body, resp)
}

// handleWS hijacks the client connection for a WebSocket handshake and
// tunnels it, parsing the frames that follow.
func (p *Proxy) handleWS(w http.ResponseWriter, r *http.Request) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "OmniFlow proxy: this connection cannot be hijacked", http.StatusInternalServerError)
		return
	}
	client, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	untrack := p.track(client)
	defer untrack()
	defer client.Close()
	target := hostPort(r.URL.Host, "80")
	p.forwardWS(client, rw.Reader, rw.Writer, r, target, false)
}

func (p *Proxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	target := hostPort(r.Host, "443")
	if !p.MITM() {
		p.tunnel(w, r, target)
		return
	}
	p.mitmConnect(w, r, target)
}

// tunnel is CONNECT without decryption: the bytes are copied both ways and
// none of them is seen.
func (p *Proxy) tunnel(w http.ResponseWriter, r *http.Request, target string) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "OmniFlow proxy: this connection cannot be hijacked", http.StatusInternalServerError)
		return
	}
	client, _, err := hj.Hijack()
	if err != nil {
		return
	}
	untrack := p.track(client)
	defer untrack()
	defer client.Close()

	upstream, err := net.DialTimeout("tcp", target, 12*time.Second)
	if err != nil {
		_, _ = client.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
		return
	}
	defer upstream.Close()
	_, _ = client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))

	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(upstream, client); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, upstream); done <- struct{}{} }()
	<-done
}

// mitmConnect answers CONNECT, then speaks TLS with a certificate for the
// host and reads the requests inside it as ordinary HTTP/1.1.
func (p *Proxy) mitmConnect(w http.ResponseWriter, r *http.Request, target string) {
	start := time.Now()
	host, _, err := net.SplitHostPort(target)
	if err != nil {
		host = target
	}
	cert, err := p.ca.Leaf(host)
	if err != nil {
		http.Error(w, "OmniFlow proxy: cannot sign a certificate for "+host, http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "OmniFlow proxy: this connection cannot be hijacked", http.StatusInternalServerError)
		return
	}
	raw, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	untrack := p.track(raw)
	defer untrack()
	defer raw.Close()
	if _, err := rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	if err := rw.Flush(); err != nil {
		return
	}
	var conn net.Conn = raw
	if n := rw.Reader.Buffered(); n > 0 {
		conn = &bufferedConn{Conn: raw, r: io.MultiReader(io.LimitReader(rw.Reader, int64(n)), raw)}
	}
	tlsConn := tls.Server(conn, &tls.Config{
		Certificates: []tls.Certificate{*cert},
		MinVersion:   tls.VersionTLS12,
		// HTTP/2 is deliberately not offered: the inspector reads HTTP/1.1,
		// and a browser that negotiates h2 would fill the list with nothing.
		NextProtos: []string{"http/1.1"},
	})
	_ = tlsConn.SetDeadline(time.Now().Add(15 * time.Second))
	if err := tlsConn.Handshake(); err != nil {
		if certRejected(err) {
			// Without this the request would vanish: say why, where the
			// person looks for it.
			p.emit(Flow{
				ID: p.nextID.Add(1), At: start, Method: http.MethodConnect, Scheme: "https",
				Host: host, URL: "https://" + target, TLS: true, Proto: r.Proto,
				Duration: time.Since(start), Err: rejectedMessage(host),
			})
		}
		return
	}
	_ = tlsConn.SetDeadline(time.Time{})
	br := bufio.NewReaderSize(tlsConn, 32*1024)

	for {
		_ = tlsConn.SetReadDeadline(time.Now().Add(3 * time.Minute))
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		_ = tlsConn.SetReadDeadline(time.Time{})
		req.URL.Scheme = "https"
		req.URL.Host = target
		if req.Host == "" {
			req.Host = target
		}
		// A wss handshake upgrades inside the decrypted stream. The bytes
		// after it are frames, so hand them to the WebSocket tunnel.
		if isWSUpgrade(req) {
			p.forwardWS(tlsConn, br, bufio.NewWriter(tlsConn), req, hostPort(target, "443"), true)
			return
		}
		resp, flow, body, ferr := p.forward(req, "https", target, true)
		if ferr != nil {
			writeProxyError(tlsConn, ferr)
			return
		}
		flow.TLS = true
		removeHopHeaders(resp.Header)
		// The client speaks HTTP/1.1 to us even when the upstream answered
		// over HTTP/2; a copied version line would leave it unable to tell
		// where a chunked body ends.
		resp.Proto, resp.ProtoMajor, resp.ProtoMinor = "HTTP/1.1", 1, 1
		if resp.Uncompressed || resp.ContentLength < 0 {
			resp.Header.Del("Content-Length")
			resp.ContentLength = -1
			// A response of unknown length needs chunked framing here:
			// without it the client cannot see where the body ends while
			// the connection stays open for the next request.
			resp.TransferEncoding = []string{"chunked"}
		}
		resp.Body = body
		if werr := resp.Write(tlsConn); werr != nil {
			_ = resp.Body.Close()
			return
		}
		_ = resp.Body.Close()
		p.finishFlow(flow, body, resp)

		if req.Close || resp.Close {
			return
		}
	}
}

// forward sends one request upstream and returns the response with a body
// reader that captures what passes through it for the inspector.
func (p *Proxy) forward(in *http.Request, scheme, authority string, isTLS bool) (*http.Response, *Flow, *captureReader, error) {
	start := time.Now()
	flow := &Flow{
		ID:     p.nextID.Add(1),
		At:     start,
		Method: in.Method,
		Scheme: scheme,
		TLS:    isTLS,
		Path:   in.URL.RequestURI(),
		Proto:  in.Proto,
	}
	if flow.Path == "" {
		flow.Path = "/"
	}
	host := in.URL.Hostname()
	if host == "" {
		h, _, _ := net.SplitHostPort(authority)
		if h == "" {
			h = authority
		}
		host = h
	}
	flow.Host = host
	flow.URL = scheme + "://" + host + flow.Path
	if !strings.HasPrefix(flow.Path, "/") {
		flow.Path = "/" + flow.Path
		flow.URL = scheme + "://" + host + flow.Path
	}
	flow.ReqHeaders = headerPairs(in.Header)
	flow.ReqSize = in.ContentLength

	out := in.Clone(context.Background())
	out.RequestURI = ""
	out.URL.Scheme = scheme
	out.URL.Host = authority
	out.Host = in.Host
	removeHopHeaders(out.Header)
	// Keep the client's own encodings, minus the ones the inspector cannot
	// decode (Brotli, zstd). With none left, Go asks upstream for gzip and
	// decompresses it for a client that did not ask to compress.
	if ae := usableEncoding(in.Header.Get("Accept-Encoding")); ae != "" {
		out.Header.Set("Accept-Encoding", ae)
	} else {
		out.Header.Del("Accept-Encoding")
	}

	reqBody, truncated, restored := captureBody(in.Body, MaxBody)
	out.Body = restored
	flow.ReqBody = reqBody
	flow.ReqTruncated = truncated
	if flow.ReqSize < 0 {
		flow.ReqSize = int64(len(reqBody))
	}

	pathname, _, _ := strings.Cut(flow.Path, "?")
	throttle := p.currentThrottle()
	if throttle.Latency > 0 {
		time.Sleep(throttle.Latency)
	}

	if resp, why, ok := p.answerRule(in.Method, host, pathname, in); ok {
		flow.Status = resp.StatusCode
		flow.StatusText = http.StatusText(resp.StatusCode)
		flow.RespHeaders = headerPairs(resp.Header)
		flow.ContentType = resp.Header.Get("Content-Type")
		flow.RespSize = resp.ContentLength
		flow.Duration = time.Since(start)
		flow.Err = why
		body := &captureReader{r: resp.Body, limit: MaxBody}
		return resp, flow, body, nil
	}

	mock, hasMock := p.mockFor(in.Method, host, flow.Path)
	if !hasMock {
		p.applyMapRemote(out, flow, in.Method, host, pathname)
	}
	p.applyRequestHeaders(out, in.Method, host, pathname)
	p.rewriteRequestBody(out, flow, in.Method, host, pathname)
	flow.ReqHeaders = headerPairs(out.Header)

	if d, paused := p.pause(RuleBreakpointReq, in.Method, host, pathname, flow); paused {
		if d.Abort {
			resp := abortResponse(in, flow, start)
			body := &captureReader{r: resp.Body, limit: MaxBody}
			return resp, flow, body, nil
		}
		applyRequestDecision(out, d, flow)
	}

	if hasMock {
		if resp, err := mock.response(out); err == nil {
			flow.Mocked = true
			p.applyResponseHeaders(resp.Header, in.Method, host, pathname)
			p.rewriteResponseBody(resp, in.Method, host, pathname)
			flow.Status = resp.StatusCode
			flow.StatusText = http.StatusText(resp.StatusCode)
			flow.RespHeaders = headerPairs(resp.Header)
			flow.ContentType = resp.Header.Get("Content-Type")
			flow.RespSize = resp.ContentLength
			flow.Duration = time.Since(start)
			body := &captureReader{r: throttleBody(resp.Body, throttle.BytesPerSec), limit: MaxBody}
			return resp, flow, body, nil
		}
	}

	resp, err := p.transport.RoundTrip(out)
	if err != nil {
		return nil, flow, nil, err
	}
	p.applyResponseHeaders(resp.Header, in.Method, host, pathname)
	p.rewriteResponseBody(resp, in.Method, host, pathname)
	resp.Body = throttleBody(resp.Body, throttle.BytesPerSec)
	flow.Status = resp.StatusCode
	flow.StatusText = http.StatusText(resp.StatusCode)
	flow.RespHeaders = headerPairs(resp.Header)
	flow.ContentType = resp.Header.Get("Content-Type")
	flow.RespSize = resp.ContentLength
	flow.Duration = time.Since(start)

	if d, paused := p.pause(RuleBreakpointResp, in.Method, host, pathname, flow); paused {
		if d.Abort {
			return abortResponse(in, flow, start), flow, &captureReader{r: http.NoBody, limit: MaxBody}, nil
		}
		applyResponseDecision(resp, d, flow)
	}

	body := &captureReader{r: resp.Body, limit: MaxBody}
	return resp, flow, body, nil
}

// mockFor returns the first mock that matches the request's method, host and
// path. The query is not part of the match.
func (p *Proxy) mockFor(method, host, path string) (Mock, bool) {
	pathname, _, _ := strings.Cut(path, "?")
	p.mu.Lock()
	mocks := append([]Mock(nil), p.mocks...)
	p.mu.Unlock()
	for _, m := range mocks {
		if m.Method != "" && !strings.EqualFold(m.Method, method) {
			continue
		}
		if !strings.EqualFold(m.Host, host) {
			continue
		}
		if m.Path != "" && m.Path != pathname {
			continue
		}
		return m, true
	}
	return Mock{}, false
}

// response builds the response a mock answers with: its file's bytes, the
// captured status, content type and headers.
func (m Mock) response(req *http.Request) (*http.Response, error) {
	body, err := os.ReadFile(m.File)
	if err != nil {
		return nil, err
	}
	status := m.Status
	if status == 0 {
		status = http.StatusOK
	}
	header := make(http.Header)
	for _, h := range m.Headers {
		header.Add(h.Key, h.Value)
	}
	// Framing belongs to this response, not the captured one: the body is
	// read from a file here.
	removeHopHeaders(header)
	header.Del("Content-Length")
	contentType := m.ContentType
	if contentType == "" {
		contentType = header.Get("Content-Type")
	}
	if contentType == "" {
		contentType = http.DetectContentType(body)
	}
	header.Set("Content-Type", contentType)
	header.Set("Content-Length", strconv.Itoa(len(body)))
	// A mock made before headers were kept has no CORS header of its own.
	// Answer the page that asked rather than let the browser block a
	// response that never went to the network.
	if origin := req.Header.Get("Origin"); origin != "" && header.Get("Access-Control-Allow-Origin") == "" {
		header.Set("Access-Control-Allow-Origin", origin)
		header.Set("Access-Control-Allow-Credentials", "true")
		header.Add("Vary", "Origin")
	}
	return &http.Response{
		StatusCode:    status,
		Status:        fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}, nil
}

// currentThrottle reads the simulated network conditions once per request.
func (p *Proxy) currentThrottle() Throttle {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.throttle
}

// rulesSnapshot is the rule list as this request sees it, so a rule changed
// mid-flight cannot split one exchange between two rule sets.
func (p *Proxy) rulesSnapshot() []Rule {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Rule(nil), p.rules...)
}

// applyMapRemote sends the request to the first matching rule's origin. The
// path and query stay; a path in the target is put in front of them.
func (p *Proxy) applyMapRemote(out *http.Request, flow *Flow, method, host, path string) {
	for _, r := range p.rulesSnapshot() {
		if r.Kind != RuleMapRemote || !ruleMatches(r, method, host, path) {
			continue
		}
		target, err := url.Parse(strings.TrimSpace(r.Target))
		if err != nil || target.Scheme == "" || target.Host == "" {
			continue
		}
		out.URL.Scheme = target.Scheme
		out.URL.Host = target.Host
		out.Host = target.Host
		if target.Path != "" && target.Path != "/" {
			out.URL.Path = joinPath(target.Path, out.URL.Path)
			out.URL.RawPath = ""
		}
		flow.Mapped = true
		flow.MappedTo = target.Scheme + "://" + target.Host + out.URL.RequestURI()
		return
	}
}

// applyRequestHeaders sets or removes the headers of the request before it
// leaves the proxy. Rules are applied oldest first, so the newest rule
// matching a header is the one seen.
func (p *Proxy) applyRequestHeaders(out *http.Request, method, host, path string) {
	rules := p.rulesSnapshot()
	for i := len(rules) - 1; i >= 0; i-- {
		r := rules[i]
		if r.Kind != RuleRequestHeader || !ruleMatches(r, method, host, path) {
			continue
		}
		applyHeader(out.Header, out, r)
	}
}

// applyResponseHeaders sets or removes the headers of the response before it
// reaches the client, newest rule last.
func (p *Proxy) applyResponseHeaders(h http.Header, method, host, path string) {
	rules := p.rulesSnapshot()
	for i := len(rules) - 1; i >= 0; i-- {
		r := rules[i]
		if r.Kind != RuleResponseHeader || !ruleMatches(r, method, host, path) {
			continue
		}
		applyHeader(h, nil, r)
	}
}

// pause holds the exchange when a breakpoint rule of the kind matches, and
// returns what the person decided. It blocks on the proxy's goroutine by
// design: the request it belongs to waits.
func (p *Proxy) pause(kind, method, host, path string, flow *Flow) (Decision, bool) {
	p.mu.Lock()
	fn := p.onBreakpoint
	rules := append([]Rule(nil), p.rules...)
	p.mu.Unlock()
	if fn == nil {
		return Decision{}, false
	}
	matched := false
	for _, r := range rules {
		if r.Kind == kind && ruleMatches(r, method, host, path) {
			matched = true
			break
		}
	}
	if !matched {
		return Decision{}, false
	}
	side := BreakpointRequest
	if kind == RuleBreakpointResp {
		side = BreakpointResponse
	}
	return fn(Breakpoint{Kind: side, Flow: *flow}), true
}

// abortResponse is the answer an aborted exchange gives, kept in the capture
// so the request is not simply missing from the list.
func abortResponse(in *http.Request, flow *Flow, start time.Time) *http.Response {
	const text = "Aborted by an OmniFlow breakpoint"
	header := make(http.Header)
	header.Set("Content-Type", "text/plain; charset=utf-8")
	header.Set("Content-Length", strconv.Itoa(len(text)))
	flow.Status = http.StatusBadGateway
	flow.StatusText = http.StatusText(http.StatusBadGateway)
	flow.RespHeaders = headerPairs(header)
	flow.ContentType = "text/plain; charset=utf-8"
	flow.RespSize = int64(len(text))
	flow.Duration = time.Since(start)
	flow.Err = "Aborted at a breakpoint"
	return &http.Response{
		StatusCode: http.StatusBadGateway,
		Status:     "502 Bad Gateway",
		Proto:      "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: header, Body: io.NopCloser(strings.NewReader(text)),
		ContentLength: int64(len(text)), Request: in,
	}
}

// applyRequestDecision writes the person's edits back to the request that is
// about to leave, and to the flow the inspector shows.
func applyRequestDecision(out *http.Request, d Decision, flow *Flow) {
	if d.Method != "" {
		out.Method = strings.ToUpper(strings.TrimSpace(d.Method))
		flow.Method = out.Method
	}
	if d.URL != "" {
		if u, err := url.Parse(d.URL); err == nil && u.Host != "" {
			out.URL = u
			out.Host = u.Host
			flow.URL = u.String()
			flow.Scheme = u.Scheme
			flow.Host = u.Hostname()
			flow.Path = u.RequestURI()
			flow.TLS = u.Scheme == "https"
		}
	}
	if d.Headers != nil {
		out.Header = headerFromPairs(d.Headers)
		out.Header.Del("Content-Length")
		flow.ReqHeaders = headerPairs(out.Header)
	}
	if d.Body != nil {
		out.Body = io.NopCloser(bytes.NewReader(d.Body))
		out.ContentLength = int64(len(d.Body))
		out.Header.Set("Content-Length", strconv.Itoa(len(d.Body)))
		flow.ReqBody, flow.ReqTruncated = capBody(d.Body)
		flow.ReqSize = int64(len(d.Body))
		flow.ReqHeaders = headerPairs(out.Header)
	}
}

// applyResponseDecision writes the person's edits back to the answer, and to
// the flow the inspector shows.
func applyResponseDecision(resp *http.Response, d Decision, flow *Flow) {
	if d.Status != 0 {
		resp.StatusCode = d.Status
		resp.Status = strconv.Itoa(d.Status) + " " + http.StatusText(d.Status)
	}
	if d.Headers != nil {
		resp.Header = headerFromPairs(d.Headers)
		resp.Header.Del("Content-Length")
	}
	if d.Body != nil {
		resp.Body = io.NopCloser(bytes.NewReader(d.Body))
		resp.ContentLength = int64(len(d.Body))
		resp.Header.Set("Content-Length", strconv.Itoa(len(d.Body)))
		resp.Header.Del("Content-Encoding")
		resp.Uncompressed = false
	}
	flow.Status = resp.StatusCode
	flow.StatusText = http.StatusText(resp.StatusCode)
	flow.RespHeaders = headerPairs(resp.Header)
	flow.ContentType = resp.Header.Get("Content-Type")
	if d.Body != nil {
		flow.RespSize = int64(len(d.Body))
	} else {
		flow.RespSize = resp.ContentLength
	}
}

// headerFromPairs builds headers from the pairs a decision carries. Framing
// headers stay the proxy's own.
func headerFromPairs(pairs []HeaderPair) http.Header {
	h := make(http.Header, len(pairs))
	for _, pair := range pairs {
		if strings.TrimSpace(pair.Key) == "" || protectedHeader(pair.Key) {
			continue
		}
		h.Add(pair.Key, pair.Value)
	}
	return h
}

// answerRule is the block or redirect that answers a request when one
// matches, and why the flow says it did.
func (p *Proxy) answerRule(method, host, path string, in *http.Request) (*http.Response, string, bool) {
	var rule Rule
	var found bool
	for _, r := range p.rulesSnapshot() {
		if (r.Kind != RuleBlock && r.Kind != RuleRedirect) || !ruleMatches(r, method, host, path) {
			continue
		}
		rule, found = r, true
		break
	}
	if !found {
		return nil, "", false
	}
	status := http.StatusForbidden
	header := make(http.Header)
	text, why := "Blocked by an OmniFlow rule", "Blocked by a rule"
	if rule.Kind == RuleRedirect {
		status, text = http.StatusFound, ""
		why = "Redirected by a rule to " + strings.TrimSpace(rule.Target)
		header.Set("Location", strings.TrimSpace(rule.Target))
	}
	if rule.Status != 0 {
		status = rule.Status
	}
	header.Set("Content-Type", "text/plain; charset=utf-8")
	header.Set("Content-Length", strconv.Itoa(len(text)))
	return &http.Response{
		StatusCode:    status,
		Status:        strconv.Itoa(status) + " " + http.StatusText(status),
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        header,
		Body:          io.NopCloser(strings.NewReader(text)),
		ContentLength: int64(len(text)),
		Request:       in,
	}, why, true
}

// maxRewrite is the largest body a rewrite rule holds in memory. A larger
// one passes through untouched rather than being cut.
const maxRewrite = 32 << 20

// rewriteRequestBody replaces a request body before it leaves the proxy.
// Only the first matching rule applies, as with Map Remote.
func (p *Proxy) rewriteRequestBody(out *http.Request, flow *Flow, method, host, path string) {
	rule, ok := p.bodyRule(RuleRequestBody, method, host, path)
	if !ok || out.Body == nil || out.ContentLength > maxRewrite {
		return
	}
	body, err := io.ReadAll(io.LimitReader(out.Body, maxRewrite+1))
	if err != nil {
		return
	}
	if int64(len(body)) > maxRewrite {
		// Too large to hold: the bytes read go back untouched, and the rest
		// follows, so the request still arrives whole.
		out.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), out.Body))
		return
	}
	_ = out.Body.Close()
	rewritten := rule.rewrite(body)
	out.Body = io.NopCloser(bytes.NewReader(rewritten))
	out.ContentLength = int64(len(rewritten))
	out.Header.Set("Content-Length", strconv.Itoa(len(rewritten)))
	flow.ReqBody, flow.ReqTruncated = capBody(rewritten)
	flow.ReqSize = int64(len(rewritten))
}

// rewriteResponseBody replaces a response body before the client reads it.
func (p *Proxy) rewriteResponseBody(resp *http.Response, method, host, path string) {
	rule, ok := p.bodyRule(RuleResponseBody, method, host, path)
	if !ok || resp.Body == nil || resp.ContentLength > maxRewrite {
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRewrite+1))
	if err != nil {
		return
	}
	if int64(len(body)) > maxRewrite {
		resp.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), resp.Body))
		resp.ContentLength = -1
		resp.Header.Del("Content-Length")
		return
	}
	_ = resp.Body.Close()
	rewritten := rule.rewrite(body)
	resp.Body = io.NopCloser(bytes.NewReader(rewritten))
	resp.ContentLength = int64(len(rewritten))
	resp.Header.Set("Content-Length", strconv.Itoa(len(rewritten)))
	// The bytes are no longer what the upstream encoded.
	resp.Header.Del("Content-Encoding")
	resp.Uncompressed = false
}

// bodyRule is the first body rule of a kind that matches the request.
func (p *Proxy) bodyRule(kind, method, host, path string) (Rule, bool) {
	for _, r := range p.rulesSnapshot() {
		if r.Kind != kind || r.Match == "" || !ruleMatches(r, method, host, path) {
			continue
		}
		return r, true
	}
	return Rule{}, false
}

// rewrite replaces what the rule matches with what it replaces it with, as a
// pattern or as plain text.
func (r Rule) rewrite(body []byte) []byte {
	if r.pattern != nil {
		return r.pattern.ReplaceAll(body, []byte(r.Replace))
	}
	return bytes.ReplaceAll(body, []byte(r.Match), []byte(r.Replace))
}

// capBody is the part of a body the inspector keeps, and whether it was cut.
func capBody(body []byte) ([]byte, bool) {
	if int64(len(body)) > MaxBody {
		return body[:MaxBody], true
	}
	return body, false
}

func applyHeader(h http.Header, req *http.Request, r Rule) {
	name := strings.TrimSpace(r.Header)
	if name == "" || protectedHeader(name) {
		return
	}
	if r.Remove {
		h.Del(name)
		return
	}
	h.Set(name, r.Target)
	if req != nil && strings.EqualFold(name, "Host") {
		req.Host = r.Target
	}
}

// protectedHeader keeps the handlers in charge of framing.
func protectedHeader(name string) bool {
	switch strings.ToLower(name) {
	case "content-length", "transfer-encoding", "connection", "content-encoding",
		"proxy-connection", "keep-alive", "te", "trailer", "upgrade":
		return true
	}
	return false
}

// ruleMatches reports whether the rule narrows the request's method, host and
// path as it asks.
func ruleMatches(r Rule, method, host, path string) bool {
	if r.Method != "" && !strings.EqualFold(r.Method, method) {
		return false
	}
	if !hostMatches(r.Host, host) {
		return false
	}
	if r.PathPrefix != "" && r.PathPrefix != "/" && !strings.HasPrefix(path, r.PathPrefix) {
		return false
	}
	return true
}

func hostMatches(pattern, host string) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" || pattern == "*" {
		return true
	}
	if strings.HasPrefix(pattern, "*.") {
		return strings.HasSuffix(strings.ToLower(host), strings.ToLower(pattern[1:]))
	}
	return strings.EqualFold(pattern, host)
}

func joinPath(a, b string) string {
	aslash := strings.HasSuffix(a, "/")
	bslash := strings.HasPrefix(b, "/")
	switch {
	case aslash && bslash:
		return a + b[1:]
	case !aslash && !bslash:
		return a + "/" + b
	}
	return a + b
}

// throttledBody slows a response body to at most bytesPerSec, timing from the
// first read so it does not add the origin's own latency twice.
type throttledBody struct {
	io.ReadCloser
	bytesPerSec int64
	started     time.Time
	read        int64
}

func throttleBody(r io.ReadCloser, bytesPerSec int64) io.ReadCloser {
	if r == nil || bytesPerSec <= 0 {
		return r
	}
	return &throttledBody{ReadCloser: r, bytesPerSec: bytesPerSec, started: time.Now()}
}

func (t *throttledBody) Read(p []byte) (int, error) {
	n, err := t.ReadCloser.Read(p)
	t.read += int64(n)
	if n > 0 {
		want := time.Duration(float64(t.read) / float64(t.bytesPerSec) * float64(time.Second))
		if wait := want - time.Since(t.started); wait > 0 {
			time.Sleep(wait)
		}
	}
	return n, err
}

// finishFlow completes a flow's body sizes and hands it to the window. It
// is called after the body has passed through captureReader.
func (p *Proxy) finishFlow(flow *Flow, body *captureReader, resp *http.Response) {
	if body != nil {
		flow.RespBody = body.bytes()
		flow.RespTruncated = body.truncated
		if flow.RespSize < 0 {
			flow.RespSize = body.total
		}
	}
	// A compressed body is kept for forwarding untouched; the inspector
	// wants to read it, so decode a copy here.
	flow.RespBody = decodeForDisplay(flow.RespBody, resp.Header.Get("Content-Encoding"))
	flow.RespHeaders = stripHidden(flow.RespHeaders)
	p.emit(*flow)
}

// emit hands a finished flow to the window.
func (p *Proxy) emit(f Flow) {
	p.mu.Lock()
	fn := p.onFlow
	p.mu.Unlock()
	if fn != nil {
		fn(f)
	}
}

// certRejected reports whether a handshake failed because the client would
// not trust the certificate it was shown, as one without the Root CA does:
// it says so with an alert, which Go reports as a remote error.
func certRejected(err error) bool {
	msg := err.Error()
	for _, alert := range []string{"bad certificate", "unknown certificate", "unsupported certificate",
		"expired certificate", "revoked certificate"} {
		if strings.Contains(msg, "remote error: tls: "+alert) {
			return true
		}
	}
	return false
}

// rejectedMessage says what to do about a client that refused the
// certificate OmniFlow signed for host.
func rejectedMessage(host string) string {
	return "The client refused OmniFlow's certificate for " + host +
		". Install the Root CA on it and trust it, or turn off Decrypt HTTPS. " +
		"Apps that pin their certificates refuse it even then."
}

func (p *Proxy) track(c net.Conn) func() {
	p.mu.Lock()
	p.conns[c] = struct{}{}
	p.mu.Unlock()
	return func() {
		p.mu.Lock()
		delete(p.conns, c)
		p.mu.Unlock()
	}
}

func writeProxyError(w io.Writer, err error) {
	msg := "OmniFlow proxy: " + err.Error()
	_, _ = fmt.Fprintf(w, "HTTP/1.1 502 Bad Gateway\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(msg), msg)
}

func hostPort(host, fallbackPort string) string {
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), fallbackPort)
}

// bufferedConn reads what the HTTP server had already buffered before
// handing the connection over, then reads the connection itself.
type bufferedConn struct {
	net.Conn
	r io.Reader
}

func (c *bufferedConn) Read(b []byte) (int, error) { return c.r.Read(b) }

// captureReader passes a body through while keeping the first limit bytes
// for the inspector. Reading goes on after the limit so the client gets the
// whole body; the copy on screen is cut.
type captureReader struct {
	r         io.Reader
	limit     int64
	buf       bytes.Buffer
	truncated bool
	total     int64
}

func (c *captureReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.total += int64(n)
		if left := c.limit - int64(c.buf.Len()); left > 0 {
			take := int64(n)
			if take > left {
				take = left
				c.truncated = true
			}
			c.buf.Write(p[:take])
		} else {
			c.truncated = true
		}
	}
	return n, err
}

func (c *captureReader) bytes() []byte { return c.buf.Bytes() }

func (c *captureReader) Close() error {
	if closer, ok := c.r.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

// captureBody reads a request body into memory, up to limit, and returns a
// reader that replays it whole: what was captured plus what was left.
func captureBody(r io.ReadCloser, limit int64) ([]byte, bool, io.ReadCloser) {
	if r == nil {
		return nil, false, nil
	}
	buf, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return buf, false, io.NopCloser(io.MultiReader(bytes.NewReader(buf), r))
	}
	truncated := int64(len(buf)) > limit
	kept := buf
	if truncated {
		kept = buf[:limit]
	}
	return kept, truncated, io.NopCloser(io.MultiReader(bytes.NewReader(buf), r))
}

// headerPairs flattens headers in name order, one pair per value.
func headerPairs(h http.Header) []HeaderPair {
	if len(h) == 0 {
		return nil
	}
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]HeaderPair, 0, len(keys))
	for _, k := range keys {
		for _, v := range h[k] {
			out = append(out, HeaderPair{Key: k, Value: v})
		}
	}
	return out
}

// stripHidden drops the headers that describe the proxy hop rather than
// the response, so the inspector shows what the server said.
func stripHidden(in []HeaderPair) []HeaderPair {
	out := in[:0]
	for _, h := range in {
		switch http.CanonicalHeaderKey(h.Key) {
		case "Proxy-Connection", "Proxy-Authenticate", "Proxy-Authorization", "Keep-Alive":
			continue
		}
		out = append(out, h)
	}
	return out
}

var hopHeaders = []string{
	"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
	"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

func removeHopHeaders(h http.Header) {
	for _, name := range h.Values("Connection") {
		for _, f := range strings.Split(name, ",") {
			if f = strings.TrimSpace(f); f != "" {
				h.Del(f)
			}
		}
	}
	for _, name := range hopHeaders {
		h.Del(name)
	}
}

func copyHeader(dst, src http.Header) {
	for k, values := range src {
		for _, v := range values {
			dst.Add(k, v)
		}
	}
}

// displayMax is the largest a decoded body grows for the viewer, so a
// compressed bomb cannot take the window down.
const displayMax = 8 << 20

// usableEncoding is the client's Accept-Encoding without the encodings the
// inspector cannot decode. An empty result lets the transport choose gzip
// and hand the client plain bytes.
func usableEncoding(header string) string {
	if strings.TrimSpace(header) == "" {
		return ""
	}
	parts := strings.Split(header, ",")
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name := part
		if i := strings.IndexByte(name, ';'); i >= 0 {
			name = name[:i]
		}
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "br", "zstd":
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, ", ")
}

// decodeForDisplay returns the body a person can read: gzip and deflate
// decoded, anything else untouched. Brotli and zstd stay off the request's
// Accept-Encoding, so almost every body is readable here.
func decodeForDisplay(body []byte, encoding string) []byte {
	enc := strings.ToLower(strings.TrimSpace(encoding))
	switch enc {
	case "gzip", "x-gzip":
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return body
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, displayMax))
		if err != nil && len(out) == 0 {
			return body
		}
		return out
	case "deflate":
		zr, err := zlib.NewReader(bytes.NewReader(body))
		if err != nil {
			return body
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, displayMax))
		if err != nil && len(out) == 0 {
			return body
		}
		return out
	}
	return body
}
