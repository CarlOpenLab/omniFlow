package httpx

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/CarlOpenLab/omniflow/internal/model"
)

// The client credentials grant posts a form with the right fields and sends
// the token back as a Bearer header on the actual request.
func TestClientCredentialsGrant(t *testing.T) {
	var gotForm url.Values
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotForm, _ = url.ParseQuery(string(body))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "tok-123", "token_type": "Bearer", "expires_in": 3600,
		})
	}))
	defer ts.Close()

	tok, err := FetchClientCredentials(context.Background(), OAuth2Config{
		TokenURL: ts.URL, ClientID: "id", ClientSecret: "secret", Scope: "read write",
	})
	if err != nil {
		t.Fatalf("FetchClientCredentials: %v", err)
	}
	if tok.AccessToken != "tok-123" || !tok.valid() {
		t.Errorf("bad token: %+v", tok)
	}
	if gotForm.Get("grant_type") != "client_credentials" || gotForm.Get("client_id") != "id" ||
		gotForm.Get("client_secret") != "secret" || gotForm.Get("scope") != "read write" {
		t.Errorf("wrong token form: %v", gotForm)
	}
}

// A token endpoint that reports an OAuth2 error gives a readable reason.
func TestTokenEndpointError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"invalid_client","error_description":"bad secret"}`)
	}))
	defer ts.Close()
	_, err := FetchClientCredentials(context.Background(), OAuth2Config{TokenURL: ts.URL, ClientID: "x"})
	if err == nil || !strings.Contains(err.Error(), "bad secret") {
		t.Errorf("wanted the provider's description, got %v", err)
	}
}

// The composer sends the token it obtains as a Bearer authorization header.
func TestOAuth2BearerOnTheWire(t *testing.T) {
	var auth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	res := New().Do(context.Background(), Spec{
		Method: "GET", URL: ts.URL, AuthType: model.AuthOAuth2,
		OAuth2Grant: model.OAuth2ClientCredentials, OAuth2TokenURL: ts.URL + "/token",
		OAuth2AccessToken: "preset-token",
	})
	if res.Err != "" {
		t.Fatalf("Do: %v", res.Err)
	}
	if auth != "Bearer preset-token" {
		t.Errorf("wrong Authorization header: %q", auth)
	}
}

// PKCE is the S256 challenge of the verifier, as the Authorization Code
// with PKCE spec requires.
func TestPKCEChallenge(t *testing.T) {
	// RFC 7636 appendix B vector.
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got := pkceChallenge(verifier); got != want {
		t.Errorf("pkceChallenge = %q, want %q", got, want)
	}
}

// The authorization-code flow starts a loopback server, builds an auth URL
// carrying state and PKCE, and returns the code the browser's redirect
// delivers.
func TestAuthorizationCodeFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var opened string
	f, err := StartAuthorizationCode(ctx, OAuth2Config{
		AuthURL: "https://id.test/authorize", ClientID: "id", Scope: "read",
	}, func(u string) error { opened = u; return nil })
	if err != nil {
		t.Fatalf("StartAuthorizationCode: %v", err)
	}
	defer f.Close()

	parsed, _ := url.Parse(opened)
	q := parsed.Query()
	if q.Get("response_type") != "code" || q.Get("state") == "" || q.Get("code_challenge") == "" ||
		q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != f.RedirectURI {
		t.Errorf("bad authorization URL: %s", opened)
	}

	// The provider redirects the browser back to the loopback page.
	go func() {
		u := f.RedirectURI + "?code=the-code&state=" + q.Get("state")
		resp, err := http.Get(u)
		if err == nil {
			resp.Body.Close()
		}
	}()
	code, err := f.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if code != "the-code" {
		t.Errorf("code = %q", code)
	}
}

// A state mismatch refuses the exchange instead of accepting a forged
// redirect.
func TestAuthorizationCodeStateMismatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	f, err := StartAuthorizationCode(ctx, OAuth2Config{AuthURL: "https://id.test/authorize", ClientID: "id"}, nil)
	if err != nil {
		t.Fatalf("StartAuthorizationCode: %v", err)
	}
	defer f.Close()
	go func() {
		resp, _ := http.Get(f.RedirectURI + "?code=x&state=wrong")
		if resp != nil {
			resp.Body.Close()
		}
	}()
	_, err = f.Wait(ctx)
	if err == nil || !strings.Contains(err.Error(), "state") {
		t.Errorf("wanted a state mismatch error, got %v", err)
	}
}
