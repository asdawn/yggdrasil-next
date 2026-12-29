// reliquia-robot：命令行测试客户端（M0 调试工具）。
// 流程：hello → char_enter → 沿方形轨迹移动，打印收到的全部 S2C 事件。
// 用法：go run ./cmd/robot -addr 127.0.0.1:7777 -name Alice -class 1
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"reliquia/server/internal/gen"
	"reliquia/server/internal/tlv"
)

func send(c net.Conn, id uint16, m interface{ EncodeBody() []byte }) {
	f, _ := tlv.AppendFrame(nil, id, 0, 1, m.EncodeBody())
	c.SetWriteDeadline(time.Now().Add(time.Second))
	c.Write(f)
}

func drain(c net.Conn, tag string) {
	for {
		c.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		id, flags, seq, body, err := tlv.ReadFrame(c)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				return
			}
			fmt.Println(tag, "conn closed:", err)
			os.Exit(0)
		}
		recordFrame(id, flags, seq, body)
		printFrame(tag, id, body)
		if onFrame != nil {
			onFrame(id, body)
		}
	}
}

// printFrame：S2C 帧的人类可读输出（drain 与 P6 B1 握手共用）。
// gSmithEid：C3 强化台 npcGuard 后，-enhance 取证要带锻造师(func=enhance, model 3102) eid；
// robot 出生王都即在 ry_enhance(130,126) 2.83 格内，进场那拍 entity_add 顺手记下，mode A 强化时用。
var gSmithEid uint32

func printFrame(tag string, id uint16, body []byte) {
	switch id {
	case gen.MsgWelcome:
		var m gen.Welcome
		m.DecodeBody(body)
		fmt.Printf("%s welcome session=%d tick=%d digest=%s\n", tag, m.Session, m.SrvTick, m.SpecDigest)
	case gen.MsgEnterScene:
		var m gen.EnterScene
		m.DecodeBody(body)
		fmt.Printf("%s enter_scene map=%d tick=%d\n", tag, m.MapId, m.Tick)
	case gen.MsgEntitySelf:
		var m gen.EntitySelf
		m.DecodeBody(body)
		fmt.Printf("%s SELF eid=%08x at (%d,%d)q\n", tag, m.Eid, m.X, m.Y)
	case gen.MsgEntityAdd:
		var m gen.EntityAdd
		m.DecodeBody(body)
		if m.Kind == 3 && m.Model == 3102 && gSmithEid == 0 {
			gSmithEid = m.Eid // C3：记第一个锻造师 eid，供 -enhance 走 npcGuard
		}
		fmt.Printf("%s + %s(kind=%d model=%d) at (%d,%d)q\n", tag, m.Name, m.Kind, m.Model, m.X, m.Y)
	case gen.MsgEntityDel:
		var m gen.EntityDel
		m.DecodeBody(body)
		fmt.Printf("%s - eid=%08x\n", tag, m.Eid)
	case gen.MsgEntitySync:
		var m gen.EntitySync
		m.DecodeBody(body)
		fmt.Printf("%s → %08x (%d,%d)q dir=%d\n", tag, m.Eid, m.X, m.Y, m.Dir)
	case gen.MsgMobHp:
		var m gen.MobHp
		m.DecodeBody(body)
		fmt.Printf("%s ♥ %08x %d/%d\n", tag, m.Eid, m.Hp, m.Max)
	case gen.MsgMapInfo:
		var m gen.MapInfo
		m.DecodeBody(body)
		fmt.Printf("%s map %d %dx%d biome=%s safe=%d\n", tag, m.MapId, m.W, m.H, m.Biome, m.Safe)
	case gen.MsgCharInfo:
		var m gen.CharInfo
		m.DecodeBody(body)
		fmt.Printf("%s char lv=%d hp=%d/%d mp=%d/%d str=%d agi=%d vit=%d spi=%d free=%d gold=%d exp=%d/%d stage=%d atk=%dms as=%d\n",
			tag, m.Level, m.Hp, m.HpMax, m.Mp, m.MpMax, m.Str, m.Agi, m.Vit, m.Spi, m.Free, m.Gold, m.Exp, m.NextExp, m.Stage, m.AtkMs, m.AsRating)
	case gen.MsgNpcMenu:
		var m gen.NpcMenu
		m.DecodeBody(body)
		fmt.Printf("%s npc_menu npc=%08x mode=%d count=%d\n", tag, m.NpcEid, m.Mode, m.Count)
	case gen.MsgJobDialog:
		var m gen.JobDialog
		m.DecodeBody(body)
		fmt.Printf("%s job_dialog stage=%d state=%d count=%d/%d text=%q\n", tag, m.Stage, m.State, m.Count, m.Goal, m.Text)
	case gen.MsgSelfUpdate:
		var m gen.SelfUpdate
		m.DecodeBody(body)
		fmt.Printf("%s self hp=%d mp=%d lv=%d exp=%d/%d free=%d gold=%d atk=%dms\n",
			tag, m.Hp, m.Mp, m.Level, m.Exp, m.NextExp, m.Free, m.Gold, m.AtkMs)
	case gen.MsgDamageEvent:
		var m gen.DamageEvent
		m.DecodeBody(body)
		fmt.Printf("%s hit %08x→%08x dmg=%d flags=0x%02x skill=%d\n", tag, m.Src, m.Dst, m.Dmg, m.Flags, m.Skill)
	case gen.MsgDeathNotice:
		var m gen.DeathNotice
		m.DecodeBody(body)
		fmt.Printf("%s death eid=%08x killer=%08x\n", tag, m.Eid, m.Killer)
	case gen.MsgPong:
		var m gen.Pong
		m.DecodeBody(body)
		fmt.Printf("%s pong t=%d tick=%d\n", tag, m.T, m.SrvTick)
	case gen.MsgChatPack: // P3
		var m gen.ChatPack
		m.DecodeBody(body)
		fmt.Printf("%s chat[%d] %s: %q\n", tag, m.Channel, m.SrcName, m.Text)
	case gen.MsgPartyState:
		var m gen.PartyState
		m.DecodeBody(body)
		fmt.Printf("%s party ev=%d leader=%s size=%d name=%s text=%q\n", tag, m.Event, m.Leader, m.Size, m.Name, m.Text)
	case gen.MsgPartyMember:
		var m gen.PartyMember
		m.DecodeBody(body)
		fmt.Printf("%s party member %s lv=%d hp=%d/%d cls=%d map=%d self=%d\n", tag, m.Name, m.Level, m.Hp, m.Maxhp, m.Cls, m.MapId, m.Self)
	case gen.MsgError:
		var m gen.Error
		m.DecodeBody(body)
		fmt.Printf("%s ERROR %d: %s\n", tag, m.Code, m.Message)
	case gen.MsgAuthOk: // P6 B1
		var m gen.AuthOk
		m.DecodeBody(body)
		fmt.Printf("%s auth_ok name=%s token=%d… token_ver=%d is_new=%d\n",
			tag, m.Name, len(m.Token), m.TokenVer, m.IsNew)
	case gen.MsgKick: // P6 B1：1=顶号 2=维护 3=封禁
		var m gen.Kick
		m.DecodeBody(body)
		fmt.Printf("%s KICK reason=%d text=%q\n", tag, m.Reason, m.Text)
	default:
		fmt.Printf("%s msg 0x%04x %d bytes\n", tag, id, len(body))
	}
}

