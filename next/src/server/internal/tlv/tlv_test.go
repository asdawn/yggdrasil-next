package tlv

// P6 C3：TLV 是全网唯一编码层（PC/掌机/服务端同式）， fuzz 与 -race 的入口就钉在这里。
// 判据写在《TODO_上线版本》C3：fuzz 10min 无 panic。单测先钉三条不变量，
// fuzz 才有" fuzz 出来能看懂"的对错锚：
//
//	① 写→Check→读 往返恒等（tag 序、值、空串、空 bytes、最大 u32）；
//	② Check 是 Reader 的前置闸门：Check 过的字节，Reader 遍历必终止、不越界、不 panic；
//	③ AppendFrame/ReadFrame 往返恒等；截断/长度伪造的帧 ReadFrame 只报错不 panic。

import (
	"bytes"
	"math"
	"testing"
)

func body(t *testing.T) []byte {
	t.Helper()
	w := NewWriter(64)
	w.U8(1, 0xFE)
	w.U16(2, 0xBEEF)
	w.U32(3, math.MaxUint32)
	w.Str(4, "遗迹传说·霜鸣谷")
	w.Bytes(5, nil) // 空 payload 合法
	w.U32(6, 0)
	return w.Bytes_()
}

func TestTLVRoundTrip(t *testing.T) {
	b := body(t)
	if err := Check(b); err != nil {
		t.Fatalf("自己写的 body 过不了 Check：%v", err)
	}
	r := NewReader(b)
	var n int
	for r.Next() {
		switch r.Tag_ {
		case 1:
			if v := r.U8(); v != 0xFE {
				t.Errorf("U8 tag1 = %#x", v)
			}
		case 2:
			if v := r.U16(); v != 0xBEEF {
				t.Errorf("U16 tag2 = %#x", v)
			}
		case 3:
			if v := r.U32(); v != math.MaxUint32 {
				t.Errorf("U32 tag3 = %#x", v)
			}
		case 4:
			if s := r.Str(); s != "遗迹传说·霜鸣谷" {
				t.Errorf("Str tag4 = %q", s)
			}
		case 5:
			if len(r.Value) != 0 {
				t.Errorf("tag5 应为空 payload，得 %d B", len(r.Value))
			}
		case 6:
			if v := r.U32(); v != 0 {
				t.Errorf("U32 tag6 = %#x", v)
			}
		}
		n++
	}
	if r.pos != len(b) {
		t.Fatalf("Reader 停在了 %d/%d（Check 过就该走完）", r.pos, len(b))
	}
	if n != 6 {
		t.Fatalf("读到 %d 个字段，应 6", n)
	}
}

func TestCheckRejects(t *testing.T) {
	good := body(t)
	for _, tc := range []struct {
		name string
		mut  func([]byte) []byte
	}{
		{"截断半个字段头", func(b []byte) []byte { return b[:len(b)-1] }},
		{"payload 长度伪造到越界", func(b []byte) []byte {
			b = append([]byte{}, b...)
			// 第一个字段：tag(1)+len(1)；把 len 改成 200
			if len(b) > 2 {
				b[1] = 200
			}
			return b
		}},
		{"字段数超 MaxFields", func([]byte) []byte {
			w := NewWriter(512)
			for i := 0; i < MaxFields+1; i++ {
				w.U8(byte(i%255)+1, 1)
			}
			return w.Bytes_()
		}},
	} {
		if err := Check(tc.mut(good)); err == nil {
			t.Errorf("%s：Check 应报错却过了", tc.name)
		}
	}
	if err := Check(nil); err != nil {
		t.Errorf("空 body 应合法（零字段），得 %v", err)
	}
}

func TestFrameRoundTrip(t *testing.T) {
	body := []byte("hello 遗迹")
	buf, err := AppendFrame(nil, 0x0081, 3, 7, body)
	if err != nil {
		t.Fatalf("AppendFrame：%v", err)
	}
	mid, flags, seq, got, err := ReadFrame(bytes.NewReader(buf))
	if err != nil {
		t.Fatalf("ReadFrame：%v", err)
	}
	if mid != 0x0081 || flags != 3 || seq != 7 || !bytes.Equal(got, body) {
		t.Errorf("帧往返不等：id=%#x flags=%d seq=%d body=%q", mid, flags, seq, got)
	}
	// 截断帧：只报错，不 panic
	for i := 0; i < len(buf); i++ {
		if _, _, _, _, err := ReadFrame(bytes.NewReader(buf[:i])); err == nil {
			t.Errorf("截断到 %d B 的帧应报错", i)
		}
	}
}

// FuzzTLV：任意字节喂进三道入口（Check / Reader 遍历 / ReadFrame），
// 只要求"不 panic、不死循环"。Check 通过的输入再走一遍 Reader，
// 把"闸门说合法但解析器越界"这类不一致也 fuzz 出来。
func FuzzTLV(f *testing.F) {
	f.Add(body(&testing.T{}))
	f.Add([]byte{})
	f.Add([]byte{1, 1, 9})
	f.Add([]byte{0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, b []byte) {
		if err := Check(b); err == nil {
			r := NewReader(b)
			for r.Next() {
				_ = r.Value
			}
		}
		_, _, _, _, _ = ReadFrame(bytes.NewReader(b))
	})
}
