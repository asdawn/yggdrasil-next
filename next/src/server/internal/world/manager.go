// manager.go — P2 多图路由：world 多实例（服务端详细设计 §2/§3，每图一 actor）。
// 纪律：同 cred 的 SUSPENDED 实体在哪张图，重连就回哪张图（CharData.MapKey 为准）；
// 跳图 = 旧图 detach（先落盘新归属）→ 新图 cmdEnter（EID 重分配，玩家侧全量重推）。
package world

import (
	"encoding/json"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"reliquia/server/internal/audit"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/store"
)

// Manager 持有全部在线地图与共享存盘出口。
type Manager struct {
	spec    *dataspec.Store
	allowGM bool
	cstore  store.BlobStore
	log     *log.Logger

	mu        sync.Mutex
	maps      map[string]*Map
	order     []string   // 创建序；[0]=新号缺省出生图
	party     *partyBook // P3：组队注册表 + 在线出口登记（跨图共享）
	lua       atomic.Pointer[luaCombat]
	luaPath   string
	capPlay   int           // P6 B2：每图在线上限（-map-cap；0=DefaultMaxPlayers）
	queueWait time.Duration // P6 C4：满员排队最长等待（0=DefaultQueueWait；<0=不排队）
	// P6 C4 Go/No-Go：会话累计计数（agent.Serve 起止注水），断连率=done/total。
	sessTotal atomic.Int64
	sessDone  atomic.Int64
	qPlay     int // P6 B2：每图 actor 队列深度（0=DefaultCmdQueue=1024）
	au        *audit.Log
	ops       OpsHooks // P6 B4：main 注入的运维动作（reloadspec/snap/shutdown）

	// P6 B4：登录公告 + 维护倒计时。maint* 单独一把锁（见 notice.go 末尾说明）。
	motd       string
	maintMu    sync.Mutex
	maintStop  chan struct{}
	maintUntil time.Time
}

// ManagerOptions 建库参数。Keys 缺省开 5 图（王都+三练级图+仙踪林竖切图）。
type ManagerOptions struct {
	Spec       *dataspec.Store
	Keys       []string
	AllowGM    bool
	SaveDir    string
	Store      store.BlobStore
	Logger     *log.Logger
	LuaScript  string // P3：combat 结算 Lua 表（"" = Go 内置式）
	MaxPlayers int    // P6 B2：每图在线上限（0=DefaultMaxPlayers=120）
	CmdQueue   int    // P6 B2：每图 actor 队列深度（0=DefaultCmdQueue=1024；单测造饱和用）
	// QueueWait P6 C4：满员排队最长等待（0=DefaultQueueWait=120s；<0=不排队，满员直接 err31 老口径）
	QueueWait time.Duration
	Audit     *audit.Log // P6 B3：关键操作流水（nil=不记）；各图与 agent 共用同一出口
}

func NewManager(opt ManagerOptions) *Manager {
	mg := &Manager{
		spec: opt.Spec, allowGM: opt.AllowGM, cstore: opt.Store,
		log: opt.Logger, maps: map[string]*Map{}, party: newPartyBook(),
		capPlay: opt.MaxPlayers, qPlay: opt.CmdQueue, au: opt.Audit, queueWait: opt.QueueWait,
	}
	if opt.LuaScript != "" {
		mg.luaPath = opt.LuaScript
		if lc, err := loadLuaCombat(opt.LuaScript); err == nil {
			mg.lua.Store(lc)
		} else if opt.Logger != nil {
			opt.Logger.Printf("manager: lua load %s: %v (fallback Go 内置式)", opt.LuaScript, err)
		}
	}
	if mg.cstore == nil {
		if opt.SaveDir != "" {
			if js, err := store.NewJSON(opt.SaveDir); err == nil {
				mg.cstore = js
			} else if opt.Logger != nil {
				opt.Logger.Printf("manager: json store %s: %v (fallback mem)", opt.SaveDir, err)
			}
		}
		if mg.cstore == nil {
			mg.cstore = store.NewMem()
		}
	}
	keys := opt.Keys
	if len(keys) == 0 {
		// C2-5：兜底＝首发 8 图（royalia 首＝新号出生图）；open_season>当前赛季的图由下方赛季过滤跳过。
		keys = []string{"royalia", "grassland", "cave", "frostvalley", "elfwood", "tower", "sands", "wasteland"}
	}
	season := 1
	if opt.Spec != nil {
		if s := opt.Spec.Get(); s != nil && s.Config.Season > 0 {
			season = s.Config.Season
		}
	}
	for _, k := range keys {
		// C2-5 赛季开关表：open_season>当前赛季的图首发不开放——即便 -maps 误列了未来赛季图，
		// 也静默跳过（留日志）而不是开成全可走空图让它看起来像 bug。锁定图的进场文案见 performJump。
		if opt.Spec != nil {
			if mp := opt.Spec.Get().MapByKey(k); mp != nil && mp.OpenSeason > season {
				if opt.Logger != nil {
					opt.Logger.Printf("manager: 图 %s open_season=%d > 当前赛季 %d，首发不开放（跳过）", k, mp.OpenSeason, season)
				}
				continue
			}
		}
		mg.addMap(k)
	}
	return mg
}

