package httpx

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/CarlOpenLab/omniflow/internal/model"
)

// jsonSpec is a POST with a body, a header and a token: the request a
// snippet has to carry everything of.
func jsonSpec() Spec {
	return Spec{
		Method: "POST",
		URL:    "https://api.example.com/v1/items?limit=5",
		Params: []model.KV{{ID: "p", Enabled: true, Key: "page", Value: "2"}},
		Headers: []model.KV{
			{ID: "h1", Enabled: true, Key: "Accept", Value: "application/json"},
			{ID: "h2", Enabled: true, Key: "X-Trace", Value: "abc"},
		},
		BodyKind: model.BodyJSON,
		Body:     "{\"name\":\"widget\"}",
		AuthType: model.AuthBearer,
		Token:    "sk-live-abc",
	}
}

func TestSnippetCarriesTheRequestInEveryLanguage(t *testing.T) {
	spec := jsonSpec()
	for _, lang := range SnippetLanguages() {
		out, err := Snippet(spec, lang.ID)
		if err != nil {
			t.Fatalf("%s: %v", lang.ID, err)
		}
		// The URL with its query rows, in the order they were written.
		for _, want := range []string{"https://api.example.com/v1/items?limit=5&page=2", "Accept", "application/json", "X-Trace", "Bearer sk-live-abc"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s snippet does not hold %q:\n%s", lang.ID, want, out)
			}
		}
		// The body, however the language escapes it.
		if !strings.Contains(out, "widget") {
			t.Errorf("%s snippet drops the body:\n%s", lang.ID, out)
		}
	}
}

func TestSnippetOmitsWhatTheRequestDoesNotSend(t *testing.T) {
	spec := Spec{Method: "GET", URL: "https://example.com/ping"}
	for _, lang := range SnippetLanguages() {
		out, err := Snippet(spec, lang.ID)
		if err != nil {
			t.Fatalf("%s: %v", lang.ID, err)
		}
		if strings.Contains(out, "Content-Type") {
			t.Errorf("%s snippet invents a content type:\n%s", lang.ID, out)
		}
		if strings.Contains(out, "Authorization") {
			t.Errorf("%s snippet invents authorization:\n%s", lang.ID, out)
		}
	}
}

// A body holding the shell's own quotes must be escaped the way each
// language escapes, or the pasted code sends something else.
func TestSnippetQuotesABody(t *testing.T) {
	spec := Spec{Method: "POST", URL: "https://x.test", BodyKind: model.BodyText, Body: "it's"}
	for lang, want := range map[string]string{
		"php":        `it\'s`,
		"powershell": `it''s`,
		"python":     `it's`,
		"ruby":       `it's`,
	} {
		out, err := Snippet(spec, lang)
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		if !strings.Contains(out, want) {
			t.Errorf("%s does not escape the body as %q:\n%s", lang, want, out)
		}
	}
}

func TestSnippetWritesABinaryBodyAsBase64(t *testing.T) {
	spec := Spec{
		Method:   "PUT",
		URL:      "https://example.com/upload",
		BodyKind: model.BodyText,
		Body:     "a\x00b\xff",
	}
	for _, lang := range []string{"python", "javascript", "node", "go", "csharp", "ruby", "php"} {
		out, err := Snippet(spec, lang)
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		if !strings.Contains(out, "YQBi/w==") {
			t.Errorf("%s snippet does not hold the body as Base64:\n%s", lang, out)
		}
	}
}

// The Go snippet is Go: it must parse, or the copy is useless.
func TestGoSnippetParses(t *testing.T) {
	for _, spec := range []Spec{
		jsonSpec(),
		{Method: "GET", URL: "https://example.com/ping"},
		{Method: "PUT", URL: "https://example.com/upload", BodyKind: model.BodyText, Body: "a\x00b\xff"},
	} {
		out, err := Snippet(spec, "go")
		if err != nil {
			t.Fatalf("go snippet: %v", err)
		}
		if _, err := parser.ParseFile(token.NewFileSet(), "snippet.go", out, parser.AllErrors); err != nil {
			t.Errorf("the Go snippet does not parse: %v\n%s", err, out)
		}
	}
}

func TestSnippetUnknownLanguage(t *testing.T) {
	if _, err := Snippet(Spec{Method: "GET", URL: "https://x.test"}, "cobol"); err == nil {
		t.Error("an unknown language wrote a snippet")
	}
	if _, err := Snippet(Spec{Method: "GET"}, "python"); err == nil {
		t.Error("a snippet was written for a request with no URL")
	}
}
