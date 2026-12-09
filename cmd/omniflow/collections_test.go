package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/CarlOpenLab/omniflow/internal/model"
	"github.com/CarlOpenLab/omniflow/internal/proxy"
)

// writeTemp writes a fixture file and returns its path.
func writeTemp(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

const importedPostman = `{
  "info": {"name": "Shop", "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
  "variable": [{"key": "host", "value": "https://shop.test"}],
  "item": [
    {"name": "Ping", "request": {"method": "GET", "url": "{{host}}/ping"}},
    {"name": "Items", "item": [
      {"name": "Create", "request": {"method": "POST", "url": "{{host}}/v1/items"}}
    ]}
  ]
}`

func TestImportCollectionAddsItToTheSidebar(t *testing.T) {
	a := newStoredTestApp(t)
	before := len(a.collections)
	path := writeTemp(t, "shop.json", importedPostman)

	if err := a.importFromPath(path); err != nil {
		t.Fatalf("import: %v", err)
	}
	if got := len(a.collections); got != before+1 {
		t.Fatalf("collections = %d, want %d", got, before+1)
	}
	c := a.collection()
	if c.Name != "Shop" {
		t.Errorf("collection name %q", c.Name)
	}
	if a.colIdx != len(a.collections)-1 {
		t.Errorf("the imported collection is not the one shown: %d of %d", a.colIdx, len(a.collections))
	}
	if len(c.Requests) != 2 {
		t.Fatalf("requests %+v", c.Requests)
	}
	if len(c.Folders) != 1 || c.Folders[0].Name != "Items" {
		t.Fatalf("folders %+v", c.Folders)
	}
	if c.Requests[1].FolderID != c.Folders[0].ID {
		t.Errorf("the folder's request does not name it: %+v", c.Requests[1])
	}
	// The top-level request stays at the top level.
	if c.Requests[0].FolderID != "" {
		t.Errorf("a top-level request was folded: %q", c.Requests[0].FolderID)
	}
	if len(a.envs) != 1 || a.envs[0].Vars[0].Key != "host" {
		t.Errorf("the collection's variables did not become an environment: %+v", a.envs)
	}
	if a.savedSel != c.Requests[0].ID {
		t.Errorf("the imported first request is not open: %q", a.savedSel)
	}
}

func TestSwitchCollectionShowsItsFirstRequest(t *testing.T) {
	a := newStoredTestApp(t)
	a.collections = append(a.collections, model.NewCollection("Second"))
	a.collections[1].Requests = []model.Request{{
		ID: "req_second", Name: "Second one", Method: "GET", URL: "https://second.test", Saved: true,
	}}
	a.switchCollection(1)
	if a.colIdx != 1 || len(a.requests) != 1 {
		t.Fatalf("colIdx %d requests %d", a.colIdx, len(a.requests))
	}
	if a.savedSel != "req_second" || a.req.Name != "Second one" {
		t.Errorf("composer holds %q (%q)", a.req.Name, a.savedSel)
	}
	// Switching back brings the first collection's requests.
	a.switchCollection(0)
	if a.colIdx != 0 || a.savedSel != a.requests[0].ID {
		t.Errorf("switching back left colIdx %d saved %q", a.colIdx, a.savedSel)
	}
}

func TestFoldersHoldAndReleaseRequests(t *testing.T) {
	a := newStoredTestApp(t)
	a.newFolder("")
	folders := a.folders()
	if len(folders) != 1 {
		t.Fatalf("folders %+v", folders)
	}
	folder := folders[0]
	id := a.requests[0].ID
	a.moveRequestToFolder(id, folder.ID)
	if got := a.requestsIn(folder.ID); len(got) != 1 || got[0].ID != id {
		t.Fatalf("requests in the folder %+v", got)
	}
	if got := a.requestsIn(""); len(got) != len(a.requests)-1 {
		t.Errorf("the top level holds %d of %d", len(got), len(a.requests))
	}

	// Deleting the folder keeps its request, at the top level.
	a.deleteFolder(folder.ID)
	if len(a.folders()) != 0 {
		t.Fatalf("the folder was not removed: %+v", a.folders())
	}
	if got := a.folderOf(id); got != "" {
		t.Errorf("the request still names a folder: %q", got)
	}
	// Undo puts the folder and the request's place in it back.
	a.runUndo()
	if len(a.folders()) != 1 || a.folderOf(id) != folder.ID {
		t.Errorf("undo did not restore the folder: %+v", a.folders())
	}
}

// folderOf is where a request sits, by id.
func (a *app) folderOf(id string) string {
	for _, r := range a.requests {
		if r.ID == id {
			return r.FolderID
		}
	}
	return ""
}

func TestImportHARAddsFlowsWithFreshIDs(t *testing.T) {
	a := newStoredTestApp(t)
	a.flows = []proxy.Flow{{ID: 7, Method: "GET", Host: "old.test", URL: "https://old.test/"}}
	path := writeTemp(t, "capture.har", `{"log": {"version": "1.2", "entries": [
	  {"startedDateTime": "2024-01-02T03:04:05Z", "time": 10,
	   "request": {"method": "GET", "url": "https://new.test/a", "headers": []},
	   "response": {"status": 200, "statusText": "OK", "headers": [], "content": {"size": 2, "mimeType": "text/plain", "text": "hi"}}}
	]}}`)

	if err := a.importHARPath(path); err != nil {
		t.Fatalf("import HAR: %v", err)
	}
	if len(a.flows) != 2 {
		t.Fatalf("flows = %d", len(a.flows))
	}
	if a.flows[0].ID != 8 {
		t.Errorf("the imported flow took id %d, want 8", a.flows[0].ID)
	}
	if a.flows[0].Host != "new.test" || a.flows[0].Status != 200 {
		t.Errorf("imported flow %+v", a.flows[0])
	}
	if a.flowSelID != 8 {
		t.Errorf("the imported flow is not selected: %d", a.flowSelID)
	}
}

func TestDiffTabShowsWhatChanged(t *testing.T) {
	a := newStoredTestApp(t)
	base := proxy.Flow{
		ID: 1, Method: "GET", Host: "api.test", Path: "/v1/users", URL: "https://api.test/v1/users",
		Status: 200, StatusText: "OK",
		RespHeaders: []proxy.HeaderPair{{Key: "Content-Type", Value: "application/json"}},
		RespBody:    []byte("{\n  \"page\": 1\n}"),
	}
	other := base
	other.ID, other.Status, other.StatusText = 2, 404, "Not Found"
	other.RespHeaders = []proxy.HeaderPair{{Key: "Content-Type", Value: "application/json"}, {Key: "X-Trace", Value: "abc"}}
	other.RespBody = []byte("{\n  \"page\": 2\n}")
	a.flows = []proxy.Flow{base, other}
	a.flowSelID = 2
	a.compareID = 1
	a.detailTab = 2
	a.mode = modeInspector
	tt := newTester(t, a)
	if !tt.HasText("- ") || !tt.HasText("+ ") {
		t.Errorf("the diff shows no added or removed line: %q", tt.Texts())
	}
	for _, want := range []string{"X-Trace: abc", "404 Not Found", "page"} {
		if !tt.HasText(want) {
			t.Errorf("the diff is missing %q: %q", want, tt.Texts())
		}
	}
}

// The sidebar draws collections, folders and the requests in them, however
// they are nested and however many are folded shut.
func TestSidebarDrawsCollectionsAndFolders(t *testing.T) {
	a := newTestApp(t)
	a.newFolder("")
	outer := a.folders()[0]
	a.moveRequestToFolder(a.requests[0].ID, outer.ID)
	a.newFolder(outer.ID)
	inner := a.folders()[1]
	a.moveRequestToFolder(a.requests[1].ID, inner.ID)
	a.collapsed[outer.ID] = true

	tt := newTester(t, a)
	tt.Frame()
	if !tt.HasText("COLLECTIONS") || !tt.HasText("My Collection") || !tt.HasText("New Folder") {
		t.Fatalf("the sidebar is missing its collection or folders: %q", tt.Texts())
	}
	// The folded folder hides its own requests and the folder inside it.
	if tt.HasText("HTTPBin — Echo JSON") {
		t.Error("a folded folder still shows the request in it")
	}

	a.collapsed[outer.ID] = false
	tt.Frame()
	if !tt.HasText("HTTPBin — Echo JSON") {
		t.Error("opening the folder did not show its request")
	}
}