func (mg *Manager) addMap(key string) *Map {
	mg.mu.Lock()
	defer mg.mu.Unlock()
	if m, ok := mg.maps[key]; ok {
		return m
	}
	mp := mg.spec.Get().MapByKey(key)
	id := uint16(0)
	if mp != nil {
		id = uint16(mp.ID)
	}
	m := NewMap(Options{
		ID: id, Key: key, Spec: mg.spec, AllowGM: mg.allowGM,
		SaveDir: "", Store: mg.cstore, Mgr: mg, Logger: mg.log,
		MaxPlayers: mg.capPlay, CmdQueue: mg.qPlay, Audit: mg.au, QueueWait: mg.queueWait,
	})
	mg.maps[key] = m
	mg.order = append(mg.order, key)
	return m
}

// Audit P6 B3：关键操作流水出口（agent 的 GM/顶号也走这里）；未配置返回 nil，方法 nil 安全。
func (mg *Manager) Audit() *audit.Log {
	if mg == nil {
		return nil
	}
	return mg.au
}

// NoteSession P6 C4 Go/No-Go：agent.Serve 起止各注一次水；nil 安全。
func (mg *Manager) NoteSession(start bool) {
	if mg == nil {
		return
	}
	if start {
		mg.sessTotal.Add(1)
	} else {
		mg.sessDone.Add(1)
	}
}

// SessTotals P6 C4 Go/No-Go：累计会话数 / 累计结束数（断连率=done/total，/stats 暴露）。
func (mg *Manager) SessTotals() (total, done int64) {
	if mg == nil {
		return 0, 0
	}
	return mg.sessTotal.Load(), mg.sessDone.Load()
}

// Map 按 key 取图（未开= nil，调用方回退缺省图）。
func (mg *Manager) Map(key string) *Map {
	mg.mu.Lock()
	defer mg.mu.Unlock()
	return mg.maps[key]
}

// SetMaxPlayers P6 B2：运行期调整每图在线上限（≤0 回到 DefaultMaxPlayers）。
// 给运维/压测用（B4 也可能接 GM），不需要重启。
// 纪律：先快照再逐图设置——持 mg.mu 时不碰 Map.m.mu（world 侧有持 m.mu 调 mgr 的路径）。
func (mg *Manager) SetMaxPlayers(n int) {
	if n <= 0 {
		n = DefaultMaxPlayers
	}
	mg.mu.Lock()
	mg.capPlay = n
	ms := make([]*Map, 0, len(mg.maps))
	for _, m := range mg.maps {
		ms = append(ms, m)
	}
	mg.mu.Unlock()
	for _, m := range ms {
		m.SetPlayerCap(n)
	}
}

// SetQueueWait P6 C4：运行期调整全部图的满员排队最长等待（0=回默认；<0=关排队回 err31 老口径）。
func (mg *Manager) SetQueueWait(d time.Duration) {
	for _, m := range mg.mapsSnapshot() {
		m.SetQueueWait(d)
	}
}

// MaxPlayers 当前每图在线上限（ready 行与指标行显示）。
func (mg *Manager) MaxPlayers() int {
	mg.mu.Lock()
	cap_, first := mg.capPlay, (*Map)(nil)
	for _, m := range mg.maps {
		first = m
		break
	}
	mg.mu.Unlock()
	if first != nil {
		return first.PlayerCap()
	}
	return cap_
}

// Default 新号出生图（Keys 首项；跳镇/跳回失败时的兜底）。
func (mg *Manager) Default() *Map {
	mg.mu.Lock()
	defer mg.mu.Unlock()
	if len(mg.order) == 0 {
		return nil
	}
	return mg.maps[mg.order[0]]
}

// Town 回城目标图（config.session.town_map；未开图则退缺省）。
func (mg *Manager) Town() *Map {
	if m := mg.Map(mg.spec.Get().Config.Session.TownMap); m != nil {
		return m
	}
	return mg.Default()
}

