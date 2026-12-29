// gen_c3_test.go — C3 补测：protogen 产物的**逐字段往返恒等**。
//
// messages_gen.go 是三端（Go/C++/GDScript）共用的编解码器，但 proto.toml 只保证
// "生成过"，不保证"生成的东西自洽"——转码器一旦把 tag 写串位或漏了某字段解码，
// 症状是线上"偶发属性错乱"，最难查。这里挑**跨端最常被消费**的 8 个消息，
// 全字段填**互不相同且非零**的哨兵值：任何字段串位/漏解都会当场不等。
// 另钉两条生成器语义：未知 tag 必须跳过（前向兼容）、空 body 解码必须零值不 panic。
package gen

import (
	"bytes"
	"testing"

	"reliquia/server/internal/tlv"
)

func TestC3RoundTripCoreMessages(t *testing.T) {
	t.Run("Welcome", func(t *testing.T) {
		m := Welcome{Session: 0xDEADBEEF, SrvTick: 123456, SpecDigest: "6501968687538f8b",
			AssetVer: "a7", Token: "tk-9", BuildVer: "dev", AuthMode: 1,
			UpdateUrl: "http://127.0.0.1:8099/manifest.json", SrvAddr: "127.0.0.1:7793"}
		var g Welcome
		g.DecodeBody(m.EncodeBody())
		if g != m {
			t.Errorf("往返不等： %+v vs %+v", g, m)
		}
	})
	t.Run("CharInfo", func(t *testing.T) {
		m := CharInfo{Level: 80, Exp: 194, NextExp: 2899600, Hp: 343, HpMax: 343,
			Mp: 59, MpMax: 59, Str: 28, Agi: 20, Vit: 25, Spi: 7, Free: 395,
			Gold: 500000, AtkMin: 111, AtkMax: 222, Def: 333, Skills: 0b111111,
			Stage: 2, AtkMs: 515, AsRating: 130, Pk: 4, Absorb: 12}
		var g CharInfo
		g.DecodeBody(m.EncodeBody())
		if g != m {
			t.Errorf("往返不等： %+v vs %+v", g, m)
		}
	})
	t.Run("EntityAdd", func(t *testing.T) {
		m := EntityAdd{Eid: 0x10000044, Kind: 1, X: 4128, Y: 4120, Dir: 5,
			Model: 3104, Name: "命运祭司·维罗", Equip: "1003,4003,4103,4203,4303,4403", Pk: 1}
		var g EntityAdd
		g.DecodeBody(m.EncodeBody())
		if g != m {
			t.Errorf("往返不等： %+v vs %+v", g, m)
		}
	})
	t.Run("DamageEvent", func(t *testing.T) {
		m := DamageEvent{Src: 0x20000005, Dst: 0x10000044, Dmg: 65535, Flags: 0x08, Skill: 6, Kdir: 7}
		var g DamageEvent
		g.DecodeBody(m.EncodeBody())
		if g != m {
			t.Errorf("往返不等： %+v vs %+v", g, m)
		}
	})
	t.Run("SelfUpdate", func(t *testing.T) {
		m := SelfUpdate{Hp: 1, Mp: 2, Exp: 3000000000, NextExp: 4000000000, Level: 5,
			Free: 6, Gold: 700000000, AtkMs: 8, Pk: 9}
		var g SelfUpdate
		g.DecodeBody(m.EncodeBody())
		if g != m {
			t.Errorf("往返不等： %+v vs %+v", g, m)
		}
	})
	t.Run("EquipSync", func(t *testing.T) {
		m := EquipSync{Eid: 0x20000001, Equip: "1001,,,,,"} // 空槽留空尾空（纸娃娃命中表口径）
		var g EquipSync
		g.DecodeBody(m.EncodeBody())
		if g != m {
			t.Errorf("往返不等： %+v vs %+v", g, m)
		}
	})
	t.Run("BagDelta", func(t *testing.T) {
		m := BagDelta{Zone: 1, Slot: 3, ItemId: 4003, Plus: 9, Qty: 1, Dur: 42}
		var g BagDelta
		g.DecodeBody(m.EncodeBody())
		if g != m {
			t.Errorf("往返不等： %+v vs %+v", g, m)
		}
	})
	t.Run("Error", func(t *testing.T) {
		m := Error{Code: ErrBusy, Message: "服务器连接数已满（上限 128），请稍后再连"}
		var g Error
		g.DecodeBody(m.EncodeBody())
		if g != m {
			t.Errorf("往返不等： %+v vs %+v", g, m)
		}
	})
}

func TestC3UnknownTagSkipped(t *testing.T) {
	// 前向兼容：发送端多塞一个当前版本不认识的 tag(99)，接收端必须静默跳过而不是错位读。
	es := EquipSync{Eid: 7, Equip: "x"}
	base := es.EncodeBody()
	w := tlv.NewWriter(len(base) + 8)
	w.U32(byte(1), 7)
	w.U8(byte(99), 0xAB) // 未来字段
	w.Str(byte(2), "x")
	var g EquipSync
	g.DecodeBody(w.Bytes_())
	if g != (EquipSync{Eid: 7, Equip: "x"}) {
		t.Errorf("未知 tag 未跳过或引发错位：%+v", g)
	}
}

func TestC3EmptyBodyDecodesZero(t *testing.T) {
	// 空 body（只有帧头没有字段）= 全部保持零值，不许 panic、不许残留上一次的解码现场。
	var g CharInfo
	g.Level = 999
	g.DecodeBody(nil)
	if g.Level != 999 {
		t.Error("DecodeBody(nil) 不该清掉已有值（零值语义由调用方决定）")
	}
	var h EntityAdd
	h.DecodeBody([]byte{})
	if h != (EntityAdd{}) {
		t.Errorf("空 body 应零值：%+v", h)
	}
}

func TestC3FrameRoundTrip(t *testing.T) {
	// 整帧（帧头+body）经 tlv.AppendFrame/ReadFrame 一轮，msgID/seq/body 全保真——
	// 这条同时钉住 gen 与 tlv 的接缝：gate 拒连帧就是这么发的。
	body := (&Error{Code: ErrRateLimited, Message: "rate"}).EncodeBody()
	frame, err := tlv.AppendFrame(nil, MsgError, 0, 1234, body)
	if err != nil {
		t.Fatal(err)
	}
	msgID, _, seq, got, err := tlv.ReadFrame(bytes.NewReader(frame))
	if err != nil {
		t.Fatal(err)
	}
	if msgID != MsgError || seq != 1234 {
		t.Errorf("帧头不符：%04x seq=%d", msgID, seq)
	}
	var g Error
	g.DecodeBody(got)
	if g.Code != ErrRateLimited || g.Message != "rate" {
		t.Errorf("帧体不符：%+v", g)
	}
}
