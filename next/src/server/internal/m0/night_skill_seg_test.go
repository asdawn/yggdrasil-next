package m0

import (
	"net"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

// TestNightSkillSegments 覆盖 V06/01 战斗细化：前摇（按下 b 到生效 e=b+Wind）、
// 多段伤害（段拍=e+偏移，每段一帧 5186）、冷却自 e 起算、前摇中移动取消
// 零扣零 CD（C03 §1/§2.2）。三条真实连接：战士打乳狼验单段与冷却，
// 弓手 302 箭雨验三段拍距，法师 203 流星验延迟单段与前摇中忙拒绝。
func TestNightSkillSegments(t *testing.T) {
	pack := mustPack(t)
	db, dir := openDB(t)
	srv := listen(t, pack, dir)
	defer srv.Close()

	// 战士（23,32）贴乳狼群；101 前摇 4 段 @0；10 级 + kit=1 第二本解锁 102（D 段多目标）。
	w := newSegChar(t, db, srv, "segW", "d1e2f304152637485960718293a4b5c6", "段战", 1, 1, 1, 10, 1, 23, 32)
	// 弓手（47,16）在鼠巢旁。田鼠偷粮后会跑回 (48,16)，留在箭雨半径内；302 要 10 级和第二本（kit&3=1）。
	a := newSegChar(t, db, srv, "segA", "e2f304152637485960718293a4b5c6d7", "段弓", 2, 2, 3, 10, 1, 47, 16)
	// 法师（45,48）对野狼群；203 要 20 级和路口本（kit&4，取 kit=5）。
	m := newSegChar(t, db, srv, "segM", "f304152637485960718293a4b5c6d7e8", "段法", 1, 1, 2, 20, 5, 45, 48)

	// A) 单段技能：5185 回执带 b/e，e-b=Wind=4；5186 段拍==e，伤害>0。
	f := w.cast(101)
	if fieldU32(t, f.Body, 5) != 101 || fieldU8(t, f.Body, 6) != 1 {
		t.Fatalf("cast 回执字段不对 skill=%d phase=%d", fieldU32(t, f.Body, 5), fieldU8(t, f.Body, 6))
	}
	b1 := fieldQ(t, f.Body, 7)
	e1 := fieldQ(t, f.Body, 9)
	if e1-b1 != 4 {
		t.Fatalf("101 前摇 %d 拍，C03 表为 4", e1-b1)
	}
	seq1 := w.seq
	hit := w.waitHitSeq(seq1, 101)
	if fieldQ(t, hit.Body, 6) != e1 {
		t.Fatalf("101 段拍 %d，应等于 e=%d", fieldQ(t, hit.Body, 6), e1)
	}
	if dmg := fieldQ(t, hit.Body, 9); dmg <= 0 {
		t.Fatalf("101 应见血，实为 %d", dmg)
	}

	// B) 冷却自 e 起算：CD=18，castNext=e1+18=b1+22。
	// b1+18 出手应拒 1016（若是自 b 起算此刻已放行），b1+22 起放行。
	tk := w.waitTick(b1 + 18)
	if tk > b1+20 {
		t.Fatalf("没赶上冷却断言窗，拍 %d（上限 %d）", tk, b1+20)
	}
	w.castWantCode(101, contract.CodeClosed)
	w.waitTick(b1 + 22)
	f = w.cast(101)
	e3 := fieldQ(t, f.Body, 9)
	seq3 := w.seq
	hit = w.waitHitSeq(seq3, 101)
	if fieldQ(t, hit.Body, 6) != e3 {
		t.Fatalf("101 第二次段拍 %d，应等于 e=%d", fieldQ(t, hit.Body, 6), e3)
	}
	if dmg := fieldQ(t, hit.Body, 9); dmg <= 0 {
		t.Fatalf("101 第二次应见血，实为 %d", dmg)
	}
	_, mpB := waitSelf(t, w.c)

	// C) 前摇中移动接管即取消：零扣蓝、零 CD（C03 §2.2）。
	w.waitTick(e3 + 18)
	f = w.cast(101)
	seq4 := w.seq
	if fieldQ(t, f.Body, 9)-fieldQ(t, f.Body, 7) != 4 {
		t.Fatal("取消场的前摇拍数不对")
	}
	w.seq++
	writeFrame(t, w.c, wire.MsgMove, 1, moveBody(w.scene, w.seq, 24, 33))
	w.waitMoveNoHit(24, 33, seq4)
	_, mpC := waitSelf(t, w.c)
	if mpC != mpB {
		t.Fatalf("前摇取消不应扣蓝：%d -> %d", mpB, mpC)
	}
	// 零 CD：取消后立刻再放，应直接拿到新的 cast 回执。
	f = w.cast(101)
	e5 := fieldQ(t, f.Body, 9)
	if e5-fieldQ(t, f.Body, 7) != 4 {
		t.Fatal("取消后重放的前摇拍数不对")
	}
	// 重放的忙窗（e+Rec=5）过完再进 D 段。
	w.waitTick(e5 + 5)

	// 弓手 302 箭雨：前摇 6，三段 @0,10,20，每段独立 5186，拍距 10/10。
	f = a.cast(302)
	if fieldU32(t, f.Body, 5) != 302 {
		t.Fatalf("弓手 cast 技能 %d", fieldU32(t, f.Body, 5))
	}
	bA := fieldQ(t, f.Body, 7)
	eA := fieldQ(t, f.Body, 9)
	if eA-bA != 6 {
		t.Fatalf("302 前摇 %d 拍，C03 表为 6", eA-bA)
	}
	seqA := a.seq
	for i, want := range []int64{eA, eA + 10, eA + 20} {
		if n := a.collectSeg(seqA, 302, want); n < 1 {
			t.Fatalf("302 第 %d 段没有命中帧", i+1)
		}
	}

	// 法师 203 流星：前摇 8，唯一伤害段 @20；前摇中再出手应拒 1007 忙。
	f = m.cast(203)
	bM := fieldQ(t, f.Body, 7)
	eM := fieldQ(t, f.Body, 9)
	if eM-bM != 8 {
		t.Fatalf("203 前摇 %d 拍，C03 表为 8", eM-bM)
	}
	seqM := m.seq
	m.seq++
	writeFrame(t, m.c, wire.MsgAction, 1, actionBody(m.scene, m.seq))
	waitCode(t, m.c, contract.CodeBusy)
	if n := m.collectSeg(seqM, 203, eM+20); n < 1 {
		t.Fatal("203 没有命中帧")
	}
	// D) 多目标形状结算（V06/03）：102 旋风扫圆 2/6 打乳狼群，同段多目标
	// 每目标一帧 5186、同段拍、见血、不重复目标。
	f = w.cast(102)
	eD := fieldQ(t, f.Body, 9)
	if eD-fieldQ(t, f.Body, 7) != 6 {
		t.Fatalf("102 前摇 %d 拍，C03 表为 6", eD-fieldQ(t, f.Body, 7))
	}
	if n := w.collectSeg(w.seq, 102, eD); n < 2 {
		t.Fatalf("102 圆 2/6 乳狼群应命中 ≥2 目标，实 %d", n)
	}
}

// segChar 是段数/前摇测试的一条会话夹具。
type segChar struct {
	t     *testing.T
	c     net.Conn
	cid   int64
	scene uint32
	seq   uint32
}

// newSegChar 建号、抬等级发书（夹具通道）、落位平原后进场。
func newSegChar(t *testing.T, db *nxstore.DB, srv *gate.NxServer, acct, hash, name string, look, sex, job, level, kit, x, y int) *segChar {
	t.Helper()
	c := dial(t, srv.Addr())
	helloOffer(t, c, contract.SupportedCaps)
	if writeRead(t, c, wire.MsgReg, authBody(acct, "secret")).ID != wire.MsgAuthOK {
		t.Fatalf("%s 注册失败", acct)
	}
	_ = readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody(hash, name, 1, look, sex, job))
	cid := fieldQ(t, rec.Body, 6)
	if level > 0 {
		if err := db.SetLevel(cid, level); err != nil {
			t.Fatal(err)
		}
	}
	if kit != 0 {
		if err := db.SaveTrail(cid, 0, 0, kit); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SavePlace(cid, "grassland", x, y, 0, 0); err != nil {
		t.Fatal(err)
	}
	pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
	scene := fieldU32(t, pres.Body, 5)
	waitCell(t, c, x, y)
	p := &segChar{t: t, c: c, cid: cid, scene: scene}
	t.Cleanup(func() { c.Close() })
	return p
}

// cast 发一次技能出手，必须拿到 5185 回执；被拒立刻失败。
func (p *segChar) cast(skill uint32) wire.Frame {
	p.t.Helper()
	p.seq++
	writeFrame(p.t, p.c, wire.MsgAction, 1, actionSkillBody(p.scene, p.seq, skill))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(p.t, p.c)
		switch f.ID {
		case wire.MsgCast:
			if got := fieldU32(p.t, f.Body, 2); got != p.seq {
				p.t.Fatalf("cast 回执 seq %d，期望 %d", got, p.seq)
			}
			return f
		case wire.MsgReject:
			p.t.Fatalf("技能 %d 被拒 %d", skill, fieldU16(p.t, f.Body, 3))
		}
	}
	p.t.Fatalf("超时，没有技能 %d 的 cast 回执", skill)
	return wire.Frame{}
}

