package proxy

// WebSocket frames are parsed as they stream past the proxy. A client frame
// is masked, a server frame is not; the parser sees both directions and
// hands complete messages to the capture. Control frames (ping, pong, close)
// pass through untouched and are shown alongside data frames.

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// WebSocket opcodes.
const (
	wsContinuation = 0x0
	wsText         = 0x1
	wsBinary       = 0x2
	wsClose        = 0x8
	wsPing         = 0x9
	wsPong         = 0xa
)

// maxWSFrame is the largest frame payload kept for the inspector. Larger
// frames still pass through; only the copy on screen is cut.
const maxWSFrame = MaxBody

// wsFrame is one parsed frame header plus its unmasked payload.
type wsFrame struct {
	fin     bool
	opcode  int
	payload []byte
}

// wsParser is an incremental parser: Feed takes bytes as they arrive, and
// Next returns complete frames. It keeps a partial frame between feeds.
type wsParser struct {
	buf    []byte
	lim    int
	frag   []byte // accumulated fragments of a fragmented message
	fragOp int    // opcode of the first fragment
}

func newWSParser(limit int) *wsParser {
	if limit <= 0 {
		limit = maxWSFrame
	}
	return &wsParser{lim: limit, fragOp: -1}
}

// Feed appends bytes to the parser's buffer.
func (p *wsParser) Feed(b []byte) {
	p.buf = append(p.buf, b...)
}

// Next returns the next complete frame, or ok=false if more bytes are
// needed. A frame larger than the limit has its payload cut for display.
func (p *wsParser) Next() (wsFrame, bool, error) {
	// Need at least two bytes for the header.
	if len(p.buf) < 2 {
		return wsFrame{}, false, nil
	}
	b0, b1 := p.buf[0], p.buf[1]
	fin := b0&0x80 != 0
	opcode := int(b0 & 0x0f)
	masked := b1&0x80 != 0
	n := int64(b1 & 0x7f)
	off := 2
	switch n {
	case 126:
		if len(p.buf) < off+2 {
			return wsFrame{}, false, nil
		}
		n = int64(p.buf[off])<<8 | int64(p.buf[off+1])
		off += 2
	case 127:
		if len(p.buf) < off+8 {
			return wsFrame{}, false, nil
		}
		n = 0
		for i := 0; i < 8; i++ {
			n = n<<8 | int64(p.buf[off+i])
		}
		off += 8
	}
	if n < 0 || n > 1<<34 {
		return wsFrame{}, false, errors.New("websocket frame length is out of range")
	}
	var mask [4]byte
	if masked {
		if len(p.buf) < off+4 {
			return wsFrame{}, false, nil
		}
		copy(mask[:], p.buf[off:off+4])
		off += 4
	}
	if int64(len(p.buf)) < int64(off)+n {
		return wsFrame{}, false, nil
	}
	payload := p.buf[off : off+int(n)]
	// The parser keeps its own copy so the buffer can be reused.
	data := make([]byte, len(payload))
	copy(data, payload)
	if masked {
		for i := range data {
			data[i] ^= mask[i%4]
		}
	}
	p.buf = p.buf[off+int(n):]
	keep := len(data) > p.lim
	if keep {
		data = data[:p.lim]
	}
	f := wsFrame{fin: fin, opcode: opcode, payload: data}
	_ = keep // truncation is already applied to the kept copy
	return f, true, nil
}

