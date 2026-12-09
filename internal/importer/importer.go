// Package importer reads collections written by other API clients into
// OmniFlow's own: a Postman collection, an Insomnia export, or an OpenAPI
// document becomes requests the composer can send.
package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/CarlOpenLab/omniflow/internal/model"
)

// Group is one folder of the imported collection. The requests of the
// collection's top level keep an empty name, and are shown before the
// folders.
type Group struct {
	Name     string
	Requests []model.Request
}

// Result is what an import read: the collection's name, its requests by
// folder, and a note for every part that could not be kept.
type Result struct {
	Format   string
	Name     string
	Groups   []Group
	Notes    []string
	Variable []model.KV
}

// Requests is every request the import read, in order.
func (r Result) Requests() []model.Request {
	var out []model.Request
	for _, g := range r.Groups {
		out = append(out, g.Requests...)
	}
	return out
}

// Parse reads a collection in any of the formats OmniFlow imports. The
// format is recognised from the document itself, not the file's name.
func Parse(raw []byte) (Result, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return Result{}, errors.New("That file is not a JSON collection")
	}
	switch {
	case hasKey(probe, "info") && strings.Contains(string(probe["info"]), "postman"):
		return parsePostman(raw)
	case hasKey(probe, "resources") && string(probe["_type"]) == `"export"`:
		return parseInsomnia(raw)
	case hasKey(probe, "openapi"):
		return parseOpenAPI(raw, true)
	case hasKey(probe, "swagger"):
		return parseOpenAPI(raw, false)
	}
	if hasKey(probe, "log") {
		return Result{}, errors.New("That is an HTTP Archive: open it in the Inspector instead")
	}
	return Result{}, errors.New("That is not a collection OmniFlow reads: Postman, Insomnia and OpenAPI are")
}

func hasKey(m map[string]json.RawMessage, key string) bool {
	_, ok := m[key]
	return ok
}

// newRequest is a request saved by the import, named and ready to edit.
func newRequest(name, method, rawURL string) model.Request {
	if strings.TrimSpace(name) == "" {
		name = "Untitled Request"
	}
	if strings.TrimSpace(method) == "" {
		method = "GET"
	}
	r := model.NewRequest()
	r.ID = model.NewID("req")
	r.Name = strings.TrimSpace(name)
	r.Method = strings.ToUpper(strings.TrimSpace(method))
	r.URL = strings.TrimSpace(rawURL)
	r.Params = nil
	r.Headers = nil
	r.Form = nil
	r.Saved = true
	r.UpdatedAt = time.Now()
	return r
}

// addHeader appends a header row. A collection that lists the same header
// twice keeps both, as the composer's table would.
func addHeader(r *model.Request, key, value string) {
	if strings.TrimSpace(key) == "" {
		return
	}
	r.Headers = append(r.Headers, model.KV{ID: model.NewID("kv"), Enabled: true, Key: key, Value: value})
}

func addParam(r *model.Request, key, value string) {
	if strings.TrimSpace(key) == "" {
		return
	}
	r.Params = append(r.Params, model.KV{ID: model.NewID("kv"), Enabled: true, Key: key, Value: value})
}

func addForm(r *model.Request, key, value string) {
	if strings.TrimSpace(key) == "" {
		return
	}
	r.Form = append(r.Form, model.KV{ID: model.NewID("kv"), Enabled: true, Key: key, Value: value})
}

// setBody writes a body and the kind it should be sent as, judged from the
// type the collection gave it and from the text itself.
func setBody(r *model.Request, mime, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if strings.Contains(strings.ToLower(mime), "x-www-form-urlencoded") {
		if form, ok := formRows(text); ok {
			r.BodyKind = model.BodyForm
			r.Form = form
			return
		}
		r.BodyKind = model.BodyText
		r.Body = text
		return
	}
	if isJSONBody(mime, text) {
		r.BodyKind = model.BodyJSON
		r.Body = text
		return
	}
	r.BodyKind = model.BodyText
	r.Body = text
}

// isJSONBody reports whether a body should be edited and checked as JSON:
// its type says so, or the text parses as an object or an array.
func isJSONBody(mime, text string) bool {
	if strings.Contains(strings.ToLower(mime), "json") {
		return true
	}
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return false
	}
	var v any
	return json.Unmarshal([]byte(trimmed), &v) == nil
}

// formRows reads an encoded form body into rows, in the order written, when
// reading it back writes the same bytes.
func formRows(text string) ([]model.KV, bool) {
	var rows []model.KV
	var written []string
	for _, part := range strings.Split(strings.TrimSpace(text), "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		uk, err := url.QueryUnescape(k)
		if err != nil {
			return nil, false
		}
		uv, err := url.QueryUnescape(v)
		if err != nil {
			return nil, false
		}
		if url.QueryEscape(uk)+"="+url.QueryEscape(uv) != part {
			return nil, false
		}
		rows = append(rows, model.KV{ID: model.NewID("kv"), Enabled: true, Key: uk, Value: uv})
		written = append(written, part)
	}
	if len(rows) == 0 {
		return nil, false
	}
	return rows, true
}

// note adds a note once, so a document that repeats a limit says so once.
func note(notes *[]string, text string) {
	for _, n := range *notes {
		if n == text {
			return
		}
	}
	*notes = append(*notes, text)
}

// nameOr is the name a document gives itself, and the fallback when it
// gives none.
func nameOr(name, fallback string) string {
	if strings.TrimSpace(name) != "" {
		return strings.TrimSpace(name)
	}
	return fallback
}

// topGroupAt is the group of requests at the collection's top level, which
// the sidebar lists before the folders.
func topGroupAt(out *Result) *Group {
	if len(out.Groups) == 0 || out.Groups[0].Name != "" {
		out.Groups = append([]Group{{}}, out.Groups...)
	}
	return &out.Groups[0]
}

// joinFolder names a nested folder the way the sidebar shows it.
func joinFolder(parent, name string) string {
	name = strings.TrimSpace(name)
	switch {
	case parent == "":
		return name
	case name == "":
		return parent
	}
	return fmt.Sprintf("%s / %s", parent, name)
}
