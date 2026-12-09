package importer

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CarlOpenLab/omniflow/internal/model"
)

const postmanFixture = `{
  "info": {
    "name": "Shop API",
    "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"
  },
  "variable": [{"key": "host", "value": "https://shop.test"}],
  "item": [
    {
      "name": "Ping",
      "request": {"method": "GET", "url": "{{host}}/ping", "header": []}
    },
    {
      "name": "Items",
      "item": [
        {
          "name": "Create item",
          "request": {
            "method": "POST",
            "url": {"protocol": "https", "host": ["shop", "test"], "path": ["v1", "items"], "query": [{"key": "dry", "value": "1"}]},
            "header": [
              {"key": "Content-Type", "value": "application/json"},
              {"key": "X-Skip", "value": "1", "disabled": true}
            ],
            "body": {"mode": "raw", "raw": "{\"name\":\"widget\"}", "options": {"raw": {"language": "json"}}},
            "auth": {"type": "bearer", "bearer": [{"key": "token", "value": "tok"}]}
          }
        },
        {
          "name": "Upload",
          "request": {
            "method": "PUT",
            "url": "https://shop.test/v1/upload",
            "body": {"mode": "formdata", "formdata": [{"key": "file", "type": "file", "src": "/tmp/a.png"}]}
          }
        }
      ]
    }
  ]
}`

func TestImportPostman(t *testing.T) {
	got, err := Parse([]byte(postmanFixture))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.Format != "Postman" || got.Name != "Shop API" {
		t.Errorf("format %q name %q", got.Format, got.Name)
	}
	if len(got.Variable) != 1 || got.Variable[0].Key != "host" {
		t.Errorf("variables %+v", got.Variable)
	}
	if len(got.Groups) != 2 {
		t.Fatalf("groups %+v", got.Groups)
	}
	if len(got.Groups[0].Requests) != 1 || got.Groups[0].Requests[0].Name != "Ping" {
		t.Errorf("top group %+v", got.Groups[0])
	}
	folder := got.Groups[1]
	if folder.Name != "Items" || len(folder.Requests) != 2 {
		t.Fatalf("folder %+v", folder)
	}

	create := folder.Requests[0]
	if create.Method != "POST" {
		t.Errorf("method %q", create.Method)
	}
	if create.URL != "https://shop.test/v1/items?dry=1" {
		t.Errorf("url %q", create.URL)
	}
	if create.BodyKind != model.BodyJSON || create.Body != `{"name":"widget"}` {
		t.Errorf("body %s %q", create.BodyKind, create.Body)
	}
	if create.AuthType != model.AuthBearer || create.Token != "tok" {
		t.Errorf("auth %s %q", create.AuthType, create.Token)
	}
	var skipKept bool
	for _, h := range create.Headers {
		if h.Key == "X-Skip" {
			skipKept = true
		}
	}
	if skipKept {
		t.Error("a disabled header was imported")
	}

	upload := folder.Requests[1]
	if upload.BodyKind != model.BodyForm || len(upload.Form) != 0 {
		t.Errorf("upload body %s %+v", upload.BodyKind, upload.Form)
	}
	if len(got.Notes) == 0 {
		t.Error("a skipped file field was not noted")
	}
}

const insomniaFixture = `{
  "_type": "export",
  "__export_format": 4,
  "resources": [
    {"_id": "wrk", "_type": "workspace", "name": "Orders"},
    {"_id": "fld", "_type": "request_group", "parentId": "wrk", "name": "Admin"},
    {"_id": "req1", "_type": "request", "parentId": "fld", "name": "List orders", "method": "GET",
     "url": "https://orders.test/admin/orders",
     "headers": [{"name": "Accept", "value": "application/json"}, {"name": "X-Old", "value": "1", "disabled": true}],
     "authentication": {"type": "bearer", "token": "abc"}},
    {"_id": "req2", "_type": "request", "parentId": "wrk", "name": "Health", "method": "GET",
     "url": "https://orders.test/health"},
    {"_id": "env1", "_type": "environment", "parentId": "wrk", "name": "Prod"}
  ]
}`

func TestImportInsomnia(t *testing.T) {
	got, err := Parse([]byte(insomniaFixture))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.Name != "Orders" || got.Format != "Insomnia" {
		t.Errorf("name %q format %q", got.Name, got.Format)
	}
	requests := got.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests %+v", requests)
	}
	if len(got.Groups) != 2 || got.Groups[0].Requests[0].Name != "Health" || got.Groups[1].Name != "Admin" {
		t.Errorf("groups %+v", got.Groups)
	}
	list := got.Groups[1].Requests[0]
	if list.AuthType != model.AuthBearer || list.Token != "abc" {
		t.Errorf("auth %s %q", list.AuthType, list.Token)
	}
	if len(list.Headers) != 1 || list.Headers[0].Key != "Accept" {
		t.Errorf("headers %+v", list.Headers)
	}
}

