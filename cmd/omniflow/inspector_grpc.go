package main

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/CarlOpenLab/omniflow/internal/grpc"
	"github.com/CarlOpenLab/omniflow/internal/uitokens"
	"github.com/CarlOpenLab/omniflow/locales"
)

// grpcMessageList shows each gRPC message with its decoded protobuf fields,
// indented for nested messages. The field numbers are shown because there is
// no schema to provide names.
func (a *app) grpcMessageList(c *ui.Context, pal *uitokens.Palette, msgs []grpc.Message) {
	scroll := ui.Scroll(c).Grow(1).Background(pal.CodeBg)
	scroll.Children(func() {
		col := ui.Column(c).Padding(10, 12).Gap(12)
		col.Children(func() {
			if len(msgs) == 0 {
				ui.Text(c, locales.InspectorGRPCNoMessages()).FontSize(12).
					TextColor(pal.TextFaint).Padding(6, 2)
				return
			}
			for _, m := range msgs {
				card := ui.Column(c).Gap(6).Padding(10, 10).Radius(7).Background(pal.Chip)
				card.Children(func() {
					ui.Row(c).Gap(8).Children(func() {
						ui.Text(c, locales.InspectorTabMessagesCount(1)+" #"+strconv.Itoa(m.Index+1)).
							Font("monospace").FontSize(10).FontWeight(650).TextColor(pal.Accent)
						if m.Compressed {
							ui.Text(c, "gzip").Font("monospace").FontSize(9).TextColor(pal.TextFaint)
						}
					})
					if m.Err != "" {
						ui.Text(c, m.Err).FontSize(10.5).TextColor(pal.Danger)
					}
					for _, f := range m.Fields {
						grpcFieldRow(c, pal, f, 0)
					}
				})
			}
		})
	})
}

// grpcFieldRow draws one field and, for a nested message, its children.
func grpcFieldRow(c *ui.Context, pal *uitokens.Palette, f grpc.Field, depth int) {
	ui.Row(c).AlignItems(ui.Start).Gap(8).Padding(2, 0).Children(func() {
		indent := strings.Repeat("  ", depth)
		ui.Text(c, indent+locales.InspectorGRPCField(f.Number)).Width(60 + float32(depth)*12).
			Shrink(0).Font("monospace").FontSize(10.5).TextColor(pal.TextFaint)
		ui.Text(c, f.Kind).Width(64).Shrink(0).Font("monospace").FontSize(9.5).
			TextColor(pal.TextMuted)
		if f.Kind == "message" {
			ui.Text(c, "{").Font("monospace").FontSize(10.5).TextColor(pal.TextMuted)
		} else {
			ui.Text(c, f.Value).Grow(1).MinWidth(0).Font("monospace").FontSize(11).
				TextColor(pal.CodeText).Selectable()
		}
	})
	if len(f.Children) > 0 {
		for _, child := range f.Children {
			grpcFieldRow(c, pal, child, depth+1)
		}
		ui.Text(c, strings.Repeat("  ", depth)+"}").Font("monospace").FontSize(10.5).
			TextColor(pal.TextMuted)
	}
}