// isWSUpgrade reports whether a request is a WebSocket handshake.
func isWSUpgrade(r *http.Request) bool {
	if r == nil {
		return false
	}
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

// wsMessages turns a frame into a message, handling continuation frames. A
// control frame is its own message; fragmented data frames are joined until
// FIN. It returns zero messages until a full message is ready.
func wsMessages(p *wsParser, f wsFrame, direction string) []WSMessage {
	if f.opcode >= 0x8 {
		return []WSMessage{wsMessage(f.opcode, direction, f.payload)}
	}
	if f.opcode == wsContinuation {
		p.frag = append(p.frag, f.payload...)
		if !f.fin {
			return nil
		}
		out := wsMessage(p.fragOp, direction, p.frag)
		p.frag, p.fragOp = nil, -1
		return []WSMessage{out}
	}
	if !f.fin {
		p.frag = append([]byte(nil), f.payload...)
		p.fragOp = f.opcode
		return nil
	}
	return []WSMessage{wsMessage(f.opcode, direction, f.payload)}
}

func wsMessage(opcode int, direction string, payload []byte) WSMessage {
	m := WSMessage{Direction: direction, OpCode: opcode, At: time.Now()}
	switch opcode {
	case wsText, wsClose:
		m.Text = string(payload)
	default:
		m.Data = append([]byte(nil), payload...)
	}
	return m
}

// wsKeyResponse computes the Sec-WebSocket-Accept value for a handshake key.
func wsAccept(key string) string {
	const magic = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	sum := sha1sum(key + magic)
	return base64.StdEncoding.EncodeToString(sum)
}

// wsFlusher is the write side of a handshake: both a hijacked connection's
// buffered writer and a TLS connection's writer can flush the 101 response.
type wsFlusher interface {
	io.Writer
	Flush() error
}

// forwardWS tunnels a WebSocket connection between the client and upstream,
// parsing frames on both directions and emitting one flow when it closes.
// cbr is the reader already positioned at the client's frames (the hijack
// buffer or the TLS request buffer); cw writes the handshake response.
func (p *Proxy) forwardWS(client net.Conn, cbr *bufio.Reader, cw wsFlusher, req *http.Request, target string, isTLS bool) {
	upstream, err := net.DialTimeout("tcp", target, 12*time.Second)
	if err != nil {
		_, _ = cw.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
		_ = cw.Flush()
		return
	}
	defer upstream.Close()

	// Write the handshake request upstream, then relay the handshake
	// response back to the client the same way bytes will flow afterwards.
	if err := writeWSHandshake(upstream, req); err != nil {
		_, _ = cw.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
		_ = cw.Flush()
		return
	}
	upBR, err := copyWSHandshakeResponse(cw, upstream)
	if err != nil {
		return
	}

	flow := &Flow{
		ID: p.nextID.Add(1), At: time.Now(), Method: http.MethodGet,
		Scheme: "ws", Host: req.URL.Hostname(), Path: req.URL.RequestURI(),
		URL: "ws://" + req.URL.Host + req.URL.RequestURI(), Proto: req.Proto,
		TLS: isTLS, Status: 101, StatusText: "Switching Protocols", WS: true,
	}
	if isTLS {
		flow.Scheme, flow.URL = "wss", "wss://"+req.URL.Host+req.URL.RequestURI()
	}
	flow.ReqHeaders = headerPairs(req.Header)

	var mu sync.Mutex
	var wg sync.WaitGroup
	relay := func(dst net.Conn, src io.Reader, direction string) {
		defer wg.Done()
		parser := newWSParser(maxWSFrame)
		buf := make([]byte, 32<<10)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				parser.Feed(chunk)
				for {
					f, ok, ferr := parser.Next()
					if ferr != nil {
						break
					}
					if !ok {
						break
					}
					for _, m := range wsMessages(parser, f, direction) {
						mu.Lock()
						flow.WSMessages = append(flow.WSMessages, m)
						mu.Unlock()
					}
				}
				if _, werr := dst.Write(chunk); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}
	wg.Add(2)
	go relay(upstream, cbr, "sent")
	go relay(client, upBR, "received")
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	flow.Duration = time.Since(flow.At)
	p.emit(*flow)
}

// writeWSHandshake writes the GET request to upstream with hop headers
// removed, so the upstream accepts the handshake as a fresh client would.
func writeWSHandshake(w io.Writer, req *http.Request) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s\r\n", req.Method, req.URL.RequestURI(), req.Proto)
	b.WriteString("Host: " + req.Host + "\r\n")
	for k, vals := range req.Header {
		if protectedHeader(k) || strings.EqualFold(k, "Host") {
			continue
		}
		for _, v := range vals {
			fmt.Fprintf(&b, "%s: %s\r\n", k, v)
		}
	}
	b.WriteString("\r\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// copyWSHandshakeResponse copies the 101 response line and headers from
// upstream to the client, up to the blank line. It returns the reader so any
// bytes buffered after the headers (the first frames) are not lost.
func copyWSHandshakeResponse(dst wsFlusher, src net.Conn) (*bufio.Reader, error) {
	br := bufio.NewReader(src)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			if _, werr := dst.Write([]byte(line)); werr != nil {
				return br, werr
			}
		}
		if err != nil {
			return br, err
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	return br, dst.Flush()
}

// wsURLFromRequest builds the target address for a WebSocket handshake.
func wsURLFromRequest(req *http.Request) *url.URL {
	return req.URL
}

// sha1sum is a tiny helper so the accept computation stays readable.
func sha1sum(s string) []byte {
	h := sha1.New()
	_, _ = io.WriteString(h, s)
	return h.Sum(nil)
}