const openapiFixture = `{
  "openapi": "3.0.3",
  "info": {"title": "Pets", "version": "1.0"},
  "servers": [{"url": "https://api.pets.test/{version}", "variables": {"version": {"default": "v1"}}}],
  "paths": {
    "/pets/{id}": {
      "get": {
        "operationId": "getPet",
        "tags": ["Pets"],
        "parameters": [
          {"name": "id", "in": "path", "required": true, "schema": {"type": "integer"}},
          {"name": "fields", "in": "query", "schema": {"type": "string", "example": "name,age"}},
          {"name": "X-Request-Id", "in": "header", "schema": {"type": "string"}}
        ],
        "responses": {"200": {"description": "ok"}}
      }
    },
    "/pets": {
      "post": {
        "summary": "Add a pet",
        "tags": ["Pets"],
        "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Pet"}}}},
        "responses": {"201": {"description": "created"}}
      }
    }
  },
  "components": {
    "schemas": {
      "Pet": {
        "type": "object",
        "properties": {
          "name": {"type": "string", "example": "Rex"},
          "age": {"type": "integer"},
          "tags": {"type": "array", "items": {"type": "string"}}
        }
      }
    }
  }
}`

func TestImportOpenAPI(t *testing.T) {
	got, err := Parse([]byte(openapiFixture))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.Name != "Pets" || !strings.HasPrefix(got.Format, "OpenAPI 3") {
		t.Errorf("name %q format %q", got.Name, got.Format)
	}
	requests := got.Requests()
	if len(requests) != 2 {
		t.Fatalf("requests %+v", requests)
	}
	if got.Groups[0].Name != "Pets" {
		t.Errorf("group %q", got.Groups[0].Name)
	}

	// Paths come out sorted, so which of the two is first is the document's
	// business: find them by method.
	var get, post model.Request
	for _, r := range requests {
		switch r.Method {
		case "GET":
			get = r
		case "POST":
			post = r
		}
	}
	if get.Name != "getPet" || get.Method != "GET" {
		t.Fatalf("GET request %s %s", get.Name, get.Method)
	}
	// The server's variable is filled in and the path parameter is left for
	// an environment to fill.
	if get.URL != "https://api.pets.test/v1/pets/{{id}}" {
		t.Errorf("url %q", get.URL)
	}
	if len(get.Params) != 1 || get.Params[0].Key != "fields" || get.Params[0].Value != "name,age" {
		t.Errorf("params %+v", get.Params)
	}
	if len(get.Headers) != 1 || get.Headers[0].Key != "X-Request-Id" {
		t.Errorf("headers %+v", get.Headers)
	}

	if post.Name != "Add a pet" || post.BodyKind != model.BodyJSON {
		t.Errorf("request %s %s", post.Name, post.BodyKind)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(post.Body), &body); err != nil {
		t.Fatalf("body %q: %v", post.Body, err)
	}
	if body["name"] != "Rex" {
		t.Errorf("the example was not used: %v", body["name"])
	}
	if _, ok := body["tags"].([]any); !ok {
		t.Errorf("an array was not sampled: %T", body["tags"])
	}
}

func TestImportSwaggerTwo(t *testing.T) {
	doc := `{
	  "swagger": "2.0",
	  "info": {"title": "Legacy", "version": "1"},
	  "host": "legacy.test",
	  "basePath": "/api",
	  "schemes": ["http"],
	  "paths": {
	    "/things": {
	      "post": {
	        "operationId": "makeThing",
	        "parameters": [
	          {"name": "body", "in": "body", "schema": {"type": "object", "properties": {"id": {"type": "integer"}}}}
	        ],
	        "responses": {"200": {"description": "ok"}}
	      }
	    }
	  }
	}`
	got, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	r := got.Requests()[0]
	if r.URL != "http://legacy.test/api/things" {
		t.Errorf("url %q", r.URL)
	}
	if r.BodyKind != model.BodyJSON || !strings.Contains(r.Body, `"id": 0`) {
		t.Errorf("body %s %q", r.BodyKind, r.Body)
	}
}

func TestParseRejectsOtherFiles(t *testing.T) {
	for _, raw := range []string{
		``,
		`{"log": {"version": "1.2", "entries": []}}`,
		`{"info": {"name": "x"}}`,
		`{"openapi": "3.0.0", "paths": {}}`,
	} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("Parse accepted %q", raw)
		}
	}
	if _, err := Parse([]byte(`{"log":{}}`)); err == nil || !strings.Contains(err.Error(), "HTTP Archive") {
		t.Errorf("an archive was not named: %v", err)
	}
}
