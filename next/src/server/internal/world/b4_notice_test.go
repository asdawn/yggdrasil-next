// b4_notice_test.go — P6 B4 验收：公告全服可达、维护倒计时到点真下线并回调关服。
//
// 两条判据对应两类事故：① "公告发出去了但有人没看见"——跨图在线出口必须都收到，
// 且超长正文要截（一条帧撑大=掌机端包缓冲被咬穿）；
// ② 维护不能只发一条消息就 os.Exit：倒计时要点名播报，最后 kick(2) 让玩家端停自动重连，
// 收尾动作交回 main（世界层不知道存盘/快照/审计怎么关）。
package world

import (
	"strings"
	"sync"
	"testing"
	"time"

	"reliquia/server/internal/gen"
)

// noteSink 记录收到的 (msgID, 关键标签值)，够断言 notice/kick。
type noteSink struct {
	mu     sync.Mutex
	tier   uint8
	texts  map[uint16][]string
	codes  map[uint16][]uint64
	pks    []*gen.PkState      // P6 B6
	dmgEv  []*gen.DamageEvent  // P6 B6：玩家互攻要断言伤害真落地
	cds    []*gen.SkillCd      // P6 B6-2：逐技能冷却帧（b6_skillcd_test.go 断言用）
	bds    []*gen.BagDelta     // P6 B6-3：格子增量（耐久变化靠它可见）
	rep    []*gen.RepairResult // P6 B6-3：修理回执汇总
	errs   []*gen.Error        // P6 B6-2：err35 要带人话文案，静默丢帧=玩家读成吞技能
	infos  []*gen.CharInfo     // P6 B6-3：耐久归零后面板要重发（char_info 是"掉数值"的可见证据）
	bufs   []*gen.BuffSync     // P6 B6-4：增益帧（施加/刷新/到期收尾，一条一帧）
	mix    []*gen.MixResult    // P6 B6-5：合成回执（成/败 + 账单文案）
	menus  []*gen.NpcMenu      // P6 B6-5：面板模式与翅膀开放位图
	selfs  []*gen.SelfUpdate   // C3：血蓝/死亡态回显（GM level 复活要断言这条到了）
	closed bool
}

func newNoteSink() *noteSink {
	return &noteSink{texts: map[uint16][]string{}, codes: map[uint16][]uint64{}}
}

func (s *noteSink) Send(msgID uint16, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch msgID {
	case gen.MsgNotice:
		var n gen.Notice
		n.DecodeBody(body)
		s.texts[msgID] = append(s.texts[msgID], n.Text)
		s.codes[msgID] = append(s.codes[msgID], uint64(n.Style), uint64(n.Secs))
	case gen.MsgChatPack:
		var cp gen.ChatPack
		cp.DecodeBody(body)
		s.texts[msgID] = append(s.texts[msgID], cp.Text)
	case gen.MsgKick:
		var k gen.Kick
		k.DecodeBody(body)
		s.codes[msgID] = append(s.codes[msgID], uint64(k.Reason))
		s.texts[msgID] = append(s.texts[msgID], k.Text)
	case gen.MsgPkState: // P6 B6：红名状态广播（b6_pvp_test.go 断言用）
		var ps gen.PkState
		ps.DecodeBody(body)
		s.pks = append(s.pks, &ps)
	case gen.MsgDamageEvent: // P6 B6：伤害落地证据（谁打的、打了几点）
		var de gen.DamageEvent
		de.DecodeBody(body)
		s.dmgEv = append(s.dmgEv, &de)
	case gen.MsgRepairResult: // P6 B6-3：修理回执（汇总帧，逐件恢复走 bag_delta）
		var rr gen.RepairResult
		rr.DecodeBody(body)
		s.rep = append(s.rep, &rr)
	case gen.MsgBagDelta: // P6 B6-3：格子增量（耐久变化要看得见）
		var bd gen.BagDelta
		bd.DecodeBody(body)
		s.bds = append(s.bds, &bd)
	case gen.MsgSkillCd: // P6 B6-2：本槽冷却（施放成功/被挡重推都会发）
		var sc gen.SkillCd
		sc.DecodeBody(body)
		s.cds = append(s.cds, &sc)
	case gen.MsgError: // P6 B6-2：断言 err35 的文案，而不只是"回过错误帧"
		var er gen.Error
		er.DecodeBody(body)
		s.errs = append(s.errs, &er)
	case gen.MsgCharInfo: // P6 B6-3：面板重发（归零掉属性 / 修理恢复属性都靠它到玩家眼前）
		var ci gen.CharInfo
		ci.DecodeBody(body)
		s.infos = append(s.infos, &ci)
	case gen.MsgBuffSync: // P6 B6-4：增益施加/刷新/到期收尾（"上了什么、还剩多久"的可见证据）
		var bs gen.BuffSync
		bs.DecodeBody(body)
		s.bufs = append(s.bufs, &bs)
	case gen.MsgMixResult: // P6 B6-5：合成回执（账单文案 = 玩家唯一能看到"吞了哪件"的地方）
		var mx gen.MixResult
		mx.DecodeBody(body)
		s.mix = append(s.mix, &mx)
		s.texts[msgID] = append(s.texts[msgID], mx.Text)
	case gen.MsgNpcMenu: // P6 B6-5：合成师面板（mode=5 的 count/wing_mask 决定灰显）
		var nm gen.NpcMenu
		nm.DecodeBody(body)
		s.menus = append(s.menus, &nm)
	case gen.MsgSelfUpdate: // C3：self_update 帧（复活/回血的可见证据）
		var su gen.SelfUpdate
		su.DecodeBody(body)
		s.selfs = append(s.selfs, &su)
	}
}
func (s *noteSink) Tier() uint8   { return s.tier }
func (s *noteSink) SetMap(*Map)   {}
func (s *noteSink) SetEID(uint32) {}