// waitAuth P6 B1：账号模式握手——login 拿 auth_ok；err27（无账号）就地转 register。
// 其它错误返回 error（调用方决定是否退出，行为与旧 robot「打印后继续」有别）。
func waitAuth(c net.Conn, tag, name, pass string) error {
	send(c, gen.MsgLogin, &gen.Login{Name: name, Pass: pass})
	deadline := time.Now().Add(8 * time.Second)
	registered := false
	for time.Now().Before(deadline) {
		c.SetReadDeadline(deadline)
		id, flags, seq, body, err := tlv.ReadFrame(c)
		if err != nil {
			return fmt.Errorf("auth 握手读帧：%w", err)
		}
		recordFrame(id, flags, seq, body)
		printFrame(tag, id, body)
		if onFrame != nil {
			onFrame(id, body)
		}
		switch id {
		case gen.MsgAuthOk:
			return nil
		case gen.MsgError:
			var m gen.Error
			m.DecodeBody(body)
			switch {
			case m.Code == gen.ErrAccountUnknown && !registered:
				registered = true
				send(c, gen.MsgRegister, &gen.Register{Name: name, Pass: pass})
			case m.Code == gen.ErrNameTaken: // 并发注册竞态：改口令登录
				registered = true
				send(c, gen.MsgLogin, &gen.Login{Name: name, Pass: pass})
			default:
				return fmt.Errorf("auth 被拒 err%d: %s", m.Code, m.Message)
			}
		}
	}
	return fmt.Errorf("auth 握手超时（8s）")
}

// runFlood P6 B2 限流取证：不睡、连写 N 帧 move，同时收帧；
// 收到 err32 或连接被断 = 服务端按规则处置；中途 exit 前打印折算速率。
func runFlood(c net.Conn, tag string, n, ms int) {
	start := time.Now()
	target := float64(n) / (float64(ms) / 1000.0)
	fmt.Printf("%s FLOOD 开始 %d 帧 / 目标 %dms（≈%.0f msg/s）\n", tag, n, ms, target)
	done := make(chan struct{})
	go func() { // 收帧线程：断连/err32 立即收尾
		for {
			select {
			case <-done:
				return
			default:
			}
			c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			id, _, _, body, err := tlv.ReadFrame(c)
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					continue
				}
				fmt.Printf("%s FLOOD 连接被服务端断开：%v\n", tag, err)
				os.Exit(0)
			}
			if id == gen.MsgError {
				var e gen.Error
				e.DecodeBody(body)
				fmt.Printf("%s FLOOD server error %d: %s\n", tag, e.Code, e.Message)
				if e.Code == gen.ErrRateLimited {
					close(done)
					os.Exit(0)
				}
			}
		}
	}()
	var sent int
	for sent < n {
		f, _ := tlv.AppendFrame(nil, gen.MsgMoveIntent, 0, 1, (&gen.MoveIntent{Dir: uint8(sent % 9)}).EncodeBody())
		c.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if _, err := c.Write(f); err != nil {
			fmt.Printf("%s FLOOD 写失败（已发 %d 帧 / %v）：%v\n", tag, sent, time.Since(start).Round(time.Millisecond), err)
			os.Exit(0)
		}
		sent++
	}
	time.Sleep(600 * time.Millisecond)
	fmt.Printf("%s FLOOD 发完 %d 帧，用时 %v（%.0f msg/s），连接仍存活=限流未断，看服务端丢帧日志\n",
		tag, sent, time.Since(start).Round(time.Millisecond), float64(sent)/time.Since(start).Seconds())
	close(done)
}

// waitWelcome P6 B1：读帧直到 welcome（其它帧照常打印，不丢 p2e2e 观察钩子输入），返回 auth_mode。
func waitWelcome(c net.Conn, tag string) (byte, error) {
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		c.SetReadDeadline(deadline)
		id, flags, seq, body, err := tlv.ReadFrame(c)
		if err != nil {
			return 0, fmt.Errorf("等 welcome：%w", err)
		}
		recordFrame(id, flags, seq, body)
		printFrame(tag, id, body)
		if onFrame != nil {
			onFrame(id, body)
		}
		if id == gen.MsgWelcome {
			var m gen.Welcome
			m.DecodeBody(body)
			return m.AuthMode, nil
		}
	}
	return 0, fmt.Errorf("8s 内没有 welcome")
}

// onFrame P2 e2e 观察钩子：drain 每帧回调（nil=关闭）。
var onFrame func(id uint16, body []byte)

// capture F 线回放包：-capture file 时把 S2C 帧原样记录
// （u32le 距上帧毫秒 | u16le 帧长 | 帧字节含 7 字节头），供 firmware fw_sim --replay 消费。
var (
	capF      *os.File
	capLast   time.Time
	capFrames int
)

func recordFrame(id uint16, flags byte, seq uint16, body []byte) {
	if capF == nil {
		return
	}
	now := time.Now()
	var d uint32
	if !capLast.IsZero() {
		d = uint32(now.Sub(capLast).Milliseconds())
	}
	capLast = now
	f, err := tlv.AppendFrame(nil, id, flags, seq, body)
	if err != nil {
		return
	}
	hdr := []byte{byte(d), byte(d >> 8), byte(d >> 16), byte(d >> 24), byte(len(f)), byte(len(f) >> 8)}
	capF.Write(hdr)
	capF.Write(f)
	capFrames++
}