// castWantCode 发一次技能出手，期望指定拒绝码（冷却 1016 等）。
func (p *segChar) castWantCode(skill uint32, code int) {
	p.t.Helper()
	p.seq++
	writeFrame(p.t, p.c, wire.MsgAction, 1, actionSkillBody(p.scene, p.seq, skill))
	waitCode(p.t, p.c, code)
}

// waitHitSeq 读到指定动作序号与技能的 5186 命中帧；跳过快照与无关拒绝。
func (p *segChar) waitHitSeq(seq, skill uint32) wire.Frame {
	p.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(p.t, p.c)
		if f.ID == wire.MsgHit && fieldU32(p.t, f.Body, 2) == seq && fieldU32(p.t, f.Body, 5) == skill {
			return f
		}
	}
	p.t.Fatalf("超时，没等到 seq %d 技能 %d 的命中帧", seq, skill)
	return wire.Frame{}
}

// tryHit 非阻塞式读命中帧：ms 毫秒内没有新帧即视为该段收齐（静默窗）。
// 复用 readFrame 的余块缓冲口径，超时不致命。
func (p *segChar) tryHit(seq, skill uint32, ms int) (wire.Frame, bool) {
	p.t.Helper()
	start := time.Now()
	limit := time.Duration(ms) * time.Millisecond
	buf := restOf(p.c)
	tmp := make([]byte, 1024)
	for {
		f, n, err := wire.Decode(buf)
		if err == nil {
			keepRest(p.c, buf[n:])
			if f.ID == wire.MsgHit && fieldU32(p.t, f.Body, 2) == seq && fieldU32(p.t, f.Body, 5) == skill {
				return f, true
			}
			// 快照流不断：静默窗自本调用起算，窗内无命中即视为该段收齐。
			if time.Since(start) > limit {
				return wire.Frame{}, false
			}
			continue
		}
		if err != wire.ErrShort {
			p.t.Fatal(err)
		}
		if time.Since(start) > limit {
			keepRest(p.c, buf)
			return wire.Frame{}, false
		}
		_ = p.c.SetReadDeadline(time.Now().Add(limit - time.Since(start)))
		rn, rerr := p.c.Read(tmp)
		if rn > 0 {
			buf = append(buf, tmp[:rn]...)
			continue
		}
		if rerr == nil {
			continue
		}
		keepRest(p.c, buf)
		_ = p.c.SetReadDeadline(time.Time{})
		return wire.Frame{}, false
	}
}

