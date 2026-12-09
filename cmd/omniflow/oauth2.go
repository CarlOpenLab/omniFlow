package main

import (
	"context"
	"os/exec"
	"runtime"
	"strings"

	"github.com/CarlOpenLab/omniflow/internal/httpx"
	"github.com/CarlOpenLab/omniflow/internal/model"
	"github.com/CarlOpenLab/omniflow/locales"
)

// oauthConfig builds the token request from the composer's resolved fields.
func (a *app) oauthConfig() httpx.OAuth2Config {
	resolved, _ := a.resolve(a.req)
	return httpx.OAuth2Config{
		Grant:        resolved.OAuth2Grant,
		TokenURL:     resolved.OAuth2TokenURL,
		AuthURL:      resolved.OAuth2AuthURL,
		ClientID:     resolved.OAuth2ClientID,
		ClientSecret: resolved.OAuth2ClientSecret,
		Scope:        resolved.OAuth2Scope,
		Insecure:     a.prefs.SkipTLSVerify,
	}
}

// getOAuth2Token obtains a token for the request on screen. Client
// credentials is a single exchange; the code grant opens the browser and
// waits on the loopback page. It runs off the window thread and reports back
// through oauthMsg when done.
func (a *app) getOAuth2Token() {
	if a.oauthBusy {
		return
	}
	if strings.TrimSpace(a.req.OAuth2TokenURL) == "" {
		a.oauthMsg = locales.Oauth2NeedTokenURL()
		return
	}
	a.oauthBusy = true
	a.oauthMsg = locales.Oauth2Working()
	cfg := a.oauthConfig()

	go func() {
		var tok httpx.Token
		var err error
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if cfg.Grant == model.OAuth2AuthorizationCode {
			var flow *httpx.Flow
			flow, err = httpx.StartAuthorizationCode(ctx, cfg, openBrowser)
			if err == nil {
				a.win.Update(func() { a.oauthFlow = flow })
				var code string
				code, err = flow.Wait(ctx)
				flow.Close()
				if err == nil {
					tok, err = httpx.ExchangeCode(ctx, cfg, code, flow.RedirectURI, flow.Verifier)
				}
			}
		} else {
			tok, err = httpx.FetchClientCredentials(ctx, cfg)
		}
		access := tok.AccessToken
		if a.win != nil {
			a.win.Update(func() {
				a.oauthBusy = false
				a.oauthFlow = nil
				if err != nil {
					a.oauthMsg = locales.Oauth2Failed(err.Error())
					return
				}
				a.req.OAuth2AccessToken = access
				a.oauthMsg = locales.Oauth2GotToken()
			})
		}
	}()
}

// cancelOAuth2 stops a code flow in progress, leaving the token as it was.
func (a *app) cancelOAuth2() {
	if a.oauthFlow != nil {
		a.oauthFlow.Close()
		a.oauthFlow = nil
	}
	a.oauthBusy = false
	a.oauthMsg = ""
}

// openBrowser opens url in the person's own browser. The loopback server in
// the flow receives the redirect; this only starts the page.
func openBrowser(rawurl string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", rawurl).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", rawurl).Start()
	default:
		return exec.Command("xdg-open", rawurl).Start()
	}
}