func main() {
	addr := flag.String("addr", "127.0.0.1:7777", "服务器地址")
	name := flag.String("name", "Robot", "角色名")
	pass := flag.String("pass", "reliquia-robot", "P6 B1：账号口令（服务端 -accounts 账号模式时用）")
	class := flag.Uint("class", 1, "职业 1=战士 2=法师 3=弓手")
	hold := flag.Duration("hold", 8*time.Second, "驻留时长（0=常驻）")
	walk := flag.Bool("walk", true, "沿方形轨迹移动")
	gm := flag.String("gm", "", "入场后依次执行的 GM 指令，分号分隔，如 \"level 60;spawnmob\"")
	fight := flag.Bool("fight", false, "GM 后挂起智能攻击")
	skill := flag.Uint("skill", 0, "周期性释放技能槽位（0=不放）")
	allocate := flag.String("alloc", "", "加点 axis:points，如 1:10（力量）")
	p2e2e := flag.Bool("p2e2e", false, "P2 端到端：建号→草原练级→80 一转（转职三表）→仙踪林闭环")
	p3e2e := flag.Bool("p3e2e", false, "C2-3 端到端：Lv1 真打→Lv140 二转（300 真杀）→六技能槽全可用（配 dataspec_p3 经验覆盖层）")
	chat := flag.String("chat", "", "P3：入场后往附近频道发一句话（配合双 robot 互见）")
	party := flag.String("party", "", "P3：组队指令序列，分号分隔：create / invite:Name / accept / reject? 无 / leave / query")
	partyWait := flag.Duration("party-wait", 0, "P3：执行 -party 序列前的等待（等对方先邀请）")
	capture := flag.String("capture", "", "F 线回放包：把 S2C 帧录到文件（firmware fw_sim --replay 消费）")
	tier := flag.Uint("tier", 0, "P5 B5：hello.tier 档位 0=High 1=Mid 2=Low（AOI 订阅上限 200/120/24；配 -capture 可录掌机流）")
	flood := flag.Int("flood", 0, "P6 B2：进场后以最大速率灌这么多帧 move（压限流；0=正常脚本）")
	floodMs := flag.Int("flood-ms", 1000, "P6 B2：-flood 的目标时长(ms)，用于折算实际 msg/s")
	enhance := flag.Uint("enhance", 0, "P6 B3：GM 之后对背包第 N 格发一次强化（0x2004；0=不发）")
	sessions := flag.Int("sessions", 0, "C3 压测：主会话之外再起 N 条 quiet 会话（独立账号 name-1..N，摊到 8 图挂机；配 -hold 30m）")
	lowSess := flag.Int("low", 0, "-sessions 里前 K 条用 tier=Low（掌机订阅上限 24，压 AOI 分账）")
	sessGap := flag.Duration("sess-gap", 20*time.Millisecond, "-sessions 起会话间隔（防瞬时惊群）")
	bossMap := flag.String("boss-map", "", "C3 世界 Boss 压测：前 -boss-n 条会话 GM 聚到该图，400ms 智能攻击围杀（需服务端 -allow-gm）")
	bossN := flag.Int("boss-n", 20, "-boss-map 围杀会话数（其余会话照旧摊 8 图，给 Boss 图留一条普通图 tick 对照）")
	flag.Parse()

	if *capture != "" {
		f, err := os.Create(*capture)
		if err != nil {
			fmt.Fprintln(os.Stderr, "capture:", err)
			os.Exit(1)
		}
		capF, capLast = f, time.Time{}
		defer func() { f.Close(); fmt.Println("[robot] captured frames:", capFrames) }()
	}

	c, err := net.Dial("tcp", *addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dial:", err)
		os.Exit(1)
	}
	tag := "[" + *name + "]"
	send(c, gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Platform: 0,
		Tier: uint8(*tier), Cred: *name})
	// P6 B1：先读 welcome 判模式，账号模式必须握手后才 char_enter（否则 err9 空转）
	authMode, err := waitWelcome(c, tag)
	if err != nil {
		fmt.Fprintln(os.Stderr, tag, err)
		os.Exit(1)
	}
	if authMode == 1 {
		if err := waitAuth(c, tag, *name, *pass); err != nil {
			fmt.Fprintln(os.Stderr, tag, err)
			os.Exit(1)
		}
	}
	send(c, gen.MsgCharEnter, &gen.CharEnter{Name: *name, Class: uint8(*class)})
	drain(c, tag)

	// C3 压测：-sessions N 起 N 条独立 quiet 会话（不占全局 onFrame/capture），
	// 主会话照常方形轨迹驻留到同一 deadline，收工打印 ok/fail。
	// 与 flood/p2e2e/p3e2e 互斥：压力脚本不混跑，数字才干净。
	if *sessions > 0 {
		done := make(chan struct{})
		go func() {
			runSessions(*addr, *name, *pass, *sessions, *lowSess, *sessGap, *hold, *bossMap, *bossN)
			close(done)
		}()
		deadline := time.Now().Add(*hold)
		dirs := []uint8{2, 4, 6, 0, 8}
		var seq uint16 = 1
		for time.Now().Before(deadline) {
			for _, d := range dirs {
				if time.Now().After(deadline) {
					break
				}
				send(c, gen.MsgMoveIntent, &gen.MoveIntent{Dir: d, Seq: seq, T: uint32(time.Now().UnixMilli())})
				seq++
				time.Sleep(300 * time.Millisecond)
				drain(c, tag)
			}
		}
		<-done
		fmt.Println(tag, "SESSIONS hold done")
		return
	}

	// P6 B2 取证：-flood N → 进场后以最大速率灌 N 帧 move（远超低限流阈值），
	// 断言"服务端不卡、按规则丢帧并最终断连"。放在最前：这是纯压力，不该和别的脚本混跑。
	if *flood > 0 {
		runFlood(c, tag, *flood, *floodMs)
		return
	}

	// P3：聊天/组队（任意模式通用，入场即发）
	if *chat != "" {
		time.Sleep(600 * time.Millisecond)
		send(c, gen.MsgChat, &gen.Chat{Channel: 1, Text: *chat})
		time.Sleep(300 * time.Millisecond)
		drain(c, tag)
	}
	if *party != "" {
		if *partyWait > 0 {
			time.Sleep(*partyWait)
		}
		for _, op := range strings.Split(*party, ";") {
			if op = strings.TrimSpace(op); op == "" {
				continue
			}
			po := gen.PartyOp{}
			switch {
			case op == "create":
				po.Op = 1
			case strings.HasPrefix(op, "invite:"):
				po.Op, po.Target = 2, strings.TrimPrefix(op, "invite:")
			case op == "accept":
				po.Op = 3
			case op == "leave":
				po.Op = 5
			case op == "query":
				po.Op = 6
			default:
				continue
			}
			send(c, gen.MsgPartyOp, &po)
			time.Sleep(400 * time.Millisecond)
			drain(c, tag)
		}
	}

	// P2 端到端闭环（优先级最高：建号→草原练级→一转→仙踪林）
	if *p2e2e {
		runP2E2E(c, tag)
		return
	}

	// C2-3 端到端闭环：1 级真打到二转，六技能槽全可用（不许 GM level）
	if *p3e2e {
		runP3E2E(c, tag)
		return
	}

	// 模式 A：战斗脚本（GM + 智能攻击 + 技能循环），站立不动
	if *gm != "" || *fight || *allocate != "" || *enhance > 0 {
		for _, g := range strings.Split(*gm, ";") {
			if g = strings.TrimSpace(g); g != "" {
				send(c, gen.MsgGmCmd, &gen.GmCmd{Cmd: g})
				time.Sleep(250 * time.Millisecond)
				drain(c, tag)
			}
		}
		// P6 B3：强化走真协议（0x2004），配合 reliquia-admin -verify 验"kill -9 不丢 + 留痕"
		// C3：enhance_op 现要锻造师 npc_eid（服务端 npcGuard 复核职能/距离）。gSmithEid 由进场 entity_add 记；
		// 若为 0（不在有锻造师的图）服务端会拒"无此 NPC"——取证前先 -gm "goto royalia" 站到铁匠边上。
		if *enhance > 0 {
			send(c, gen.MsgEnhanceOp, &gen.EnhanceOp{NpcEid: gSmithEid, BagSlot: uint8(*enhance)})
			time.Sleep(400 * time.Millisecond)
			drain(c, tag)
		}
		if *allocate != "" {
			var axis uint8
			var pts uint16
			if _, err := fmt.Sscanf(*allocate, "%d:%d", &axis, &pts); err == nil {
				send(c, gen.MsgStatAlloc, &gen.StatAlloc{Axis: axis, Points: pts})
				time.Sleep(250 * time.Millisecond)
				drain(c, tag)
			}
		}
		if *fight {
			send(c, gen.MsgAction, &gen.Action{Act: 1, Target: 0})
		}
		deadline := time.Time{}
		if *hold > 0 {
			deadline = time.Now().Add(*hold)
		}
		lastSkill := time.Time{}
		for deadline.Equal(time.Time{}) || time.Now().Before(deadline) {
			if *skill > 0 && time.Since(lastSkill) >= 800*time.Millisecond {
				send(c, gen.MsgAction, &gen.Action{Act: 2, Target: 0, Skill: uint8(*skill)})
				lastSkill = time.Now()
			}
			time.Sleep(150 * time.Millisecond)
			drain(c, tag)
		}
		fmt.Println(tag, "done")
		return
	}

	// 模式 B（默认）：方形轨迹移动；期间持续收帧。hold=0 → 常驻
	if !*walk {
		fmt.Println(tag, "(no-walk) idle, draining frames")
		deadline := time.Time{}
		if *hold > 0 {
			deadline = time.Now().Add(*hold)
		}
		for deadline.Equal(time.Time{}) || time.Now().Before(deadline) {
			time.Sleep(400 * time.Millisecond)
			drain(c, tag)
		}
		fmt.Println(tag, "done")
		return
	}
	dirs := []uint8{2, 4, 6, 0, 8}
	step := 300 * time.Millisecond
	deadline := time.Time{}
	if *hold > 0 {
		deadline = time.Now().Add(*hold)
	}
	seq := uint16(1)
	for deadline.Equal(time.Time{}) || time.Now().Before(deadline) {
		for _, d := range dirs {
			if !deadline.Equal(time.Time{}) && time.Now().After(deadline) {
				break
			}
			send(c, gen.MsgMoveIntent, &gen.MoveIntent{Dir: d, Seq: seq, T: uint32(time.Now().UnixMilli())})
			seq++
			time.Sleep(step)
			drain(c, tag)
		}
		send(c, gen.MsgPing, &gen.Ping{T: 42})
		drain(c, tag)
	}
	fmt.Println(tag, "done")
}

