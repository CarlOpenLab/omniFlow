package main

import (
	"strings"
	"testing"

	"github.com/CarlOpenLab/omniflow/internal/proxy"
)

func TestSavedFiltersKeepWhatTheToolbarShows(t *testing.T) {
	a := newStoredTestApp(t)
	a.flowFilter = "login"
	a.searchBodies = true
	a.domainFilter = "api.example"
	a.statusFilter = "4xx"

	a.saveCurrentFilter()
	if len(a.filters) != 1 {
		t.Fatalf("filters %+v", a.filters)
	}
	f := a.filters[0]
	if f.ID == "" || !strings.Contains(f.Name, "api.example") || !strings.Contains(f.Name, "4XX") {
		t.Errorf("the filter is named %q", f.Name)
	}
	if got := a.store.Data().Filters; len(got) != 1 || got[0].Text != "login" {
		t.Errorf("the filter was not saved: %+v", got)
	}

	// Saving the same narrowing again updates the one filter rather than
	// adding a second.
	a.saveCurrentFilter()
	if len(a.filters) != 1 {
		t.Errorf("saving twice made %d filters", len(a.filters))
	}

	// Another narrowing is another filter, and applying it puts the fields
	// back.
	a.flowFilter, a.searchBodies, a.domainFilter, a.statusFilter = "", false, "other.example", "err"
	a.saveCurrentFilter()
	if len(a.filters) != 2 {
		t.Fatalf("filters %+v", a.filters)
	}
	a.applyFilter(f)
	if a.flowFilter != "login" || !a.searchBodies || a.domainFilter != "api.example" || a.statusFilter != "4xx" {
		t.Errorf("applying left %+v", a.currentFilter())
	}
	if !a.filterApplied(f) {
		t.Error("the applied filter does not read as applied")
	}

	a.removeFilter(f.ID)
	if len(a.filters) != 1 || a.filters[0].Domain != "other.example" {
		t.Errorf("filters after removal %+v", a.filters)
	}
}

func TestAFilterThatNarrowsNothingIsNotSaved(t *testing.T) {
	a := newStoredTestApp(t)
	a.saveCurrentFilter()
	if len(a.filters) != 0 {
		t.Errorf("an empty filter was saved: %+v", a.filters)
	}
}

func TestHighlightsMarkMatchingFlows(t *testing.T) {
	a := newStoredTestApp(t)
	a.addHighlight("API.example")
	if len(a.highlights) != 1 {
		t.Fatalf("highlights %+v", a.highlights)
	}
	// The same pattern in another case is not added twice.
	a.addHighlight("api.EXAMPLE")
	if len(a.highlights) != 1 {
		t.Errorf("the same pattern was added twice: %+v", a.highlights)
	}
	if !a.highlighted(proxy.Flow{Host: "api.example", Path: "/v1/users"}) {
		t.Error("a flow of the highlighted host is not highlighted")
	}
	if !a.highlighted(proxy.Flow{Host: "other.test", Path: "/v1/api.example/callback"}) {
		t.Error("a path holding the pattern is not highlighted")
	}
	if a.highlighted(proxy.Flow{Host: "other.test", Path: "/v1/users"}) {
		t.Error("an unrelated flow is highlighted")
	}
	if got := a.store.Data().Highlights; len(got) != 1 || got[0].Pattern != "API.example" {
		t.Errorf("the highlight was not saved: %+v", got)
	}

	a.clearHighlights()
	if len(a.highlights) != 0 || a.highlighted(proxy.Flow{Host: "api.example"}) {
		t.Error("clearing left a highlight behind")
	}
}
