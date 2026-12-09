package main

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/CarlOpenLab/omniflow/internal/model"
	"github.com/CarlOpenLab/omniflow/internal/proxy"
	"github.com/CarlOpenLab/omniflow/internal/uitokens"
	"github.com/CarlOpenLab/omniflow/locales"
)

// filterMenu is the toolbar's list of saved filters and highlights: the
// filter on screen can be kept by name, and a host can be marked so its
// traffic stands out of the rest.
func (a *app) filterMenu(c *ui.Context, pal *uitokens.Palette) {
	var act func()
	iconButton(c, pal, iconFilter, locales.InspectorSavedFilters(), 28).Menu(func(m *ui.Menu) {
		if m.Item(locales.InspectorSaveFilter()).Disabled(a.currentFilter().Empty()).Chosen() {
			act = a.saveCurrentFilter
		}
		if len(a.filters) > 0 {
			m.Separator()
		}
		for _, f := range a.filters {
			f := f
			if m.Item(f.Name).Checked(a.filterApplied(f)).Chosen() {
				act = func() { a.applyFilter(f) }
			}
		}
		if len(a.filters) > 0 {
			m.Submenu(locales.InspectorRemoveFilter(), func(sub *ui.Menu) {
				for _, f := range a.filters {
					id := f.ID
					if sub.Item(f.Name).Chosen() {
						act = func() { a.removeFilter(id) }
					}
				}
			})
		}
		m.Separator()
		if f := a.selectedFlow(); f != nil {
			host := f.Host
			if m.Item(locales.InspectorHighlightHost(host)).Chosen() {
				act = func() { a.addHighlight(host) }
			}
		}
		if len(a.highlights) > 0 {
			if m.Item(locales.InspectorClearHighlights()).Chosen() {
				act = a.clearHighlights
			}
		}
	})
	if act != nil {
		act()
	}
}

// currentFilter is the filter the toolbar holds now.
func (a *app) currentFilter() model.SavedFilter {
	return model.SavedFilter{
		Text:   a.flowFilter,
		Bodies: a.searchBodies,
		Domain: a.domainFilter,
		Status: a.statusFilter,
	}
}

// filterApplied reports whether a saved filter is the one on screen.
func (a *app) filterApplied(f model.SavedFilter) bool {
	return sameFilter(f, a.currentFilter())
}

// sameFilter compares what a filter narrows, not its name or id.
func sameFilter(a, b model.SavedFilter) bool {
	return a.Text == b.Text && a.Bodies == b.Bodies && a.Domain == b.Domain && a.Status == b.Status
}

// applyFilter puts a saved filter back in the toolbar's fields.
func (a *app) applyFilter(f model.SavedFilter) {
	a.flowFilter, a.searchBodies = f.Text, f.Bodies
	a.domainFilter, a.statusFilter = f.Domain, f.Status
	a.flowRev++
	a.setNotice(locales.NoticeFilterApplied(f.Name))
}

// saveCurrentFilter keeps the filter on screen under a name, replacing the
// saved one it already is, so saving twice updates rather than doubles it.
func (a *app) saveCurrentFilter() {
	f := a.currentFilter()
	if f.Empty() {
		a.setNotice(locales.NoticeFilterNeedsSomething())
		return
	}
	f.Name = a.filterLabel(f)
	for i := range a.filters {
		if !sameFilter(a.filters[i], f) {
			continue
		}
		a.filters[i].Name = f.Name
		a.persistFilters()
		a.setNotice(locales.NoticeFilterSaved(f.Name))
		return
	}
	f.ID = model.NewID("filter")
	a.filters = append([]model.SavedFilter{f}, a.filters...)
	a.persistFilters()
	a.setNotice(locales.NoticeFilterSaved(f.Name))
}

// filterLabel names a filter by what it narrows, so the list reads as the
// traffic it shows.
func (a *app) filterLabel(f model.SavedFilter) string {
	var parts []string
	if f.Domain != "" {
		parts = append(parts, f.Domain)
	}
	if f.Status != "" {
		parts = append(parts, statusFilterHead(f.Status))
	}
	if f.Text != "" {
		parts = append(parts, "“"+shortText(f.Text, 28)+"”")
	}
	if len(parts) == 0 {
		return locales.InspectorFilterEverything()
	}
	if f.Bodies {
		parts = append(parts, locales.InspectorSearchBodies())
	}
	return strings.Join(parts, " · ")
}

func (a *app) removeFilter(id string) {
	for i := range a.filters {
		if a.filters[i].ID != id {
			continue
		}
		name := a.filters[i].Name
		a.filters = append(a.filters[:i], a.filters[i+1:]...)
		a.persistFilters()
		a.setNotice(locales.NoticeFilterRemoved(name))
		return
	}
}

func (a *app) persistFilters() {
	if a.store != nil {
		_ = a.store.SetFilters(a.filters)
	}
}

// addHighlight marks a pattern, so the rows of the capture that hold it in
// their host or path are tinted.
func (a *app) addHighlight(pattern string) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return
	}
	for _, h := range a.highlights {
		if strings.EqualFold(h.Pattern, pattern) {
			a.setNotice(locales.NoticeHighlightExists(pattern))
			return
		}
	}
	a.highlights = append([]model.HighlightRule{{
		ID: model.NewID("hl"), Pattern: pattern, Enabled: true,
	}}, a.highlights...)
	a.persistHighlights()
	a.setNotice(locales.NoticeHighlightAdded(pattern))
}

// clearHighlights takes every highlight rule away.
func (a *app) clearHighlights() {
	if len(a.highlights) == 0 {
		return
	}
	a.highlights = nil
	a.persistHighlights()
	a.setNotice(locales.NoticeHighlightsCleared())
}

func (a *app) persistHighlights() {
	if a.store != nil {
		_ = a.store.SetHighlights(a.highlights)
	}
}

// highlighted reports whether a flow matches a highlight rule: its host or
// its path holds the pattern, in either case.
func (a *app) highlighted(f proxy.Flow) bool {
	for _, h := range a.highlights {
		if !h.Enabled || h.Pattern == "" {
			continue
		}
		if strings.Contains(strings.ToLower(f.Host), strings.ToLower(h.Pattern)) ||
			strings.Contains(strings.ToLower(f.Path), strings.ToLower(h.Pattern)) {
			return true
		}
	}
	return false
}
