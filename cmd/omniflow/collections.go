package main

import (
	"os"
	"strings"

	"github.com/egoist/mygo"

	"github.com/CarlOpenLab/omniflow/internal/importer"
	"github.com/CarlOpenLab/omniflow/internal/model"
	"github.com/CarlOpenLab/omniflow/locales"
)

// collection is the collection on screen, or nil when there is none, which
// the window never shows: an app always has one.
func (a *app) collection() *model.Collection {
	if a.colIdx < 0 || a.colIdx >= len(a.collections) {
		return nil
	}
	return &a.collections[a.colIdx]
}

// collectionTitle is the name a collection goes by. A collection that was
// never named, as the seeded one is not, goes by the app's own word for it
// until someone names it.
func (a *app) collectionTitle(c model.Collection) string {
	if strings.TrimSpace(c.Name) != "" {
		return c.Name
	}
	return locales.SidebarMyCollection()
}

// switchCollection shows another collection: its requests replace the
// sidebar's, and the composer opens its first one.
func (a *app) switchCollection(i int) {
	if i < 0 || i >= len(a.collections) || i == a.colIdx {
		return
	}
	a.stashDraft()
	a.persistRequests()
	a.colIdx = i
	a.requests = a.collections[i].Requests
	// A draft belongs to the request it was written against, and that
	// request is not on screen any more.
	a.drafts = map[string]model.Request{}
	if len(a.requests) > 0 {
		first := a.requests[0].Clone()
		first.Saved = true
		a.open(first, first.ID)
		return
	}
	a.open(model.NewRequest(), "")
}

// newCollection adds an empty collection after the others and shows it.
func (a *app) newCollection() {
	a.stashDraft()
	a.persistRequests()
	a.collections = append(a.collections, model.NewCollection(""))
	a.colIdx = len(a.collections) - 1
	a.requests = []model.Request{}
	a.drafts = map[string]model.Request{}
	a.open(model.NewRequest(), "")
	a.persistRequests()
	a.setNotice(locales.NoticeCollectionCreated())
}

// renameCollection names the collection on screen.
func (a *app) renameCollection(name string) {
	name = strings.TrimSpace(name)
	c := a.collection()
	if c == nil || name == c.Name {
		return
	}
	c.Name = name
	if a.store != nil {
		_ = a.store.SetCollections(a.collections)
	}
}

// deleteCollection takes the collection on screen away, with Undo in the
// notice to put it back with everything it held. The last collection stays:
// the window always shows one.
func (a *app) deleteCollection(i int) {
	if len(a.collections) < 2 || i < 0 || i >= len(a.collections) {
		a.setNotice(locales.NoticeLastCollection())
		return
	}
	a.stashDraft()
	a.persistRequests()
	removed := a.collections[i]
	a.collections = append(a.collections[:i:i], a.collections[i+1:]...)
	if a.colIdx >= len(a.collections) {
		a.colIdx = len(a.collections) - 1
	} else if i < a.colIdx {
		a.colIdx--
	} else if i == a.colIdx {
		a.colIdx = min(i, len(a.collections)-1)
	}
	a.requests = a.collections[a.colIdx].Requests
	a.drafts = map[string]model.Request{}
	if len(a.requests) > 0 {
		first := a.requests[0].Clone()
		first.Saved = true
		a.open(first, first.ID)
	} else {
		a.open(model.NewRequest(), "")
	}
	a.persistRequests()
	a.setUndo(locales.NoticeCollectionDeleted(a.collectionTitle(removed)), func() {
		a.collections = append(a.collections[:i:i], append([]model.Collection{removed}, a.collections[i:]...)...)
		a.switchTo(i)
		if a.store != nil {
			_ = a.store.SetCollections(a.collections)
		}
	})
}

// switchTo shows the collection at i without the draft handling of a switch
// by hand, for an Undo that has already put it back.
func (a *app) switchTo(i int) {
	if i < 0 || i >= len(a.collections) {
		return
	}
	a.colIdx = i
	a.requests = a.collections[i].Requests
	a.drafts = map[string]model.Request{}
	if len(a.requests) > 0 {
		first := a.requests[0].Clone()
		first.Saved = true
		a.open(first, first.ID)
		return
	}
	a.open(model.NewRequest(), "")
}

// folders are the folders of the collection on screen, in the order they
// were made.
func (a *app) folders() []model.Folder {
	if c := a.collection(); c != nil {
		return c.Folders
	}
	return nil
}

// folderByID finds a folder of the collection on screen.
func (a *app) folderByID(id string) (model.Folder, bool) {
	for _, f := range a.folders() {
		if f.ID == id {
			return f, true
		}
	}
	return model.Folder{}, false
}

// newFolder adds a folder to the collection on screen, under parent, and
// starts naming it.
func (a *app) newFolder(parent string) {
	c := a.collection()
	if c == nil {
		return
	}
	f := model.Folder{ID: model.NewID("fld"), Name: locales.SidebarNewFolderName(), ParentID: parent}
	c.Folders = append(c.Folders, f)
	if a.collapsed == nil {
		a.collapsed = map[string]bool{}
	}
	a.collapsed[f.ID] = false
	a.persistRequests()
	a.setNotice(locales.NoticeFolderCreated(f.Name))
}

