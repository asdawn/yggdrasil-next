// b3_test.go — P6 B3 验收：存档版本迁移链、关键操作即时落盘、金币/强化/跳图流水可对账。
//
// 三条判据对应三段现实事故：① 老客户端档进新服必须能升上来（否则玩家"号没了"）；
// ② 强化/转职结果不能等 5s 脏批（kill -9 就回档，赔不起）；
// ③ "我金币少了 N"要能按人按时间查回（散着改金币永远只能猜）。
package world

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/audit"
)

// waitFor 轮询（actor 是异步线程，测试不能假设同步完成）。
func waitFor(d time.Duration, fn func() bool) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if fn() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fn()
}

// TestCharMigrate 判据①：P4 前的老档（无 schema_ver/rev、skills=0、stage=0、含坏格）
// 进新服要自动升到当前版，并把升级结果写回磁盘。
func TestCharMigrate(t *testing.T) {
	s := loadRepoSpec(t)
	dir := t.TempDir()
	old := `{"name":"Old","class_id":1,"level":37,"exp":100,"alloc_str":5,"free":3,
"gold":12345,"kills":9,"deaths":1,"x":130,"y":126,
"bag":{"1":{"item":1001,"qty":1},"2":{"item":0,"qty":0}},
"equip":{"1":{"item":1001,"qty":1,"plus":3}},"map_key":"royalia"}`
	if err := os.WriteFile(filepath.Join(dir, "char_old.json"), []byte(old), 0644); err != nil {
		t.Fatal(err)
	}

	lg := &bufLog{}
	mg := NewManager(ManagerOptions{
		Spec: s, Keys: []string{"royalia"}, SaveDir: dir,
		Logger: log.New(lg, "reliquia ", 0),
	})
	defer mg.StopAll()
	m := mg.Map("royalia")

	e, err := m.EnterPlayer(&recSink{tier: 0}, "Old", 1)
	if err != nil {
		t.Fatalf("老档进场：%v（日志：%s）", err, lg.String())
	}
	if e.char.Level != 37 || e.char.Gold != 12345 {
		t.Fatalf("老档数值丢失：Lv%d 金%d", e.char.Level, e.char.Gold)
	}
	if e.char.Stage != 1 || e.char.Skills != 1 {
		t.Fatalf("老档归一失败：stage=%d skills=%d（期望 1/1）", e.char.Stage, e.char.Skills)
	}
	if _, bad := e.char.Bag[2]; bad {
		t.Fatal("空/坏背包格没被迁移摘掉（渲染时会炸）")
	}

	// 离场触发同步落盘，再验盘上真的升级了结构版本
	m.Leave(e.EID)
	path := filepath.Join(dir, "char_old.json")
	ok := waitFor(3*time.Second, func() bool {
		b, err := os.ReadFile(path)
		return err == nil && json.Valid(b) && containsVer(b)
	})
	if !ok {
		b, _ := os.ReadFile(path)
		t.Fatalf("老档没被重写为新版：%s", string(b))
	}
	var ch CharData
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &ch); err != nil {
		t.Fatalf("新版档解析失败：%v", err)
	}
	if ch.SchemaVer != CharSchemaVer {
		t.Fatalf("schema_ver=%d，期望 %d", ch.SchemaVer, CharSchemaVer)
	}
	if ch.Rev == 0 {
		t.Fatal("rev 没随落盘递增（对账时无法定位是哪次写入）")
	}
	t.Logf("迁移链 OK：v0 → v%d，rev=%d，Lv%d 金%d 背包 %d 格", ch.SchemaVer, ch.Rev, ch.Level, ch.Gold, len(ch.Bag))
}

// containsVer 粗检 JSON 里有没有 schema_ver 字段（避免解析成功但字段缺省被当成 0）。
func containsVer(b []byte) bool {
	var raw map[string]any
	if json.Unmarshal(b, &raw) != nil {
		return false
	}
	_, ok := raw["schema_ver"]
	return ok
}

