package proxy

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// sampleHAR is an archive as another tool writes one: a POST with a body,
// answered in base64, and a GET that failed.
var sampleHAR = `{
  "log": {
    "version": "1.2",
    "creator": {"name": "Chrome DevTools", "version": "120"},
    "entries": [
      {
        "startedDateTime": "2024-05-06T07:08:09.123Z",
        "time": 123.5,
        "request": {
          "method": "POST",
          "url": "https://api.example.com/v1/items?limit=5",
          "httpVersion": "HTTP/2",
          "headers": [
            {"name": ":authority", "value": "api.example.com"},
            {"name": "Accept", "value": "application/json"},
            {"name": "Cookie", "value": "sid=abc"}
          ],
          "postData": {"mimeType": "application/json", "text": "{\"name\":\"widget\"}"},
          "bodySize": 17
        },
        "response": {
          "status": 201,
          "statusText": "Created",
          "httpVersion": "HTTP/2",
          "headers": [{"name": "Content-Type", "value": "application/json"}],
          "content": {
            "size": 4,
            "mimeType": "application/json",
            "text": "` + base64.StdEncoding.EncodeToString([]byte("\x00\x01\x02\x03")) + `",
            "encoding": "base64"
          },
          "bodySize": 4
        },
        "timings": {"send": 1, "wait": 100, "receive": 22.5}
      },
      {
        "startedDateTime": "2024-05-06T07:08:10Z",
        "time": 5,
        "request": {
          "method": "GET",
          "url": "http://plain.test/health",
          "httpVersion": "HTTP/1.1",
          "headers": []
        },
        "response": {"status": 0, "statusText": "", "headers": [], "content": {"size": 0}},
        "timings": {"send": 1, "wait": 3, "receive": 1},
        "_error": "net::ERR_CONNECTION_REFUSED"
      }
    ]
  }
}`

func TestParseHARReadsBothEntries(t *testing.T) {
	flows, err := ParseHAR([]byte(sampleHAR))
	if err != nil {
		t.Fatalf("ParseHAR: %v", err)
	}
	if len(flows) != 2 {
		t.Fatalf("read %d flows, want 2", len(flows))
	}

	post := flows[0]
	if post.Method != "POST" || post.Status != 201 || post.StatusText != "Created" {
		t.Errorf("flow is %s %d %q", post.Method, post.Status, post.StatusText)
	}
	if post.Scheme != "https" || !post.TLS || post.Host != "api.example.com" || post.Path != "/v1/items?limit=5" {
		t.Errorf("flow parts %s %s %s %s", post.Scheme, post.Host, post.Path, post.URL)
	}
	if got := string(post.ReqBody); got != `{"name":"widget"}` {
		t.Errorf("request body %q", got)
	}
	if got := string(post.RespBody); got != "\x00\x01\x02\x03" {
		t.Errorf("response body %q", got)
	}
	if post.Duration != 123500*time.Microsecond {
		t.Errorf("duration %v", post.Duration)
	}
	if post.ReqSize != 17 {
		t.Errorf("request size %d", post.ReqSize)
	}
	for _, h := range post.ReqHeaders {
		if strings.HasPrefix(h.Key, ":") {
			t.Errorf("a pseudo-header was kept: %q", h.Key)
		}
	}
	if post.ContentType != "application/json" {
		t.Errorf("content type %q", post.ContentType)
	}

	failed := flows[1]
	if failed.Err != "net::ERR_CONNECTION_REFUSED" {
		t.Errorf("failed flow error %q", failed.Err)
	}
	if failed.Scheme != "http" || failed.TLS || failed.Host != "plain.test" {
		t.Errorf("failed flow parts %s %s %s", failed.Scheme, failed.Host, failed.Path)
	}
	if failed.At.Year() != 2024 {
		t.Errorf("failed flow at %v", failed.At)
	}
}

func TestParseHARRejectsWhatIsNotAnArchive(t *testing.T) {
	for _, raw := range []string{``, `[1,2,3]`, `{"log":{"version":"1.2","entries":[]}}`, `"text"`} {
		if _, err := ParseHAR([]byte(raw)); err == nil {
			t.Errorf("ParseHAR accepted %q", raw)
		}
	}
}

// What OmniFlow exports it must be able to read back: an archive that
// round-trips keeps the fields the inspector filters by.
func TestHARRoundTrip(t *testing.T) {
	at := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	flows := []Flow{{
		ID: 7, At: at, Method: "PUT", Scheme: "https", Host: "api.example.com",
		Path: "/v1/items/3", URL: "https://api.example.com/v1/items/3", TLS: true, Proto: "HTTP/2",
		ReqHeaders: []HeaderPair{{Key: "Content-Type", Value: "text/plain"}},
		ReqBody:    []byte("hello"),
		ReqSize:    5,
		Status:     204, StatusText: "No Content", RespHeaders: []HeaderPair{{Key: "X-Trace", Value: "abc"}},
		Duration: 42 * time.Millisecond, ContentType: "text/plain",
	}}
	raw, err := HAR(flows, "OmniFlow", "test")
	if err != nil {
		t.Fatalf("HAR: %v", err)
	}
	back, err := ParseHAR(raw)
	if err != nil {
		t.Fatalf("ParseHAR: %v", err)
	}
	if len(back) != 1 {
		t.Fatalf("read %d flows, want 1", len(back))
	}
	got := back[0]
	if got.Method != "PUT" || got.Status != 204 || got.URL != flows[0].URL {
		t.Errorf("flow is %s %d %q", got.Method, got.Status, got.URL)
	}
	if got.Host != "api.example.com" || got.Path != "/v1/items/3" || got.Scheme != "https" {
		t.Errorf("flow parts %s %s %s", got.Scheme, got.Host, got.Path)
	}
	if string(got.ReqBody) != "hello" || got.Duration != 42*time.Millisecond {
		t.Errorf("body %q duration %v", got.ReqBody, got.Duration)
	}
	if got.At.Unix() != at.Unix() {
		t.Errorf("at %v, want %v", got.At, at)
	}
}

func TestHAREntriesCounts(t *testing.T) {
	n, err := HAREntries([]byte(sampleHAR))
	if err != nil || n != 2 {
		t.Errorf("HAREntries = %d, %v; want 2", n, err)
	}
}
