package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/CarlOpenLab/omniflow/internal/model"
)

// An OpenAPI document, or a Swagger 2 one: every path and method is a
// request, the server is the base of its URL, and the schema of a body is
// filled in with a sample so the request sends something real.
type (
	oaDoc struct {
		OpenAPI string `json:"openapi"`
		Swagger string `json:"swagger"`
		Info    struct {
			Title   string `json:"title"`
			Version string `json:"version"`
		} `json:"info"`
		Servers []struct {
			URL       string `json:"url"`
			Variables map[string]struct {
				Default string `json:"default"`
			} `json:"variables"`
		} `json:"servers"`
		Host       string                                `json:"host"`
		BasePath   string                                `json:"basePath"`
		Schemes    []string                              `json:"schemes"`
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
		Definitions map[string]json.RawMessage `json:"definitions"`
	}
	oaOperation struct {
		OperationID string    `json:"operationId"`
		Summary     string    `json:"summary"`
		Tags        []string  `json:"tags"`
		Parameters  []oaParam `json:"parameters"`
		RequestBody *oaBody   `json:"requestBody"`
	}
	oaParam struct {
		Name    string          `json:"name"`
		In      string          `json:"in"`
		Schema  json.RawMessage `json:"schema"`
		Example any             `json:"example"`
	}
	oaBody struct {
		Content map[string]oaMedia `json:"content"`
		// Swagger 2 writes the body as one parameter instead.
		Schema json.RawMessage `json:"schema"`
	}
	oaMedia struct {
		Schema   json.RawMessage `json:"schema"`
		Example  any             `json:"example"`
		Examples map[string]struct {
			Value any `json:"value"`
		} `json:"examples"`
	}
)

// oaMethods are the keys of a path item that describe an operation, in the
// order the import lists them.
var oaMethods = []string{"get", "post", "put", "patch", "delete", "head", "options"}

func parseOpenAPI(raw []byte, v3 bool) (Result, error) {
	var doc oaDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return Result{}, fmt.Errorf("That OpenAPI document cannot be read: %w", err)
	}
	version := doc.OpenAPI
	if version == "" {
		version = "Swagger " + doc.Swagger
	}
	out := Result{Format: "OpenAPI " + version, Name: nameOr(doc.Info.Title, "OpenAPI")}
	base := oaBaseURL(&doc, v3)
	root := doc.Components.Schemas
	if len(root) == 0 {
		root = doc.Definitions
	}
	if len(doc.Paths) == 0 {
		return Result{}, errors.New("That OpenAPI document holds no paths")
	}
	// Sorted so that importing the same document twice gives the same
	// collection, whatever order the JSON was written in.
	paths := make([]string, 0, len(doc.Paths))
	for p := range doc.Paths {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, path := range paths {
		item := doc.Paths[path]
		shared := oaParamsOf(item)
		for _, method := range oaMethods {
			opRaw, ok := item[method]
			if !ok {
				continue
			}
			var op oaOperation
			if err := json.Unmarshal(opRaw, &op); err != nil {
				continue
			}
			r := oaRequestOf(base, path, method, op, shared, root, &out.Notes)
			folder := ""
			if len(op.Tags) > 0 {
				folder = strings.TrimSpace(op.Tags[0])
			}
			if folder == "" {
				topGroupAt(&out).Requests = append(topGroupAt(&out).Requests, r)
				continue
			}
			groupAt(&out, folder).Requests = append(groupAt(&out, folder).Requests, r)
		}
	}
	if len(out.Requests()) == 0 {
		return Result{}, errors.New("That OpenAPI document holds no operations")
	}
	return out, nil
}

// oaParamsOf reads the parameters a path item shares with every operation
// on it, which Swagger 2 often writes there.
func oaParamsOf(item map[string]json.RawMessage) []oaParam {
	raw, ok := item["parameters"]
	if !ok {
		return nil
	}
	var params []oaParam
	if json.Unmarshal(raw, &params) != nil {
		return nil
	}
	return params
}

