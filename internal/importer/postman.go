package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/CarlOpenLab/omniflow/internal/model"
)

// The Postman collection format, as far as OmniFlow reads it: folders of
// requests, each with a URL, headers, a body and auth.
type (
	postmanDoc struct {
		Info struct {
			Name   string `json:"name"`
			Schema string `json:"schema"`
		} `json:"info"`
		Item     []postmanItem `json:"item"`
		Variable []postmanPair `json:"variable"`
		Auth     *postmanAuth  `json:"auth"`
	}
	postmanItem struct {
		Name    string          `json:"name"`
		Item    []postmanItem   `json:"item"`
		Request *postmanRequest `json:"request"`
	}
	postmanRequest struct {
		Method string          `json:"method"`
		URL    json.RawMessage `json:"url"`
		Header []postmanPair   `json:"header"`
		Body   *postmanBody    `json:"body"`
		Auth   *postmanAuth    `json:"auth"`
	}
	postmanBody struct {
		Mode       string         `json:"mode"`
		Raw        string         `json:"raw"`
		URLEncoded []postmanPair  `json:"urlencoded"`
		FormData   []postmanPair  `json:"formdata"`
		GraphQL    *postmanGraphQ `json:"graphql"`
		File       *struct {
			Src string `json:"src"`
		} `json:"file"`
		Options struct {
			Raw struct {
				Language string `json:"language"`
			} `json:"raw"`
		} `json:"options"`
	}
	postmanGraphQ struct {
		Query     string `json:"query"`
		Variables string `json:"variables"`
	}
	postmanAuth struct {
		Type   string        `json:"type"`
		Bearer []postmanPair `json:"bearer"`
		Basic  []postmanPair `json:"basic"`
		APIKey []postmanPair `json:"apikey"`
	}
	postmanPair struct {
		Key      string `json:"key"`
		Value    string `json:"value"`
		Name     string `json:"name"`
		Src      any    `json:"src"`
		Type     string `json:"type"`
		Disabled bool   `json:"disabled"`
	}
	// postmanURL is the object form of a URL, which the raw form stands in
	// for when the collection has one.
	postmanURL struct {
		Raw      string        `json:"raw"`
		Protocol string        `json:"protocol"`
		Host     []string      `json:"host"`
		Path     []string      `json:"path"`
		Port     string        `json:"port"`
		Query    []postmanPair `json:"query"`
	}
)

func parsePostman(raw []byte) (Result, error) {
	var doc postmanDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return Result{}, fmt.Errorf("That Postman collection cannot be read: %w", err)
	}
	if len(doc.Item) == 0 {
		return Result{}, errors.New("That Postman collection holds no requests")
	}
	out := Result{Format: "Postman", Name: nameOr(doc.Info.Name, "Postman Collection")}
	for _, v := range doc.Variable {
		if strings.TrimSpace(v.Key) != "" {
			out.Variable = append(out.Variable, model.KV{ID: model.NewID("kv"), Enabled: !v.Disabled, Key: v.Key, Value: v.Value})
		}
	}
	// Requests and folders of one folder come out in the order the
	// collection holds them; the top level is the first group.
	walkPostman(doc.Item, "", doc.Auth, &out, &out.Notes)
	return out, nil
}

// walkPostman reads one level of items: requests become rows, folders
// become groups, and a folder inside a folder is named by both.
func walkPostman(items []postmanItem, folder string, inherited *postmanAuth, out *Result, notes *[]string) {
	for _, item := range items {
		if item.Request != nil {
			r, why := postmanRequestOf(item, inherited)
			for _, n := range why {
				note(notes, n)
			}
			if folder == "" {
				topGroupAt(out).Requests = append(topGroupAt(out).Requests, r)
			} else {
				groupAt(out, folder).Requests = append(groupAt(out, folder).Requests, r)
			}
			continue
		}
		if len(item.Item) == 0 {
			continue
		}
		walkPostman(item.Item, joinFolder(folder, item.Name), inherited, out, notes)
	}
}

// groupAt finds or adds the group named name.
func groupAt(out *Result, name string) *Group {
	for i := range out.Groups {
		if out.Groups[i].Name == name {
			return &out.Groups[i]
		}
	}
	out.Groups = append(out.Groups, Group{Name: name})
	return &out.Groups[len(out.Groups)-1]
}

func postmanRequestOf(item postmanItem, inherited *postmanAuth) (model.Request, []string) {
	req := item.Request
	r := newRequest(item.Name, req.Method, postmanURLOf(req.URL))
	var notes []string

	for _, h := range req.Header {
		if h.Disabled {
			continue
		}
		addHeader(&r, h.Key, h.Value)
	}
	if req.Body != nil {
		notes = append(notes, postmanBodyOf(&r, req.Body, item.Name)...)
	}
	auth := req.Auth
	if auth == nil {
		auth = inherited
	}
	notes = append(notes, postmanAuthOf(&r, auth)...)
	return r, notes
}

