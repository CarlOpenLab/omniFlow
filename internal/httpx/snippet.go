package httpx

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SnippetLanguage is one of the languages the composer can write a request
// out in: a name to show in the menu, and an id that names the writer.
type SnippetLanguage struct {
	ID   string
	Name string
}

// snippetLanguages is the order the Copy as submenu lists them in: the
// languages a request is pasted into most often come first.
var snippetLanguages = []SnippetLanguage{
	{ID: "curl", Name: "cURL"},
	{ID: "python", Name: "Python — requests"},
	{ID: "javascript", Name: "JavaScript — fetch"},
	{ID: "node", Name: "Node.js — axios"},
	{ID: "go", Name: "Go — net/http"},
	{ID: "java", Name: "Java — HttpClient"},
	{ID: "csharp", Name: "C# — HttpClient"},
	{ID: "ruby", Name: "Ruby — Net::HTTP"},
	{ID: "php", Name: "PHP — curl"},
	{ID: "powershell", Name: "PowerShell — Invoke-WebRequest"},
}

// SnippetLanguages lists the languages a request can be copied as, in menu
// order.
func SnippetLanguages() []SnippetLanguage {
	return append([]SnippetLanguage(nil), snippetLanguages...)
}

// Snippet writes the spec out as code in the language named by id. The code,
// like the request, follows redirects and checks certificates as the spec
// does.
func Snippet(spec Spec, id string) (string, error) {
	if id == "curl" {
		return Curl(spec)
	}
	write, ok := snippetWriters[id]
	if !ok {
		return "", fmt.Errorf("no snippet for %q", id)
	}
	p, err := prepare(spec)
	if err != nil {
		return "", err
	}
	return write(p, spec), nil
}

// snippetWriters turns a prepared request into code. Each keeps the body as
// text when it is text and as Base64 when it is not, so a binary upload
// pastes without mangling.
var snippetWriters = map[string]func(prepared, Spec) string{
	"python":     pythonSnippet,
	"javascript": javascriptSnippet,
	"node":       nodeSnippet,
	"go":         goSnippet,
	"java":       javaSnippet,
	"csharp":     csharpSnippet,
	"ruby":       rubySnippet,
	"php":        phpSnippet,
	"powershell": powershellSnippet,
}

// snippetText is the body as text when it can be a string literal, and
// whether it must be Base64 instead: a body that is not UTF-8 would not
// survive a literal in any of these languages.
func snippetText(body []byte) (text string, binary bool) {
	return string(body), len(body) > 0 && !utf8.Valid(body)
}

// quoteDouble is a double-quoted literal with only ASCII in it, which every
// language below reads back as the same text. Go's own quoting is used: it
// escapes newlines, quotes and non-ASCII, and leaves printable text alone.
func quoteDouble(s string) string { return strconv.QuoteToASCII(s) }