// quietFrame 会话专用收帧：只回"读到了一帧"，不打印、不回调全局钩子
// （onFrame/capF 是主会话的取证现场，压测会话碰它们=数据竞争+日志洪水）。
// 返回 fatal≠nil 表示连接已死（EOF/RST），超时不算错（ok=false, fatal=nil）。
func quietFrame(c net.Conn, until time.Time) (id uint16, body []byte, ok bool, fatal error) {
	for time.Now().Before(until) {
		c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		id, _, _, body, err := tlv.ReadFrame(c)
		if err != nil {
			if ne, isNE := err.(net.Error); isNE && ne.Timeout() {
				continue
			}
			return 0, nil, false, err
		}
		return id, body, true, nil
	}
	return 0, nil, false, nil
}

// oneSession 一条压测会话：quiet 握手（登录失败自动注册，与 waitAuth 同逻辑但无输出）
// → 进场 → 可选 GM 跳图摊平 map-cap → 700ms 换向走路 + 2s 心跳 + 持续排帧，直到 deadline。
//
// 超时纪律（200 人首跑血泪）：每个等待段用**独立且足额**的 deadline，到点**报错退场**。
// 曾经三段共用一个 hs=10s：并发注册慢于 10s 后 quietFrame 永远 (false,nil) 静默空转，
// 连接挂着不发包 → 60s 后被服务端 IdleTimeout 整批判死（online 46/200 全是这么没的）。
func oneSession(addr, name, pass string, tier uint8, class uint8, gotoMap string, fight bool, deadline time.Time) error {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return err
	}
	defer c.Close()
	send(c, gen.MsgHello, &gen.Hello{ProtoVer: uint16(gen.ProtoVer), Platform: 0, Tier: tier, Cred: name})
	var authMode byte
	hs := time.Now().Add(30 * time.Second) // 200 并发下 welcome 也要挤 accept/认证队列
	for {
		id, body, ok, fatal := quietFrame(c, hs)
		if fatal != nil {
			return fatal
		}
		if !ok {
			return fmt.Errorf("wait welcome timeout")
		}
		if id == gen.MsgWelcome {
			var m gen.Welcome
			m.DecodeBody(body)
			authMode = m.AuthMode
			break
		}
	}
	if authMode == 1 {
		send(c, gen.MsgLogin, &gen.Login{Name: name, Pass: pass})
		registered := false
		au := time.Now().Add(150 * time.Second) // 注册要过 argon2id + 落盘；清档服 200 号排队时实测 >45s（45s 会把冷启动压测全打成 authok timeout，这是夹具问题不是服务端问题）
		for {
			id, body, ok, fatal := quietFrame(c, au)
			if fatal != nil {
				return fatal
			}
			if !ok {
				return fmt.Errorf("wait authok timeout")
			}
			switch id {
			case gen.MsgAuthOk:
				goto entered
			case gen.MsgError:
				var er gen.Error
				er.DecodeBody(body)
				switch {
				case er.Code == gen.ErrAccountUnknown && !registered:
					registered = true
					send(c, gen.MsgRegister, &gen.Register{Name: name, Pass: pass})
				case er.Code == gen.ErrNameTaken:
					registered = true
					send(c, gen.MsgLogin, &gen.Login{Name: name, Pass: pass})
				case er.Code == gen.ErrBusy || er.Code == gen.ErrRateLimited:
					// 200 号齐_login 撞认证预算：退避重发，别弃线（弃线=online 上不去）
					time.Sleep(2 * time.Second)
					send(c, gen.MsgLogin, &gen.Login{Name: name, Pass: pass})
				default:
					return fmt.Errorf("auth err%d", er.Code)
				}
			}
		}
	}