// oaBaseURL is where the document's server lives: the first server of
// OpenAPI 3 with its variables filled in, or host and basePath of Swagger 2.
func oaBaseURL(doc *oaDoc, v3 bool) string {
	if v3 {
		if len(doc.Servers) == 0 {
			return ""
		}
		base := doc.Servers[0].URL
		for name, variable := range doc.Servers[0].Variables {
			base = strings.ReplaceAll(base, "{"+name+"}", variable.Default)
		}
		return strings.TrimSuffix(base, "/")
	}
	if doc.Host == "" {
		return strings.TrimSuffix(doc.BasePath, "/")
	}
	scheme := "https"
	if len(doc.Schemes) > 0 {
		scheme = doc.Schemes[0]
	}
	return scheme + "://" + doc.Host + strings.TrimSuffix(doc.BasePath, "/")
}

func oaRequestOf(base, path, method string, op oaOperation, shared []oaParam, root map[string]json.RawMessage, notes *[]string) model.Request {
	name := op.OperationID
	if strings.TrimSpace(name) == "" {
		name = op.Summary
	}
	if strings.TrimSpace(name) == "" {
		name = strings.ToUpper(method) + " " + path
	}
	// A path parameter is written as a variable, so an environment can fill
	// it in: {id} becomes {{id}} and is left for the person to set.
	rawURL := base + strings.TrimSuffix(path, "/")
	for _, p := range append(append([]oaParam(nil), shared...), op.Parameters...) {
		if p.In != "path" || p.Name == "" {
			continue
		}
		rawURL = strings.ReplaceAll(rawURL, "{"+p.Name+"}", "{{"+p.Name+"}}")
	}
	r := newRequest(name, method, rawURL)

	params := append(append([]oaParam(nil), shared...), op.Parameters...)
	var bodySchema json.RawMessage
	var formFields int
	for _, p := range params {
		switch p.In {
		case "query":
			addParam(&r, p.Name, oaSample(p, root))
		case "header":
			addHeader(&r, p.Name, oaSample(p, root))
		case "body":
			// Swagger 2 writes the body as a parameter, not a requestBody.
			bodySchema = p.Schema
		case "formData":
			addForm(&r, p.Name, oaSample(p, root))
			formFields++
		}
	}
	switch {
	case op.RequestBody != nil:
		oaBodyOf(&r, op.RequestBody, root, notes)
	case len(bodySchema) > 0:
		r.BodyKind, r.Body = model.BodyJSON, prettyJSON(sampleOf(bodySchema, root, 0))
	case formFields > 0:
		r.BodyKind = model.BodyForm
	}
	return r
}

