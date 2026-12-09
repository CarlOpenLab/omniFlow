package grpc

import (
	"bytes"
	"compress/gzip"
	"reflect"
	"testing"
)

// protoField builds a length-delimited string field.
func protoString(num int, s string) []byte {
	var b bytes.Buffer
	b.WriteByte(byte(num<<3 | 2))
	b.WriteByte(byte(len(s)))
	b.WriteString(s)
	return b.Bytes()
}

// protoVarint builds a varint field.
func protoVarint(num int, v uint64) []byte {
	var b bytes.Buffer
	b.WriteByte(byte(num<<3 | 0))
	for v >= 0x80 {
		b.WriteByte(byte(v&0x7f) | 0x80)
		v >>= 7
	}
	b.WriteByte(byte(v))
	return b.Bytes()
}

// grpcFrame wraps a protobuf message in the gRPC length prefix.
func grpcFrame(payload []byte, compressed bool) []byte {
	var b bytes.Buffer
	if compressed {
		b.WriteByte(1)
	} else {
		b.WriteByte(0)
	}
	lenbuf := make([]byte, 4)
	lenbuf[0] = byte(len(payload) >> 24)
	lenbuf[1] = byte(len(payload) >> 16)
	lenbuf[2] = byte(len(payload) >> 8)
	lenbuf[3] = byte(len(payload))
	b.Write(lenbuf)
	b.Write(payload)
	return b.Bytes()
}

func TestDecodeProto(t *testing.T) {
	payload := append(protoString(1, "hello"), protoVarint(2, 42)...)
	fields := DecodeProto(payload)
	if len(fields) != 2 {
		t.Fatalf("fields = %+v", fields)
	}
	if fields[0].Number != 1 || fields[0].Kind != "string" || fields[0].Value != "hello" {
		t.Errorf("field 1 = %+v", fields[0])
	}
	if fields[1].Number != 2 || fields[1].Kind != "varint" || fields[1].Value != "42" {
		t.Errorf("field 2 = %+v", fields[1])
	}
}

func TestDecodeNestedMessage(t *testing.T) {
	inner := protoString(1, "nested")
	outer := append([]byte{byte(1<<3 | 2), byte(len(inner))}, inner...)
	fields := DecodeProto(outer)
	if len(fields) != 1 || fields[0].Kind != "message" || len(fields[0].Children) != 1 {
		t.Fatalf("nested field = %+v", fields)
	}
	if fields[0].Children[0].Value != "nested" {
		t.Errorf("nested child = %+v", fields[0].Children[0])
	}
}

func TestDecodeGRPCFrame(t *testing.T) {
	payload := protoString(1, "world")
	msgs := Decode(grpcFrame(payload, false))
	if len(msgs) != 1 || msgs[0].Err != "" {
		t.Fatalf("messages = %+v", msgs)
	}
	if len(msgs[0].Fields) != 1 || msgs[0].Fields[0].Value != "world" {
		t.Errorf("decoded = %+v", msgs[0])
	}
}

func TestDecodeMultipleFrames(t *testing.T) {
	raw := append(grpcFrame(protoString(1, "a"), false), grpcFrame(protoString(1, "b"), false)...)
	msgs := Decode(raw)
	if len(msgs) != 2 {
		t.Fatalf("want 2 messages, got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].Fields[0].Value != "a" || msgs[1].Fields[0].Value != "b" {
		t.Errorf("messages = %+v", msgs)
	}
}

func TestDecodeCompressedFrame(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(protoString(1, "gzipped"))
	_ = zw.Close()
	msgs := Decode(grpcFrame(buf.Bytes(), true))
	if len(msgs) != 1 || msgs[0].Compressed != true {
		t.Fatalf("compressed messages = %+v", msgs)
	}
	if len(msgs[0].Fields) != 1 || msgs[0].Fields[0].Value != "gzipped" {
		t.Errorf("decompressed = %+v", msgs[0])
	}
}

func TestDecodeTruncated(t *testing.T) {
	msgs := Decode([]byte{0, 0, 0, 0, 10, 'x'})
	if len(msgs) != 1 || msgs[0].Err == "" {
		t.Errorf("truncated frame = %+v", msgs)
	}
}

func TestIsGRPC(t *testing.T) {
	for _, tc := range []struct {
		ct   string
		want bool
	}{
		{"application/grpc", true},
		{"application/grpc+proto", true},
		{"application/grpc-web+json", true},
		{"application/json", false},
	} {
		if got := IsGRPC(tc.ct); got != tc.want {
			t.Errorf("IsGRPC(%q) = %v, want %v", tc.ct, got, tc.want)
		}
	}
}

func TestFieldsDeterministic(t *testing.T) {
	payload := protoString(1, "x")
	a := DecodeProto(payload)
	b := DecodeProto(payload)
	if !reflect.DeepEqual(a, b) {
		t.Errorf("decoding is not deterministic: %+v vs %+v", a, b)
	}
}
