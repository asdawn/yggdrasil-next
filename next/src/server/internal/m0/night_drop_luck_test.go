package m0

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

// TestNightDropLuckWeights 真实连接在农田杀乳狼，验证掉落换接 night 权重表
// （luck.go RollGear/FinalBP，luck 会话恒 0）后行为与 M1_掉落表一致：
// 只可能掉本职 1 级白主手 Gear(1,1)、小生命药或小法力药（1 级狼小瓶档），
// 不出现表外模板。定点补刀与地面保护手法沿用 hunter（night_session_test.go）。
func TestNightDropLuckWeights(t *testing.T) {
	pack := mustPack(t)
	db, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()

	c := dial(t, srv.Addr())
	defer c.Close()
	// 只测基础权重表。开启迷宫后，另一次独立判定可能先投影一张野外藏宝图。
	// 额外掉落走 gate 的迷宫测试，不把图纸当成普通掉落放宽下面的断言。
	helloOffer(t, c, contract.SupportedCaps&^contract.BitMaze)
	if writeRead(t, c, wire.MsgReg, authBody("luckW", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("注册失败")
	}
	_ = readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("0a1b2c3d4e5f60718293a4b5c6d7e8f9", "权甲", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cid, "grassland", 23, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	waitCell(t, c, 23, 32)

	h := newHunter(t, c, db, cid, scene, 23, 32)
	info := h.hunt()

	// 无幸运口径（luck=0）下 V11 品质一律转白：装备行只出战士 1 级白主手，
	// 药行 1..39 级只出小瓶。掉出任何表外模板都算权重表接线错了。
	// hunt()→finish() 已同时验本人投影 priority=1（地面权属不回归）。
	switch int(info.tpl) {
	case night.Gear(1, 1), 2100001, 2100011:
	default:
		t.Fatalf("掉落模板 %d 不在首夜表内（白主手 %d/小生命药/小法力药）", info.tpl, night.Gear(1, 1))
	}
}