entered:
	send(c, gen.MsgCharEnter, &gen.CharEnter{Name: name, Class: class})
	if gotoMap != "" {
		es := time.Now().Add(30 * time.Second)
		for {
			id, _, ok, fatal := quietFrame(c, es)
			if fatal != nil {
				return fatal
			}
			if !ok {
				return fmt.Errorf("wait enter_scene timeout")
			}
			if id == gen.MsgEnterScene {
				break
			}
		}
		send(c, gen.MsgGmCmd, &gen.GmCmd{Cmd: "goto " + gotoMap})
	}
	dirs := []uint8{2, 4, 6, 8}
	var seq uint16 = 1
	var lastMove, lastPing, lastAtk, lastRevive time.Time
	for time.Now().Before(deadline) {
		now := time.Now()
		if now.Sub(lastMove) >= 700*time.Millisecond {
			send(c, gen.MsgMoveIntent, &gen.MoveIntent{Dir: dirs[int(now.UnixMilli()/700)%4], Seq: seq, T: uint32(now.UnixMilli())})
			seq++
			lastMove = now
		}
		if fight && now.Sub(lastAtk) >= 400*time.Millisecond {
			send(c, gen.MsgAction, &gen.Action{Act: 1, Target: 0}) // 智能攻击：自动索敌最近目标（世界 Boss 就在出生圈）
			if now.Sub(lastRevive) >= 5*time.Second {
				send(c, gen.MsgAction, &gen.Action{Act: 9, Target: 0}) // 阵亡即复活（5s 一查，围杀不断流；活着时是 no-op）
				lastRevive = now
			}
			lastAtk = now
		}
		if now.Sub(lastPing) >= 2*time.Second {
			send(c, gen.MsgPing, &gen.Ping{T: 42})
			lastPing = now
		}
		_, _, _, fatal := quietFrame(c, now.Add(200*time.Millisecond))
		if fatal != nil {
			return fatal
		}
	}
	return nil
}

// runSessions C3 压测主体：N 条会话按 sess-gap 错峰起跑，前 low 条 tier=Low，
// 职业 1/2/3 轮转、出生点摊到 8 图（绕开单图 map-cap=120 的排队闸）。
// C3 世界 Boss 档：bossMap 非空时前 bossN 条聚到该图并开 400ms 智能攻击围杀，
// 其余照旧摊图——Boss 图 tick P99 与"同机普通图"的对比要在同一次跑里取。
// 结束打印 ok/fail；fail 明细只放前 5 条（200 条全打会把日志刷爆）。
func runSessions(addr, nameBase, pass string, n, low int, gap, dur time.Duration, bossMap string, bossN int) {
	maps := []string{"royalia", "grassland", "cave", "frostvalley", "elfwood", "tower", "sands", "wasteland"}
	deadline := time.Now().Add(dur)
	var wg sync.WaitGroup
	var ok, fail atomic.Int64
	failDetail := make(chan string, 16)
	go func() {
		for s := range failDetail {
			fmt.Println("[robot] SESSION FAIL:", s)
		}
	}()
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tier := uint8(0)
			if i < low {
				tier = 2
			}
			name := fmt.Sprintf("%s-%d", nameBase, i+1)
			class := uint8(i%3 + 1)
			gotoMap := maps[i%len(maps)]
			fight := false
			if bossMap != "" && i < bossN {
				gotoMap = bossMap // 围杀档：GM goto 聚图 + 持续智能攻击
				fight = true
			}
			if err := oneSession(addr, name, pass, tier, class, gotoMap, fight, deadline); err != nil {
				if fail.Add(1) <= 5 {
					select {
					case failDetail <- fmt.Sprintf("%s: %v", name, err):
					default:
					}
				}
				return
			}
			ok.Add(1)
		}(i)
		time.Sleep(gap)
	}
	wg.Wait()
	close(failDetail)
	fmt.Printf("[robot] SESSIONS done ok=%d fail=%d（tier=Low 前 %d 条，8 图摊平）\n", ok.Load(), fail.Load(), low)
}

