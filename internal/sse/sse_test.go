package sse

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	raw := "event: message\ndata: hello\nid: 1\n\n" +
		"data: line one\ndata: line two\n\n" +
		": a comment\nevent: update\ndata: {\"n\":2}\n\n"
	got := Parse([]byte(raw))
	want := []Event{
		{Type: "message", Data: "hello", ID: "1"},
		{Data: "line one\nline two"},
		{Type: "update", Data: `{"n":2}`, Comment: " a comment"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse =\n%+v\nwant\n%+v", got, want)
	}
}

func TestParseTrailingEventWithoutBlankLine(t *testing.T) {
	got := Parse([]byte("event: tick\ndata: 42"))
	if len(got) != 1 || got[0].Type != "tick" || got[0].Data != "42" {
		t.Errorf("trailing event not parsed: %+v", got)
	}
}

func TestParseCRLF(t *testing.T) {
	got := Parse([]byte("data: a\r\n\r\ndata: b\r\n\r\n"))
	if len(got) != 2 || got[0].Data != "a" || got[1].Data != "b" {
		t.Errorf("CRLF stream not parsed: %+v", got)
	}
}

func TestIDWithNullIgnored(t *testing.T) {
	got := Parse([]byte("id: bad\x00id\ndata: x\n\n"))
	if len(got) != 1 || got[0].ID != "" {
		t.Errorf("id with NUL should be ignored: %+v", got)
	}
}

func TestIsEventStream(t *testing.T) {
	for _, tc := range []struct {
		ct   string
		want bool
	}{
		{"text/event-stream", true},
		{"text/event-stream; charset=utf-8", true},
		{"Text/Event-Stream", true},
		{"application/json", false},
		{"text/plain", false},
	} {
		if got := IsEventStream(tc.ct); got != tc.want {
			t.Errorf("IsEventStream(%q) = %v, want %v", tc.ct, got, tc.want)
		}
	}
}
