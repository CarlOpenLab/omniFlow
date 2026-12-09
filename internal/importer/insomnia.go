package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/CarlOpenLab/omniflow/internal/model"
)

// An Insomnia export: resources of different kinds, each pointing at its
// parent by id, so the folders are rebuilt from the links.
type (
	insomniaDoc struct {
		Type      string             `json:"_type"`
		Resources []insomniaResource `json:"resources"`
	}
	insomniaResource struct {
		ID       string         `json:"_id"`
		Type     string         `json:"_type"`
		ParentID string         `json:"parentId"`
		Name     string         `json:"name"`
		Method   string         `json:"method"`
		URL      string         `json:"url"`
		Headers  []insomniaPair `json:"headers"`
		Body     *insomniaBody  `json:"body"`
		Auth     *insomniaAuth  `json:"authentication"`
	}
	insomniaPair struct {
		Name     string `json:"name"`
		Value    string `json:"value"`
		Disabled bool   `json:"disabled"`
	}
	insomniaBody struct {
		MimeType string           `json:"mimeType"`
		Text     string           `json:"text"`
		Params   []insomniaBodyKV `json:"params"`
	}
	insomniaBodyKV struct {
		Name     string `json:"name"`
		Value    string `json:"value"`
		Disabled bool   `json:"disabled"`
		Type     string `json:"type"`
		FileName string `json:"fileName"`
	}
	insomniaAuth struct {
		Type     string `json:"type"`
		Token    string `json:"token"`
		Username string `json:"username"`
		Password string `json:"password"`
		Key      string `json:"key"`
		Value    string `json:"value"`
		In       string `json:"in"`
		Prefix   string `json:"prefix"`
	}
)

func parseInsomnia(raw []byte) (Result, error) {
	var doc insomniaDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return Result{}, fmt.Errorf("That Insomnia export cannot be read: %w", err)
	}
	// Folders are named by their whole path, which is what the sidebar
	// shows; a request names its parent, and the workspace is the root.
	folders := map[string]string{}
	out := Result{Format: "Insomnia"}
	for _, res := range doc.Resources {
		switch res.Type {
		case "workspace":
			if out.Name == "" {
				out.Name = res.Name
			}
		case "request_group":
			folders[res.ID] = joinFolder(folders[res.ParentID], res.Name)
		}
	}
	if out.Name == "" {
		out.Name = "Insomnia Collection"
	}

	var top []model.Request
	var requests int
	for _, res := range doc.Resources {
		if res.Type != "request" {
			continue
		}
		requests++
		r := newRequest(res.Name, res.Method, res.URL)
		for _, h := range res.Headers {
			if !h.Disabled {
				addHeader(&r, h.Name, h.Value)
			}
		}
		for _, n := range insomniaBodyOf(&r, res.Body) {
			note(&out.Notes, n)
		}
		insomniaAuthOf(&r, res.Auth, &out.Notes)
		if folder := folders[res.ParentID]; folder != "" {
			groupAt(&out, folder).Requests = append(groupAt(&out, folder).Requests, r)
		} else {
			top = append(top, r)
		}
	}
	if requests == 0 {
		return Result{}, errors.New("That Insomnia export holds no requests")
	}
	if len(top) > 0 {
		out.Groups = append([]Group{{Requests: top}}, out.Groups...)
	}
	return out, nil
}

func insomniaBodyOf(r *model.Request, body *insomniaBody) []string {
	if body == nil {
		return nil
	}
	var notes []string
	for _, kv := range body.Params {
		if kv.Type == "file" || kv.FileName != "" {
			note(&notes, "A file field of "+r.Name+" was skipped: OmniFlow's forms have no file fields")
			break
		}
	}
	switch {
	case strings.Contains(strings.ToLower(body.MimeType), "json"):
		r.BodyKind, r.Body = model.BodyJSON, strings.TrimSpace(body.Text)
	case strings.Contains(strings.ToLower(body.MimeType), "x-www-form-urlencoded"):
		r.BodyKind = model.BodyForm
		for _, kv := range body.Params {
			if !kv.Disabled {
				addForm(r, kv.Name, kv.Value)
			}
		}
	case body.Text != "":
		r.BodyKind, r.Body = model.BodyText, body.Text
	}
	return notes
}

func insomniaAuthOf(r *model.Request, auth *insomniaAuth, notes *[]string) {
	if auth == nil {
		return
	}
	switch auth.Type {
	case "bearer":
		r.AuthType, r.Token = model.AuthBearer, auth.Token
	case "basic":
		r.AuthType, r.User, r.Pass = model.AuthBasic, auth.Username, auth.Password
	case "apikey":
		if auth.Key == "" {
			return
		}
		value := auth.Value
		if auth.Prefix != "" && value != "" {
			value = auth.Prefix + " " + value
		}
		if auth.In == "query" {
			addParam(r, auth.Key, value)
		} else {
			addHeader(r, auth.Key, value)
		}
	case "", "none":
	default:
		note(notes, r.Name+" used "+strings.ToUpper(auth.Type)+" auth, which was not kept")
	}
}
