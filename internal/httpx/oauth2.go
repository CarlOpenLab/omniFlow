package httpx

// OAuth2 obtains an access token the composer sends as a Bearer token. Two
// grants are supported: client credentials, which needs no browser, and
// authorization code with PKCE, which opens a loopback page and waits for
// the identity provider to redirect back. Tokens are cached by endpoint and
// client, and refreshed with the refresh token when one was returned.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/CarlOpenLab/omniflow/internal/model"
)

// Token is what a token endpoint returns and the composer needs to keep.
type Token struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	ExpiresIn    int64  `json:"expires_in"`

	obtained time.Time
}

// valid reports whether a token can still be sent: it has a value and is
// either not known to expire or has more than a minute of life left.
func (t Token) valid() bool {
	if t.AccessToken == "" {
		return false
	}
	if t.ExpiresIn <= 0 || t.obtained.IsZero() {
		return true
	}
	return time.Since(t.obtained) < time.Duration(t.ExpiresIn)*time.Second-time.Minute
}

// OAuth2Config is the part of a request that drives a token request.
type OAuth2Config struct {
	Grant        string
	TokenURL     string
	AuthURL      string
	ClientID     string
	ClientSecret string
	Scope        string
	Insecure     bool
}

// oauth2Spec builds a config from the resolved spec the composer sends.
func oauth2Spec(s Spec) OAuth2Config {
	return OAuth2Config{
		Grant:        s.OAuth2Grant,
		TokenURL:     s.OAuth2TokenURL,
		AuthURL:      s.OAuth2AuthURL,
		ClientID:     s.OAuth2ClientID,
		ClientSecret: s.OAuth2ClientSecret,
		Scope:        s.OAuth2Scope,
		Insecure:     s.Insecure,
	}
}

// cacheKey identifies a token by the endpoint, client and scope that define
// it, so two requests to the same provider share one.
func (c OAuth2Config) cacheKey() string {
	return strings.Join([]string{c.TokenURL, c.ClientID, c.Scope}, "\x00")
}