// renameFolder names a folder of the collection on screen.
func (a *app) renameFolder(id, name string) {
	name = strings.TrimSpace(name)
	c := a.collection()
	if c == nil || name == "" {
		return
	}
	for i := range c.Folders {
		if c.Folders[i].ID != id {
			continue
		}
		if c.Folders[i].Name == name {
			return
		}
		c.Folders[i].Name = name
		a.persistRequests()
		return
	}
}

// deleteFolder takes a folder away. The requests it held move up to where
// it was, and its own folders take its place, so nothing is lost with it.
func (a *app) deleteFolder(id string) {
	c := a.collection()
	folder, ok := a.folderByID(id)
	if c == nil || !ok {
		return
	}
	before := c.Clone()
	for i := range c.Folders {
		if c.Folders[i].ParentID == id {
			c.Folders[i].ParentID = folder.ParentID
		}
	}
	for i := range a.requests {
		if a.requests[i].FolderID == id {
			a.requests[i].FolderID = folder.ParentID
			if a.req.ID == a.requests[i].ID {
				a.req.FolderID = folder.ParentID
			}
		}
	}
	kept := make([]model.Folder, 0, len(c.Folders)-1)
	for _, f := range c.Folders {
		if f.ID != id {
			kept = append(kept, f)
		}
	}
	c.Folders = kept
	a.persistRequests()
	a.setUndo(locales.NoticeFolderDeleted(folder.Name), func() {
		*a.collection() = before
		a.requests = a.collection().Requests
		a.persistRequests()
	})
}

// moveRequestToFolder puts a request in a folder, "" for the top level of
// its collection.
func (a *app) moveRequestToFolder(id, folderID string) {
	for i := range a.requests {
		if a.requests[i].ID != id {
			continue
		}
		a.requests[i].FolderID = folderID
		if a.req.ID == id {
			a.req.FolderID = folderID
		}
		a.persistRequests()
		return
	}
}

// requestsIn lists the requests of the collection on screen that sit
// directly in a folder, "" for the top level.
func (a *app) requestsIn(folderID string) []model.Request {
	var out []model.Request
	for _, r := range a.requests {
		if r.FolderID == folderID {
			out = append(out, r)
		}
	}
	return out
}

// importCollection adds what an importer read as a new collection and shows
// it. Variable the file declared become an environment, so {{host}} and the
// like are filled in at once.
func (a *app) importCollection(res importer.Result) {
	a.stashDraft()
	a.persistRequests()

	c := model.NewCollection(res.Name)
	folderIDs := make(map[string]string, len(res.Groups))
	for _, g := range res.Groups {
		if strings.TrimSpace(g.Name) == "" {
			continue
		}
		id := model.NewID("fld")
		folderIDs[g.Name] = id
		c.Folders = append(c.Folders, model.Folder{ID: id, Name: g.Name})
	}
	requests := 0
	for _, g := range res.Groups {
		for _, r := range g.Requests {
			r.FolderID = folderIDs[g.Name]
			c.Requests = append(c.Requests, r)
			requests++
		}
	}
	a.collections = append(a.collections, c)
	a.colIdx = len(a.collections) - 1
	a.requests = c.Requests
	a.drafts = map[string]model.Request{}
	if len(a.requests) > 0 {
		first := a.requests[0].Clone()
		first.Saved = true
		a.open(first, first.ID)
	}

	if len(res.Variable) > 0 {
		name := locales.NoticeImportedEnvName(a.collectionTitle(c))
		env := model.Environment{ID: model.NewID("env"), Name: name, Vars: append([]model.KV(nil), res.Variable...)}
		a.envs = append(a.envs, env)
		if a.store != nil {
			_ = a.store.SetEnvironments(a.envs)
		}
	}
	a.persistRequests()
	a.setNotice(locales.NoticeImported(res.Format, requests, len(res.Notes)))
}

// importFromFile asks for a collection file and imports it. The dialog
// blocks until it is answered, as the export dialog does.
func (a *app) importFromFile() {
	path, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: a.win,
		Title:  locales.ImportDialogTitle(),
		Filters: []mygo.FileFilter{
			{Name: locales.ImportDialogCollections(), Extensions: []string{"json", "yaml", "yml", "har", "txt"}},
			{Name: locales.ImportDialogAllFiles(), Extensions: []string{"*"}},
		},
	})
	if err != nil || len(path) == 0 {
		return
	}
	raw, err := os.ReadFile(path[0])
	if err != nil {
		a.setNotice(locales.NoticeImportFailed(err.Error()))
		return
	}
	res, err := importer.Parse(raw)
	if err != nil {
		a.setNotice(locales.NoticeImportFailed(err.Error()))
		return
	}
	a.importCollection(res)
}

// importFromPath imports a collection from a path without a dialog, for a
// test or a dropped file.
func (a *app) importFromPath(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	res, err := importer.Parse(raw)
	if err != nil {
		return err
	}
	a.importCollection(res)
	return nil
}