// TestB3CriticalPersistAndAudit 判据②③：强化结果不等 5s 脏批（即时落盘），
// 且金币/强化/跳图都在流水里留痕、按人累加能与盘上余额对上。
func TestB3CriticalPersistAndAudit(t *testing.T) {
	s := loadRepoSpec(t)
	dir := t.TempDir()
	al, err := audit.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer al.Close()
	lg := &bufLog{}
	mg := NewManager(ManagerOptions{
		Spec: s, Keys: []string{"royalia", "elfwood"}, SaveDir: dir, AllowGM: true,
		Logger: log.New(lg, "reliquia ", 0), Audit: al,
	})
	defer mg.StopAll()
	m := mg.Map("royalia")

	e, err := m.EnterPlayer(&recSink{tier: 0}, "Rich", 1)
	if err != nil {
		t.Fatalf("进场：%v（%s）", err, lg.String())
	}
	m.GM(e.EID, "gold 200000")
	m.GM(e.EID, "give war_sword_t1")  // 新号背包为空 → 必落第 1 格
	m.GM(e.EID, "give gem_bless 0 5") // 强化材料（+1 需辉石·命 ×1）

	// 等 actor 把 GM 三棒吃完（背包出现武器）。C3 -race：char 字段进 actor 读，不许外面裸摸
	var bagN int
	if !waitFor(2*time.Second, func() bool {
		actorGet(m, func(*Map) { bagN = len(e.char.Bag) })
		return bagN >= 2
	}) {
		t.Fatalf("GM give 未生效，背包 %d 格（日志：%s）", bagN, lg.String())
	}
	var gold int64
	inActor(t, m, func(*Map) { gold = e.char.Gold })
	if gold != 200000 {
		t.Fatalf("GM gold 未生效：%d", gold)
	}

	t0 := time.Now()
	// C3：强化台现走 npcGuard——王都建图 seed 了锻造师 ry_enhance(130,126)，出生点(128,128) 距 2.83 格够得着，
	// 取它的 eid 喂 EnhanceOp（进 actor 读实体表，-race 干净）。
	var smithEid uint32
	inActor(t, m, func(*Map) {
		for _, ent := range m.entities {
			if ent.Kind == KindNPC && ent.npcKey == "ry_enhance" {
				smithEid = ent.EID
			}
		}
	})
	if smithEid == 0 {
		t.Fatal("royalia 没 seed 锻造师 ry_enhance（enhance npcGuard 前提不成立）")
	}
	m.EnhanceOp(e.EID, smithEid, 1)
	// 即时落盘：脏批是 5s，这里 2s 内读到 +1 才算真即时（判据"kill -9 后强化结果不丢"）
	path := filepath.Join(dir, "char_rich.json")
	var disk CharData
	if !waitFor(2*time.Second, func() bool {
		b, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		if json.Unmarshal(b, &disk) != nil {
			return false
		}
		return disk.Bag[1].Plus >= 1
	}) {
		t.Fatalf("强化结果 2s 内没落盘（还在等 5s 脏批？）：%+v", disk.Bag[1])
	}
	el := time.Since(t0)
	if disk.Bag[1].Plus != e.char.Bag[1].Plus {
		t.Fatalf("盘上 +%-d 与内存 +%-d 不一致", disk.Bag[1].Plus, e.char.Bag[1].Plus)
	}
	t.Logf("强化即时落盘：%v 内可见（+1，rate=100 确定性成功）", el.Round(time.Millisecond))

	// 跳图也要留痕
	m.GM(e.EID, "goto elfwood")
	if !waitFor(3*time.Second, func() bool { return hasKind(al, "jump") }) {
		t.Fatalf("流水缺 jump：%s", lg.String())
	}

	// 对账：gold 事件的净增量 == 盘上余额（起点 0）
	net, cnt, err := audit.Summarize(filepath.Dir(al.Path()), []string{"gold"})
	if err != nil {
		t.Fatal(err)
	}
	who := strings.ToLower(e.char.Name) // 汇总按小写归组（经济事件记显示名，GM 事件记账号名）
	if cnt[who] < 2 {
		t.Fatalf("金币事件太少（%d 条）：强化费没走 addGold？", cnt[who])
	}
	if net[who] != disk.Gold {
		t.Fatalf("流水对不上账：Σdelta=%d 盘上余额=%d", net[who], disk.Gold)
	}
	if !hasKind(al, "enhance") {
		t.Fatal("流水缺 enhance 事件（强化只能靠猜）")
	}
	t.Logf("对账 OK：%d 条金币事件净 %+d == 余额 %d；事件类型齐（gold/enhance/jump）",
		cnt[who], net[who], disk.Gold)
}

// hasKind 流水里是否出现过该类型事件。
func hasKind(l *audit.Log, kind string) bool {
	es, _, err := audit.Load(l.Path())
	if err != nil {
		return false
	}
	for _, e := range es {
		if e.Kind == kind {
			return true
		}
	}
	return false
}