// quotePHP is a PHP single-quoted literal: only \ and ' are special there,
// so a body keeps its newlines and dollars as written.
func quotePHP(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// quotePowerShell is a PowerShell single-quoted literal, where ' is doubled.
func quotePowerShell(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// base64Text is the body as one line of Base64.
func base64Text(body []byte) string { return base64.StdEncoding.EncodeToString(body) }

// headerLines writes "key": "value" pairs, one per line, indented by two
// spaces, which is the object literal every language below shares.
func headerLines(headers []Header) []string {
	lines := make([]string, 0, len(headers))
	for _, h := range headers {
		lines = append(lines, "  "+quoteDouble(h.Key)+": "+quoteDouble(h.Value)+",")
	}
	return lines
}

func pythonSnippet(p prepared, spec Spec) string {
	var b strings.Builder
	b.WriteString("import requests\n\n")
	b.WriteString("url = " + quoteDouble(p.url.String()) + "\n")
	if headers := headerLines(p.headers); len(headers) > 0 {
		b.WriteString("headers = {\n" + strings.Join(headers, "\n") + "\n}\n")
	}
	if len(p.body) > 0 {
		if text, binary := snippetText(p.body); binary {
			b.WriteString("import base64\n\nbody = base64.b64decode(" + quoteDouble(base64Text(p.body)) + ")\n")
		} else {
			b.WriteString("body = " + quoteDouble(text) + "\n")
		}
	}
	b.WriteString("\nresp = requests.request(\n")
	b.WriteString("    " + quoteDouble(p.method) + ",\n    url,\n")
	if len(p.headers) > 0 {
		b.WriteString("    headers=headers,\n")
	}
	if len(p.body) > 0 {
		b.WriteString("    data=body,\n")
	}
	b.WriteString("    timeout=" + strconv.Itoa(int(spec.timeoutSeconds())) + ",\n")
	b.WriteString("    allow_redirects=" + strconv.FormatBool(!spec.NoRedirects) + ",\n")
	b.WriteString("    verify=" + strconv.FormatBool(!spec.Insecure) + ",\n")
	b.WriteString(")\nprint(resp.status_code)\nprint(resp.text)\n")
	return b.String()
}

func javascriptSnippet(p prepared, spec Spec) string {
	var b strings.Builder
	b.WriteString("const res = await fetch(" + quoteDouble(p.url.String()) + ", {\n")
	b.WriteString("  method: " + quoteDouble(p.method) + ",\n")
	if headers := headerLines(p.headers); len(headers) > 0 {
		b.WriteString("  headers: {\n" + strings.Join(headers, "\n") + "\n  },\n")
	}
	if len(p.body) > 0 {
		if text, binary := snippetText(p.body); binary {
			b.WriteString("  body: Uint8Array.from(atob(" + quoteDouble(base64Text(p.body)) + "), (c) => c.charCodeAt(0)),\n")
		} else {
			b.WriteString("  body: " + quoteDouble(text) + ",\n")
		}
	}
	if spec.NoRedirects {
		b.WriteString("  redirect: \"manual\",\n")
	}
	b.WriteString("});\n\nconsole.log(res.status, await res.text());\n")
	return b.String()
}

func nodeSnippet(p prepared, spec Spec) string {
	var b strings.Builder
	b.WriteString("import axios from \"axios\";\n\n")
	b.WriteString("const res = await axios.request({\n")
	b.WriteString("  method: " + quoteDouble(strings.ToLower(p.method)) + ",\n")
	b.WriteString("  url: " + quoteDouble(p.url.String()) + ",\n")
	if headers := headerLines(p.headers); len(headers) > 0 {
		b.WriteString("  headers: {\n" + strings.Join(headers, "\n") + "\n  },\n")
	}
	if len(p.body) > 0 {
		if text, binary := snippetText(p.body); binary {
			b.WriteString("  data: Buffer.from(" + quoteDouble(base64Text(p.body)) + ", \"base64\"),\n")
		} else {
			b.WriteString("  data: " + quoteDouble(text) + ",\n")
		}
	}
	b.WriteString("  timeout: " + strconv.Itoa(int(spec.timeoutSeconds())*1000) + ",\n")
	b.WriteString("  maxRedirects: " + strconv.Itoa(boolInt(!spec.NoRedirects)*10) + ",\n")
	b.WriteString("  validateStatus: () => true,\n")
	b.WriteString("});\n\nconsole.log(res.status, res.data);\n")
	return b.String()
}

func goSnippet(p prepared, spec Spec) string {
	body, binary := snippetText(p.body)
	var b strings.Builder
	b.WriteString("package main\n\nimport (\n")
	b.WriteString("\t\"fmt\"\n\t\"io\"\n\t\"net/http\"\n")
	if spec.Insecure {
		b.WriteString("\t\"crypto/tls\"\n")
	}
	if len(p.body) > 0 && !binary {
		b.WriteString("\t\"strings\"\n")
	}
	if binary {
		b.WriteString("\t\"bytes\"\n\t\"encoding/base64\"\n")
	}
	b.WriteString(")\n\nfunc main() {\n")
	b.WriteString("\treq, err := http.NewRequest(" + quoteDouble(p.method) + ", " + quoteDouble(p.url.String()) + ", ")
	switch {
	case len(p.body) == 0:
		b.WriteString("nil")
	case binary:
		b.WriteString("bytes.NewReader(mustBase64(" + quoteDouble(base64Text(p.body)) + "))")
	default:
		b.WriteString("strings.NewReader(" + quoteDouble(body) + ")")
	}
	b.WriteString(")\n\tif err != nil {\n\t\tpanic(err)\n\t}\n")
	for _, h := range p.headers {
		b.WriteString("\treq.Header.Set(" + quoteDouble(h.Key) + ", " + quoteDouble(h.Value) + ")\n")
	}
	b.WriteString("\n\tclient := &http.Client{}\n")
	if spec.NoRedirects {
		b.WriteString("\tclient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }\n")
	}
	if spec.Insecure {
		b.WriteString("\tclient.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}\n")
	}
	b.WriteString("\tresp, err := client.Do(req)\n\tif err != nil {\n\t\tpanic(err)\n\t}\n\tdefer resp.Body.Close()\n\n")
	b.WriteString("\tbody, _ := io.ReadAll(resp.Body)\n\tfmt.Println(resp.Status)\n\tfmt.Println(string(body))\n}\n")
	if binary {
		b.WriteString("\n// mustBase64 is the body, which is binary, as it was uploaded.\n")
		b.WriteString("func mustBase64(s string) []byte {\n\tdata, err := base64.StdEncoding.DecodeString(s)\n\tif err != nil {\n\t\tpanic(err)\n\t}\n\treturn data\n}\n")
	}
	return b.String()
}

func javaSnippet(p prepared, spec Spec) string {
	redirect := "NORMAL"
	if spec.NoRedirects {
		redirect = "NEVER"
	}
	var b strings.Builder
	b.WriteString("import java.net.URI;\nimport java.net.http.HttpClient;\nimport java.net.http.HttpRequest;\nimport java.net.http.HttpResponse;\n\n")
	b.WriteString("HttpClient client = HttpClient.newBuilder()\n")
	b.WriteString("    .followRedirects(HttpClient.Redirect." + redirect + ")\n")
	b.WriteString("    .build();\n\n")
	b.WriteString("HttpRequest request = HttpRequest.newBuilder()\n")
	b.WriteString("    .uri(URI.create(" + quoteDouble(p.url.String()) + "))\n")
	for _, h := range p.headers {
		b.WriteString("    .header(" + quoteDouble(h.Key) + ", " + quoteDouble(h.Value) + ")\n")
	}
	if len(p.body) > 0 {
		if _, binary := snippetText(p.body); binary {
			b.WriteString("    .method(" + quoteDouble(p.method) + ", HttpRequest.BodyPublishers.ofByteArray(java.util.Base64.getDecoder().decode(" + quoteDouble(base64Text(p.body)) + ")))\n")
		} else {
			b.WriteString("    .method(" + quoteDouble(p.method) + ", HttpRequest.BodyPublishers.ofString(" + quoteDouble(p.bodyString()) + "))\n")
		}
	} else {
		b.WriteString("    .method(" + quoteDouble(p.method) + ", HttpRequest.BodyPublishers.noBody())\n")
	}
	b.WriteString("    .build();\n\n")
	b.WriteString("HttpResponse<String> response = client.send(request, HttpResponse.BodyHandlers.ofString());\n")
	b.WriteString("System.out.println(response.statusCode());\nSystem.out.println(response.body());\n")
	if spec.Insecure {
		b.WriteString("\n// To skip certificate checks, give the builder an SSLContext that trusts everything.\n")
	}
	return b.String()
}

func csharpSnippet(p prepared, spec Spec) string {
	var b strings.Builder
	b.WriteString("using System.Net.Http;\nusing System.Text;\n\n")
	b.WriteString("using var client = new HttpClient();\n")
	b.WriteString("using var request = new HttpRequestMessage(new HttpMethod(" + quoteDouble(p.method) + "), " + quoteDouble(p.url.String()) + ");\n")
	for _, h := range p.headers {
		b.WriteString("request.Headers.TryAddWithoutValidation(" + quoteDouble(h.Key) + ", " + quoteDouble(h.Value) + ");\n")
	}
	if len(p.body) > 0 {
		if _, binary := snippetText(p.body); binary {
			b.WriteString("request.Content = new ByteArrayContent(Convert.FromBase64String(" + quoteDouble(base64Text(p.body)) + "));\n")
		} else {
			b.WriteString("request.Content = new StringContent(" + quoteDouble(p.bodyString()) + ", Encoding.UTF8);\n")
		}
	}
	b.WriteString("\nusing var response = await client.SendAsync(request);\n")
	b.WriteString("Console.WriteLine((int)response.StatusCode);\nConsole.WriteLine(await response.Content.ReadAsStringAsync());\n")
	return b.String()
}

func rubySnippet(p prepared, spec Spec) string {
	var b strings.Builder
	b.WriteString("require \"net/http\"\nrequire \"uri\"\n\n")
	b.WriteString("uri = URI(" + quoteDouble(p.url.String()) + ")\n")
	b.WriteString("http = Net::HTTP.new(uri.host, uri.port)\n")
	b.WriteString("http.use_ssl = uri.scheme == \"https\"\n")
	if spec.Insecure {
		b.WriteString("http.verify_mode = OpenSSL::SSL::VERIFY_NONE\n")
	}
	b.WriteString("\nrequest = Net::HTTP::" + rubyMethod(p.method) + ".new(uri)\n")
	for _, h := range p.headers {
		b.WriteString("request[" + quoteDouble(h.Key) + "] = " + quoteDouble(h.Value) + "\n")
	}
	if len(p.body) > 0 {
		if _, binary := snippetText(p.body); binary {
			b.WriteString("require \"base64\"\nrequest.body = Base64.decode64(" + quoteDouble(base64Text(p.body)) + ")\n")
		} else {
			b.WriteString("request.body = " + quoteDouble(p.bodyString()) + "\n")
		}
	}
	b.WriteString("\nresponse = http.request(request)\nputs response.code\nputs response.body\n")
	return b.String()
}

// rubyMethod names the Net::HTTP class for a method, falling back to the
// generic one for methods Ruby has no class for.
func rubyMethod(method string) string {
	switch method {
	case http.MethodGet:
		return "Get"
	case http.MethodPost:
		return "Post"
	case http.MethodPut:
		return "Put"
	case http.MethodPatch:
		return "Patch"
	case http.MethodDelete:
		return "Delete"
	case http.MethodHead:
		return "Head"
	case http.MethodOptions:
		return "Options"
	}
	return "Generic"
}

func phpSnippet(p prepared, spec Spec) string {
	var b strings.Builder
	b.WriteString("<?php\n\n$ch = curl_init();\n\n")
	b.WriteString("curl_setopt_array($ch, [\n")
	b.WriteString("    CURLOPT_URL => " + quotePHP(p.url.String()) + ",\n")
	b.WriteString("    CURLOPT_CUSTOMREQUEST => " + quotePHP(p.method) + ",\n")
	b.WriteString("    CURLOPT_RETURNTRANSFER => true,\n")
	b.WriteString("    CURLOPT_FOLLOWLOCATION => " + strconv.FormatBool(!spec.NoRedirects) + ",\n")
	b.WriteString("    CURLOPT_TIMEOUT => " + strconv.Itoa(int(spec.timeoutSeconds())) + ",\n")
	if spec.Insecure {
		b.WriteString("    CURLOPT_SSL_VERIFYPEER => false,\n    CURLOPT_SSL_VERIFYHOST => 0,\n")
	}
	if len(p.headers) > 0 {
		b.WriteString("    CURLOPT_HTTPHEADER => [\n")
		for _, h := range p.headers {
			b.WriteString("        " + quotePHP(h.Key+": "+h.Value) + ",\n")
		}
		b.WriteString("    ],\n")
	}
	if len(p.body) > 0 {
		if _, binary := snippetText(p.body); binary {
			b.WriteString("    CURLOPT_POSTFIELDS => base64_decode(" + quotePHP(base64Text(p.body)) + "),\n")
		} else {
			b.WriteString("    CURLOPT_POSTFIELDS => " + quotePHP(p.bodyString()) + ",\n")
		}
	}
	b.WriteString("]);\n\n$body = curl_exec($ch);\n$status = curl_getinfo($ch, CURLINFO_HTTP_CODE);\ncurl_close($ch);\n\necho $status, \"\\n\", $body;\n")
	return b.String()
}

func powershellSnippet(p prepared, spec Spec) string {
	var b strings.Builder
	b.WriteString("$headers = @{\n")
	for _, h := range p.headers {
		b.WriteString("    " + quotePowerShell(h.Key) + " = " + quotePowerShell(h.Value) + "\n")
	}
	b.WriteString("}\n\n")
	b.WriteString("$response = Invoke-WebRequest -Method " + p.method + " -Uri " + quotePowerShell(p.url.String()) + " -Headers $headers")
	if len(p.body) > 0 {
		if _, binary := snippetText(p.body); binary {
			b.WriteString(" -Body ([Convert]::FromBase64String(" + quotePowerShell(base64Text(p.body)) + "))")
		} else {
			b.WriteString(" -Body " + quotePowerShell(p.bodyString()))
		}
	}
	if spec.NoRedirects {
		b.WriteString(" -MaximumRedirection 0")
	}
	if spec.Insecure {
		b.WriteString(" -SkipCertificateCheck")
	}
	b.WriteString("\n\n$response.StatusCode\n$response.Content\n")
	return b.String()
}

// bodyString is the prepared body as text, for the writers that only take
// the body when it is text.
func (p prepared) bodyString() string { return string(p.body) }

// timeoutSeconds is the spec's timeout in whole seconds, the default when
// it names none.
func (spec Spec) timeoutSeconds() int64 {
	if spec.Timeout <= 0 {
		return 30
	}
	return int64(spec.Timeout.Seconds())
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