// CharMapKey 读档判断应在哪张图入场（无档/坏档 → ""）。
func (mg *Manager) CharMapKey(cred string) string {
	b, found, err := mg.cstore.Load(cred)
	if err != nil || !found {
		return ""
	}
	var ch struct {
		MapKey string `json:"map_key"`
	}
	if json.Unmarshal(b, &ch) != nil {
		return ""
	}
	return ch.MapKey
}

// Enter agent 入场路由：存档图优先，其次缺省图；接管 SUSPENDED 由 EnterPlayer 完成。
func (mg *Manager) Enter(sink Sink, cred string, classID int) (*Entity, *Map, error) {
	m := mg.Map(mg.CharMapKey(cred))
	if m == nil {
		m = mg.Default()
	}
	if m == nil {
		return nil, nil, errNoMap
	}
	e, err := m.EnterPlayer(sink, cred, classID)
	if err != nil {
		return nil, nil, err
	}
	e.sink.SetMap(m)
	return e, m, nil
}

// PlayerEIDs P6 B1：某账号在全部图上的在线实体（顶号后应只剩一个）。
func (mg *Manager) PlayerEIDs(cred string) []uint32 {
	n := store.NormCred(cred)
	var out []uint32
	for _, m := range mg.mapsSnapshot() {
		if eid, ok := m.Players()[n]; ok {
			out = append(out, eid)
		}
	}
	return out
}

// PurgeChar P6 C0-5 注销：先把该 cred 在全部图上的实体摘干净（Leave 会落盘一次），
// 再删角色存档。顺序不能反——先删后摘会被 actor 写回，表现成"注销成功但下次还能登进来"。
// 快照目录 savedb/snap 里的历史副本**不动**：那是备份，不是可登录状态（口径见 deploy/BACKUP.md，
// 真要"连历史一起抹掉"是运维动作，得人工确认，不该由一个客户端按钮触发）。
// 返回值=被摘掉的实体数，供审计留痕。
func (mg *Manager) PurgeChar(cred string) (int, error) {
	dropped := 0
	for _, m := range mg.mapsSnapshot() {
		if eid := m.EidForCred(cred); eid != 0 && m.LeaveSync(eid) {
			dropped++
		}
	}
	if mg.cstore == nil {
		return dropped, errors.New("world: 未配置角色存档出口，无法删档")
	}
	return dropped, mg.cstore.Delete(cred)
}

// StopAll 关服：各图清场存盘。
func (mg *Manager) StopAll() {
	mg.maintMu.Lock() // P6 B4：先停倒计时，否则收尾过程中它还在广播"剩余 N 秒"
	if mg.maintStop != nil {
		close(mg.maintStop)
		mg.maintStop, mg.maintUntil = nil, time.Time{}
	}
	mg.maintMu.Unlock()
	mg.mu.Lock()
	ms := make([]*Map, 0, len(mg.maps))
	for _, k := range mg.order {
		ms = append(ms, mg.maps[k])
	}
	mg.mu.Unlock()
	for _, m := range ms {
		m.Stop()
	}
}

// MapsForTest 测试枚举（只读快照）。
func (mg *Manager) MapsForTest() []*Map {
	mg.mu.Lock()
	defer mg.mu.Unlock()
	out := make([]*Map, 0, len(mg.order))
	for _, k := range mg.order {
		out = append(out, mg.maps[k])
	}
	return out
}

// mapsSnapshot 内部：全部图的有序快照（Dispatch/world 广播遍历用）。
func (mg *Manager) mapsSnapshot() []*Map { return mg.MapsForTest() }

// ReloadLua P3：热载 combat.lua（GM 指令 / 测试）。成功替换、失败保留旧表并返回错误。
func (mg *Manager) ReloadLua() error {
	if mg.luaPath == "" {
		return errors.New("no lua script configured")
	}
	lc, err := loadLuaCombat(mg.luaPath)
	if err != nil {
		return err
	}
	mg.lua.Store(lc)
	if mg.log != nil {
		mg.log.Printf("manager: lua combat reloaded from %s", mg.luaPath)
	}
	return nil
}

// Lua 当前 combat 表（nil = 用 Go 内置式）。各 Map 经 mgr.Lua() 现取（RCU 语义）。
func (mg *Manager) Lua() *luaCombat {
	if mg == nil {
		return nil
	}
	return mg.lua.Load()
}

var errNoMap = errors.New("no maps opened")
