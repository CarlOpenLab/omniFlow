package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/CarlOpenLab/omniflow/internal/proxy"
	"github.com/CarlOpenLab/omniflow/internal/uitokens"
	"github.com/CarlOpenLab/omniflow/locales"
)

// pendingBreakpoint is an exchange paused by the proxy and the channel its
// goroutine waits on. The queue keeps several in flight, as a browser sends
// requests in parallel.
type pendingBreakpoint struct {
	bp   proxy.Breakpoint
	wait chan proxy.Decision
}

// holdBreakpoint is the proxy's callback: it hands the paused exchange to
// the window and waits for the answer. It runs on the proxy's goroutine,
// which must wait, so the wait has a long limit rather than none.
func (a *app) holdBreakpoint(bp proxy.Breakpoint) proxy.Decision {
	if a.win == nil {
		return proxy.Decision{}
	}
	wait := make(chan proxy.Decision, 1)
	a.win.Update(func() { a.enqueueBreakpoint(bp, wait) })
	select {
	case d := <-wait:
		return d
	case <-time.After(10 * time.Minute):
		// Nobody answered: the exchange goes on as it was, so a forgotten
		// breakpoint cannot hang a client for good.
		return proxy.Decision{}
	}
}

// enqueueBreakpoint adds a paused exchange to the queue, and shows it when
// the dialog is free.
func (a *app) enqueueBreakpoint(bp proxy.Breakpoint, wait chan proxy.Decision) {
	a.bpQueue = append(a.bpQueue, pendingBreakpoint{bp: bp, wait: wait})
	a.showNextBreakpoint()
}

// showNextBreakpoint fills the dialog from the first paused exchange, if the
// dialog is free.
func (a *app) showNextBreakpoint() {
	if a.bpOpen || len(a.bpQueue) == 0 {
		return
	}
	next := a.bpQueue[0]
	a.bpQueue = a.bpQueue[1:]
	a.bpOpen = true
	a.bpErr = ""
	a.bpKind = next.bp.Kind
	a.bpFlow = next.bp.Flow
	a.bpWait = next.wait
	a.bpMethod = next.bp.Flow.Method
	a.bpURL = next.bp.Flow.URL
	status := next.bp.Flow.Status
	if status == 0 {
		status = 200
	}
	a.bpStatus = strconv.Itoa(status)
	if a.bpKind == proxy.BreakpointResponse {
		a.bpHeaders, a.bpBody = headerText(next.bp.Flow.RespHeaders), string(next.bp.Flow.RespBody)
		return
	}
	a.bpHeaders, a.bpBody = headerText(next.bp.Flow.ReqHeaders), string(next.bp.Flow.ReqBody)
}

// headerText writes headers as the dialog edits them: one "Name: value" a
// line.
func headerText(headers []proxy.HeaderPair) string {
	lines := make([]string, 0, len(headers))
	for _, h := range headers {
		lines = append(lines, h.Key+": "+h.Value)
	}
	return strings.Join(lines, "\n")
}

// parseHeaderText reads the dialog's headers back, ignoring a line that is
// not a header.
func parseHeaderText(text string) []proxy.HeaderPair {
	var out []proxy.HeaderPair
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		out = append(out, proxy.HeaderPair{Key: name, Value: strings.TrimSpace(value)})
	}
	return out
}

// decideBreakpoint lets the paused exchange go, changed or aborted, and
// shows the next one waiting.
func (a *app) decideBreakpoint(abort bool) {
	wait := a.bpWait
	kind := a.bpKind
	a.bpWait, a.bpOpen = nil, false
	a.showNextBreakpoint()
	if wait == nil {
		return
	}
	d := proxy.Decision{Abort: abort}
	if !abort {
		status, err := strconv.Atoi(strings.TrimSpace(a.bpStatus))
		if kind == proxy.BreakpointResponse && (err != nil || status < 100 || status > 599) {
			a.bpErr = locales.BreakpointBadStatus()
			// The exchange stays paused: the answer was refused.
			a.bpOpen = true
			a.bpWait = wait
			return
		}
		d.Method = strings.TrimSpace(a.bpMethod)
		d.Headers = parseHeaderText(a.bpHeaders)
		d.Body = []byte(a.bpBody)
		if kind == proxy.BreakpointResponse {
			d.Status = status
		} else {
			d.URL = strings.TrimSpace(a.bpURL)
		}
	}
	// The channel holds one answer, so this never blocks the window.
	wait <- d
}

