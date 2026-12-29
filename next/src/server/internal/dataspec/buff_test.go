// buff_test.go — P6 B6-4 消耗品与临时增益：表侧数值锚 + 跨语言对账。
//
// 这一批最容易出的两类事故：
//
//	① 规则散进物品表——某瓶药自己写了 use_cd=0，全局 potion_cd_ms 就形同虚设（脚本连喝回满）。
//	   所以 [buff] 是唯一节奏源，物品只声明"给什么"，本文件把这条钉住。
//	② 客户端预估与服务端裁决不同源——玩家右键看到"攻击 +12 / 60 秒"，服务端只上 5 秒。
//	   TestB64ClientBuffMatchesServer 读的是**生成物** items_data.gd 里的数字（同 B6-3 纪律）。
package dataspec

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"reliquia/server/internal/testrepo"
)

// dsDir 把仓库 dataspec/*.toml 复制进临时目录（只复制顶层表：terrain 卷对本锚无意义，
// 载入期缺目录=按"无逐格卷"处理，与 -dataspec 指到裁剪包的同一条路径）。
func dsDir(t *testing.T) string {
	t.Helper()
	src := filepath.Join(repoRoot(t), "settings", "dataspec")
	dst := t.TempDir()
	ents, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

// patchItem 定位 items.toml 里某个 [[item]] 块，改/加一个字段，返回新内容（没命中=原串）。
// 块定位用 key 行（唯一），只在该块范围内动刀——别做全文替换，同名字段在别的块里也有。
func patchItem(t *testing.T, text, key, field, val string) string {
	t.Helper()
	lines := strings.Split(text, "\n")
	start := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == `key = "`+key+`"` {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatalf("items.toml 里找不到 %s", key)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "[[item]]" {
			end = i
			break
		}
	}
	re := regexp.MustCompile(`(?m)^(\s*` + field + `\s*=).*$`)
	hit := false
	for i := start; i < end; i++ {
		if loc := re.FindStringIndex(lines[i]); loc != nil {
			lines[i] = lines[i][:loc[0]] + field + " = " + val
			hit = true
			break
		}
	}
	if !hit {
		lines = append(lines[:start+1], append([]string{field + " = " + val}, lines[start+1:]...)...)
	}
	return strings.Join(lines, "\n")
}

// loadItemsWith 用改过的 items.toml 载入临时表目录，返回载入错误。
func loadItemsWith(t *testing.T, key, field, val string) error {
	t.Helper()
	dir := dsDir(t)
	src := filepath.Join(repoRoot(t), "settings", "dataspec", "items.toml")
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	patched := patchItem(t, string(raw), key, field, val)
	if patched == string(raw) {
		t.Fatalf("%s.%s 未被改动（锚失效）", key, field)
	}
	if err := os.WriteFile(filepath.Join(dir, "items.toml"), []byte(patched), 0o644); err != nil {
		t.Fatal(err)
	}
	var s Store
	return s.Load(dir)
}

func TestB64BuffRuleGates(t *testing.T) {
	// 缺省回落：Normalize 把 0/负数填成首发定稿值，"服务端在读默认、客户端在读空"不会发生。
	var b BuffRule
	if err := b.Normalize(); err != nil {
		t.Fatalf("零值不该报错（要回落默认）: %v", err)
	}
	if got := DefaultBuffRule(); b.MaxSlots != got.MaxSlots || b.PotionCdMs != got.PotionCdMs ||
		b.MaxDurS != got.MaxDurS || b.MaxVal != got.MaxVal {
		t.Fatalf("缺省不一致： %+v vs %+v", b, got)
	}
	// 越界一律拒表（位上限超过固定数组 = 静默丢增益；护栏写成 0 = 任何 buff 都上不了，
	// 那是笔误而不是开关——要关玩法有 max_slots=0）。
	bad := []BuffRule{
		{MaxSlots: MaxBuffs + 1, PotionCdMs: 1200, MaxDurS: 600, MaxVal: 2000},
		{MaxSlots: 4, PotionCdMs: -1, MaxDurS: 600, MaxVal: 2000},
		{MaxSlots: 4, PotionCdMs: 70000, MaxDurS: 600, MaxVal: 2000},
		{MaxSlots: 4, PotionCdMs: 1200, MaxDurS: 0, MaxVal: 2000},
		{MaxSlots: 4, PotionCdMs: 1200, MaxDurS: 90000, MaxVal: 2000},
		{MaxSlots: 4, PotionCdMs: 1200, MaxDurS: 600, MaxVal: 0},
		{MaxSlots: -2, PotionCdMs: 1200, MaxDurS: 600, MaxVal: 2000},
	}
	for i, r := range bad {
		x := r
		if err := x.Normalize(); err == nil {
			t.Errorf("坏规则 %d（%+v）被 Normalize 放行", i, r)
		}
	}
	// 显式开关（段在、值取 0）：max_slots=0 不接受增益、potion_cd_ms=0 不判冷却。
	// 这两条必须合法，否则"关掉某个玩法"只能靠删表段——删段又会被当成缺段回填默认。
	off := BuffRule{MaxSlots: 0, PotionCdMs: 0, MaxDurS: 600, MaxVal: 2000}
	if err := off.Normalize(); err != nil {
		t.Errorf("显式开关组合应合法（max_slots=0/potion_cd_ms=0）: %v", err)
	}
	if off.MaxSlots != 0 || off.PotionCdMs != 0 {
		t.Errorf("显式 0 被回填成默认了：%+v（缺段与关法必须分得开）", off)
	}
}

func TestB64DurAndCdCurves(t *testing.T) {
	rule := DefaultBuffRule()
	// 时长：秒→毫秒，并夹在 max_dur_s 内（表写飞了也不会出现"永久 buff"）。
	if got := (&Item{BuffKind: BuffAtk, BuffDurS: 60}).DurMs(rule); got != 60_000 {
		t.Errorf("DurMs(60s) = %d, want 60000", got)
	}
	if got := (&Item{BuffKind: BuffAtk, BuffDurS: 99999}).DurMs(rule); got != int64(rule.MaxDurS)*1000 {
		t.Errorf("DurMs 未夹到 max_dur_s：%d", got)
	}
	if got := (&Item{BuffKind: BuffAtk}).DurMs(rule); got != 0 {
		t.Errorf("没配 dur_s 的 buff 件应给 0（=不可施加），实际 %d", got)
	}
	if got := (&Item{HealHP: 60}).DurMs(rule); got != 0 {
		t.Errorf("纯治疗件不应有增益时长")
	}
	// 冷却三态：负数=该件不吃公共冷却、正数=自带、0/缺省=跟随全局。
	if got := (&Item{HealHP: 60}).UseCdMs(rule); got != rule.PotionCdMs {
		t.Errorf("缺省 use_cd 应回落全局 %d，实际 %d", rule.PotionCdMs, got)
	}
	if got := (&Item{HealHP: 60, UseCd: -1}).UseCdMs(rule); got != 0 {
		t.Errorf("use_cd<0 应=不判冷却，实际 %d", got)
	}
	if got := (&Item{HealHP: 60, UseCd: 5000}).UseCdMs(rule); got != 5000 {
		t.Errorf("use_cd>0 应用自带值，实际 %d", got)
	}
	// IsConsumable 只认 slot=0：装备误填 heal_hp 时这里也必须 false（配合载入期拒表双保险）。
	if (&Item{Slot: 1, HealHP: 60}).IsConsumable() {
		t.Error("slot=1 带 heal_hp 不应算消耗品")
	}
	for _, it := range []*Item{{Slot: 0, Recall: 1}, {Slot: 0, Skill: 2}, {Slot: 0, HealHP: 1}, {Slot: 0, BuffKind: BuffSpd, BuffVal: 1, BuffDurS: 1}} {
		if !it.IsConsumable() {
			t.Errorf("%+v 应判为可消耗品", it)
		}
	}
	// 文案：至少覆盖 HP/MP/增益三种，且不能出现空串（空串=toast 里"使用 X（）"这种怪样子）。
	s := (&Item{Name: "p", HealHP: 60, HealMP: 40, BuffKind: BuffAtk, BuffVal: 12, BuffDurS: 60}).UsableText()
	if s != "HP +60·MP +40·攻击 +12 / 60秒" {
		t.Errorf("UsableText = %q，逐字期望 \"HP +60·MP +40·攻击 +12 / 60秒\"（客户端 items_data.gd::usable_text 是同一条串，改一处要改两处）", s)
	}
	if got := (&Item{Slot: 0}).UsableText(); got != "" {
		t.Errorf("空物品 UsableText 应为空，实际 %q", got)
	}
	if BuffKindName(BuffAtk) == "" || BuffKindName(BuffDef) == "" || BuffKindName(BuffSpd) == "" {
		t.Error("三种增益都得有名字（toast/err39 文案要念得出）")
	}
	if BuffKindName(99) == "" {
		t.Error("BuffKindName 越界应有回落文案，不该空串或 panic")
	}
}

// TestB64RealTables 仓库表口径：节奏 = 数值/01 §2 战吼档定稿；药水档位递增；
// 三种增益各自有货架（否则"只能靠精英掉"= 玩家永远凑不齐）；装备不夹带消耗品字段。
func TestB64RealTables(t *testing.T) {
	snap := repoSnap(t)
	b := snap.Config.Buff
	if b.MaxSlots != 4 || b.PotionCdMs != 1200 || b.MaxDurS != 600 || b.MaxVal != 2000 {
		t.Fatalf("[buff] 与定稿不符：%+v（改了表请同步 数值/01 §2 与本锚）", b)
	}
	if got := snap.BuffRuleOf(); got.MaxSlots != b.MaxSlots || got.PotionCdMs != b.PotionCdMs {
		t.Fatal("BuffRuleOf 未透传 [buff]")
	}

	shopOf := map[string][]string{}
	for _, sh := range snap.Shops.Shop {
		for _, k := range sh.Items {
			shopOf[k] = append(shopOf[k], sh.Npc)
		}
	}
	hp := map[string]int{}
	kinds := map[uint8]int{}
	for i := range snap.Items.Item {
		it := &snap.Items.Item[i]
		if it.Slot >= 1 {
			if it.HealHP != 0 || it.HealMP != 0 || it.BuffKind != 0 || it.BuffVal != 0 || it.BuffDurS != 0 {
				t.Fatalf("%s：装备槽件夹带了消耗品字段（会变成第二套面板来源）", it.Key)
			}
			continue
		}
		if it.HealHP > 0 {
			hp[it.Key] = it.HealHP
		}
		if it.BuffKind > 0 {
			kinds[it.BuffKind]++
			if len(shopOf[it.Key]) == 0 {
				t.Errorf("%s：增益剂没有任何货架（掉率通道不该是唯一来源）", it.Key)
			}
			if it.BuffDurS > b.MaxDurS || it.BuffVal > b.MaxVal {
				t.Errorf("%s 超出 [buff] 上限", it.Key)
			}
		}
	}
	// HP 药三档递增，价格也跟着递增（否则玩家只买某一档，货架形同虚设）。
	for _, l := range []struct{ key, prev string }{{"potion_hp_m", "potion_hp_s"}, {"potion_hp_l", "potion_hp_m"}} {
		a, ok1 := hp[l.key]
		p, ok2 := hp[l.prev]
		if !ok1 || !ok2 {
			t.Fatalf("缺 HP 药档：%v（现有 %v）", l, hp)
		}
		if a <= p {
			t.Errorf("%s 回复量 %d 未超过 %s 的 %d", l.key, a, l.prev, p)
		}
		if snap.ItemByKey(l.key).Price <= snap.ItemByKey(l.prev).Price {
			t.Errorf("%s 价格未随档位上升", l.key)
		}
	}
	for _, k := range []uint8{BuffAtk, BuffDef, BuffSpd} {
		if kinds[k] == 0 {
			t.Errorf("增益种类 %d（%s）在表里一件都没有", k, BuffKindName(k))
		}
	}
	// 初级红药必须能在起步两图买到——进游戏第一件事是补给，不该逼玩家跑两级图。
	if n := len(shopOf["potion_hp_s"]); n == 0 {
		t.Fatal("potion_hp_s 无货架")
	} else {
		found := false
		for _, npc := range shopOf["potion_hp_s"] {
			if strings.HasPrefix(npc, "ry_") || strings.HasPrefix(npc, "gr_") {
				found = true
			}
		}
		if !found {
			t.Errorf("potion_hp_s 只在高级图出售：%v（新手必须能在起步两图补给）", shopOf["potion_hp_s"])
		}
	}
	// 掉落通道存在但不越权：这里只挡"配到 100% 掉药"的表笔误（货架才是主力来源）。
	for _, r := range snap.Drops.Roll {
		if !strings.HasPrefix(r.Key, "potion_") && !strings.HasPrefix(r.Key, "elixir_") {
			continue
		}
		if r.RateWan > 3000 || r.EliteRateWan > 5000 {
			t.Errorf("掉落 %s 概率异常（%d/%d 万分比）", r.Key, r.RateWan, r.EliteRateWan)
		}
	}
	// 旧死键 newbie_buff_enabled 已删（真正生效的是 mult=0），别让它复活成"看着像开关"的注释。
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "settings", "dataspec", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "newbie_buff_enabled") {
		t.Error("config.toml 仍有 newbie_buff_enabled（死配置：mult=0 才是关法）")
	}
	if snap.Config.ExpFormula.NewbieBuffMult <= 0 || snap.Config.ExpFormula.NewbieBuffLevel <= 0 {
		t.Error("新手经验 buff 档被清零（04 号 §2 定稿：前 40 级 ×2）")
	}
}

