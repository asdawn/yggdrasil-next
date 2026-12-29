package wire

import (
	"bytes"
	"strings"
	"testing"
)

func TestReservedTextField(t *testing.T) {
	var regular Builder
	prepared := NewBuilder(MaxBody + 100)
	payload := []byte(strings.Repeat("界", 85))
	if err := regular.Str(4, string(payload)); err != nil {
		t.Fatal(err)
	}
	if err := prepared.StrBytes(4, payload); err != nil {
		t.Fatal(err)
	}
	payload[0] = '!'
	for _, invalid := range [][]byte{{0xff}, bytes.Repeat([]byte{'x'}, 256)} {
		if err := prepared.StrBytes(5, invalid); err != ErrUTF8 {
			t.Fatal(err)
		}
	}
	want, _ := regular.Bytes()
	got, err := prepared.Bytes()
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("temporary string or failed field changed encoded bytes", err)
	}
	for i := 0; i < 3; i++ {
		if err := prepared.StrBytes(5, bytes.Repeat([]byte{'x'}, 255)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := prepared.Bytes(); err != ErrBody {
		t.Fatal("body limit", err)
	}
}

func TestRoundTripHello(t *testing.T) {
	var b Builder
	b.U16(1, 2)
	b.U8(2, 1)
	b.U8(3, 1)
	if err := b.Str(4, ""); err != nil {
		t.Fatal(err)
	}
	body, err := b.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	frame, err := Encode(MsgHello, 1, body)
	if err != nil {
		t.Fatal(err)
	}
	got, n, err := Decode(frame)
	if err != nil || n != len(frame) || got.ID != MsgHello || got.Seq != 1 {
		t.Fatalf("decode %+v n=%d err=%v", got, n, err)
	}
	fs, err := Parse(got.Body)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := U16(fs[0])
	if !ok || v != 2 {
		t.Fatalf("proto_ver=%d", v)
	}
}

func TestBuilderReset(t *testing.T) {
	b := NewBuilder(144)
	for range MaxField + 1 {
		b.U8(1, 42)
	}
	if _, err := b.Bytes(); err != ErrBody {
		t.Fatal("missing field limit", err)
	}
	b.Reset()
	b.U8(3, 9)
	body, err := b.Bytes()
	if err != nil || string(body) != "\x03\x01\x09" {
		t.Fatalf("residual fields or bytes: %x %v", body, err)
	}
}

func TestRejectOversizeBody(t *testing.T) {
	_, err := Encode(MsgHello, 1, make([]byte, MaxBody+1))
	if err != ErrBody {
		t.Fatalf("err=%v", err)
	}
}

func TestRejectBadUTF8(t *testing.T) {
	var b Builder
	err := b.Str(1, string([]byte{0xff}))
	if err != ErrUTF8 {
		t.Fatalf("err=%v", err)
	}
}
