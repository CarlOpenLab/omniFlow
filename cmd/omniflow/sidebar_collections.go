package main

import (
	"github.com/egoist/mygo/ui"

	"github.com/CarlOpenLab/omniflow/internal/model"
	"github.com/CarlOpenLab/omniflow/internal/uitokens"
	"github.com/CarlOpenLab/omniflow/locales"
)

// collectionList is the sidebar's list of requests: the collection on
// screen, its folders, and the requests at its top level. It returns what a
// row's menu chose, for after the list is built, as the rest of the sidebar
// does.
func (a *app) collectionList(c *ui.Context, pal *uitokens.Palette) (act func()) {
	coll := a.collection()
	if coll == nil {
		return nil
	}

	head := ui.Row(c).Height(28).Padding(4, 0, 0, 0).Gap(2)
	head.Children(func() {
		sectionTitle(c, pal, locales.SidebarCollections(), len(a.collections))
		if b := iconButton(c, pal, iconPlus, locales.ComposerNewRequest(), 22); b.Clicked() {
			act = a.newRequest
		}
		iconButton(c, pal, iconChevron, locales.SidebarNewCollection(), 22).Menu(func(m *ui.Menu) {
			for i, col := range a.collections {
				i := i
				if m.Item(a.collectionTitle(col)).Checked(i == a.colIdx).Chosen() {
					act = func() { a.switchCollection(i) }
				}
			}
			m.Separator()
			if m.Item(locales.SidebarNewCollection()).Chosen() {
				act = a.newCollection
			}
			if m.Item(locales.SidebarImportCollection()).Shortcut(ui.Cmd|ui.Shift, ui.KeyI).Chosen() {
				act = a.importFromFile
			}
			m.Separator()
			if m.Item(locales.CommonDelete()).Disabled(len(a.collections) < 2).Chosen() {
				i := a.colIdx
				act = func() { a.deleteCollection(i) }
			}
		})
	})

	// The collection's name is edited in place by a double click, as the
	// request's title is.
	name := a.collectionTitle(*coll)
	nameRow := ui.Row(c).Height(24).Padding(0, 8).Gap(6)
	nameRow.Children(func() {
		ui.Icon(c, iconLayers).Size(11, 11).TextColor(pal.TextMuted)
		ed := ui.EditableText(c.Key("collection-name"), &name).FontSize(11.5).FontWeight(700).
			TextColor(pal.Text).Grow(1).MinWidth(0).Label(locales.SidebarRenameCollection())
		if ed.Changed() {
			a.renameCollection(name)
		}
	})

	a.folderRows(c, pal, "", 0, &act)
	for _, r := range a.requestsIn("") {
		if f := a.requestRow(c, pal, r, 0); f != nil {
			act = f
		}
	}
	if len(a.requests) == 0 && len(coll.Folders) == 0 {
		ui.Row(c).Height(30).Padding(4, 10).Children(func() {
			ui.Text(c, locales.SidebarNoRequests()).FontSize(11.5).TextColor(pal.TextFaint)
		})
	}
	return act
}

// folderRows lists the folders of one level and, open, the requests in
// them. A folder inside a folder is indented once more.
func (a *app) folderRows(c *ui.Context, pal *uitokens.Palette, parent string, depth int, act *func()) {
	if depth > 6 {
		return
	}
	for _, f := range a.folders() {
		if f.ParentID != parent {
			continue
		}
		f := f
		count := len(a.requestsIn(f.ID))
		closed := a.collapsed[f.ID]
		row := ui.Row(c).Height(26).Padding(0, 8, 0, float32(8+depth*12)).Gap(5)
		row.Children(func() {
			chev := ui.ButtonBase(c.Key("fold:"+f.ID)).Size(18, 18).Shrink(0).Radius(5).Center().
				Label(f.Name)
			if chev.Hovered() {
				chev.Background(pal.RowHover)
			}
			chev.Children(func() {
				icon := iconChevron
				if closed {
					icon = iconRight
				}
				ui.Icon(c, icon).Size(10, 10).TextColor(pal.TextFaint)
			})
			if chev.Clicked() {
				a.collapsed[f.ID] = !closed
			}
			ui.Icon(c, iconFolder).Size(11, 11).TextColor(pal.TextFaint)
			name := f.Name
			ed := ui.EditableText(c.Key("foldname:"+f.ID), &name).FontSize(11.5).FontWeight(600).
				TextColor(pal.TextMuted).Grow(1).MinWidth(0).Label(locales.SidebarRenameFolder())
			if ed.Changed() {
				a.renameFolder(f.ID, name)
			}
			if count > 0 {
				ui.Text(c, intText(count)).FontSize(9.5).FontWeight(600).TextColor(pal.TextFaint).
					Shrink(0).Padding(0, 4, 0, 0)
			}
		})
		row.ContextMenu(func(m *ui.Menu) {
			if m.Item(locales.SidebarNewFolder()).Chosen() {
				*act = func() { a.newFolder(f.ID) }
			}
			if m.Item(locales.SidebarToggleFolder()).Chosen() {
				*act = func() { a.collapsed[f.ID] = !closed }
			}
			m.Separator()
			if m.Item(locales.CommonDelete()).Chosen() {
				*act = func() { a.deleteFolder(f.ID) }
			}
		})
		if closed {
			continue
		}
		a.folderRows(c, pal, f.ID, depth+1, act)
		for _, r := range a.requestsIn(f.ID) {
			if fn := a.requestRow(c, pal, r, depth+1); fn != nil {
				*act = fn
			}
		}
	}
}

// folderMenu is the list of folders a request can be moved to, at the level
// the request sits: the top level first, then every folder.
func (a *app) folderMenu(m *ui.Menu, id string) {
	if len(a.folders()) == 0 {
		return
	}
	m.Separator()
	m.Submenu(locales.SidebarMoveToFolder(), func(sub *ui.Menu) {
		if sub.Item(locales.SidebarTopLevel()).Chosen() {
			a.moveRequestToFolder(id, "")
		}
		for _, f := range a.folders() {
			f := f
			if sub.Item(f.Name).Chosen() {
				a.moveRequestToFolder(id, f.ID)
			}
		}
	})
}

// intText is a count as the sidebar writes it.
func intText(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [8]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}

// folderPathOf names where a request sits, for a tooltip: its folder, or
// the collection's top level.
func (a *app) folderPathOf(r model.Request) string {
	if r.FolderID == "" {
		return locales.SidebarTopLevel()
	}
	if f, ok := a.folderByID(r.FolderID); ok {
		return f.Name
	}
	return locales.SidebarTopLevel()
}