func (s *noteSink) got(msgID uint16) ([]string, []uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.texts[msgID]...), append([]uint64(nil), s.codes[msgID]...)
}

// dmgs P6 B6：取已收到的 damage_event 副本（b6_pvp_test.go 断言伤害真落地）。
func (s *noteSink) dmgs() []*gen.DamageEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*gen.DamageEvent(nil), s.dmgEv...)
}

// bags P6 B6-3：取已收到的 bag_delta 帧副本（耐久/损耗断言用）。
func (s *noteSink) bags() []*gen.BagDelta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*gen.BagDelta(nil), s.bds...)
}

// reps P6 B6-3：取已收到的 repair_result 汇总帧。
func (s *noteSink) reps() []*gen.RepairResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*gen.RepairResult(nil), s.rep...)
}

// charInfos P6 B6-3：取已收到的 char_info 面板帧（归零/修理后的属性变化要看得见）。
func (s *noteSink) charInfos() []*gen.CharInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*gen.CharInfo(nil), s.infos...)
}

// skillCds P6 B6-2：取已收到的 skill_cd 帧副本（b6_skillcd_test.go 断言冷却曲线与重推）。
func (s *noteSink) skillCds() []*gen.SkillCd {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*gen.SkillCd(nil), s.cds...)
}

// buffs P6 B6-4：取已收到的 buff_sync 帧副本（上栈/刷新/到期收尾都靠它举证）。
func (s *noteSink) buffs() []*gen.BuffSync {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*gen.BuffSync(nil), s.bufs...)
}

// mixes P6 B6-5：取已收到的 mix_result 帧（成/败与账单）。
func (s *noteSink) mixes() []*gen.MixResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*gen.MixResult(nil), s.mix...)
}

// npcMenus P6 B6-5：取已收到的 npc_menu 帧（mode/count/wing_mask 三件事都在这一帧里）。
func (s *noteSink) npcMenus() []*gen.NpcMenu {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*gen.NpcMenu(nil), s.menus...)
}

// errCodes P6 B6-2：取已收到的 error 帧错误码序列（只关心码，文案另有 errsTexts）。
func (s *noteSink) errCodes() []uint16 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]uint16, 0, len(s.errs))
	for _, e := range s.errs {
		out = append(out, e.Code)
	}
	return out
}

// errsTexts P6 B6-2：取指定错误码的文案（err35 要说清"哪个槽、还剩几秒"）。
func (s *noteSink) errsTexts(code uint16) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, e := range s.errs {
		if e.Code == code {
			out = append(out, e.Message)
		}
	}
	return out
}

// reset P6 B6-2：清掉已收帧（分段断言用，避免上一条测的帧混进这一条的计数）。
func (s *noteSink) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.texts = map[uint16][]string{}
	s.codes = map[uint16][]uint64{}
	s.pks = nil
	s.dmgEv = nil
	s.cds = nil
	s.errs = nil
	s.bds = nil // P6 B6-3：reset 漏掉新字段 = 分段断言吃到上一条测的帧（消耗式读的另一种坑）
	s.rep = nil
	s.infos = nil
	s.bufs = nil  // P6 B6-4：同上一条教训——新字段不进 reset，分段断言就永远多算一帧
	s.mix = nil   // P6 B6-5：合成回执
	s.menus = nil // P6 B6-5：NPC 面板帧
}

