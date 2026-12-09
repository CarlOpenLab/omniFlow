// Package store keeps OmniFlow's collections, history and preferences in
// one JSON file under the app's user-data directory.
package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/CarlOpenLab/omniflow/internal/model"
)

// Store is the app's saved data, loaded once and written when it changes.
type Store struct {
	mu   sync.Mutex
	path string
	data model.Data
}

// Open loads the file at path, seeding a collection on a fresh install.
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &s.data); err != nil {
			// A corrupt file must not take the app down: keep it beside the
			// new one so it can be looked at, and start fresh.
			_ = os.Rename(path, path+".corrupt")
			s.data = seed()
		}
	case errors.Is(err, os.ErrNotExist):
		s.data = seed()
	default:
		return nil, err
	}
	if s.data.Prefs.ProxyPort == "" {
		s.data.Prefs = model.DefaultPrefs()
	}
	// A file written before collections held one flat list; it becomes the
	// one collection it was, and is not written back in the old shape.
	if s.data.Requests != nil {
		s.data.Collections = model.UpgradeCollections(s.data.Collections, s.data.Requests)
		s.data.Requests = nil
	}
	if s.data.Collections == nil {
		s.data.Collections = model.SeedCollections()
	}
	for i := range s.data.Collections {
		if s.data.Collections[i].Requests == nil {
			s.data.Collections[i].Requests = []model.Request{}
		}
		for j := range s.data.Collections[i].Requests {
			s.data.Collections[i].Requests[j].Normalize()
		}
	}
	if s.data.History == nil {
		s.data.History = []model.HistoryEntry{}
	}
	if s.data.Environments == nil {
		s.data.Environments = []model.Environment{}
	}
	if s.data.Mocks == nil {
		s.data.Mocks = []model.MockRule{}
	}
	if s.data.Rules == nil {
		s.data.Rules = []model.ProxyRule{}
	}
	if s.data.Filters == nil {
		s.data.Filters = []model.SavedFilter{}
	}
	if s.data.Highlights == nil {
		s.data.Highlights = []model.HighlightRule{}
	}
	return s, nil
}

func seed() model.Data {
	return model.Data{
		Prefs:       model.DefaultPrefs(),
		Collections: model.SeedCollections(),
		History:     []model.HistoryEntry{},
	}
}

// Path is the file the store writes.
func (s *Store) Path() string { return s.path }

// Data returns a snapshot of the saved data. The app builds its window from
// its own state and calls Sync to write changes, so the copy is not hot.
func (s *Store) Data() model.Data {
	s.mu.Lock()
	defer s.mu.Unlock()
	return model.Data{
		Prefs:        s.data.Prefs,
		Collections:  cloneCollections(s.data.Collections),
		History:      append([]model.HistoryEntry(nil), s.data.History...),
		Environments: append([]model.Environment(nil), s.data.Environments...),
		Mocks:        append([]model.MockRule(nil), s.data.Mocks...),
		Rules:        append([]model.ProxyRule(nil), s.data.Rules...),
		Filters:      append([]model.SavedFilter(nil), s.data.Filters...),
		Highlights:   append([]model.HighlightRule(nil), s.data.Highlights...),
	}
}

// Prefs returns the saved preferences.
func (s *Store) Prefs() model.Prefs {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.Prefs
}

// SetPrefs replaces the preferences and writes the file.
func (s *Store) SetPrefs(p model.Prefs) error {
	s.mu.Lock()
	s.data.Prefs = p
	s.mu.Unlock()
	return s.write()
}

// SetCollections replaces the saved collections and writes the file.
func (s *Store) SetCollections(cols []model.Collection) error {
	s.mu.Lock()
	s.data.Collections = cloneCollections(cols)
	s.mu.Unlock()
	return s.write()
}

// cloneCollections copies the collections and everything under them, so a
// window that keeps editing its own copy changes nothing here.
func cloneCollections(cols []model.Collection) []model.Collection {
	if cols == nil {
		return []model.Collection{}
	}
	out := make([]model.Collection, len(cols))
	for i, c := range cols {
		out[i] = c.Clone()
	}
	return out
}

// SetHistory replaces the recent list and writes the file.
func (s *Store) SetHistory(entries []model.HistoryEntry) error {
	s.mu.Lock()
	s.data.History = append([]model.HistoryEntry(nil), entries...)
	s.mu.Unlock()
	return s.write()
}

// SetEnvironments replaces the environments and writes the file.
func (s *Store) SetEnvironments(envs []model.Environment) error {
	s.mu.Lock()
	s.data.Environments = make([]model.Environment, len(envs))
	for i, e := range envs {
		s.data.Environments[i] = e.Clone()
	}
	s.mu.Unlock()
	return s.write()
}

// SetMocks replaces the mock rules and writes the file.
func (s *Store) SetMocks(mocks []model.MockRule) error {
	s.mu.Lock()
	s.data.Mocks = append([]model.MockRule(nil), mocks...)
	s.mu.Unlock()
	return s.write()
}

// SetRules replaces the proxy rules and writes the file.
func (s *Store) SetRules(rules []model.ProxyRule) error {
	s.mu.Lock()
	s.data.Rules = append([]model.ProxyRule(nil), rules...)
	s.mu.Unlock()
	return s.write()
}

// SetFilters replaces the saved capture filters and writes the file.
func (s *Store) SetFilters(filters []model.SavedFilter) error {
	s.mu.Lock()
	s.data.Filters = append([]model.SavedFilter(nil), filters...)
	s.mu.Unlock()
	return s.write()
}

// SetHighlights replaces the highlight rules and writes the file.
func (s *Store) SetHighlights(highlights []model.HighlightRule) error {
	s.mu.Lock()
	s.data.Highlights = append([]model.HighlightRule(nil), highlights...)
	s.mu.Unlock()
	return s.write()
}

// write saves all of the data atomically: a crash mid-write leaves the old
// file rather than half a file.
func (s *Store) write() error {
	s.mu.Lock()
	raw, err := json.MarshalIndent(s.data, "", "  ")
	s.mu.Unlock()
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".omniflow-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.path)
}
