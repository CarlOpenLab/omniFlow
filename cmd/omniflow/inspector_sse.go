package main

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/CarlOpenLab/omniflow/internal/sse"
	"github.com/CarlOpenLab/omniflow/internal/uitokens"
	"github.com/CarlOpenLab/omniflow/locales"
)

// sseEventList draws a parsed event stream: one card per dispatched event,
// with its name, id and data, so a long stream reads as distinct messages.
func (a *app) sseEventList(c *ui.Context, pal *uitokens.Palette, events []sse.Event) {
	scroll := ui.Scroll(c).Grow(1).Background(pal.CodeBg)
	scroll.Children(func() {
		col := ui.Column(c).Padding(10, 12).Gap(8)
		col.Children(func() {
			if len(events) == 0 {
				ui.Text(c, locales.InspectorNoEvents()).FontSize(12).TextColor(pal.TextFaint).Padding(6, 2)
				return
			}
			for i, ev := range events {
				ev := ev
				card := ui.Row(c).AlignItems(ui.Start).Padding(8, 10).Gap(10).Radius(7).
					Background(pal.Chip)
				card.Children(func() {
					// The index stays put so a row is easy to point at.
					ui.Text(c, strconv.Itoa(i+1)).Width(22).Shrink(0).Font("monospace").
						FontSize(10.5).TextColor(pal.TextFaint)
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Row(c).Gap(8).Children(func() {
							name := ev.Type
							if name == "" {
								name = "message"
							}
							ui.Row(c).Center().Height(18).Padding(0, 6).Radius(5).Background(pal.AccentSoft).
								Children(func() {
									ui.Text(c, name).Font("monospace").FontSize(9.5).
										FontWeight(650).TextColor(pal.Accent)
								})
							if ev.ID != "" {
								ui.Text(c, locales.InspectorSSEID(ev.ID)).Font("monospace").
									FontSize(9.5).TextColor(pal.TextFaint).MinWidth(0).Ellipsis("…")
							}
							if ev.Retry != "" {
								ui.Text(c, locales.InspectorSSERetry(ev.Retry)).Font("monospace").
									FontSize(9.5).TextColor(pal.TextFaint)
							}
						})
						if ev.Data != "" {
							ui.Text(c, ev.Data).Font("monospace").FontSize(11).
								TextColor(pal.CodeText).Selectable()
						}
						if ev.Comment != "" {
							ui.Text(c, locales.InspectorSSEComment(ev.Comment)).FontSize(9.5).
								TextColor(pal.TextFaint).Selectable()
						}
					})
				})
			}
		})
	})
}
