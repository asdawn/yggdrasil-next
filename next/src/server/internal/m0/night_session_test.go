package m0

import (
	"fmt"
	"net"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// 5106 nx_drink：B group_id:b item:q item_rev:q。
func drinkBody(scene uint32, group byte, iid, irev int64) []byte {
	var b wire.Builder
	b.U32(1, scene)
	_ = b.Str(2, "drink")
	b.Q(3, 1)
	b.Q(5, 1)
	b.U8(7, group)
	b.Q(8, iid)
	b.Q(10, irev)
	out, _ := b.Bytes()
	return out
}

// 5202 nx_pick：B eid:u drop_id:q drop_rev:q。
func pickBody(scene uint32, dropID, dropRev int64) []byte {
	var b wire.Builder
	b.U32(1, scene)
	_ = b.Str(2, "pick")
	b.Q(3, 1)
	b.Q(5, 1)
	b.U32(7, 0)
	b.Q(8, dropID)
	b.Q(10, dropRev)
	out, _ := b.Bytes()
	return out
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// potCount 数背包里某模板的药共几件。
func potCount(t *testing.T, db *nxstore.DB, cid int64, tpl int) int {
	t.Helper()
	rows, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, h := range rows {
		if h.Tpl == tpl && h.Container == nxstore.BoxBag {
			n += h.Qty
		}
	}
	return n
}

func bagHas(t *testing.T, db *nxstore.DB, cid int64, tpl int) bool {
	t.Helper()
	rows, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rows {
		if h.Tpl == tpl && h.Container == nxstore.BoxBag {
			return true
		}
	}
	return false
}

// TestNightDrinkPotions 覆盖 5106 喝药：满值拒绝不扣件、冷却拒绝不扣件、
// 成功喝下扣件并回血回蓝。血用狼咬耗，蓝用裂斩耗。
func TestNightDrinkPotions(t *testing.T) {
	pack := mustPack(t)
	db, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()

	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody("drink1", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("注册失败")
	}
	_ = readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody("a1b2c3d4e5f60718293a4b5c6d7e8f90", "喝甲", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cid, "grassland", 8, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	waitCell(t, c, 8, 32)

	var hpPots, mpPots []nxstore.Holding
	for i := 0; i < 2; i++ {
		if _, err := db.GiveBound(cid, 2100001, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GiveBound(cid, 2100011, 0); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rows {
		switch h.Tpl {
		case 2100001:
			hpPots = append(hpPots, h)
		case 2100011:
			mpPots = append(mpPots, h)
		}
	}
	if len(hpPots) != 2 || len(mpPots) != 2 {
		t.Fatalf("发药不齐 血%d 蓝%d", len(hpPots), len(mpPots))
	}

	// Missing both halves of item_rev is a format error, even at full HP.
	partial := drinkBody(scene, 1, hpPots[0].IID, hpPots[0].Rev)
	writeFrame(t, c, wire.MsgDrink, 1, partial[:len(partial)-12])
	waitCode(t, c, contract.CodeFormat)

	// 满血满蓝：两组都拒绝，且不扣件。
	writeFrame(t, c, wire.MsgDrink, 1, drinkBody(scene, 1, hpPots[0].IID, hpPots[0].Rev))
	waitCode(t, c, contract.CodeUnmet)
	writeFrame(t, c, wire.MsgDrink, 1, drinkBody(scene, 2, mpPots[0].IID, mpPots[0].Rev))
	waitCode(t, c, contract.CodeUnmet)
	// 药组不符：血药走蓝组被拒。
	writeFrame(t, c, wire.MsgDrink, 1, drinkBody(scene, 2, hpPots[0].IID, hpPots[0].Rev))
	waitCode(t, c, contract.CodeClosed)
	if potCount(t, db, cid, 2100001) != 2 || potCount(t, db, cid, 2100011) != 2 {
		t.Fatal("拒绝后不应扣件")
	}

	// 走到狼群，耗血耗蓝，再撤回安全营地。
	var seq uint32 = 1
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, seq, 23, 32))
	waitCell(t, c, 23, 32)
	seq++
	writeFrame(t, c, wire.MsgAction, 1, actionSkillBody(scene, seq, 101))
	waitID(t, c, wire.MsgHit)
	low := false
	for i := 0; i < 15 && !low; i++ {
		f := waitID(t, c, wire.MsgSelf)
		if int(fieldU32(t, f.Body, 17)) < 240 {
			low = true
		}
	}
	if !low {
		t.Fatal("狼群没有咬掉血")
	}
	seq++
	writeFrame(t, c, wire.MsgMove, 1, moveBody(scene, seq, 8, 32))
	waitCell(t, c, 8, 32)
	self := waitID(t, c, wire.MsgSelf)
	hp0 := int(fieldU32(t, self.Body, 17))
	mp0 := int(fieldU32(t, self.Body, 19))
	if hp0 >= 240 || mp0 >= 108 {
		t.Fatalf("回营面板应缺口 血%d 蓝%d", hp0, mp0)
	}

	// 喝血药成功，最多回 132，扣一件。
	writeFrame(t, c, wire.MsgDrink, 1, drinkBody(scene, 1, hpPots[0].IID, hpPots[0].Rev))
	self = waitID(t, c, wire.MsgSelf)
	hp1 := int(fieldU32(t, self.Body, 17))
	if hp1 != minInt(240, hp0+132) || hp1 <= hp0 {
		t.Fatalf("血 %d -> %d", hp0, hp1)
	}
	if potCount(t, db, cid, 2100001) != 1 {
		t.Fatal("喝下后应扣一件血药")
	}
	// 冷却中：第二瓶拒绝且不扣件。
	writeFrame(t, c, wire.MsgDrink, 1, drinkBody(scene, 1, hpPots[1].IID, hpPots[1].Rev))
	waitCode(t, c, contract.CodeBusy)
	if potCount(t, db, cid, 2100001) != 1 {
		t.Fatal("冷却拒绝不应扣件")
	}

	// 喝蓝药成功：回 60，扣一件；再喝拒绝。
	writeFrame(t, c, wire.MsgDrink, 1, drinkBody(scene, 2, mpPots[0].IID, mpPots[0].Rev))
	self = waitID(t, c, wire.MsgSelf)
	mp1 := int(fieldU32(t, self.Body, 19))
	if mp1 != minInt(108, mp0+60) || mp1 <= mp0 {
		t.Fatalf("蓝 %d -> %d", mp0, mp1)
	}
	if potCount(t, db, cid, 2100011) != 1 {
		t.Fatal("喝下后应扣一件蓝药")
	}
	writeFrame(t, c, wire.MsgDrink, 1, drinkBody(scene, 2, mpPots[1].IID, mpPots[1].Rev))
	waitCode(t, c, contract.CodeBusy)
	if potCount(t, db, cid, 2100011) != 1 {
		t.Fatal("冷却拒绝不应扣蓝药")
	}
}

// TestNightPartyCoinSplit 覆盖同图队员均分击杀币：两级战士组小队，
// 甲杀一只一级乳狼得 120，两人各 60。
func TestNightPartyCoinSplit(t *testing.T) {
	pack := mustPack(t)
	db, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()

	a := dial(t, srv.Addr())
	defer a.Close()
	helloOffer(t, a, contract.SupportedCaps)
	if writeRead(t, a, wire.MsgReg, authBody("splitA", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("甲注册失败")
	}
	_ = readFrame(t, a)
	rec := writeRead(t, a, wire.MsgCreate, createBody("b1c2d3e4f506172839405a6b7c8d9e01", "分甲", 1, 1, 1, 1))
	cidA := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cidA, "grassland", 8, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, a, wire.MsgSelect, selectBody(cidA, 0, false))
	sceneA := fieldU32(t, pres.Body, 5)
	waitCell(t, a, 8, 32)

	b := dial(t, srv.Addr())
	defer b.Close()
	helloOffer(t, b, contract.SupportedCaps)
	if writeRead(t, b, wire.MsgReg, authBody("splitB", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("乙注册失败")
	}
	_ = readFrame(t, b)
	rec = writeRead(t, b, wire.MsgCreate, createBody("c2d3e4f5061728394051627384950a12", "分乙", 1, 1, 1, 1))
	cidB := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cidB, "grassland", 10, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres = writeRead(t, b, wire.MsgSelect, selectBody(cidB, 0, false))
	sceneB := fieldU32(t, pres.Body, 5)
	waitCell(t, b, 10, 32)

	// 组队：甲建队、邀乙、乙接受。
	writeFrame(t, a, wire.MsgParty, 1, partyBody(sceneA, 1, 0))
	waitMember(t, a, cidA, 1)
	writeFrame(t, a, wire.MsgParty, 1, partyBody(sceneA, 2, cidB))
	waitMember(t, b, cidB, 2)
	writeFrame(t, b, wire.MsgParty, 1, partyBody(sceneB, 3, 0))
	waitMember(t, b, cidB, 1)

	// 甲走进狼群杀一只乳狼；乙留在营地但同在平原图。
	var seq uint32 = 1
	writeFrame(t, a, wire.MsgMove, 1, moveBody(sceneA, seq, 23, 32))
	waitCell(t, a, 23, 32)
	var list wire.Frame
	killed := false
	for i := 0; i < 14 && !killed; i++ {
		seq++
		writeFrame(t, a, wire.MsgAction, 1, actionBody(sceneA, seq))
		// 地面列表由场景时钟独立投影，分币写入时可能先于命中抵达。
		// 相同列表不会再次推送，不能在等待命中时丢弃它。
		until := time.Now().Add(15 * time.Second)
		for {
			if time.Now().After(until) {
				t.Fatal("未收到命中帧")
			}
			f := readFrame(t, a)
			if f.ID == wire.MsgGroundList {
				list = f
				t.Log("地面列表先于命中抵达")
			}
			if f.ID == wire.MsgHit {
				break
			}
		}
		coin, err := db.Coin(cidB)
		if err != nil {
			t.Fatal(err)
		}
		if coin > 0 {
			killed = true
			break
		}
		time.Sleep(1100 * time.Millisecond)
	}
	if !killed {
		t.Fatal("没能击杀乳狼")
	}
	if before, err := db.Coin(cidA); err != nil || before != 0 {
		t.Fatalf("killer was credited before picking up: %d %v", before, err)
	}
	// A previous kill may have left only an item. Wait for the coin projection
	// if it did not arrive before the killing blow.
	var id, rev int64
	var amount int
coins:
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if list.ID != wire.MsgGroundList {
			list = waitID(t, a, wire.MsgGroundList)
		}
		for i := byte(0); i < fieldU8(t, list.Body, 3); i++ {
			var tpl, x, y int
			if _, err := fmt.Sscanf(fieldStr(t, list.Body, 4+i), "%d,%d,%d,%d,%d,%d", &id, &rev, &tpl, &x, &y, &amount); err == nil && tpl == 0 && amount > 0 {
				break coins
			}
		}
		list.ID = 0
		id, amount = 0, 0
	}
	if amount != 60 || id == 0 {
		t.Fatal("missing killer's share", amount)
	}
	// An incomplete drop revision must leave the same pile for a retry.
	partial := pickBody(sceneA, id, rev)
	writeFrame(t, a, wire.MsgPick, 1, partial[:len(partial)-6])
	waitCode(t, a, contract.CodeFormat)
	if coin, err := db.Coin(cidA); err != nil || coin != 0 {
		t.Fatal("credited an incomplete pickup", coin, err)
	}
	writeFrame(t, a, wire.MsgPick, 1, pickBody(sceneA, id, rev))
	ack := waitID(t, a, wire.MsgPicked)
	if fieldQ(t, ack.Body, 2) != id || fieldU32(t, ack.Body, 5) != 60 {
		t.Fatal("incorrect coin receipt")
	}
	writeFrame(t, a, wire.MsgPick, 1, pickBody(sceneA, id, rev))
	waitCode(t, a, contract.CodeMissing)
	coinA, err := db.Coin(cidA)
	if err != nil {
		t.Fatal(err)
	}
	coinB, err := db.Coin(cidB)
	if err != nil {
		t.Fatal(err)
	}
	if coinA != 60 || coinB != 60 {
		t.Fatalf("一级狼 120 币应均分：甲 %d 乙 %d", coinA, coinB)
	}
}

// dropInfo 是一次落地投影的摘要。x、y 为击杀者所在格，落点与其切比雪夫距离不超过 1。
type dropInfo struct {
	id   int64
	rev  int64
	tpl  uint32
	x, y int
	land time.Time
}

func dropOf(t *testing.T, f wire.Frame, x, y int) dropInfo {
	t.Helper()
	return dropInfo{
		id:   fieldQ(t, f.Body, 7),
		rev:  fieldQ(t, f.Body, 9),
		tpl:  fieldU32(t, f.Body, 12),
		x:    x,
		y:    y,
		land: time.Now(),
	}
}

// hunter 是带自动喝药兜底的打怪会话状态。
type hunter struct {
	t         *testing.T
	c         net.Conn
	db        *nxstore.DB
	cid       int64
	scene     uint32
	seq       uint32
	ax, ay    int
	pots      []int64
	potIdx    int
	lastHp    int
	lastDrink time.Time
}

func newHunter(t *testing.T, c net.Conn, db *nxstore.DB, cid int64, scene uint32, ax, ay int) *hunter {
	t.Helper()
	for i := 0; i < 30; i++ {
		if _, err := db.GiveBound(cid, 2100001, 0); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	var pots []int64
	for _, h := range rows {
		if h.Tpl == 2100001 && h.Container == nxstore.BoxBag {
			pots = append(pots, h.IID)
		}
	}
	return &hunter{t: t, c: c, db: db, cid: cid, scene: scene, ax: ax, ay: ay, pots: pots, lastHp: 240}
}

// drink 在血线低于 140 且冷却已过时补一瓶。响应帧留给下一次读循环消化，
// 忙/满拒绝按喝药副产物忽略。
func (h *hunter) drink() {
	if h.lastHp >= 140 || h.potIdx >= len(h.pots) {
		return
	}
	if !h.lastDrink.IsZero() && time.Since(h.lastDrink) < 5200*time.Millisecond {
		return
	}
	h.lastDrink = time.Now()
	writeFrame(h.t, h.c, wire.MsgDrink, 1, drinkBody(h.scene, 1, h.pots[h.potIdx], 0))
	h.potIdx++
}

// readUntilHit 读到命中帧为止；途中记下第一件地面件投影和最新血线。
func (h *hunter) readUntilHit() (dmg int64, eid uint32, drop *wire.Frame) {
	t := h.t
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(t, h.c)
		switch f.ID {
		case wire.MsgDrop:
			if drop == nil {
				fr := f
				drop = &fr
			}
		case wire.MsgSelf:
			h.lastHp = int(fieldU32(t, f.Body, 17))
		case wire.MsgReject:
			if code := fieldU16(t, f.Body, 3); code != contract.CodeBusy && code != contract.CodeUnmet {
				t.Fatalf("被拒 %d", code)
			}
		case wire.MsgHit:
			return fieldQ(t, f.Body, 9), fieldU32(t, f.Body, 4), drop
		}
	}
	t.Fatal("没有命中帧")
	return
}

func (h *hunter) swing() (int64, uint32, *wire.Frame) {
	h.seq++
	writeFrame(h.t, h.c, wire.MsgAction, 1, actionBody(h.scene, h.seq))
	return h.readUntilHit()
}

func (h *hunter) cast(skill uint32) (int64, uint32, *wire.Frame) {
	h.seq++
	writeFrame(h.t, h.c, wire.MsgAction, 1, actionSkillBody(h.scene, h.seq, skill))
	return h.readUntilHit()
}

func (h *hunter) finish(drop *wire.Frame) dropInfo {
	if fieldU8(h.t, drop.Body, 15) != 1 {
		h.t.Fatalf("本人投影优先级应为 1，实为 %d", fieldU8(h.t, drop.Body, 15))
	}
	return dropOf(h.t, *drop, h.ax, h.ay)
}

// hunt 在农田狼群 deterministically 打出一件地面掉落：
// 先自由杀两只乳狼（途中随机掉落就直接用），对最后一只用裂斩（固定 31 伤）
// 削血到 31 以内，再用 night.Basis 预定一个三连必掉落的拍点补刀。
func (h *hunter) hunt() dropInfo {
	t := h.t
	cum := map[uint32]int64{}
	coin := int64(0)
	for i := 0; i < 40 && coin < 240; i++ {
		h.drink()
		dmg, eid, drop := h.swing()
		if drop != nil {
			return h.finish(drop)
		}
		if eid != 0 && dmg > 0 {
			cum[eid] += dmg
		}
		var err error
		coin, err = h.db.Coin(h.cid)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(1100 * time.Millisecond)
	}
	if coin < 240 {
		t.Fatalf("没能杀掉两只乳狼 coin=%d", coin)
	}
	var surv uint32
	hp := int64(-1)
	for eid := uint32(1); eid <= 3; eid++ {
		if cum[eid] < 80 {
			surv = eid
			hp = 80 - cum[eid]
			break
		}
	}
	if surv == 0 || hp <= 0 {
		t.Fatalf("找不到幸存乳狼 cum=%v", cum)
	}
	// 削血到 1..31，让预定拍点的裂斩正好致死。
	for tries := 0; hp > 31; tries++ {
		if tries > 8 {
			t.Fatalf("削血收不住 hp=%d", hp)
		}
		h.drink()
		time.Sleep(time.Second)
		dmg, eid, drop := h.cast(101)
		if drop != nil {
			return h.finish(drop)
		}
		if eid == surv && dmg > 0 {
			hp -= dmg
		} else if eid != 0 && eid != surv {
			t.Fatalf("削血打错目标 eid=%d 幸存=%d", eid, surv)
		}
	}
	// 对拍：拿服务器当前拍，扫一个三连必掉落的拍点。
	writeFrame(t, h.c, wire.MsgPing, 1, u32Body(1, 7))
	pong := waitID(t, h.c, wire.MsgPong)
	t0 := int64(fieldU32(t, pong.Body, 2))
	tau0 := time.Now()
	sat := func(tk int64) bool {
		return night.Basis(h.cid, surv, int(tk), "gear") < 300 ||
			night.Basis(h.cid, surv, int(tk), "pot") < 2000
	}
	// 裂斩补刀现在带 4 拍前摇（V06/01）：出手拍 b 落在 target-1/target，
	// 击杀结算拍在 [b+4,b+6]，窗口四拍都必须保证掉落。
	satWin := func(tk int64) bool {
		for d := int64(3); d <= 6; d++ {
			if !sat(tk + d) {
				return false
			}
		}
		return true
	}
	target := int64(-1)
	for tk := t0 + 25; tk < t0+4000; tk++ {
		if satWin(tk) {
			target = tk
			break
		}
	}
	if target < 0 {
		t.Fatal("扫不到必掉落拍点")
	}
	// +10ms 偏置：避免出手帧提前一拍到达，落到窗口之外。
	send := tau0.Add(time.Duration(target-1-t0)*50*time.Millisecond + 10*time.Millisecond)
	for {
		now := time.Now()
		if !now.Before(send) {
			break
		}
		h.drink()
		if send.Sub(now) > 20*time.Millisecond {
			time.Sleep(10 * time.Millisecond)
		}
	}
	_, eid, drop := h.cast(101)
	if drop == nil {
		t.Fatalf("预定拍点 %d 补刀没掉落 eid=%d surv=%d hp=%d 血线=%d", target, eid, surv, hp, h.lastHp)
	}
	return h.finish(drop)
}

// waitDropFor 从缓冲帧里捞出指定地面件的投影页。
func waitDropFor(t *testing.T, c net.Conn, id int64) wire.Frame {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(t, c)
		if f.ID == wire.MsgDrop && fieldQ(t, f.Body, 7) == id {
			return f
		}
	}
	t.Fatalf("超时，没有地面件 %d 的投影", id)
	return wire.Frame{}
}

// TestNightGroundDropProtect 覆盖地面件权属窗口：外人 10 秒内拾取被拒 1004，
// 自由期后同一外人拾取成功入包。
func TestNightGroundDropProtect(t *testing.T) {
	pack := mustPack(t)
	db, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()

	a := dial(t, srv.Addr())
	defer a.Close()
	helloOffer(t, a, contract.SupportedCaps)
	if writeRead(t, a, wire.MsgReg, authBody("pickA", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("甲注册失败")
	}
	_ = readFrame(t, a)
	rec := writeRead(t, a, wire.MsgCreate, createBody("d3e4f506172839405162738495a6b718", "拾甲", 1, 1, 1, 1))
	cidA := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cidA, "grassland", 23, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, a, wire.MsgSelect, selectBody(cidA, 0, false))
	sceneA := fieldU32(t, pres.Body, 5)
	waitCell(t, a, 23, 32)

	b := dial(t, srv.Addr())
	defer b.Close()
	helloOffer(t, b, contract.SupportedCaps)
	if writeRead(t, b, wire.MsgReg, authBody("pickB", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("乙注册失败")
	}
	_ = readFrame(t, b)
	rec = writeRead(t, b, wire.MsgCreate, createBody("e4f5061728394051627384950a1b2c39", "拾乙", 1, 1, 1, 1))
	cidB := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cidB, "grassland", 15, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres = writeRead(t, b, wire.MsgSelect, selectBody(cidB, 0, false))
	sceneB := fieldU32(t, pres.Body, 5)
	waitCell(t, b, 15, 32)

	h := newHunter(t, a, db, cidA, sceneA, 23, 32)
	info := h.hunt()

	// 乙也收到投影，且作为外人优先级为 4 无权。
	seen := waitDropFor(t, b, info.id)
	if fieldU8(t, seen.Body, 15) != 4 {
		t.Fatalf("外人投影优先级应为 4，实为 %d", fieldU8(t, seen.Body, 15))
	}

	// 乙走到落点旁（甲的格子），保护窗内拾取应拒 1004。
	writeFrame(t, b, wire.MsgMove, 1, moveBody(sceneB, 1, 23, 32))
	waitCell(t, b, 23, 32)
	writeFrame(t, b, wire.MsgPick, 1, pickBody(sceneB, info.id, info.rev))
	waitCode(t, b, contract.CodeOwner)
	if bagHas(t, db, cidB, int(info.tpl)) {
		t.Fatal("保护窗内不应拾到")
	}

	// 等到落地 11 秒（自由期）再拾，应成功入包。
	if wait := time.Until(info.land.Add(11 * time.Second)); wait > 0 {
		time.Sleep(wait)
	}
	writeFrame(t, b, wire.MsgPick, 1, pickBody(sceneB, info.id, info.rev))
	deadline := time.Now().Add(5 * time.Second)
	for !bagHas(t, db, cidB, int(info.tpl)) {
		if time.Now().After(deadline) {
			t.Fatal("自由期拾取没有入包")
		}
		time.Sleep(100 * time.Millisecond)
	}
	// 同一件再拾应报不存在。
	writeFrame(t, b, wire.MsgPick, 1, pickBody(sceneB, info.id, info.rev))
	waitCode(t, b, contract.CodeMissing)
}

// TestNightGroundLocker 覆盖满包拾取转待领柜：拾取时包满则件进柜（持久化投影
// container=3），包腾出空位后用 5201 verb=10 取柜入包，重复取柜报 1019。
func TestNightGroundLocker(t *testing.T) {
	pack := mustPack(t)
	db, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()

	a := dial(t, srv.Addr())
	defer a.Close()
	helloOffer(t, a, contract.SupportedCaps)
	if writeRead(t, a, wire.MsgReg, authBody("lockA", "secret")).ID != wire.MsgAuthOK {
		t.Fatal("注册失败")
	}
	_ = readFrame(t, a)
	rec := writeRead(t, a, wire.MsgCreate, createBody("f5061728394a5b6c7d8e9f0011223344", "柜甲", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	if err := db.SavePlace(cid, "grassland", 23, 32, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, a, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	waitCell(t, a, 23, 32)

	h := newHunter(t, a, db, cid, scene, 23, 32)
	info := h.hunt()

	// Exercise the same-template case on the common starter sword drop too.
	if info.tpl == 1001001 {
		if _, err := db.GiveBound(cid, int(info.tpl), 0); err != nil {
			t.Fatal(err)
		}
	}
	// 塞满背包 48 格。
	for i := 0; i < 60; i++ {
		if _, err := db.GiveBound(cid, 9000001, 0); err != nil {
			break
		}
	}
	rows, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, h := range rows {
		if h.Container == nxstore.BoxBag {
			n++
		}
	}
	if n != 48 {
		t.Fatalf("背包应满 48 格，实为 %d", n)
	}

	// newHunter carries 30 unbound small life potions. A bound potion drop
	// can share that template, so verify the actual change in bag quantity.
	countDrop := func(items []nxstore.Holding) int {
		qty := 0
		for _, h := range items {
			if h.Container == nxstore.BoxBag && h.Tpl == int(info.tpl) {
				qty += h.Qty
			}
		}
		return qty
	}
	before := countDrop(rows)
	t.Logf("ground template=%d preexisting quantity=%d", info.tpl, before)
	bagQuantity := func() int {
		t.Helper()
		items, err := db.Holdings(cid)
		if err != nil {
			t.Fatal(err)
		}
		return countDrop(items)
	}

	// 满包拾取：件应进待领柜，投影 container=3。
	writeFrame(t, a, wire.MsgPick, 1, pickBody(scene, info.id, info.rev))
	var slot, total uint32
	var iid, revision int64
	deadline := time.Now().Add(5 * time.Second)
	for slot == 0 {
		if time.Now().After(deadline) {
			t.Fatal("超时，没有待领柜投影")
		}
		f := readFrame(t, a)
		if f.ID == wire.MsgSelf {
			total, _ = wire.U32(fieldMap(t, f.Body)[60])
		}
		if f.ID == wire.MsgCell && fieldQ(t, f.Body, 7) == nxstore.BoxLocker && fieldU32(t, f.Body, 15) == info.tpl {
			slot = fieldU32(t, f.Body, 9)
			iid = fieldQ(t, f.Body, 11)
			revision = fieldQ(t, f.Body, 13)
		}
	}
	if total != 1 || iid <= 0 || revision != 1 {
		t.Fatalf("暂存快照错误 total=%d iid=%d revision=%d", total, iid, revision)
	}
	receipt := waitID(t, a, wire.MsgPicked)
	if fieldQ(t, receipt.Body, 2) != info.id || fieldU8(t, receipt.Body, 6) != nxstore.BoxLocker {
		t.Fatal("拾取回执缺少暂存标记")
	}
	if qty := bagQuantity(); qty != before {
		t.Fatalf("满包暂存时包内数量不应变化，拾取前 %d，拾取后 %d", before, qty)
	}
	// 地面件已收走，再拾报不存在。
	writeFrame(t, a, wire.MsgPick, 1, pickBody(scene, info.id, info.rev))
	waitCode(t, a, contract.CodeMissing)
	// 包仍满，取柜应拒 1012 且件留在柜里。
	writeFrame(t, a, wire.MsgItem, 1, itemBody(scene, 10, nxstore.BoxLocker, slot, 0, 0))
	waitCode(t, a, contract.CodeSpace)

	// 腾一格再取柜：应入包。
	for _, h := range rows {
		if h.Tpl == 9000001 && h.Container == nxstore.BoxBag {
			if _, err := db.Consume(cid, h.IID, 0); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	writeFrame(t, a, wire.MsgItem, 1, versionedItemBody(scene, 10, nxstore.BoxLocker, slot, 0, 0, iid, revision+1))
	waitCode(t, a, contract.CodeRevision)
	writeFrame(t, a, wire.MsgItem, 1, versionedItemBody(scene, 10, nxstore.BoxLocker, slot, 0, 0, iid, revision))
	deadline = time.Now().Add(5 * time.Second)
	for qty := bagQuantity(); qty != before+1; qty = bagQuantity() {
		if qty > before+1 || time.Now().After(deadline) {
			t.Fatalf("取柜入包数量 %d，期望 %d", qty, before+1)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// 同一柜位再取应报不存在。
	writeFrame(t, a, wire.MsgItem, 1, itemBody(scene, 10, nxstore.BoxLocker, slot, 0, 0))
	waitCode(t, a, contract.CodeMissing)
}