func TestB4NoticeToAllMaps(t *testing.T) {
	s := loadRepoSpec(t)
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"royalia", "grassland"}})
	defer mg.StopAll()

	a, b := newNoteSink(), newNoteSink()
	if _, err := mg.Map("royalia").EnterPlayer(a, "Ann", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := mg.Map("grassland").EnterPlayer(b, "Bob", 1); err != nil {
		t.Fatal(err)
	}
	// C2-2 起进场序列会推任务帧/任务 toast（Bob 落草原=q1 reach 就地交付），
	// 本测验的是 Notice 广播口径 → 进场杂帧在断言前清掉。
	a.reset()
	b.reset()

	if n := mg.Notice("", NoticeBanner, 5); n != 0 {
		t.Fatalf("空公告不该广播，送达 %d", n)
	}
	if n := mg.Notice("今晚 22:00 停机更新", NoticeBanner, 12); n != 2 {
		t.Fatalf("应送达 2 人，得 %d", n)
	}
	for i, sk := range []*noteSink{a, b} {
		texts, codes := sk.got(gen.MsgNotice)
		if len(texts) != 1 || texts[0] != "今晚 22:00 停机更新" {
			t.Fatalf("sink%d 公告不对：%v", i, texts)
		}
		if len(codes) != 2 || codes[0] != uint64(NoticeBanner) || codes[1] != 12 {
			t.Fatalf("sink%d style/secs 不对：%v", i, codes)
		}
	}
	// 超长截断（240 rune）+ 控制字符剥离：一条帧不能因为有人贴 4K 文本就撑爆
	long := strings.Repeat("字", 300) + "\x07x"
	if got := SanitizeNotice(long); len([]rune(got)) != 240 || strings.Contains(got, "\a") {
		t.Fatalf("截断/清洗不对：len=%d %q", len([]rune(got)), got[len(got)-8:])
	}
	// secs 越界钳制（别让人发 secs=65535 把 HUD 挂住）
	mg.Notice("钳制测试", NoticeMaintain, 99999)
	if _, codes := a.got(gen.MsgNotice); codes[len(codes)-1] != 3600 {
		t.Fatalf("secs 应钳到 3600，得 %d", codes[len(codes)-1])
	}
}

func TestB4MaintainFlow(t *testing.T) {
	s := loadRepoSpec(t)
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"royalia"}})
	defer mg.StopAll()

	// 没接钩子（单图/测试单体）：maint 必须明确拒绝，不能"看起来在倒数但其实没人关服"
	if r := mg.MaintainStart(5, "x"); r != -2 {
		t.Fatalf("无钩子应拒绝，得 %d", r)
	}
	var shut atomicInt
	mg.SetOpsHooks(OpsHooks{Shutdown: func() error { shut.set(1); return nil }})

	sk := newNoteSink()
	if _, err := mg.Map("royalia").EnterPlayer(sk, "Mel", 1); err != nil {
		t.Fatal(err)
	}
	if r := mg.MaintainStart(2, "数据更新"); r != 2 {
		t.Fatalf("MaintainStart=%d", r)
	}
	if left := mg.MaintRemaining(); left < 1 || left > 2 {
		t.Fatalf("剩余秒数不对：%d", left)
	}
	texts, codes := sk.got(gen.MsgNotice)
	if len(texts) == 0 || codes[0] != uint64(NoticeMaintain) {
		t.Fatalf("开场倒计时公告缺失：%v %v", texts, codes)
	}
	if !strings.Contains(texts[0], "2 秒后维护停机") || !strings.Contains(texts[0], "数据更新") {
		t.Fatalf("公告文案不对：%q", texts[0])
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && shut.get() == 0 {
		time.Sleep(50 * time.Millisecond)
	}
	if shut.get() == 0 {
		t.Fatal("倒计时到点没回调关服钩子")
	}
	if left := mg.MaintRemaining(); left != 0 {
		t.Fatalf("结束后剩余秒数应清零，得 %d", left)
	}
	kicks, reasons := sk.got(gen.MsgKick)
	if len(kicks) == 0 || reasons[0] != 2 {
		t.Fatalf("维护下线必须 reason=2（客户端据此停自动重连）：%v %v", kicks, reasons)
	}
	if mg.MaintainStart(-3, "") != -1 {
		t.Fatal("secs<=0 应视为取消并返回 -1")
	}
}

