package main

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/CarlOpenLab/omniflow/internal/httpx"
	"github.com/CarlOpenLab/omniflow/internal/uitokens"
	"github.com/CarlOpenLab/omniflow/locales"
)

// cookiesTab lists the cookies the app holds: what the composer's answers
// and the capture set, with the host and path each goes to. A cookie can be
// taken out here, and all of them at once.
func (a *app) cookiesTab(c *ui.Context, pal *uitokens.Palette) {
	cookies := a.jar.All()
	head := ui.Row(c).Height(32).Padding(0, 14).Gap(10).
		BorderWidth(0, 0, 1, 0).BorderColor(pal.Divider)
	head.Children(func() {
		ui.Text(c, locales.ComposerCookiesHint()).FontSize(10.5).TextColor(pal.TextFaint).
			SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		ui.Text(c, intText(len(cookies))).Font("monospace").FontSize(10).
			TextColor(pal.TextMuted).Shrink(0)
		if len(cookies) > 0 {
			if quietButton(c, pal, "cookies-clear", locales.ComposerCookiesClear()).Clicked() {
				a.jar.Clear()
				a.setNotice(locales.NoticeCookiesCleared())
			}
		}
	})
	if len(cookies) == 0 {
		ui.Column(c).Grow(1).Center().Gap(8).Padding(24).Children(func() {
			ui.Icon(c, iconKey).Size(20, 20).TextColor(pal.TextFaint)
			ui.Text(c, locales.ComposerCookiesEmpty()).FontSize(11.5).TextColor(pal.TextMuted).
				TextAlign(ui.Center).MaxWidth(380).LineHeight(1.4)
		})
		return
	}
	applicable := map[string]bool{}
	for _, cookie := range a.cookiesForRequest() {
		applicable[cookieKey(cookie)] = true
	}
	ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
		inner := ui.Column(c).FillWidth().Padding(8, 10).Gap(1)
		inner.Children(func() {
			var act func()
			for _, cookie := range cookies {
				cookie := cookie
				row := ui.Row(c).Height(30).Padding(0, 8).Gap(8).Radius(6)
				if row.Hovered() {
					row.Background(pal.RowHover)
				}
				row.Children(func() {
					ui.Text(c, cookie.Name).Font("monospace").FontSize(11).
						TextColor(pal.Text).Shrink(0).MaxWidth(180).SingleLine().Ellipsis("…")
					ui.Text(c, "=").Font("monospace").FontSize(11).TextColor(pal.TextFaint).Shrink(0)
					ui.Text(c, cookie.Value).Font("monospace").FontSize(11).
						TextColor(pal.TextMuted).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").
						Tooltip(cookie.Value)
					if applicable[cookieKey(cookie)] {
						ui.Row(c).Center().Height(16).Padding(0, 5).Radius(4).
							Background(pal.AccentSoft).Children(func() {
							ui.Text(c, locales.ComposerCookieSent()).FontSize(8.5).
								FontWeight(750).TextColor(pal.Accent)
						})
					}
					ui.Text(c, a.cookieWhere(cookie)).FontSize(9.5).Font("monospace").
						TextColor(pal.TextFaint).Shrink(0).MaxWidth(220).SingleLine().Ellipsis("…")
					if b := iconButton(c, pal, iconTrash, locales.ComposerCookieRemove(cookie.Name), 22); b.Clicked() {
						act = func() { a.jar.Remove(cookie.Name, cookie.Domain, cookie.Path) }
					}
				})
			}
			if act != nil {
				act()
			}
		})
	})
}

// cookiesForRequest lists the cookies a request to the composer's URL would
// carry. A URL still holding {{variables}} is resolved first, so the cookies
// of the host it becomes are the ones shown.
func (a *app) cookiesForRequest() []httpx.Cookie {
	resolved, _ := a.resolve(a.req)
	u, err := httpx.BuildURL(resolved.URL, resolved.Params)
	if err != nil {
		return nil
	}
	return a.jar.For(u.String())
}

// cookieKey identifies a cookie in the jar: a name can exist twice under two
// paths.
func cookieKey(c httpx.Cookie) string {
	return c.Name + "|" + c.Domain + "|" + c.Path
}

// cookieWhere says where a cookie goes, and when it ends.
func (a *app) cookieWhere(c httpx.Cookie) string {
	where := locales.ComposerCookieWhere(c.Domain, c.Path)
	if c.Expires.IsZero() {
		return where
	}
	return where + " · " + locales.ComposerCookieExpires(c.Expires.Format(time.DateOnly))
}

// cookieCountLabel is the Cookies tab's name, with the cookies a request
// would carry.
func (a *app) cookieCountLabel() string {
	return countLabel(locales.ComposerTabCookies(), len(a.cookiesForRequest()))
}

// hasCookies reports whether the request would carry any, for the tab's dot.
func (a *app) hasCookies() bool {
	return len(a.cookiesForRequest()) > 0
}
