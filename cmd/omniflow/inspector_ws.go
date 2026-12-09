package main

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/CarlOpenLab/omniflow/internal/proxy"
	"github.com/CarlOpenLab/omniflow/internal/uitokens"
	"github.com/CarlOpenLab/omniflow/locales"
)

// wsMessagePane lists the frames of a captured WebSocket, in the order they
// passed, with the direction, kind and payload of each one.
func (a *app) wsMessagePane(c *ui.Context, pal *uitokens.Palette, f *proxy.Flow) {
	col := ui.Column(c).Fill().MinHeight(0)
	col.Children(func() {
		ui.Row(c).Height(28).Shrink(0).Padding(0, 12).Gap(8).Children(func() {
			ui.Text(c, locales.InspectorWSMessagesCount(len(f.WSMessages))).
				FontSize(10.5).TextColor(pal.TextFaint)
		})
		scroll := ui.Scroll(c).Grow(1).Background(pal.CodeBg)
		scroll.Children(func() {
			list := ui.Column(c).Padding(10, 12).Gap(6)
			list.Children(func() {
				if len(f.WSMessages) == 0 {
					ui.Text(c, locales.InspectorWSNoMessages()).FontSize(12).
						TextColor(pal.TextFaint).Padding(6, 2)
					return
				}
				for i, m := range f.WSMessages {
					m := m
					row := ui.Row(c).AlignItems(ui.Start).Padding(8, 10).Gap(10).Radius(7).
						Background(pal.Chip)
					row.Children(func() {
						ui.Text(c, strconv.Itoa(i+1)).Width(22).Shrink(0).Font("monospace").
							FontSize(10.5).TextColor(pal.TextFaint)
						// Direction arrow, coloured by which way it went.
						arrow, col := "→", pal.Accent
						if m.Direction == "received" {
							arrow, col = "←", pal.Success
						}
						ui.Text(c, arrow).Width(14).Shrink(0).FontSize(13).FontWeight(700).TextColor(col)
						ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
							ui.Row(c).Gap(8).Children(func() {
								label := wsOpLabel(m.OpCode)
								ui.Row(c).Center().Height(18).Padding(0, 6).Radius(5).Background(pal.AccentSoft).
									Children(func() {
										ui.Text(c, label).Font("monospace").FontSize(9.5).
											FontWeight(650).TextColor(pal.Accent)
									})
								dir := locales.InspectorWSSent()
								if m.Direction == "received" {
									dir = locales.InspectorWSReceived()
								}
								ui.Text(c, dir).FontSize(9.5).TextColor(pal.TextFaint)
							})
							if m.Text != "" {
								ui.Text(c, m.Text).Font("monospace").FontSize(11).
									TextColor(pal.CodeText).Selectable()
							} else if len(m.Data) > 0 {
								ui.Text(c, wsHex(m.Data)).Font("monospace").FontSize(10.5).
									TextColor(pal.CodeText).Selectable()
							}
						})
					})
				}
			})
		})
	})
}

func wsOpLabel(opcode int) string {
	switch opcode {
	case 1:
		return locales.InspectorWSText()
	case 2:
		return locales.InspectorWSBinary()
	case 8:
		return locales.InspectorWSClose()
	case 9:
		return locales.InspectorWSPing()
	case 10:
		return locales.InspectorWSPong()
	}
	return "0x" + strconv.FormatInt(int64(opcode), 16)
}

// wsHex renders binary payloads as hex bytes, with a readable prefix.
func wsHex(data []byte) string {
	const max = 512
	cut := data
	if len(cut) > max {
		cut = cut[:max]
	}
	return strings.ToUpper(hex.EncodeToString(cut))
}
