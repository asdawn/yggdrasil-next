package wire

import "testing"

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