// postmanURLOf is the URL a request targets: the raw one when the collection
// has it, and otherwise the parts put back together.
func postmanURLOf(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var u postmanURL
	if err := json.Unmarshal(raw, &u); err != nil {
		return ""
	}
	protocol := u.Protocol
	if protocol == "" {
		protocol = "https"
	}
	host := strings.Join(u.Host, ".")
	if host == "" {
		return u.Raw
	}
	raw2 := protocol + "://" + host
	if u.Port != "" {
		raw2 += ":" + u.Port
	}
	for _, part := range u.Path {
		raw2 += "/" + part
	}
	var query []string
	for _, q := range u.Query {
		if q.Disabled {
			continue
		}
		query = append(query, q.Key+"="+q.Value)
	}
	if len(query) > 0 {
		raw2 += "?" + strings.Join(query, "&")
	}
	return raw2
}

// postmanBodyOf writes a body in the kind the collection says it is. What
// has no equivalent is named in a note rather than sent as something else.
func postmanBodyOf(r *model.Request, body *postmanBody, name string) []string {
	var notes []string
	switch body.Mode {
	case "raw":
		mime := "text/plain"
		switch strings.ToLower(body.Options.Raw.Language) {
		case "json":
			mime = "application/json"
		case "xml":
			mime = "application/xml"
		case "html":
			mime = "text/html"
		}
		setBody(r, mime, body.Raw)
		if strings.Contains(mime, "json") {
			// A raw body the collection marked as JSON keeps that kind even
			// when it is empty or not strictly valid yet.
			r.BodyKind, r.Body = model.BodyJSON, strings.TrimSpace(body.Raw)
		}
	case "urlencoded":
		r.BodyKind = model.BodyForm
		for _, kv := range body.URLEncoded {
			if !kv.Disabled {
				addForm(r, kv.Key, kv.Value)
			}
		}
	case "formdata":
		// OmniFlow sends forms URL-encoded, so text fields keep their names
		// and values; a file field has no equivalent and is skipped.
		r.BodyKind = model.BodyForm
		for _, kv := range body.FormData {
			if kv.Type == "file" || kv.Src != nil {
				note(&notes, "A file field of "+name+" was skipped: OmniFlow's forms have no file fields")
				continue
			}
			if !kv.Disabled {
				addForm(r, kv.Key, kv.Value)
			}
		}
	case "graphql":
		if body.GraphQL != nil {
			payload := map[string]any{"query": body.GraphQL.Query}
			if v := strings.TrimSpace(body.GraphQL.Variables); v != "" {
				var vars any
				if json.Unmarshal([]byte(v), &vars) == nil {
					payload["variables"] = vars
				}
			}
			encoded, _ := json.MarshalIndent(payload, "", "  ")
			r.BodyKind, r.Body = model.BodyJSON, string(encoded)
			note(&notes, name+" was a GraphQL body: it was kept as the JSON it sends")
		}
	case "file":
		note(&notes, name+" uploaded a file, which OmniFlow's composer did not keep")
	}
	return notes
}

// postmanAuthOf fills the Auth tab. The schemes the composer has are kept;
// the others are named in a note and their headers left as written.
func postmanAuthOf(r *model.Request, auth *postmanAuth) []string {
	if auth == nil {
		return nil
	}
	var notes []string
	switch auth.Type {
	case "bearer":
		r.AuthType = model.AuthBearer
		r.Token = pairValue(auth.Bearer, "token")
		for _, h := range r.Headers {
			if strings.EqualFold(h.Key, "Authorization") && r.Token == "" {
				r.Token = strings.TrimPrefix(h.Value, "Bearer ")
			}
		}
	case "basic":
		r.AuthType = model.AuthBasic
		r.User = pairValue(auth.Basic, "username")
		r.Pass = pairValue(auth.Basic, "password")
	case "apikey":
		key, value, in := pairValue(auth.APIKey, "key"), pairValue(auth.APIKey, "value"), pairValue(auth.APIKey, "in")
		if key == "" {
			return nil
		}
		if in == "query" {
			addParam(r, key, value)
		} else {
			addHeader(r, key, value)
		}
		note(&notes, "An API key of "+r.Name+" was kept as a header or query row")
	case "", "noauth":
	case "oauth2", "digest", "ntlm", "awsv4", "hawk", "edgegrid", "jwt":
		note(&notes, r.Name+" used "+strings.ToUpper(auth.Type)+" auth, which was not kept")
	}
	return notes
}

func pairValue(pairs []postmanPair, key string) string {
	key = strings.ToLower(key)
	for _, p := range pairs {
		name := strings.ToLower(p.Key)
		if name == "" {
			name = strings.ToLower(p.Name)
		}
		if name == key {
			return p.Value
		}
	}
	return ""
}
