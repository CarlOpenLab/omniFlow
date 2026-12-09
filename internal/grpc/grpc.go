// Package grpc decodes gRPC wire messages into a readable form without a
// protobuf schema. gRPC carries length-prefixed protobuf messages; protobuf
// fields can be walked with a generic wire reader, so numbers, strings,
// bytes and nested messages can be shown even without the .proto file.
package grpc

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxDepth bounds nested-message decoding so a malicious payload cannot
// recurse without end.
const maxDepth = 12

// Message is one length-prefixed gRPC message and the protobuf fields read
// from it.
type Message struct {
	Index      int
	Compressed bool
	Fields     []Field
	Raw        []byte
	Err        string
}

// Field is one decoded protobuf field.
type Field struct {
	Number   int
	WireType int
	Kind     string
	Value    string
	Children []Field
}

// IsGRPC reports whether a content type names gRPC traffic.
func IsGRPC(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	return strings.HasPrefix(ct, "application/grpc")
}

// Decode splits a gRPC stream into its messages and decodes each one. A
// stream may hold several messages (a response stream) back to back.
func Decode(raw []byte) []Message {
	var out []Message
	for len(raw) > 0 {
		m := Message{Index: len(out)}
		if len(raw) < 5 {
			m.Err = "truncated gRPC header"
			m.Raw = append([]byte(nil), raw...)
			out = append(out, m)
			break
		}
		m.Compressed = raw[0] != 0
		n := int(binary.BigEndian.Uint32(raw[1:5]))
		if n < 0 || len(raw)-5 < n {
			m.Err = "gRPC message body is shorter than its length"
			m.Raw = append([]byte(nil), raw...)
			out = append(out, m)
			break
		}
		payload := raw[5 : 5+n]
		raw = raw[5+n:]
		body := payload
		if m.Compressed {
			zr, err := gzip.NewReader(bytes.NewReader(payload))
			if err != nil {
				m.Err = "gRPC message is compressed but could not be decompressed: " + err.Error()
				m.Raw = append([]byte(nil), payload...)
				out = append(out, m)
				continue
			}
			decoded, err := io.ReadAll(io.LimitReader(zr, 1<<24))
			_ = zr.Close()
			if err != nil {
				m.Err = "could not decompress gRPC message: " + err.Error()
			} else {
				body = decoded
			}
		}
		m.Raw = append([]byte(nil), body...)
		m.Fields = DecodeProto(body)
		out = append(out, m)
	}
	return out
}

// DecodeProto walks protobuf wire fields. Unknown or malformed fields are
// skipped with a note rather than failing the whole message.
func DecodeProto(data []byte) []Field {
	return decodeFields(data, 0)
}

func decodeFields(data []byte, depth int) []Field {
	var out []Field
	r := &wireReader{b: data}
	for r.remaining() > 0 {
		tag, ok := r.varint()
		if !ok {
			return out
		}
		num := int(tag >> 3)
		wt := int(tag & 7)
		if num == 0 || wt == 3 || wt == 4 || wt > 5 {
			return out // reserved or unusable field number / wire type
		}
		f := Field{Number: num, WireType: wt}
		switch wt {
		case 0: // varint
			v, ok := r.varint()
			if !ok {
				return out
			}
			f.Kind, f.Value = "varint", strconv.FormatUint(v, 10)
		case 1: // fixed64
			v, ok := r.fixed64()
			if !ok {
				return out
			}
			f.Kind = "fixed64"
			f.Value = "0x" + fmt.Sprintf("%016x", v)
		case 2: // length-delimited
			n, ok := r.varint()
			if !ok || n > uint64(r.remaining()) {
				return out
			}
			chunk := r.take(int(n))
			f.Kind, f.Value, f.Children = decodeLengthDelimited(chunk, depth)
		case 5: // fixed32
			v, ok := r.fixed32()
			if !ok {
				return out
			}
			f.Kind = "fixed32"
			f.Value = "0x" + fmt.Sprintf("%08x", v)
		}
		out = append(out, f)
	}
	return out
}

// decodeLengthDelimited decides whether bytes are text, a nested message,
// or opaque bytes. It prefers text when the whole chunk is printable UTF-8,
// otherwise it tries to read it as a message; if that yields nothing usable,
// the bytes are shown as hex.
func decodeLengthDelimited(chunk []byte, depth int) (kind, value string, children []Field) {
	if text, ok := printableText(chunk); ok {
		return "string", text, nil
	}
	if depth < maxDepth {
		fields := decodeFields(chunk, depth+1)
		if len(fields) > 0 {
			return "message", "", fields
		}
	}
	return "bytes", "0x" + strings.ToUpper(hexEncode(chunk)), nil
}

// printableText reports whether data reads as UTF-8 text worth showing.
func printableText(data []byte) (string, bool) {
	if len(data) == 0 {
		return "", true
	}
	if !utf8.Valid(data) {
		return "", false
	}
	s := string(data)
	control := 0
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			continue
		}
		if unicode.IsControl(r) {
			control++
		}
	}
	if control > 0 {
		return "", false
	}
	return s, true
}

// hexEncode is a small local helper to keep the import list tidy.
func hexEncode(data []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, len(data)*2)
	for i, b := range data {
		out[i*2], out[i*2+1] = digits[b>>4], digits[b&0xf]
	}
	return string(out)
}

// wireReader reads protobuf wire primitives from a byte slice.
type wireReader struct {
	b   []byte
	pos int
}

func (r *wireReader) remaining() int { return len(r.b) - r.pos }

func (r *wireReader) varint() (uint64, bool) {
	var v uint64
	var shift uint
	for i := 0; i < 10 && r.pos < len(r.b); i++ {
		b := r.b[r.pos]
		r.pos++
		v |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return v, true
		}
		shift += 7
	}
	return 0, false
}

func (r *wireReader) fixed32() (uint32, bool) {
	if r.remaining() < 4 {
		return 0, false
	}
	v := binary.LittleEndian.Uint32(r.b[r.pos : r.pos+4])
	r.pos += 4
	return v, true
}

func (r *wireReader) fixed64() (uint64, bool) {
	if r.remaining() < 8 {
		return 0, false
	}
	v := binary.LittleEndian.Uint64(r.b[r.pos : r.pos+8])
	r.pos += 8
	return v, true
}

func (r *wireReader) take(n int) []byte {
	if n > r.remaining() {
		n = r.remaining()
	}
	chunk := r.b[r.pos : r.pos+n]
	r.pos += n
	return chunk
}
