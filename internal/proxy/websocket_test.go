package proxy

import (
	"bytes"
	"reflect"
	"testing"
)

// frame builds a WebSocket frame. When mask is non-nil the payload is
// masked and the mask bit is set, as a client's frames must be.
func frame(fin bool, opcode int, payload []byte, mask []byte) []byte {
	var b bytes.Buffer
	first := byte(opcode)
	if fin {
		first |= 0x80
	}
	b.WriteByte(first)
	n := len(payload)
	switch {
	case n < 126:
		maskBit := byte(0)
		if mask != nil {
			maskBit = 0x80
		}
		b.WriteByte(maskBit | byte(n))
	case n < 1<<16:
		maskBit := byte(0)
		if mask != nil {
			maskBit = 0x80
		}
		b.WriteByte(maskBit | 126)
		b.WriteByte(byte(n >> 8))
		b.WriteByte(byte(n))
	default:
		maskBit := byte(0)
		if mask != nil {
			maskBit = 0x80
		}
		b.WriteByte(maskBit | 127)
		for i := 7; i >= 0; i-- {
			b.WriteByte(byte(n >> (8 * i)))
		}
	}
	if mask != nil {
		b.Write(mask)
		masked := make([]byte, n)
		for i := range payload {
			masked[i] = payload[i] ^ mask[i%4]
		}
		b.Write(masked)
	} else {
		b.Write(payload)
	}
	return b.Bytes()
}

// A server text frame is unmasked and reads back as it went in.
func TestWSFrameUnmasked(t *testing.T) {
	p := newWSParser(0)
	p.Feed(frame(true, wsText, []byte("hello"), nil))
	f, ok, err := p.Next()
	if err != nil || !ok {
		t.Fatalf("Next: ok=%v err=%v", ok, err)
	}
	if !f.fin || f.opcode != wsText || string(f.payload) != "hello" {
		t.Errorf("frame = %+v", f)
	}
	if _, ok, _ := p.Next(); ok {
		t.Error("an extra frame was returned")
	}
}

// Client frames are masked; the parser removes the mask.
func TestWSFrameMasked(t *testing.T) {
	mask := []byte{0x12, 0x34, 0x56, 0x78}
	p := newWSParser(0)
	p.Feed(frame(true, wsText, []byte("secret"), mask))
	f, ok, _ := p.Next()
	if !ok || string(f.payload) != "secret" {
		t.Errorf("masked payload = %q", string(f.payload))
	}
}

// Frames arriving in pieces are assembled across feeds.
func TestWSFrameIncremental(t *testing.T) {
	raw := frame(true, wsText, []byte("hello world"), nil)
	p := newWSParser(0)
	p.Feed(raw[:3])
	if _, ok, _ := p.Next(); ok {
		t.Error("a frame was complete too early")
	}
	p.Feed(raw[3:6])
	if _, ok, _ := p.Next(); ok {
		t.Error("a frame was complete too early")
	}
	p.Feed(raw[6:])
	f, ok, err := p.Next()
	if err != nil || !ok || string(f.payload) != "hello world" {
		t.Errorf("assembled frame = %+v ok=%v err=%v", f, ok, err)
	}
}

// Several frames in one feed come back one at a time.
func TestWSFrameMultiple(t *testing.T) {
	p := newWSParser(0)
	p.Feed(append(frame(true, wsPing, []byte("p"), nil), frame(true, wsText, []byte("hi"), nil)...))
	var kinds []int
	for {
		f, ok, _ := p.Next()
		if !ok {
			break
		}
		kinds = append(kinds, f.opcode)
	}
	if !reflect.DeepEqual(kinds, []int{wsPing, wsText}) {
		t.Errorf("opcodes = %v", kinds)
	}
}

// Fragmented messages are joined until FIN and become one message.
func TestWSMessageFragments(t *testing.T) {
	p := newWSParser(0)
	p.Feed(frame(false, wsText, []byte("hel"), nil))
	f1, _, _ := p.Next()
	if got := wsMessages(p, f1, "sent"); len(got) != 0 {
		t.Errorf("first fragment should not dispatch: %+v", got)
	}
	p.Feed(frame(false, wsContinuation, []byte("lo "), nil))
	f2, _, _ := p.Next()
	if got := wsMessages(p, f2, "sent"); len(got) != 0 {
		t.Errorf("middle fragment should not dispatch: %+v", got)
	}
	p.Feed(frame(true, wsContinuation, []byte("world"), nil))
	f3, _, _ := p.Next()
	got := wsMessages(p, f3, "sent")
	if len(got) != 1 || got[0].Text != "hello world" || got[0].OpCode != wsText {
		t.Errorf("joined message = %+v", got)
	}
}

// Control frames become their own messages with the right opcode.
func TestWSMessageControl(t *testing.T) {
	p := newWSParser(0)
	p.Feed(frame(true, wsPing, []byte("x"), nil))
	f, _, _ := p.Next()
	got := wsMessages(p, f, "received")
	if len(got) != 1 || got[0].OpCode != wsPing || got[0].Direction != "received" {
		t.Errorf("ping message = %+v", got)
	}
}

// The Sec-WebSocket-Accept value matches the RFC example.
func TestWSAccept(t *testing.T) {
	key := "dGhlIHNhbXBsZSBub25jZQ=="
	want := "s3pPLMBiTxaQ9kYGzzhZRbK+xOo="
	if got := wsAccept(key); got != want {
		t.Errorf("wsAccept = %q, want %q", got, want)
	}
}

// Oversized frames are cut for display, not dropped.
func TestWSFrameTruncated(t *testing.T) {
	p := newWSParser(8)
	p.Feed(frame(true, wsBinary, bytes.Repeat([]byte{1}, 20), nil))
	f, ok, _ := p.Next()
	if !ok || len(f.payload) != 8 {
		t.Errorf("payload should be cut to 8, got %d", len(f.payload))
	}
}