// runP2E2E P2 验收闭环：草原跳图+练级战斗 → 王都转职三表（接受/试炼/交付→stage2）→ 仙踪林。
// 任一检查点缺失 → 退出码 1 并打印缺失项（可进 CI）。
func runP2E2E(c net.Conn, tag string) {
	var e struct {
		self, jobNpc   uint32
		scene2, scene5 bool
		hits           bool
		jobMenu        bool
		jd1, jd2, jd3  bool
		stage2         bool
	}
	onFrame = func(id uint16, body []byte) {
		switch id {
		case gen.MsgEntitySelf:
			var m gen.EntitySelf
			m.DecodeBody(body)
			e.self = m.Eid
		case gen.MsgEnterScene:
			var m gen.EnterScene
			m.DecodeBody(body)
			if m.MapId == 2 {
				e.scene2 = true
			}
			if m.MapId == 5 {
				e.scene5 = true
			}
		case gen.MsgEntityAdd:
			var m gen.EntityAdd
			m.DecodeBody(body)
			if m.Kind == 3 && m.Model == 3104 {
				e.jobNpc = m.Eid
			}
		case gen.MsgNpcMenu:
			var m gen.NpcMenu
			m.DecodeBody(body)
			if m.Mode == 4 {
				e.jobMenu = true
			}
		case gen.MsgJobDialog:
			var m gen.JobDialog
			m.DecodeBody(body)
			switch m.State {
			case 1:
				e.jd1 = true
			case 2:
				e.jd2 = true
			case 3:
				e.jd3 = true
			}
		case gen.MsgCharInfo:
			var m gen.CharInfo
			m.DecodeBody(body)
			if m.Stage >= 2 {
				e.stage2 = true
			}
		case gen.MsgDamageEvent:
			var m gen.DamageEvent
			m.DecodeBody(body)
			if m.Src == e.self && m.Dst != e.self {
				e.hits = true
			}
		}
	}
	gm := func(s string) {
		send(c, gen.MsgGmCmd, &gen.GmCmd{Cmd: s})
		time.Sleep(400 * time.Millisecond)
		drain(c, tag)
	}
	wait := func(d time.Duration) {
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			time.Sleep(200 * time.Millisecond)
			drain(c, tag)
		}
	}

	// 1) 草原：跳图 + 练级（GM 达级后怪堆里自动战斗，出伤害事件即闭环）
	// P6 B6-5 修门禁：同图 goto 是空操作 → 既不发 enter_scene(map=2)，也不发新的 entity_self
	// （每图换 eid），于是 scene2/hits 两项永远读不到——清档后必红。往返王都↔草原保证这两帧一定
	// 出现，且与出生图无关（缺省 -maps 首项=royalia 时 goto royalia 空操作、goto grassland 发帧；
	// 出生在别图时两跳都发帧）。
	// 达级必须**跳图前**做：草原怪有范围攻击，Lv1 落点挨两波就死（死亡回王都后
	// spawnmob/攻击全落在安全区 → hits 永远读不到，闸门假红）。
	gm("gold 500000")
	gm("level 80")
	gm("goto royalia")
	gm("goto grassland")
	wait(800 * time.Millisecond)
	gm("heal")
	gm("spawnmob")
	send(c, gen.MsgAction, &gen.Action{Act: 1, Target: 0})
	wait(3 * time.Second)

	// 2) 王都转职三表：走近命运祭司（出生 128,128 → NPC 126,125，先北移半步）
	gm("goto royalia")
	send(c, gen.MsgMoveIntent, &gen.MoveIntent{Dir: 4})
	time.Sleep(600 * time.Millisecond)
	send(c, gen.MsgMoveIntent, &gen.MoveIntent{Dir: 8})
	wait(1 * time.Second)
	if e.jobNpc != 0 {
		send(c, gen.MsgNpcTalk, &gen.NpcTalk{Eid: e.jobNpc})
		wait(1 * time.Second)
		send(c, gen.MsgJobOp, &gen.JobOp{Op: 1, Stage: 2}) // 接受
		wait(1 * time.Second)
		gm("jobkill 200") // 试炼达标
		wait(1 * time.Second)
		send(c, gen.MsgJobOp, &gen.JobOp{Op: 2, Stage: 2}) // 交付
		wait(1 * time.Second)
	}

	// 3) 仙踪林收尾
	gm("goto elfwood")
	wait(800 * time.Millisecond)

	var miss []string
	chk := func(ok bool, name string) {
		if !ok {
			miss = append(miss, name)
		}
	}
	chk(e.scene2, "jump:grassland")
	chk(e.hits, "grassland-combat")
	chk(e.jobMenu, "npc_menu:mode4")
	chk(e.jd1, "job:offer")
	chk(e.jd2, "job:accepted")
	chk(e.jd3, "job:deliverable")
	chk(e.stage2, "job:stage2")
	chk(e.scene5, "jump:elfwood")
	if len(miss) > 0 {
		fmt.Println(tag, "P2 E2E FAIL, missing:", strings.Join(miss, ", "))
		os.Exit(1)
	}
	fmt.Println(tag, "P2 E2E PASS: 建号→草原练级→80 一转→仙踪林 全链路 OK")
}