// tokenClient is the transport used for the token endpoint, kept separate
// from the composer's own so a token exchange never reuses a connection the
// request under test opened.
func (c OAuth2Config) client(ctx context.Context) (*http.Client, context.CancelFunc) {
	tr := &http.Transport{
		Proxy:               nil,
		MaxIdleConns:        8,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	if c.Insecure {
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	return &http.Client{Transport: tr, Timeout: 30 * time.Second}, cancel
}

// FetchClientCredentials runs the client credentials grant: a direct POST to
// the token endpoint with the client's identity and the scope it asks for.
func FetchClientCredentials(ctx context.Context, cfg OAuth2Config) (Token, error) {
	if strings.TrimSpace(cfg.TokenURL) == "" {
		return Token{}, errors.New("Enter a token URL to get an OAuth2 token")
	}
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", cfg.ClientID)
	if cfg.Scope != "" {
		form.Set("scope", cfg.Scope)
	}
	// The secret goes in the body unless the endpoint rejects it there; a
	// client that needs HTTP Basic can still put its id and secret in the
	// URL's userinfo, which Go sends as an Authorization header.
	return postToken(ctx, cfg, form, cfg.ClientSecret)
}

// ExchangeCode redeems an authorization code at the token endpoint. The
// redirect URI and verifier are the ones the flow opened the browser with.
func ExchangeCode(ctx context.Context, cfg OAuth2Config, code, redirectURI, verifier string) (Token, error) {
	if strings.TrimSpace(cfg.TokenURL) == "" {
		return Token{}, errors.New("Enter a token URL to get an OAuth2 token")
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", cfg.ClientID)
	if verifier != "" {
		form.Set("code_verifier", verifier)
	}
	return postToken(ctx, cfg, form, cfg.ClientSecret)
}

// Refresh exchanges a refresh token for a fresh access token.
func Refresh(ctx context.Context, cfg OAuth2Config, refreshToken string) (Token, error) {
	if strings.TrimSpace(cfg.TokenURL) == "" {
		return Token{}, errors.New("Enter a token URL to refresh an OAuth2 token")
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("client_id", cfg.ClientID)
	return postToken(ctx, cfg, form, cfg.ClientSecret)
}

// postToken sends the form to the token endpoint and reads back the token.
// A secret, when given, is added to the form rather than the URL so it does
// not end up in logs; endpoints that need Basic auth can read it from the
// form too, which is the common convention.
func postToken(ctx context.Context, cfg OAuth2Config, form url.Values, secret string) (Token, error) {
	if secret != "" {
		form.Set("client_secret", secret)
	}
	hc, cancel := cfg.client(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return Token{}, errors.New(friendlyError(err))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Token{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Token{}, fmt.Errorf("token endpoint answered %d: %s", resp.StatusCode, tokenError(raw))
	}
	var tok Token
	if err := json.Unmarshal(raw, &tok); err != nil {
		return Token{}, fmt.Errorf("the token endpoint did not return JSON: %w", err)
	}
	if tok.AccessToken == "" {
		return Token{}, errors.New("the token endpoint returned no access token")
	}
	if tok.TokenType == "" {
		tok.TokenType = "Bearer"
	}
	tok.obtained = time.Now()
	return tok, nil
}

// tokenError pulls a human message out of an OAuth2 error response.
func tokenError(raw []byte) string {
	var e struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if json.Unmarshal(raw, &e) == nil {
		if e.Description != "" {
			return e.Description
		}
		if e.Error != "" {
			return e.Error
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

// Flow is an authorization-code exchange in progress: the loopback server
// listening for the redirect, the URL to open, and the state to check.
type Flow struct {
	ln          net.Listener
	srv         *http.Server
	RedirectURI string
	AuthURL     string
	Verifier    string
	state       string
	code        chan string
	err         chan error
	closeOnce   sync.Once
}

// StartAuthorizationCode starts a loopback server, builds the authorization
// URL with PKCE and a random state, and returns the flow to hand to Wait.
// OpenBrowser is called with that URL unless it is nil.
func StartAuthorizationCode(ctx context.Context, cfg OAuth2Config, open func(string) error) (*Flow, error) {
	if strings.TrimSpace(cfg.AuthURL) == "" {
		return nil, errors.New("Enter an authorization URL to get an OAuth2 token")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	redirect := "http://" + ln.Addr().String() + "/callback"
	verifier, err := randomToken(32)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	challenge := pkceChallenge(verifier)
	state, err := randomToken(16)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", cfg.ClientID)
	q.Set("redirect_uri", redirect)
	if cfg.Scope != "" {
		q.Set("scope", cfg.Scope)
	}
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")

	f := &Flow{
		ln:          ln,
		RedirectURI: redirect,
		Verifier:    verifier,
		state:       state,
		code:        make(chan string, 1),
		err:         make(chan error, 1),
	}
	sep := "?"
	if strings.Contains(cfg.AuthURL, "?") {
		sep = "&"
	}
	f.AuthURL = cfg.AuthURL + sep + q.Encode()

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		got := r.URL.Query().Get("state")
		if got != f.state {
			f.err <- errors.New("the authorization state did not match; the request was refused")
			http.Error(w, "State mismatch", http.StatusBadRequest)
			return
		}
		if e := r.URL.Query().Get("error"); e != "" {
			f.err <- fmt.Errorf("the provider refused the request: %s", e)
			http.Error(w, "Authorization refused", http.StatusBadRequest)
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" {
			f.err <- errors.New("the provider did not return an authorization code")
			http.Error(w, "No code", http.StatusBadRequest)
			return
		}
		f.code <- code
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<html><body><p>You can close this window and return to OmniFlow.</p></body></html>")
	})
	f.srv = &http.Server{Handler: mux}
	go func() { _ = f.srv.Serve(ln) }()

	if open != nil {
		if err := open(f.AuthURL); err != nil {
			f.Close()
			return nil, fmt.Errorf("could not open the browser: %w", err)
		}
	}
	return f, nil
}

// Wait blocks until the browser redirects back, the context ends, or the
// flow is closed. It returns the code to exchange at the token endpoint.
func (f *Flow) Wait(ctx context.Context) (string, error) {
	select {
	case code := <-f.code:
		return code, nil
	case err := <-f.err:
		return "", err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Close stops the loopback server. Safe to call more than once.
func (f *Flow) Close() {
	f.closeOnce.Do(func() {
		if f.srv != nil {
			_ = f.srv.Close()
		}
		_ = f.ln.Close()
	})
}

// randomToken returns n random bytes as an unpadded URL-safe string.
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// pkceChallenge is the S256 challenge the spec asks for: base64url of the
// SHA-256 of the verifier.
func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// tokenCacheKey keeps tokens for the composer's client, so a second send to
// the same provider does not ask for a new token every time.
type tokenCacheKey struct {
	key      string
	grant    string
	insecure bool
}

var (
	tokenCacheMu sync.Mutex
	tokenCache   = map[tokenCacheKey]Token{}
)

// CachedToken returns the token remembered for this config, if any.
func CachedToken(cfg OAuth2Config) (Token, bool) {
	tokenCacheMu.Lock()
	defer tokenCacheMu.Unlock()
	tok, ok := tokenCache[tokenCacheKey{cfg.cacheKey(), cfg.Grant, cfg.Insecure}]
	return tok, ok && tok.valid()
}

// cacheToken remembers a token, replacing the one held for the same config.
func cacheToken(cfg OAuth2Config, tok Token) {
	tokenCacheMu.Lock()
	tokenCache[tokenCacheKey{cfg.cacheKey(), cfg.Grant, cfg.Insecure}] = tok
	tokenCacheMu.Unlock()
}

// ClearOAuth2Tokens forgets every cached token. It is exposed so settings
// can offer a "sign out" without closing the app.
func ClearOAuth2Tokens() {
	tokenCacheMu.Lock()
	tokenCache = map[tokenCacheKey]Token{}
	tokenCacheMu.Unlock()
}

// ensureToken returns a usable access token for the spec, obtaining or
// refreshing one when the cache has none. Client credentials is silent;
// the authorization-code grant cannot run here because it needs a browser,
// so it uses the token the composer already obtained and kept in the spec.
func ensureToken(ctx context.Context, s Spec) (string, error) {
	cfg := oauth2Spec(s)
	if tok, ok := CachedToken(cfg); ok {
		return tok.AccessToken, nil
	}
	// A code flow's token was obtained by the UI and stored on the spec.
	if s.OAuth2AccessToken != "" {
		return s.OAuth2AccessToken, nil
	}
	if cfg.Grant == model.OAuth2AuthorizationCode {
		return "", errors.New("Get an OAuth2 token before sending, or use the client credentials grant")
	}
	tok, err := FetchClientCredentials(ctx, cfg)
	if err != nil {
		return "", err
	}
	cacheToken(cfg, tok)
	return tok.AccessToken, nil
}