// TestB64BadTablesRejected 校验链负例：坏表必须在载入期炸，而不是带着"用了没效果"的药进游戏。
func TestB64BadTablesRejected(t *testing.T) {
	cases := []struct {
		name, key, field, val, want string
	}{
		{"增益数值超上限", "elixir_atk", "buff_val", "99999", "buff_val"},
		{"增益时长超上限", "elixir_def", "buff_dur_s", "99999", "buff_dur_s"},
		{"增益种类越界", "elixir_spd", "buff_kind", "9", "bad buff_kind"},
		{"有 buff 却没时长", "elixir_atk", "buff_dur_s", "0", "needs buff_val"},
		{"数值为 0 的增益", "elixir_atk", "buff_val", "0", "needs buff_val"},
		{"负回复量", "potion_hp_s", "heal_hp", "-50", "negative heal"},
		{"装备夹带治疗字段", "war_sword_t1", "heal_hp", "50", "must not carry consumable fields"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := loadItemsWith(t, c.key, c.field, c.val)
			if err == nil {
				t.Fatalf("坏表（%s=%s on %s）被放行，应含 %q", c.field, c.val, c.key, c.want)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("报错文案不含 %q：%v", c.want, err)
			}
		})
	}
}

var gdBuffLine = regexp.MustCompile(`(?m)^const BUFF := \{(.*)\}$`)