// runP3E2E C2-3 验收闭环：Lv1 战士**真打**到 Lv140（禁 GM level）→ 300 真杀交付二转 →
// 五本技能书读全 → 六个技能槽逐一真放（skill_cd/伤害/buff_sync 三路举证）。
// 让步仅三处且全部记录在案：经验覆盖层 dataspec_p3（global_mult 1.2→6000，升级仍全靠真杀）、
// 二转手续费 gm gold 补足、装备 gm give/wear 按等级线发放。任一门缺失 → 退出码 1。
func runP3E2E(c net.Conn, tag string) {
	var e struct {
		self, jobNpc uint32
		level        uint16
		hp, free     uint16
		stage        uint8
		skills       uint16
		bag          map[uint8]uint16 // BagDelta zone0：slot → itemId
		cdSeen       [7]bool          // slot → 收到过 skill_cd
		dmgBySlot    [7]int           // damage_event(src=self) 按技能槽（0=平A）
		buffSrc      map[uint16]bool  // buff_sync 出现过的 src（技能 buff=0xF000+slot）
		hits, kills  int              // 出手段数 / death_notice(killer=self) 数
		lastHit      time.Time
		jobMenu      bool
		jdAccept     bool // job_dialog stage3 state≥2
		jdGoal       bool // job_dialog stage3 state=3（300 杀达标）
		errs         []string
	}
	e.bag = map[uint8]uint16{}
	e.buffSrc = map[uint16]bool{}
	e.lastHit = time.Now()
	onFrame = func(id uint16, body []byte) {
		switch id {
		case gen.MsgEntitySelf:
			var m gen.EntitySelf
			m.DecodeBody(body)
			e.self = m.Eid
		case gen.MsgEntityAdd:
			var m gen.EntityAdd
			m.DecodeBody(body)
			if m.Kind == 3 && m.Model == 3104 {
				e.jobNpc = m.Eid
			}
		case gen.MsgNpcMenu:
			var m gen.NpcMenu
			m.DecodeBody(body)
			if m.Mode == 4 {
				e.jobMenu = true
			}
		case gen.MsgJobDialog:
			var m gen.JobDialog
			m.DecodeBody(body)
			if m.Stage == 3 && m.State >= 2 {
				e.jdAccept = true
			}
			if m.Stage == 3 && m.State == 3 {
				e.jdGoal = true
			}
		case gen.MsgCharInfo:
			var m gen.CharInfo
			m.DecodeBody(body)
			if m.Level > 0 {
				e.level = m.Level
			}
			e.stage, e.skills, e.hp, e.free = m.Stage, m.Skills, m.Hp, m.Free
		case gen.MsgSelfUpdate:
			var m gen.SelfUpdate
			m.DecodeBody(body)
			if m.Level > 0 {
				e.level = m.Level
			}
			e.hp, e.free = m.Hp, m.Free
		case gen.MsgDamageEvent:
			var m gen.DamageEvent
			m.DecodeBody(body)
			if e.self != 0 && m.Src == e.self && m.Dst != e.self {
				e.hits++
				e.lastHit = time.Now()
				if m.Skill <= 6 {
					e.dmgBySlot[m.Skill]++
				}
			}
		case gen.MsgSkillCd:
			var m gen.SkillCd
			m.DecodeBody(body)
			if m.Slot >= 1 && m.Slot <= 6 {
				e.cdSeen[m.Slot] = true
			}
		case gen.MsgBuffSync:
			var m gen.BuffSync
			m.DecodeBody(body)
			e.buffSrc[m.Src] = true
		case gen.MsgBagDelta:
			var m gen.BagDelta
			m.DecodeBody(body)
			if m.Zone == 0 {
				if m.Qty > 0 {
					e.bag[m.Slot] = m.ItemId
				} else {
					delete(e.bag, m.Slot)
				}
			}
		case gen.MsgDeathNotice:
			var m gen.DeathNotice
			m.DecodeBody(body)
			if m.Killer == e.self {
				e.kills++
			}
		case gen.MsgError:
			var m gen.Error
			m.DecodeBody(body)
			e.errs = append(e.errs, fmt.Sprintf("err%d:%s", m.Code, m.Message))
			if len(e.errs) > 20 {
				e.errs = e.errs[len(e.errs)-20:]
			}
		}
	}
	gm := func(s string) {
		send(c, gen.MsgGmCmd, &gen.GmCmd{Cmd: s})
		time.Sleep(400 * time.Millisecond)
		drain(c, tag)
	}
	wait := func(d time.Duration) {
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			time.Sleep(200 * time.Millisecond)
			drain(c, tag)
		}
	}
	fail := func(format string, a ...interface{}) {
		fmt.Printf(tag+" P3 E2E FAIL: "+format+"\n", a...)
		if len(e.errs) > 0 {
			fmt.Println(tag, "recent errors:", strings.Join(e.errs, " | "))
		}
		os.Exit(1)
	}

	// 装备按等级线自动发放（give+wear 各一次；未达级 wear 会被裁决拒，等到级再发）
	gearDone := map[string]bool{}
	gear := func(key string, atLevel int) {
		if gearDone[key] || int(e.level) < atLevel {
			return
		}
		gearDone[key] = true
		gm("give " + key)
		gm("wear " + key)
	}

	// hunt：当前图保持智能攻击。断粮(4s 无出手伤害)→spawnmob 拉本图最低级怪到脚边；
	// 周期回血/免费修装备/加点全力量；死亡→act=9 复活续打。到达 toLevel 或超时返回。
	hunt := func(toLevel int, timeout time.Duration, label string) bool {
		deadline := time.Now().Add(timeout)
		lastSpawn, lastCare, lastAlloc, lastLog := time.Time{}, time.Time{}, time.Time{}, time.Time{}
		send(c, gen.MsgAction, &gen.Action{Act: 1, Target: 0})
		for time.Now().Before(deadline) {
			if int(e.level) >= toLevel {
				return true
			}
			now := time.Now()
			if now.Sub(e.lastHit) > 4*time.Second && now.Sub(lastSpawn) > 2*time.Second {
				send(c, gen.MsgGmCmd, &gen.GmCmd{Cmd: "spawnmob"})
				lastSpawn = now
			}
			if now.Sub(lastCare) > 4*time.Second {
				send(c, gen.MsgGmCmd, &gen.GmCmd{Cmd: "heal"})
				send(c, gen.MsgGmCmd, &gen.GmCmd{Cmd: "dur"})
				lastCare = now
			}
			if now.Sub(lastAlloc) > 5*time.Second && e.free > 0 {
				send(c, gen.MsgStatAlloc, &gen.StatAlloc{Axis: 1, Points: e.free})
				lastAlloc = now
			}
			gear("war_sword_t2", 28)
			gear("armor_t2", 28)
			gear("war_sword_t3", 55)
			gear("armor_t3", 55)
			gear("war_sword_t4", 80)
			gear("armor_t4", 80)
			gear("helm_t4", 80)
			if e.hp == 0 {
				send(c, gen.MsgAction, &gen.Action{Act: 9, Target: 0}) // 阵亡复活
				wait(1500 * time.Millisecond)
				send(c, gen.MsgGmCmd, &gen.GmCmd{Cmd: "heal"})
				send(c, gen.MsgAction, &gen.Action{Act: 1, Target: 0})
			}
			if now.Sub(lastLog) > 30*time.Second {
				fmt.Printf("%s [p3e2e] %s: Lv%d kills=%d hits=%d\n", tag, label, e.level, e.kills, e.hits)
				lastLog = now
			}
			time.Sleep(250 * time.Millisecond)
			drain(c, tag)
		}
		return int(e.level) >= toLevel
	}

	// 0) 出生装：铁脊短剑（req str20，战士初始 28 ✓）。无论出生在哪图，
	//    先王都↔草原往返一轮逼出新的 entity_self/char_info（同图 goto 是空操作，P6 B6-5 教训）。
	gm("give war_sword_t1")
	gm("wear war_sword_t1")
	gm("goto royalia")
	gm("goto grassland")
	wait(800 * time.Millisecond)

	// 1) 真打升级阶梯：每段用本图最低级怪（spawnmob 语义），压级公式仍生效——
	//    等级全靠击杀经验堆出来，没有任何 GM level。
	//    梯子实测修订：frostvalley 最低怪 Lv44，玩家过 59 后吃压级、怪 2300 血磨得慢，
	//    硬磨到 108 会超时（第一轮 24min 只到 Lv75）；85 起改走 tower（towergolem Lv90，
	//    玩家 ≤105 无压级、单杀经验高一个量级）→ sands → wasteland 收尾。
	bands := []struct {
		key     string
		to      int
		timeout time.Duration
	}{
		{"grassland", 25, 8 * time.Minute},
		{"cave", 40, 8 * time.Minute},
		{"frostvalley", 85, 20 * time.Minute},
		{"tower", 112, 14 * time.Minute},
		{"sands", 136, 10 * time.Minute},
		{"wasteland", 140, 8 * time.Minute},
	}
	for _, b := range bands {
		gm("goto " + b.key)
		wait(600 * time.Millisecond)
		if !hunt(b.to, b.timeout, b.key) {
			fail("卡在 %s：Lv%d < %d（kills=%d hits=%d）", b.key, e.level, b.to, e.kills, e.hits)
		}
		fmt.Printf("%s [p3e2e] %s 达标 → Lv%d（累计真杀 %d）\n", tag, b.key, e.level, e.kills)
	}

	// 2) 二转：王都命运祭司接受 stage3 → 草原 300 **真杀**（Lv3 幼兽一刀一只，
	//    不用 gm jobkill）→ gm gold 补 100 万手续费 → 交付，char_info.stage≥3。
	gm("goto royalia")
	send(c, gen.MsgMoveIntent, &gen.MoveIntent{Dir: 4})
	time.Sleep(600 * time.Millisecond)
	send(c, gen.MsgMoveIntent, &gen.MoveIntent{Dir: 8})
	wait(1 * time.Second)
	if e.jobNpc == 0 {
		fail("王都没见到命运祭司（entity_add kind=3 model=3104）")
	}
	send(c, gen.MsgNpcTalk, &gen.NpcTalk{Eid: e.jobNpc})
	wait(1 * time.Second)
	send(c, gen.MsgJobOp, &gen.JobOp{Op: 1, Stage: 3})
	wait(1 * time.Second)
	if !e.jdAccept {
		fail("Lv%d 接受二转试炼失败（job_dialog stage3 state≥2 没来）", e.level)
	}
	gm("goto grassland")
	send(c, gen.MsgAction, &gen.Action{Act: 1, Target: 0})
	k0 := e.kills
	deadline := time.Now().Add(15 * time.Minute)
	lastSpawn, lastCare, lastLog := time.Time{}, time.Time{}, time.Time{}
	for !e.jdGoal && time.Now().Before(deadline) {
		now := time.Now()
		if now.Sub(lastSpawn) > 1500*time.Millisecond {
			send(c, gen.MsgGmCmd, &gen.GmCmd{Cmd: "spawnmob"})
			lastSpawn = now
		}
		if now.Sub(lastCare) > 10*time.Second {
			send(c, gen.MsgGmCmd, &gen.GmCmd{Cmd: "heal"})
			send(c, gen.MsgGmCmd, &gen.GmCmd{Cmd: "dur"})
			lastCare = now
		}
		if now.Sub(lastLog) > 30*time.Second {
			fmt.Printf("%s [p3e2e] 二转试炼：%d/300 真杀\n", tag, e.kills-k0)
			lastLog = now
		}
		time.Sleep(200 * time.Millisecond)
		drain(c, tag)
	}
	if !e.jdGoal {
		fail("二转试炼 300 杀未达标（实杀 %d，job_dialog state3 没来）", e.kills-k0)
	}
	fmt.Printf("%s [p3e2e] 二转试炼达标：%d 真杀\n", tag, e.kills-k0)
	gm("gold 2000000") // 手续费 100 万（经济让步，记录在案）
	gm("goto royalia")
	send(c, gen.MsgMoveIntent, &gen.MoveIntent{Dir: 4})
	time.Sleep(600 * time.Millisecond)
	send(c, gen.MsgMoveIntent, &gen.MoveIntent{Dir: 8})
	wait(1 * time.Second)
	send(c, gen.MsgNpcTalk, &gen.NpcTalk{Eid: e.jobNpc})
	wait(1 * time.Second)
	send(c, gen.MsgJobOp, &gen.JobOp{Op: 2, Stage: 3})
	wait(1500 * time.Millisecond)
	if e.stage < 3 {
		fail("交付二转后 stage=%d < 3", e.stage)
	}
	fmt.Println(tag, "[p3e2e] 二转完成 stage=3")

	// 3) 六技能槽：五本书（槽 2~6；槽 1 职业自带）全读 → skills 位图 0b111111 →
	//    草原逐槽真放：每槽举证 skill_cd；伤害槽(1/2/3/5)举证 damage_event；
	//    buff 槽(4 战吼/6 血怒)举证 buff_sync src=0xF000+slot。
	for _, k := range []string{"book_war_2", "book_war_3", "book_war_4", "book_war_5", "book_war_6"} {
		gm("give " + k)
	}
	wait(500 * time.Millisecond)
	books := map[uint16]bool{6102: true, 6103: true, 6104: true, 6105: true, 6106: true}
	used := 0
	for slot, itemId := range e.bag {
		if books[itemId] {
			gm(fmt.Sprintf("use %d", slot))
			used++
		}
	}
	wait(500 * time.Millisecond)
	if used < 5 {
		fail("背包里只找到 %d/5 本技能书（bag_delta 跟踪漏了？）", used)
	}
	if e.skills&0b111111 != 0b111111 {
		fail("读完后 skills 位图 %#b ≠ 111111", e.skills)
	}
	gm("goto grassland")
	wait(600 * time.Millisecond)
	castSlot := func(s uint8) {
		gm("spawnmob")
		gm("heal") // MP 补满，逐槽放
		send(c, gen.MsgAction, &gen.Action{Act: 2, Target: 0, Skill: s})
		wait(1400 * time.Millisecond)
	}
	for s := uint8(1); s <= 6; s++ {
		castSlot(s)
	}
	for _, s := range []uint8{1, 2, 3, 5} { // 伤害槽没打出数字的补放一轮（rollHit 有随机 miss）
		if e.dmgBySlot[s] == 0 {
			castSlot(s)
		}
	}
	wait(1 * time.Second)

	var miss []string
	chk := func(ok bool, name string) {
		if !ok {
			miss = append(miss, name)
		}
	}
	chk(e.level >= 140, fmt.Sprintf("level≥140(got %d)", e.level))
	chk(e.stage >= 3, fmt.Sprintf("stage≥3(got %d)", e.stage))
	chk(e.jdGoal, "job3:300kill-goal")
	chk(e.skills&0b111111 == 0b111111, fmt.Sprintf("skills=111111(got %#b)", e.skills))
	for s := uint8(1); s <= 6; s++ {
		chk(e.cdSeen[s], fmt.Sprintf("skill_cd:slot%d", s))
	}
	for _, s := range []uint8{1, 2, 3, 5} {
		chk(e.dmgBySlot[s] > 0, fmt.Sprintf("damage:slot%d", s))
	}
	chk(e.buffSrc[0xF004], "buff_sync:战吼(slot4)")
	chk(e.buffSrc[0xF006], "buff_sync:血怒(slot6)")
	if len(miss) > 0 {
		fail("missing: %s", strings.Join(miss, ", "))
	}
	fmt.Printf("%s P3 E2E PASS: Lv1 真打→Lv%d 二转（%d 真杀）→六技能槽全可用\n", tag, e.level, e.kills)
}
