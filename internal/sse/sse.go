// Package sse parses a Server-Sent Events stream into the events the
// inspector shows one by one. The grammar follows the WHATWG Event Streams
// spec: lines are field: value, blank lines dispatch an event, lines that
// start with a colon are comments, and data lines are joined with newlines.
package sse

import (
	"strings"
)

// Event is one dispatched event of the stream.
type Event struct {
	// Type is the event's name; "" for the default "message" event.
	Type string
	// Data is the event's data, with several data lines joined by \n.
	Data string
	// ID is the last event id seen, applied to this event.
	ID string
	// Retry is the reconnection time in milliseconds, when given.
	Retry string
	// Comment holds comment lines, shown in the inspector but not part of
	// the event's data.
	Comment string
}

// IsEventStream reports whether a content type names an SSE stream.
func IsEventStream(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	return ct == "text/event-stream"
}

// Parse splits a stream into its dispatched events. A trailing event with no
// blank line after it is still returned, as a stream cut short by the proxy
// often ends that way.
func Parse(raw []byte) []Event {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var out []Event
	var cur Event
	var data []string
	var comments []string
	has := false

	dispatch := func() {
		if !has && len(data) == 0 && len(comments) == 0 {
			return
		}
		cur.Data = strings.Join(data, "\n")
		cur.Comment = strings.Join(comments, "\n")
		out = append(out, cur)
		cur, data, comments, has = Event{}, nil, nil, false
	}

	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			dispatch()
			continue
		}
		if strings.HasPrefix(line, ":") {
			comments = append(comments, strings.TrimPrefix(line, ":"))
			has = true
			continue
		}
		field, value := line, ""
		if i := strings.IndexByte(line, ':'); i >= 0 {
			field, value = line[:i], strings.TrimPrefix(line[i+1:], " ")
		}
		switch field {
		case "event":
			cur.Type = value
			has = true
		case "data":
			data = append(data, value)
			has = true
		case "id":
			if !strings.Contains(value, "\x00") {
				cur.ID = value
				has = true
			}
		case "retry":
			cur.Retry = value
			has = true
		default:
			// Unknown fields are ignored by the spec.
		}
	}
	dispatch()
	return out
}