// oaBodyOf picks the body the document describes best: JSON first, then a
// form, and fills it with a sample of its schema.
func oaBodyOf(r *model.Request, body *oaBody, root map[string]json.RawMessage, notes *[]string) {
	if len(body.Content) > 0 {
		for _, mime := range []string{"application/json", "application/x-www-form-urlencoded", "multipart/form-data", "text/plain"} {
			media, ok := body.Content[mime]
			if !ok {
				continue
			}
			if strings.Contains(mime, "json") {
				r.BodyKind, r.Body = model.BodyJSON, oaJSON(media, root)
				return
			}
			if strings.Contains(mime, "x-www-form-urlencoded") || strings.Contains(mime, "multipart") {
				if fields := oaFormFields(media.Schema, root); len(fields) > 0 {
					r.BodyKind, r.Form = model.BodyForm, fields
					return
				}
			}
			if v, ok := media.Example.(string); ok {
				r.BodyKind, r.Body = model.BodyText, v
				return
			}
			note(notes, r.Name+" has a "+mime+" body, which was not kept")
			return
		}
		// A body of a type not listed above: keep its JSON sample when it
		// has a schema, and name the type otherwise.
		keys := make([]string, 0, len(body.Content))
		for k := range body.Content {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		media := body.Content[keys[0]]
		if len(media.Schema) > 0 {
			r.BodyKind, r.Body = model.BodyJSON, oaJSON(media, root)
			note(notes, r.Name+" sends "+keys[0]+"; its sample is kept as JSON")
		}
		return
	}
	if len(body.Schema) > 0 {
		r.BodyKind = model.BodyJSON
		r.Body = prettyJSON(sampleOf(body.Schema, root, 0))
	}
}

// oaJSON is a media type's example when it has one, and a sample of its
// schema otherwise.
func oaJSON(media oaMedia, root map[string]json.RawMessage) string {
	if media.Example != nil {
		return prettyJSON(media.Example)
	}
	for _, ex := range media.Examples {
		if ex.Value != nil {
			return prettyJSON(ex.Value)
		}
	}
	return prettyJSON(sampleOf(media.Schema, root, 0))
}

func prettyJSON(v any) string {
	if v == nil {
		return "{}"
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// oaFormFields turns a form schema into rows with a sample value each.
func oaFormFields(raw json.RawMessage, root map[string]json.RawMessage) []model.KV {
	schema := schemaMap(raw, root)
	if schema == nil {
		return nil
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return nil
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	rows := make([]model.KV, 0, len(keys))
	for _, k := range keys {
		prop, _ := props[k].(map[string]any)
		rows = append(rows, model.KV{ID: model.NewID("kv"), Enabled: true, Key: k, Value: oaValue(prop, root)})
	}
	return rows
}

// oaSample is a parameter's example, its schema's sample, or empty.
func oaSample(p oaParam, root map[string]json.RawMessage) string {
	if p.Example != nil {
		return fmt.Sprint(p.Example)
	}
	if v := oaValue(schemaMap(p.Schema, root), root); v != "" {
		return v
	}
	return ""
}

func oaValue(schema map[string]any, root map[string]json.RawMessage) string {
	sample := sampleSchema(schema, root, 0)
	switch v := sample.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64, bool, int:
		return fmt.Sprint(v)
	}
	encoded, _ := json.Marshal(sample)
	return string(encoded)
}

// schemaMap reads a schema and follows a $ref to the component it names.
func schemaMap(raw json.RawMessage, root map[string]json.RawMessage) map[string]any {
	var m map[string]any
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return resolveRef(m, root)
}

func resolveRef(schema map[string]any, root map[string]json.RawMessage) map[string]any {
	for depth := 0; depth < 8; depth++ {
		ref, ok := schema["$ref"].(string)
		if !ok {
			return schema
		}
		name := ref[strings.LastIndex(ref, "/")+1:]
		raw, ok := root[name]
		if !ok {
			return nil
		}
		var next map[string]any
		if json.Unmarshal(raw, &next) != nil {
			return nil
		}
		schema = next
	}
	return schema
}

// sampleOf fills a schema with values a request can send: examples where the
// document gives them, and a placeholder of the right type otherwise.
func sampleOf(raw json.RawMessage, root map[string]json.RawMessage, depth int) any {
	return sampleSchema(schemaMap(raw, root), root, depth)
}

func sampleSchema(schema map[string]any, root map[string]json.RawMessage, depth int) any {
	if schema == nil || depth > 8 {
		return nil
	}
	if all, ok := schema["allOf"].([]any); ok {
		merged := map[string]any{}
		for _, part := range all {
			m, ok := part.(map[string]any)
			if !ok {
				continue
			}
			sample, _ := sampleSchema(resolveRef(m, root), root, depth+1).(map[string]any)
			for k, v := range sample {
				merged[k] = v
			}
		}
		if len(merged) > 0 {
			return merged
		}
	}
	for _, key := range []string{"example", "default"} {
		if v, ok := schema[key]; ok && v != nil {
			return v
		}
	}
	if enum, ok := schema["enum"].([]any); ok && len(enum) > 0 {
		return enum[0]
	}
	kind, _ := schema["type"].(string)
	if kind == "" {
		if _, ok := schema["properties"]; ok {
			kind = "object"
		}
	}
	switch kind {
	case "object":
		props, _ := schema["properties"].(map[string]any)
		out := make(map[string]any, len(props))
		for name, prop := range props {
			if m, ok := prop.(map[string]any); ok {
				out[name] = sampleSchema(m, root, depth+1)
			}
		}
		return out
	case "array":
		if items, ok := schema["items"].(map[string]any); ok {
			return []any{sampleSchema(items, root, depth+1)}
		}
		return []any{}
	case "string":
		switch schema["format"] {
		case "date-time":
			return "2024-01-01T00:00:00Z"
		case "date":
			return "2024-01-01"
		case "uuid":
			return "00000000-0000-0000-0000-000000000000"
		case "email":
			return "user@example.com"
		case "uri", "url":
			return "https://example.com"
		case "byte":
			return "AA=="
		}
		return "string"
	case "integer":
		return 0
	case "number":
		return 0
	case "boolean":
		return true
	}
	return nil
}