// TestB64ClientBuffMatchesServer 跨语言对账：items_data.gd 的 BUFF 规则与逐件 heal/buff 字段
// 必须和表一致，且客户端复现的时长/冷却与服务端 DurMs/UseCdMs 同值。
func TestB64ClientBuffMatchesServer(t *testing.T) {
	p := filepath.Clean(filepath.Join(testrepo.Client(t), "src", "godot", "items_data.gd"))
	src, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("读 items_data.gd 失败: %v", err)
	}
	text := string(src)
	blk := gdBuffLine.FindStringSubmatch(text)
	if blk == nil {
		t.Fatal("items_data.gd 里没有 const BUFF：跑 node tools/godot/items2gd.mjs")
	}
	cb := map[string]int{}
	for _, m := range gdKV.FindAllStringSubmatch(blk[1], -1) {
		cb[m[1]], _ = strconv.Atoi(m[2])
	}
	for _, k := range []string{"max_slots", "potion_cd_ms", "max_dur_s", "max_val"} {
		if _, ok := cb[k]; !ok {
			t.Fatalf("客户端 BUFF 缺键 %s", k)
		}
	}
	snap := repoSnap(t)
	s := snap.Config.Buff
	if cb["max_slots"] != s.MaxSlots || cb["potion_cd_ms"] != s.PotionCdMs ||
		cb["max_dur_s"] != s.MaxDurS || cb["max_val"] != s.MaxVal {
		t.Fatalf("客户端 BUFF 规则与 [buff] 不符：%v vs %+v（跑 items2gd）", cb, s)
	}

	client := map[int]map[string]int{}
	for _, m := range gdItemRow.FindAllStringSubmatch(text, -1) {
		id, _ := strconv.Atoi(m[1])
		kv := map[string]int{}
		for _, pair := range gdKV.FindAllStringSubmatch(m[2], -1) {
			n, _ := strconv.Atoi(pair[2])
			kv[pair[1]] = n
		}
		client[id] = kv
	}
	checked := 0
	for i := range snap.Items.Item {
		it := &snap.Items.Item[i]
		c, ok := client[it.ID]
		if !ok {
			t.Fatalf("items_data.gd 没有 id %d（%s）", it.ID, it.Key)
		}
		for k, want := range map[string]int{
			"heal_hp": it.HealHP, "heal_mp": it.HealMP, "buff_kind": int(it.BuffKind),
			"buff_val": it.BuffVal, "buff_dur_s": it.BuffDurS,
		} {
			if c[k] != want {
				t.Fatalf("%s：客户端 %s=%d，表内 %d（转表过期，跑 items2gd）", it.Key, k, c[k], want)
			}
		}
		if it.Slot != 0 || !it.IsConsumable() {
			continue
		}
		// 客户端 use_cd 的等价式（键缺省 = 跟随全局；负数 = 不判）——与服务端 UseCdMs 逐件对齐。
		cCd, hasCd := c["use_cd"]
		if !hasCd {
			cCd = it.UseCd
		}
		got := s.PotionCdMs
		switch {
		case cCd < 0:
			got = 0
		case cCd > 0:
			got = cCd
		}
		if want := it.UseCdMs(s); got != want {
			t.Fatalf("%s：客户端冷却 %d，服务端 %d", it.Key, got, want)
		}
		if it.BuffKind > 0 {
			cDur := int64(c["buff_dur_s"]) * 1000
			if cap := int64(s.MaxDurS) * 1000; cDur > cap {
				cDur = cap
			}
			if want := it.DurMs(s); cDur != want {
				t.Fatalf("%s：客户端时长 %d，服务端 %d", it.Key, cDur, want)
			}
		}
		checked++
	}
	if checked < 9 {
		t.Fatalf("只核对了 %d 件消耗品（药水 6 + 增益剂 3 起步）", checked)
	}
}
