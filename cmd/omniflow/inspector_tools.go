package main

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/CarlOpenLab/omniflow/internal/diff"
	"github.com/CarlOpenLab/omniflow/internal/proxy"
	"github.com/CarlOpenLab/omniflow/internal/uitokens"
	"github.com/CarlOpenLab/omniflow/locales"
)

// importHARFile asks for an HTTP Archive and opens it in the inspector: a
// capture another proxy or a browser made becomes traffic the list can
// filter, replay and compare.
func (a *app) importHARFile() {
	path, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: a.win,
		Title:  locales.InspectorImportHAR(),
		Filters: []mygo.FileFilter{
			{Name: "HTTP Archive", Extensions: []string{"har", "json"}},
			{Name: locales.ImportDialogAllFiles(), Extensions: []string{"*"}},
		},
	})
	if err != nil || len(path) == 0 {
		return
	}
	raw, err := os.ReadFile(path[0])
	if err != nil {
		a.setNotice(locales.NoticeHARImportFailed(err.Error()))
		return
	}
	flows, err := proxy.ParseHAR(raw)
	if err != nil {
		a.setNotice(locales.NoticeHARImportFailed(err.Error()))
		return
	}
	a.addImportedFlows(flows)
}

// importHARPath opens an archive from a path, for a test.
func (a *app) importHARPath(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	flows, err := proxy.ParseHAR(raw)
	if err != nil {
		return err
	}
	a.addImportedFlows(flows)
	return nil
}

// addImportedFlows puts flows read from an archive into the capture, with
// ids the capture has not used, and selects the first of them.
func (a *app) addImportedFlows(flows []proxy.Flow) {
	if len(flows) == 0 {
		return
	}
	next := a.nextFlowID()
	for i := range flows {
		flows[i].ID = next + uint64(i)
		a.capturedBytes += flowBytes(flows[i])
	}
	a.flows = append(flows, a.flows...)
	a.trimFlows()
	a.flowRev++
	a.flowSelID = flows[0].ID
	a.compareID = 0
	a.setNotice(locales.NoticeHARImported(len(flows)))
}

// nextFlowID is one past the highest id in the capture, so an imported flow
// never takes the id of a captured one.
func (a *app) nextFlowID() uint64 {
	var maxID uint64
	for _, f := range a.flows {
		maxID = max(maxID, f.ID)
	}
	return maxID + 1
}

// diffPane shows what differs between the selected flow and the pinned one:
// the status, the headers and the body, line by line.
func (a *app) diffPane(c *ui.Context, pal *uitokens.Palette, f *proxy.Flow) {
	base := a.flowByID(a.compareID)
	if base == nil || base.ID == f.ID {
		emptyState(c, pal, iconFilter, locales.InspectorCompare(), locales.InspectorSelectFlowHint())
		return
	}
	headersLeft, headersRight := headerLinesSorted(base), headerLinesSorted(f)
	bodyLeft, bodyRight := diffText(base.RespBody), diffText(f.RespBody)
	headerDiff := diff.Lines(headersLeft, headersRight)
	bodyDiff := diff.Lines(bodyLeft, bodyRight)
	if a.detailTab == 0 {
		bodyLeft, bodyRight = diffText(base.ReqBody), diffText(f.ReqBody)
		bodyDiff = diff.Lines(bodyLeft, bodyRight)
	}
	headerAdded, headerRemoved := diff.Stats(headerDiff)
	bodyAdded, bodyRemoved := diff.Stats(bodyDiff)

	col := ui.Column(c).Fill().MinHeight(0)
	col.Children(func() {
		summary := ui.Row(c).Height(32).Shrink(0).Padding(0, 12).Gap(10).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.Divider)
		summary.Children(func() {
			ui.Text(c, locales.InspectorDiffAgainst(fmt.Sprint(base.ID))).FontSize(10.5).
				TextColor(pal.TextMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			statusText := fmt.Sprintf("%d %s", base.Status, base.StatusText)
			current := fmt.Sprintf("%d %s", f.Status, f.StatusText)
			if statusText != current {
				ui.Text(c, statusText).Font("monospace").FontSize(10).TextColor(pal.Danger)
				ui.Text(c, "→").FontSize(10).TextColor(pal.TextFaint)
			}
			ui.Text(c, current).Font("monospace").FontSize(10).TextColor(pal.TextMuted)
			ui.Text(c, locales.InspectorDiffCounts(headerAdded+bodyAdded, headerRemoved+bodyRemoved)).
				Font("monospace").FontSize(10).TextColor(pal.TextFaint).Shrink(0)
			if quietButton(c, pal, "diff-close", locales.InspectorDiffClear()).Clicked() {
				a.compareID, a.detailTab = 0, 1
			}
		})
		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			inner := ui.Column(c).FillWidth().Padding(10, 12).Gap(2)
			inner.Children(func() {
				diffSection(c, pal, locales.InspectorDiffHeaders(), headerDiff)
				if len(bodyDiff) > 0 {
					diffSection(c, pal, locales.ComposerTabRespBody(), bodyDiff)
				}
			})
		})
	})
}

// diffSection is one headed block of a comparison, its lines colored by
// what happened to them.
func diffSection(c *ui.Context, pal *uitokens.Palette, title string, lines []diff.Line) {
	ui.Text(c, strings.ToUpper(title)).FontSize(9).FontWeight(750).LetterSpacing(0.7).
		TextColor(pal.TextFaint).Padding(0, 0, 4, 0)
	if len(lines) == 0 {
		ui.Text(c, locales.InspectorDiffNoChanges()).FontSize(11).TextColor(pal.TextFaint)
		return
	}
	const maxLines = 500
	for i, line := range lines {
		if i == maxLines {
			ui.Text(c, locales.InspectorDiffTruncated(len(lines)-maxLines)).FontSize(10).
				TextColor(pal.TextFaint)
			break
		}
		prefix, color := "  ", pal.TextMuted
		switch line.Kind {
		case diff.Added:
			prefix, color = "+ ", pal.Success
		case diff.Removed:
			prefix, color = "- ", pal.Danger
		}
		ui.Text(c, prefix+line.Text).Font("monospace").FontSize(11).TextColor(color).
			SingleLine().Ellipsis("…")
	}
}

// headerLinesSorted is a flow's headers as text with the status line first,
// sorted, so a server that reorders its headers does not read as a change.
func headerLinesSorted(f *proxy.Flow) string {
	lines := []string{fmt.Sprintf("HTTP %d %s", f.Status, f.StatusText)}
	for _, h := range f.RespHeaders {
		lines = append(lines, h.Key+": "+h.Value)
	}
	sort.SliceStable(lines[1:], func(i, j int) bool {
		return strings.ToLower(lines[1+i]) < strings.ToLower(lines[1+j])
	})
	return strings.Join(lines, "\n")
}

// diffText is a body as text to compare. A body that is not text has no
// lines worth diffing, so its size stands in.
func diffText(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	if !utf8.Valid(body) {
		return fmt.Sprintf("(%d bytes of binary)", len(body))
	}
	return string(body)
}

// flowByID finds a captured flow.
func (a *app) flowByID(id uint64) *proxy.Flow {
	for i := range a.flows {
		if a.flows[i].ID == id {
			return &a.flows[i]
		}
	}
	return nil
}
