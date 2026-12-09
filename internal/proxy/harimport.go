package proxy

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ParseHAR reads an HTTP Archive, as a browser's developer tools or another
// proxy writes one, back into flows. A capture saved by OmniFlow, by Chrome,
// or by Charles opens the same way: the inspector can then filter, replay and
// diff traffic it did not record itself.
func ParseHAR(raw []byte) ([]Flow, error) {
	var log harLog
	if err := json.Unmarshal(raw, &log); err != nil {
		return nil, fmt.Errorf("That file is not an HTTP Archive: %w", err)
	}
	if len(log.Log.Entries) == 0 {
		return nil, errors.New("That HTTP Archive has no entries")
	}
	flows := make([]Flow, 0, len(log.Log.Entries))
	for i, e := range log.Log.Entries {
		flows = append(flows, flowOf(e, uint64(i+1)))
	}
	return flows, nil
}

// flowOf turns one archive entry into the flow the inspector shows. What the
// entry leaves out keeps the zero value: an entry with no response is a flow
// that failed, as the proxy records one.
func flowOf(e harEntry, id uint64) Flow {
	f := Flow{
		ID:       id,
		At:       harTime(e.StartedDateTime),
		Method:   strings.ToUpper(strings.TrimSpace(e.Request.Method)),
		URL:      e.Request.URL,
		Proto:    e.Request.HTTPVersion,
		Duration: durationOf(e),
		Err:      e.Error,
	}
	if f.Method == "" {
		f.Method = http.MethodGet
	}
	fillURL(&f)
	if f.Proto == "" {
		f.Proto = "HTTP/1.1"
	}

	for _, h := range e.Request.Headers {
		// HTTP/2 pseudo-headers are the URL's own parts in another spelling.
		if strings.HasPrefix(h.Name, ":") {
			continue
		}
		f.ReqHeaders = append(f.ReqHeaders, HeaderPair{Key: h.Name, Value: h.Value})
	}
	if e.Request.PostData != nil {
		f.ReqBody = []byte(e.Request.PostData.Text)
		f.ReqTruncated = false
	}
	f.ReqSize = bodySize(e.Request.BodySize, f.ReqBody)

	for _, h := range e.Response.Headers {
		if strings.HasPrefix(h.Name, ":") {
			continue
		}
		f.RespHeaders = append(f.RespHeaders, HeaderPair{Key: h.Name, Value: h.Value})
	}
	f.Status = e.Response.Status
	f.StatusText = e.Response.StatusText
	f.ContentType = e.Response.Content.MimeType
	if f.ContentType == "" {
		f.ContentType = headerOf(f.RespHeaders, "Content-Type")
	}
	f.RespBody = contentOf(e.Response.Content)
	f.RespSize = bodySize(e.Response.BodySize, f.RespBody)
	if f.ReqSize == 0 {
		f.ReqSize = int64(len(f.ReqBody))
	}
	if f.RespSize == 0 {
		f.RespSize = int64(len(f.RespBody))
	}
	if f.Status == 0 && f.Err == "" {
		f.Err = "The archive has no response for this request"
	}
	return f
}

// contentOf is a response body, decoded when the archive wrote it in base64.
func contentOf(c harContent) []byte {
	if c.Text == "" {
		return nil
	}
	if strings.EqualFold(c.Encoding, "base64") {
		if data, err := base64.StdEncoding.DecodeString(c.Text); err == nil {
			return data
		}
	}
	return []byte(c.Text)
}

// bodySize is the size the archive reports, or the body it kept when the
// archive left the size out (-1 is the format's "unknown").
func bodySize(size int64, body []byte) int64 {
	if size > 0 {
		return size
	}
	return int64(len(body))
}

// harTime reads the archive's date, and falls back to now rather than
// dropping the entry when another tool wrote it in another form.
func harTime(raw string) time.Time {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	if t, err := time.Parse("2006-01-02T15:04:05.000Z0700", raw); err == nil {
		return t
	}
	return time.Now()
}

// durationOf is the entry's total time, or the sum of its phases when it
// left the total out.
func durationOf(e harEntry) time.Duration {
	ms := e.Time
	if ms <= 0 {
		for _, v := range []float64{e.Timings.Send, e.Timings.Wait, e.Timings.Receive} {
			if v > 0 {
				ms += v
			}
		}
	}
	if ms <= 0 {
		return 0
	}
	return time.Duration(ms * float64(time.Millisecond))
}

// fillURL fills the parts the inspector sorts and filters by. The URL stays
// exactly as the archive wrote it, so a replay sends what was recorded; the
// host is the hostname without the port, as a captured flow records it.
func fillURL(f *Flow) {
	u, err := url.Parse(strings.TrimSpace(f.URL))
	if err != nil || u.Host == "" {
		return
	}
	f.Scheme = u.Scheme
	f.Host = u.Hostname()
	f.Path = u.RequestURI()
	if f.Path == "" {
		f.Path = "/"
	}
	f.TLS = u.Scheme == "https"
}

// HAREntries is how many entries an archive holds, without building the
// flows: the inspector shows it before it commits the import.
func HAREntries(raw []byte) (int, error) {
	var log harLog
	if err := json.Unmarshal(raw, &log); err != nil {
		return 0, fmt.Errorf("That file is not an HTTP Archive: %w", err)
	}
	return len(log.Log.Entries), nil
}