// breakpointDialog is the paused exchange: what it is, the parts that can be
// edited, and the two ways out.
func (a *app) breakpointDialog(c *ui.Context, pal *uitokens.Palette) {
	if !a.bpOpen && a.bpWait == nil {
		return
	}
	ui.DialogBase(c, &a.bpOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(pal.Overlay)
		panel.Width(720).Radius(uitokens.CardRadius).Background(pal.Popover).
			Border(1, pal.EdgeHigh).Shadow(0, 30, 80, 0, pal.FloatShadow).Clip().
			InsetShadow(0, 1, 0, 0, ui.RGBA(255, 255, 255, 0.08)).Padding(20)
		panel.Children(func() {
			ui.Row(c).Height(30).Children(func() {
				ui.Text(c, locales.BreakpointTitle()).FontSize(15).FontWeight(700).
					TextColor(pal.Text).Shrink(0)
				ui.Row(c).Center().Height(20).Padding(0, 7).Radius(5).
					Background(pal.AccentSoft).Margin(10, 0, 0, 0).Children(func() {
					label := locales.BreakpointRequestSide()
					if a.bpKind == proxy.BreakpointResponse {
						label = locales.BreakpointResponseSide()
					}
					ui.Text(c, label).FontSize(9.5).FontWeight(700).TextColor(pal.Accent)
				})
				ui.Text(c, a.bpFlow.Method+" "+a.bpFlow.Host+a.bpFlow.Path).
					Font("monospace").FontSize(10.5).TextColor(pal.TextMuted).
					Grow(1).MinWidth(0).SingleLine().Ellipsis("…").Margin(10, 0, 0, 0)
				if len(a.bpQueue) > 0 {
					ui.Text(c, locales.BreakpointQueued(len(a.bpQueue))).FontSize(9.5).
						TextColor(pal.TextFaint).Shrink(0)
				}
			})
			ui.Text(c, locales.BreakpointWaiting()).FontSize(10.5).
				TextColor(pal.TextFaint).Padding(0, 0, 8, 0)

			ui.Column(c).Gap(10).Children(func() {
				ruleRow(c, func() {
					ruleField(c, pal, locales.BreakpointMethod(), &a.bpMethod, "GET", 110, a.bpKind == proxy.BreakpointResponse)
					if a.bpKind == proxy.BreakpointResponse {
						ruleField(c, pal, locales.BreakpointStatus(), &a.bpStatus, "200", 110, false)
					} else {
						ruleField(c, pal, locales.BreakpointURL(), &a.bpURL, "https://example.com", 0, false)
					}
				})
				a.breakpointTextArea(c, pal, locales.BreakpointHeaders(), &a.bpHeaders, 96)
				a.breakpointTextArea(c, pal, locales.BreakpointBody(), &a.bpBody, 170)
			})
			if a.bpErr != "" {
				ui.Text(c, a.bpErr).FontSize(11).TextColor(pal.Danger)
			}
			ui.Row(c).Height(32).Gap(8).Justify(ui.End).Padding(0, 8, 0, 0).Children(func() {
				if ui.Button(c.Key("bp-abort"), locales.BreakpointAbort()).Clicked() {
					a.decideBreakpoint(true)
				}
				if ui.PrimaryButton(c.Key("bp-continue"), locales.BreakpointContinue()).Clicked() {
					a.decideBreakpoint(false)
				}
			})
		})
	})
	// A dialog dismissed another way answers the exchange rather than
	// leaving it waiting for a window that has moved on.
	if !a.bpOpen && a.bpWait != nil {
		a.decideBreakpoint(false)
	}
}

// breakpointTextArea is a labelled multi-line field.
func (a *app) breakpointTextArea(c *ui.Context, pal *uitokens.Palette, label string, value *string, height float32) {
	ui.Column(c).Gap(4).Children(func() {
		ui.Text(c, label).FontSize(10.5).TextColor(pal.TextFaint)
		ui.TextArea(c, value).Height(height).FillWidth().Font("monospace").FontSize(11).
			Padding(6, 8).Background(pal.CodeBg).Border(1, pal.Edge).Label(label)
	})
}