// collectSeg 收一段段拍的全部 5186 帧：首帧阻塞等，之后 250ms 静默窗收同段拍
// 余帧（多目标每目标一帧，V06/03）。校验见血、同段不重复目标。返回帧数。
func (p *segChar) collectSeg(seq, skill uint32, tick int64) int {
	p.t.Helper()
	seen := map[uint32]bool{}
	n := 0
	for {
		var f wire.Frame
		var ok bool
		if n == 0 {
			f = p.waitHitSeq(seq, skill)
			if got := fieldQ(p.t, f.Body, 6); got != tick {
				p.t.Fatalf("seq %d 段拍 %d，应为 %d", seq, got, tick)
			}
			ok = true
		} else {
			f, ok = p.tryHit(seq, skill, 250)
			if ok {
				if got := fieldQ(p.t, f.Body, 6); got != tick {
					p.t.Fatalf("seq %d 出现多余段拍 %d（应只 %d）", seq, got, tick)
				}
			}
		}
		if !ok {
			return n
		}
		if dmg := fieldQ(p.t, f.Body, 9); dmg <= 0 {
			p.t.Fatalf("seq %d 段拍 %d 应见血，实 %d", seq, tick, dmg)
		}
		dst := fieldU32(p.t, f.Body, 4)
		if seen[dst] {
			p.t.Fatalf("seq %d 段拍 %d 目标 %d 被重复命中", seq, tick, dst)
		}
		seen[dst] = true
		n++
	}
}

// waitMoveNoHit 走到目标格；途中若见到指定序号的命中帧，说明移动没取消前摇。
func (p *segChar) waitMoveNoHit(x, y int, badSeq uint32) {
	p.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		f := readFrame(p.t, p.c)
		switch f.ID {
		case wire.MsgReject:
			p.t.Fatalf("取消场移动被拒 %d", fieldU16(p.t, f.Body, 3))
		case wire.MsgHit:
			if fieldU32(p.t, f.Body, 2) == badSeq {
				p.t.Fatalf("移动没有取消前摇：seq %d 的命中帧仍落地", badSeq)
			}
		case wire.MsgScene:
			if fieldU16(p.t, f.Body, 13) == x*4+2 && fieldU16(p.t, f.Body, 14) == y*4+2 {
				return
			}
		}
	}
	p.t.Fatalf("超时，未到 (%d,%d)", x, y)
}

// tick 用 0002/0082 拿服务器当前拍（MsgPong 字段 2）。
func (p *segChar) tick() int64 {
	writeFrame(p.t, p.c, wire.MsgPing, 1, u32Body(1, 7))
	pong := waitID(p.t, p.c, wire.MsgPong)
	return int64(fieldU32(p.t, pong.Body, 2))
}

// waitTick 轮询到服务器拍不小于 lo，返回观察到的拍。
func (p *segChar) waitTick(lo int64) int64 {
	p.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if tk := p.tick(); tk >= lo {
			return tk
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.t.Fatalf("超时，等不到拍 %d", lo)
	return 0
}