func TestB4MaintainCancelAndOverride(t *testing.T) {
	s := loadRepoSpec(t)
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"royalia"}})
	defer mg.StopAll()
	var shut atomicInt
	mg.SetOpsHooks(OpsHooks{Shutdown: func() error { shut.set(1); return nil }})
	sk := newNoteSink()
	if _, err := mg.Map("royalia").EnterPlayer(sk, "Cal", 1); err != nil {
		t.Fatal(err)
	}

	mg.MaintainStart(600, "预告")
	if left := mg.MaintRemaining(); left < 590 {
		t.Fatalf("倒计时没立起来：%d", left)
	}
	mg.MaintainStart(0, "") // 取消
	if left := mg.MaintRemaining(); left != 0 {
		t.Fatalf("取消后剩余 %d", left)
	}
	time.Sleep(1200 * time.Millisecond)
	if shut.get() != 0 {
		t.Fatal("取消后旧 goroutine 仍在跑（会误关机）")
	}
	// 覆盖：再次设定应替换旧倒计时，两条 ticker 不能都活着
	mg.MaintainStart(60, "改点")
	if left := mg.MaintRemaining(); left > 61 || left < 55 {
		t.Fatalf("覆盖后剩余 %d", left)
	}
	if r := mg.gmMaint([]string{"99999"}); !strings.Contains(r, "维护倒计时开始") {
		t.Fatalf("GM 回执不对：%s", r)
	}
	if left := mg.MaintRemaining(); left > 3601 {
		t.Fatalf("secs 未钳制：%d", left)
	}
	mg.MaintainStart(0, "") // 收尾前取消，别让 ticker 在测试里跑到 1 小时
}

func TestB4GMOpsCommands(t *testing.T) {
	s := loadRepoSpec(t)
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"royalia"}, AllowGM: true})
	defer mg.StopAll()
	var reloaded, snapped atomicInt // C3 -race：钩子在 actor 协程里跑，计数器必须带锁
	mg.SetOpsHooks(OpsHooks{
		ReloadSpec: func() error { reloaded.add(1); return nil },
		Shutdown:   func() error { return nil }, // maint 需要关服钩子才会启动（否则只回执"未接入"）
		Snapshot: func(label string) {
			snapped.add(1)
			if label != "gm" {
				t.Errorf("label=%s", label)
			}
		},
	})
	sk := newNoteSink()
	e, err := mg.Map("royalia").EnterPlayer(sk, "Ops", 1)
	if err != nil {
		t.Fatal(err)
	}
	m := mg.Map("royalia")
	gm := func(cmd string) { m.GM(e.EID, cmd) }

	gm("notice 2 5 开服啦")
	gm("snap")
	gm("reloadspec")
	gm("maint 30 更新")
	if !waitFor(2*time.Second, func() bool { return snapped.get() == 1 && reloaded.get() == 1 && mg.MaintRemaining() > 0 }) {
		t.Fatalf("GM 运维指令未生效：snap=%d reload=%d maint=%d", snapped.get(), reloaded.get(), mg.MaintRemaining())
	}
	gm("maint 0")
	if !waitFor(2*time.Second, func() bool { return mg.MaintRemaining() == 0 }) {
		t.Fatal("GM maint 0 没取消倒计时")
	}
	// 参数错误要有可读回执（GM 打错字最想知道的是"哪一段错了"），且不改状态
	for _, bad := range []string{"notice", "notice 9 5 x", "notice 2 abc x", "maint abc"} {
		gm(bad)
	}
	if !waitFor(3*time.Second, func() bool {
		replies, _ := sk.got(gen.MsgChatPack)
		return len(replies) >= 9
	}) {
		r, _ := sk.got(gen.MsgChatPack)
		t.Fatalf("GM 回执太少（%d 条）：%v", len(r), r)
	}
	replies, _ := sk.got(gen.MsgChatPack)
	joined := strings.Join(replies, "｜")
	for _, want := range []string{"用法：notice", "公告样式只能是", "停留秒数必须是数字", "秒数必须是数字", "维护倒计时已取消", "数值表已热重载", "已触发存档快照"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("回执缺 %q：%s", want, joined)
		}
	}
	if mg.MaintRemaining() != 0 || reloaded.get() != 1 || snapped.get() != 1 {
		t.Fatalf("错误参数改了状态：maint=%d reload=%d snap=%d", mg.MaintRemaining(), reloaded.get(), snapped.get())
	}
	// 无钩子时 reloadspec/snap 也要说清楚，而不是"看起来成功了"
	mg2 := NewManager(ManagerOptions{Spec: s, Keys: []string{"royalia"}})
	defer mg2.StopAll()
	if r := mg2.gmOps("reloadspec", nil); !strings.Contains(r, "未启用") {
		t.Fatalf("无钩子回执不对：%s", r)
	}
	if r := mg2.gmOps("snap", nil); !strings.Contains(r, "未启用") {
		t.Fatalf("无快照钩子回执不对：%s", r)
	}
}

// atomicInt 小工具（避免为两个字段引 sync/atomic 整包名冲突）。
type atomicInt struct {
	mu sync.Mutex
	v  int
}

func (a *atomicInt) set(v int) { a.mu.Lock(); a.v = v; a.mu.Unlock() }
func (a *atomicInt) add(v int) { a.mu.Lock(); a.v += v; a.mu.Unlock() }
func (a *atomicInt) get() int  { a.mu.Lock(); defer a.mu.Unlock(); return a.v }
