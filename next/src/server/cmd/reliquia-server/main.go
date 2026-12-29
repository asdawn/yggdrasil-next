// reliquia-server：竖切单体入口（--role=all 形态，服务端详细设计 §10）。
// 启动顺序：加载数值表（失败即退出）→ 建 Manager（多图）→ 起 gate。
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"reliquia/server/internal/account"
	"reliquia/server/internal/agent"
	"reliquia/server/internal/audit"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/oplog"
	"reliquia/server/internal/opsapi"
	"reliquia/server/internal/profile"
	"reliquia/server/internal/store"
	"reliquia/server/internal/world"
)

// buildVer 由 -ldflags "-X main.buildVer=<git describe>" 注入（tools/release/build.cmd）；
// 未注入时是 "dev"，HUD 与日志都能看到，避免"包里跑的到底是哪版"靠猜。
var buildVer = "dev"

// queueWaitDur 把 -queue-wait 的秒数翻成 world 的口径：0=默认，负数=关排队。
func queueWaitDur(sec int) time.Duration {
	if sec == 0 {
		return 0 // world 侧回落 DefaultQueueWait
	}
	if sec < 0 {
		return -1 // world 侧 <0 = 不排队
	}
	return time.Duration(sec) * time.Second
}

func main() {
	var (
		dir    = flag.String("dataspec", "settings/dataspec", "数值表目录（唯一事实源）")
		listen = flag.String("listen", "127.0.0.1:7777", "gate 监听地址")
		// P6 C0-1 传输安全：PC 端走 TLS 口；明文口留着给固件（无 TLS，HMAC 轨）与本机冒烟。
		tlsListen  = flag.String("tls-listen", "", "P6 C0-1 TLS 监听口（PC 客户端连这个；空=不开）")
		tlsCert    = flag.String("tls-cert", "", "P6 C0-1 TLS 证书 PEM（reliquia-admin -mkcert 生成）")
		tlsKey     = flag.String("tls-key", "", "P6 C0-1 TLS 私钥 PEM")
		tlsHS      = flag.Duration("tls-handshake-timeout", 5*time.Second, "P6 C0-1 TLS 握手上限（超时即断并计数，不占连接名额）")
		requireTLS = flag.Bool("require-tls", false, "P6 C0-1 公网模式：明文口只允许绑回环，否则拒绝启动（防止「以为加密了其实没有」）")
		// P6 C0-2 换机能跑：监听地址（0.0.0.0:7789）不是"玩家能连的地址"，得有对外口径。
		publicAddrF = flag.String("public-addr", "", "P6 C0-2 公告给玩家的地址（域名/公网 IP，可省端口）；进 /stats、welcome、启动横幅。空=从监听口推断，绑通配时不公告")
		mapsF       = flag.String("maps", "royalia,grassland,cave,frostvalley,elfwood,tower,sands,wasteland", "开放地图 key（逗号分隔，首项=新号出生图，须为王都 royalia——q1「reach grassland」要新号走出镇才交付，生在草原会进场秒过；C2-5 首发 8 图覆盖 Lv1→165+Lv140 二转；trial/event_ds/event_bc/secret 赛季锁定(open_season=2)首发不开，见 maps.toml）")
		allowGM     = flag.Bool("allow-gm", false, "启用开发指令 gm_cmd（level/gold/heal/goto/jobkill/reset…）")
		saveDir     = flag.String("savedb", "server/savedb", "角色存盘目录（空串=内存档）")
		storeK      = flag.String("store", "json", "存盘后端：json | sqlite（modernc 零 CGO）| mem")
		luaF        = flag.String("lua", "src/scripts/combat.lua", "P3 战斗结算 Lua 表（相对仓库根；空串或加载失败=Go 内置式）")
		// P6 §7 切口 3/4 + B1：身份闸门 + 连接治理
		strictAuth  = flag.Bool("strict-auth", false, "开发模式（无账号表）下仍绑定角色名与登录凭证，并拒绝空 cred")
		accountsF   = flag.String("accounts", "", "账号表 JSON（空=savedb/accounts.json；off=退回开发放行）")
		gmAccounts  = flag.String("gm-accounts", "", "GM 白名单昵称（逗号分隔，大小写不敏感；空=-allow-gm 打开即全员）")
		inviteCodes = flag.String("invite-codes", "", "P6 C4 内测邀请码白名单（逗号分隔；空=注册不查码）")
		topLogin    = flag.Bool("top-login", true, "同账号二次进场踢旧端（0x8003，需账号表）")
		idleTO      = flag.Duration("idle-timeout", 60*time.Second, "已认证连接静默判死上限（客户端 2s 一跳；0=不判）")
		helloTO     = flag.Duration("hello-timeout", 10*time.Second, "TCP 连上后未发 hello 的判死上限（0=同 idle-timeout）")
		// P6 B2 连接治理：容量 + 每连接限流
		maxConns   = flag.Int("max-conns", gate.DefaultMaxConns, "同时接受的 TCP 连接上限（超限直接拒并给 err31 文案）")
		mapCap     = flag.Int("map-cap", world.DefaultMaxPlayers, "每图在线玩家上限（超限进场回 err31）")
		queueWait  = flag.Int("queue-wait", 120, "满员排队最长秒数（0=用默认 120；负数=不排队，满员直接 err31）")
		rate       = flag.Float64("rate", 40, "每连接入站帧速率上限 msg/s（0=不限流，仅开发用）")
		rateBurst  = flag.Int("rate-burst", 80, "令牌桶 burst（瞬时可容帧数）")
		rateChat   = flag.Float64("rate-chat", 2, "chat 小门 msg/s（0=不设小门）")
		rateMove   = flag.Float64("rate-move", 30, "move 小门 msg/s（0=不设小门）。12/5 老值会误伤贴墙滑动/绕怪转向的正常抖动（实测 RATE 断连 gate=move），30 仍能拦脚本")
		ratePunish = flag.Int("rate-punish", 20, "限流窗口内丢帧达到该次数 → 断连（0=只丢不断）。5 太敏感：掉线一次重连又是一波突发，越断越掉")
		authFails  = flag.Int("auth-fails", 12, "单连接认证失败（口令错/账号不存在）达到该次数 → 断连（爆破封顶）")
		auditDir   = flag.String("audit-dir", "", "P6 B3 关键操作流水(JSONL)目录，空=savedb 同目录，\"off\"=不记")
		snapKeep   = flag.Int("snap-keep", 14, "P6 B3 存档快照保留份数（0=不自动快照）")
		snapHours  = flag.Float64("snap-hours", 24, "P6 B3 自动快照间隔（小时）；停服时额外做一次全量")
		// P6 B4 可观测：落盘日志 / 5s 指标行 / 只读运维口
		logDir     = flag.String("log-dir", "logs", "P6 B4 运行日志目录（按天切分；空或 off=只写 stderr）")
		logLevel   = flag.String("log-level", "info", "P6 B4 日志级别 debug|info|warn|error（低于该级的行不落盘也不上屏）")
		logKeep    = flag.Int("log-keep", 14, "P6 B4 保留最近 N 个日志文件（0=不清理）")
		metricsItv = flag.Duration("metrics", 5*time.Second, "P6 B4 指标行间隔（0=关闭）")
		metricsWar = flag.Float64("metrics-warn", 60, "P6 B4 帧预算告警阈值（某图 tick P99 占预算 ≥该百分比时打 WARN）")
		httpAddr   = flag.String("http", "127.0.0.1:7778", "P6 B4 运维口地址 /healthz /stats（空=不开；绑非回环时必须配 -http-user/-http-pass，否则拒绝启动）")
		httpUser   = flag.String("http-user", "", "P6 B4 运维口 Basic Auth 用户名（空=仅允许本机回环免鉴权）")
		httpPass   = flag.String("http-pass", "", "P6 B4 运维口 Basic Auth 口令")
		pprofOn    = flag.Bool("pprof", false, "P6 B4 挂 /debug/pprof（能读进程内存，默认不挂）")
		motd       = flag.String("motd", "", "P6 B4 登录公告（横幅样式，进场后单发；空=不发）。C0-2：文案里的 {addr} 会替换成 -public-addr 的对外地址")
		// P6 B5 版本与更新通道
		assetVer    = flag.String("asset-ver", "", "P6 B5 服务端资源包指纹（导出脚本算，welcome 回显；空=老包语义 m0）")
		updateURL   = flag.String("update-url", "", "P6 B5 更新指引地址（版本不符时随 0x8005/welcome 给客户端）")
		strictDig   = flag.Bool("strict-digest", false, "P6 B5 数值表闸门：客户端上报 digest 与本进程不符即拒（老包空 digest 不受影响）")
		strictAsst  = flag.Bool("strict-asset", false, "P6 B5 资源闸门：客户端上报 asset_ver 与 -asset-ver 不符即拒（需两者非空）")
		printDigest = flag.Bool("print-digest", false, "P6 B5 只打印 dataspec 摘要后退出（导出脚本烘焙 build_info 用，唯一实现）")
		showVer     = flag.Bool("version", false, "打印构建号/协议版本/数值表目录后退出")
		// next.r1 B02：世界 profile。省略或 legacy 保持原启动；next 走独立校验与存档根。
		profileF      = flag.String("profile", "legacy", "世界规则包：legacy|next")
		worldID       = flag.String("world", "", "next 世界标识（[a-z][a-z0-9_-]{0,31}）")
		initNext      = flag.Bool("init-next", false, "next 首次允许创建空存档根")
		exportDisplay = flag.String("export-display", "", "next：导出展示投影到目录后退出")
	)
	flag.Parse()
	visited := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	digestOnly := *printDigest || *exportDisplay != ""
	cfg, err := profile.Resolve(profile.Flags{
		Profile:    *profileF,
		World:      *worldID,
		Dataspec:   *dir,
		Maps:       *mapsF,
		Listen:     *listen,
		HTTP:       *httpAddr,
		Store:      *storeK,
		SaveDB:     *saveDir,
		LogDir:     *logDir,
		InitNext:   *initNext,
		AllowGM:    *allowGM,
		Accounts:   *accountsF,
		Lua:        *luaF,
		Visited:    visited,
		DigestOnly: digestOnly && (*profileF == profile.Next || *profileF == "next"),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "profile: %v\n", err)
		os.Exit(2)
	}
	if cfg.Profile == profile.Next {
		if *showVer {
			fmt.Printf("reliquia-server build=%s profile=next dataspec=%s\n", buildVer, cfg.Dataspec)
			return
		}
		if *printDigest {
			printNextDigest(cfg.Dataspec)
			return
		}
		runNext(cfg, *exportDisplay)
		return
	}
	if *exportDisplay != "" {
		fmt.Fprintln(os.Stderr, "legacy 不支持 -export-display")
		os.Exit(2)
	}
	if *printDigest {
		var st dataspec.Store
		if err := st.Load(*dir); err != nil {
			fmt.Printf("digest error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("%s\n", st.Get().Digest)
		return
	}
	if *showVer {
		fmt.Printf("reliquia-server build=%s proto=%d dataspec=%s\n", buildVer, gen.ProtoVer, *dir)
		return
	}

	// P6 B4：日志出口换成"分级 + 按天落盘 + stderr 镜像"，上层拿到的仍是 *log.Logger
	// （56 处 logger.Printf 一行不用改）。级别拼错要立刻说，别静默按 info 跑一天。
	lvl, err := oplog.ParseLevel(*logLevel)
	if err != nil {
		fmt.Printf("reliquia WARN %v（按 info 运行）\n", err)
		lvl = oplog.Info
	}
	ld := *logDir
	if ld == "off" || ld == "none" {
		ld = ""
	}
	logger, logSink := oplog.New(oplog.Options{
		Dir: ld, Level: lvl, Mirror: true, Prefix: "reliquia ", Keep: *logKeep,
	})
	started := time.Now() // P6 B4：uptime 从这里算（指标行与 /healthz 同一口径）
	var ready atomic.Bool // P6 B4：/healthz 的"能不能进人"（停服时先置 false）
	if ld != "" {
		logger.Printf("日志：目录 %s 级别 %s 保留 %d 份（当前文件 %s）", ld, lvl, *logKeep, logSink.Path())
	}
	defer func() {
		// 正常退出走 graceful；这里兜住"起服中途就 Fatalf/报错退出"的路径（Sink 未关=最后几行没 Sync，
		// 但每行都 Sync 过，所以只可能少 0 行，重复 Close 无害）。
		if err := logSink.Close(); err != nil {
			fmt.Printf("reliquia WARN 日志文件关闭失败：%v\n", err)
		}
	}()

	var spec dataspec.Store
	if err := spec.Load(*dir); err != nil {
		logger.Fatalf("dataspec load: %v", err)
	}
	snap := spec.Get()
	nPortal, nJob := 0, 0
	if snap.Portals != nil {
		nPortal = len(snap.Portals.Portal)
	}
	if snap.Jobs != nil {
		nJob = len(snap.Jobs.Job)
	}
	logger.Printf("dataspec ok: classes=%d monsters=%d portals=%d jobs=%d tick_hz=%d digest=%s",
		len(snap.Classes.Class), len(snap.Monsters.Monster), nPortal, nJob,
		snap.Config.TickHz, snap.Digest)
	// P5 逐格地形（可走性权威）：落盘图数 + 与矩形外观层的漂移说明
	if len(snap.Terrain) > 0 {
		nb := 0
		var keys []string
		for _, g := range snap.Terrain {
			nb += g.Count()
			keys = append(keys, fmt.Sprintf("%s=%d", g.Map, g.Count()))
		}
		logger.Printf("dataspec terrain: %d 图逐格阻挡 %d 格 (%s)", len(snap.Terrain), nb, strings.Join(keys, " "))
		for _, note := range snap.TerrainNotes {
			logger.Printf("dataspec terrain drift: %s", note)
		}
	} else {
		logger.Printf("dataspec terrain: 无 terrain/ 目录 → 可走性按 structures 矩形回退")
	}

	var cs store.BlobStore
	switch *storeK {
	case "sqlite":
		if *saveDir == "" {
			logger.Fatalf("sqlite 需要 -savedb 目录")
		}
		db, err := store.NewSQLite(*saveDir + "/reliquia.db")
		if err != nil {
			logger.Fatalf("sqlite store: %v", err)
		}
		cs = db
		defer db.Close()
	case "mem":
		cs = store.NewMem()
	default:
		if *saveDir != "" {
			js, err := store.NewJSON(*saveDir)
			if err != nil {
				logger.Fatalf("json store: %v", err)
			}
			cs = js
		}
	}

	// P6 B1 账号表：默认与角色档同目录（savedb/accounts.json）；-accounts=off 退回开发放行。
	accPath := *accountsF
	switch accPath {
	case "":
		if *saveDir != "" {
			accPath = *saveDir + "/accounts.json"
		}
	case "off", "none":
		accPath = ""
	}
	var accts *account.Store
	if *accountsF != "off" && *accountsF != "none" {
		as, err := account.Open(accPath)
		if err != nil {
			logger.Fatalf("accounts: %v", err)
		}
		accts = as
	}

	// P6 C0-2：对外公告地址。必须在 gate.Listen 之前算——它要进 agent.Options 随 welcome 下发，
	// 而且写错就该在起服时说清楚（0.0.0.0 当公告地址是最常见的那种"照着报错信息反而连不上"）。
	publicAddr, err := gate.PublicAddr(*publicAddrF, *listen, *tlsListen)
	if err != nil {
		logger.Fatalf("公告地址不对：%v", err)
	}

	luaScript := *luaF
	if luaScript != "" {
		if _, err := os.Stat(luaScript); err != nil {
			logger.Printf("lua 表 %s 不可用（%v）：改用 Go 内置式", luaScript, err)
			luaScript = ""
		}
	}
	// P6 B3：关键操作流水（金币/强化/转职/跳图/GM/顶号）。与 stdout 日志分文件写：
	// 日志会被节流与轮转，流水要能按人按时间反查。建不出来只降级告警，绝不拦开服。
	var al *audit.Log
	ad := *auditDir
	if ad == "" {
		ad = *saveDir
	}
	if ad != "" && ad != "off" {
		a, err := audit.New(ad)
		if err != nil {
			logger.Printf("WARN 审计流水关闭（%v）：金币/强化将对不上账，尽快修", err)
		} else {
			al = a
			logger.Printf("审计流水：%s", al.Path())
		}
	}
	mgr := world.NewManager(world.ManagerOptions{
		Spec: &spec, Keys: splitKeys(*mapsF), AllowGM: *allowGM, Store: cs, Logger: logger,
		LuaScript: luaScript, MaxPlayers: *mapCap, Audit: al, QueueWait: queueWaitDur(*queueWait),
	})
	// P6 C4：ban 钩子要按账号名踢在线的人，注册表由 main 持有引用（gate 见到非 nil 就直接用）。
	online := agent.NewOnlineRegistry()
	g, err := gate.Listen(*listen, &spec, mgr, agent.Options{
		AllowGM: *allowGM, GMAccounts: splitKeys(*gmAccounts), Accounts: accts,
		Online:      online,
		InviteCodes: splitKeys(*inviteCodes),
		TopLogin:    *topLogin && accts != nil, StrictAuth: *strictAuth,
		IdleTimeout: *idleTO, HelloTimeout: *helloTO, BuildVer: buildVer,
		MaxConns: *maxConns, RatePerSec: *rate, RateBurst: *rateBurst,
		ChatPerSec: *rateChat, MovePerSec: *rateMove, RatePunish: *ratePunish,
		AuthMaxFails: *authFails,
		AssetVer:     *assetVer, UpdateURL: *updateURL, PublicAddr: publicAddr,
		RequireDigest: *strictDig, RequireAsset: *strictAsst,
	}, logger)
	if err != nil {
		logger.Fatalf("gate: %v", err)
	}
	// P6 C0-1 传输安全。顺序是刻意的：先判明文口合规（一条 Fatalf 就够，别签完证书才发现绑错），
	// 再开 TLS 口。requireTLS 不做"强制所有端加密"——那是把固件/HMAC 轨和测试链一起打死；
	// 它做的是"公网地址上绝不出现明文业务口"。
	if err := gate.PlainAddrAllowed(*listen, *requireTLS); err != nil {
		logger.Fatalf("明文口配置不安全：%v", err)
	}
	tlsDesc := "off"
	if *tlsListen != "" {
		if *tlsCert == "" || *tlsKey == "" {
			logger.Fatalf("-tls-listen 需要 -tls-cert 与 -tls-key（先生成：reliquia-admin -mkcert -mkcert-host localhost,127.0.0.1）")
		}
		if err := g.AddTLS(*tlsListen, *tlsCert, *tlsKey, *tlsHS); err != nil {
			logger.Fatalf("TLS gate: %v", err)
		}
		tlsDesc = fmt.Sprintf("%s(握手≤%v)", g.TLSAddr(), *tlsHS)
	} else if *requireTLS {
		logger.Printf("WARN -require-tls 已开但没有 -tls-listen：现在只是把明文口收成回环，外部谁也连不上（不是加密，是关门）")
	} else if !gate.IsLoopbackAddr(*listen) {
		// 只在"明文口绑到了非回环地址"时报警——那是真的把口令/token 摊到公网上。
		// 本机开发天天跑，天天 WARN 只会让人无视它。
		logger.Printf("WARN 明文口 %s 不在回环上且未开 TLS：口令与 token 在网络层是明文，公网请配 -tls-listen（C0-1）", *listen)
	}
	for _, m := range mgr.MapsForTest() {
		w, h, biome, safe := m.Dims()
		logger.Printf("map %s(id=%d) %dx%d biome=%s safe=%v", m.Key, m.ID, w, h, biome, safe)
	}
	authDesc := "dev(无账号表)"
	if accts != nil {
		authDesc = fmt.Sprintf("accounts=%s(%d) top-login=%v kdf=argon2id m=%d t=%d p=%d",
			accPath, accts.Count(), *topLogin, account.Params().Memory, account.Params().Time, account.Params().Threads)
	}
	logger.Printf("ready on %s build=%s proto=%d (maps=%s store=%s gm=%v save=%q auth=%s strict=%v idle=%v hello=%v tls=%s)",
		*listen, buildVer, gen.ProtoVer, *mapsF, *storeK, *allowGM, *saveDir, authDesc, *strictAuth, *idleTO, *helloTO, tlsDesc)
	// P6 C0-2：把"玩家该连哪儿"单独一行喊出来。部署的人照这行抄进公告/防火墙，
	// 而不是照 -listen 抄——0.0.0.0 抄出去就是一堆"连不上"的报障。
	if publicAddr != "" {
		how := "明文（不加密，只适合本机/内网测试）"
		if g.TLSEnabled() {
			how = "TLS：客户端带 --tls --tls-ca=<ca.crt>"
		}
		logger.Printf("玩家连接地址：%s　%s", publicAddr, how)
		if !gate.IsLoopbackAddr(publicAddr) && !g.TLSEnabled() {
			logger.Printf("WARN 对外地址 %s 不在回环上但没开 TLS 口：现在开服等于把口令明文发给整条链路", publicAddr)
		}
	} else {
		logger.Printf("玩家连接地址：未公告（监听口绑在通配地址上，进程无法推断公网地址；请配 -public-addr=<域名:端口>）")
	}
	// P6 B5：闸门开没开要说清楚，否则"内测包连不上"会查半天。空 digest 的老包永远放行。
	on := map[bool]string{true: "开", false: "关"}
	logger.Printf("版本闸门：digest %s（本进程 %s）· 资源 %s（-asset-ver %q）· 更新地址 %q",
		on[*strictDig], snap.Digest, on[*strictAsst], *assetVer, *updateURL)
	rateDesc := "off"
	if *rate > 0 {
		rateDesc = fmt.Sprintf("%v/s burst %d（chat %v/s · move %v/s · 超限 %d 次/%v 断连）",
			*rate, *rateBurst, *rateChat, *rateMove, *ratePunish, time.Minute)
		if *ratePunish <= 0 {
			rateDesc = fmt.Sprintf("%v/s burst %d（只丢不断）", *rate, *rateBurst)
		}
	}
	queueDesc := fmt.Sprintf("满员排队 ≤%ds（等满回落 err31）", *queueWait)
	if *queueWait < 0 {
		queueDesc = "满员不排队（直接 err31）"
	}
	logger.Printf("gate 容量：连接 ≤%d，每图在线 ≤%d；%s；入站限流：%s；认证失败 ≤%d 次/连接",
		*maxConns, *mapCap, queueDesc, rateDesc, *authFails)
	if accts == nil {
		logger.Printf("WARN 未启用账号表：任何连接都能用任意昵称进场（-strict-auth 只绑名称不验口令）。内测/正式必须带 -accounts")
	}
	if *allowGM {
		if *gmAccounts == "" {
			logger.Printf("WARN GM 指令全局开放（任意连接可 gold/give/level）：内测请用 -gm-accounts 收成白名单")
		} else {
			logger.Printf("GM 白名单：%s", *gmAccounts)
		}
	}

	// P6 B3：自动快照（默认每 24h 一份，保留 14 份）。快照是"回滚演练"的前提——
	// 没有可指的时点，备份等于不存在。
	snapOn := *storeK == "json" && *saveDir != "" && *snapKeep > 0
	doSnap := func(label string) {
		if !snapOn {
			return
		}
		name, err := store.Snapshot(*saveDir, label)
		if err != nil {
			logger.Printf("WARN 快照失败 label=%q: %v", label, err)
			return
		}
		gone, perr := store.PruneSnaps(*saveDir, *snapKeep)
		logger.Printf("快照 %s（保留 %d 份，清理 %d 份）", name, *snapKeep, len(gone))
		if perr != nil {
			logger.Printf("WARN 快照清理失败：%v", perr)
		}
	}
	snapStop := make(chan struct{})
	if snapOn {
		go func() {
			t := time.NewTicker(time.Duration(*snapHours * float64(time.Hour)))
			defer t.Stop()
			for {
				select {
				case <-t.C:
					doSnap("")
				case <-snapStop:
					return
				}
			}
		}()
		logger.Printf("存档快照：每 %vh 一份，保留 %d 份（%s）", *snapHours, *snapKeep, store.SnapDir(*saveDir))
	}

	// P6 B4：5s 指标行 + 只读运维口。两者共用一份快照口径，避免"日志说没事、网页说有事"。
	// 纪律：指标只读，改状态一律走 GM 指令；运维口默认绑回环，公网暴露必须带口令。
	header := func() world.MetricsHeader {
		return world.MetricsHeader{Uptime: time.Since(started), Conns: int(g.Conns()), Online: g.Online(), BuildVer: buildVer}
	}
	stopMetrics := mgr.StartMetrics(*metricsItv, header, *metricsWar)
	defer stopMetrics()
	if *metricsItv > 0 {
		logger.Printf("指标行：每 %v 一条（帧预算告警阈值 %v%%）；关服前会再打一条汇总", *metricsItv, *metricsWar)
	}
	// P6 C0-2：运维口一旦绑到非回环，就必须带口令。以前只是"没配口令就只放行回环"，
	// 结果是端口开着、外面谁都进不来、/healthz 还照回——运维以为服务坏了，安全上也没省。
	opsAuth := !gate.IsLoopbackAddr(*httpAddr)
	if *httpAddr != "" && opsAuth && (*httpUser == "" || *httpPass == "") {
		logger.Fatalf("运维口 %s 不在回环上：请配 -http-user/-http-pass，或改绑 127.0.0.1:7778 再走本机反代（deploy/README.md §3）", *httpAddr)
	}
	web, err := opsapi.Listen(opsapi.Options{
		Addr: *httpAddr, User: *httpUser, Pass: *httpPass, PPROF: *pprofOn, Logger: logger,
		RequireAuth: opsAuth,
		Snapshot: func() opsapi.Snapshot {
			h := header()
			ms := mgr.Metrics()
			s := opsapi.Snapshot{
				Uptime: h.Uptime, BuildVer: buildVer, ProtoVer: gen.ProtoVer,
				Digest: spec.Get().Digest, // 热重载后必须是现值，不能是启动期快照
				Conns:  g.Conns(), MaxConns: g.MaxConns(), Rejected: g.Rejected(), Online: h.Online,
				Maps: ms, Line: mgr.MetricsLine(h), Ready: ready.Load(),
				MaintLeft: mgr.MaintRemaining(), // GM maint 后 /stats 也能看到还剩几秒
				// P6 C0-2：换机部署时最常被问的三项——对外地址、TLS 口开没开、握手失败在不在涨。
				PublicAddr: publicAddr, TLSEnabled: g.TLSEnabled(),
				TLSConns: g.TLSConns(), TLSFailures: g.TLSFailures(),
			}
			s.ConnsTotal, s.DiscTotal = mgr.SessTotals() // P6 C4 Go/No-Go：断连率=DiscTotal/ConnsTotal
			if p := logSink.Path(); p != "" {
				s.LogPath = p
				_, _, s.LogErrors, _ = logSink.Stats()
			}
			if al != nil {
				s.AuditPath = al.Path()
				_, s.AuditErrs = al.Stats()
			}
			if hs, ok := mgr.HungryMap(*metricsWar); ok {
				s.Alert = fmt.Sprintf("%s tick p99=%.1fms（预算 %.0f%%，慢帧 %d，丢命令 %d，队列 %d/%d）",
					hs.Key, hs.TickP99MS, hs.BudgetP99(), hs.SlowTicks, hs.Dropped, hs.Queued, hs.QueueCap)
			}
			return s
		},
	})
	if err != nil {
		logger.Printf("WARN 运维口未启动（%v）：/healthz /stats 不可用，指标仍写日志", err)
	} else if web != nil {
		defer web.Close()
	}
	ready.Store(true)

	// P6 B4：优雅停服收拢成一个函数——信号（Ctrl+C/SIGTERM）和 GM maint 倒计时到点走同一条路。
	// 只走一次（once），且顺序固定：先摘 ready/停 ticker（不再进新指标）→ 关 gate（拒新连）
	// → 各图存盘 → 快照 → 关审计。反过来先关盘再关连接，最后一秒的操作就丢了。
	var shutdownOnce sync.Once
	graceful := func(why string) {
		shutdownOnce.Do(func() {
			ready.Store(false)
			stopMetrics()
			logger.Printf("shutting down（%s）", why)
			logger.Printf("%s", mgr.MetricsLine(header())) // 停服汇总（含各图最终 P99/队列/丢弃）
			if hs, ok := mgr.HungryMap(0); ok && hs.Dropped > 0 {
				logger.Printf("WARN 本次运行有命令被丢弃：%s drop=%d（队列 %d/%d）——玩家侧表现为「指令没反应」",
					hs.Key, hs.Dropped, hs.Queued, hs.QueueCap)
			}
			if web != nil {
				web.Close()
			}
			close(snapStop)
			g.Close()
			mgr.StopAll() // 各图清场存盘
			doSnap("shutdown")
			if al != nil {
				if n, e := al.Stats(); e > 0 {
					logger.Printf("WARN 审计流水写入失败 %d 次（成功 %d 条）：检查磁盘与权限", e, n)
				}
				if err := al.Close(); err != nil {
					logger.Printf("审计流水关闭失败：%v", err)
				}
			}
			if n, muted, errs, rot := logSink.Stats(); errs > 0 {
				logger.Printf("WARN 日志落盘失败 %d 行（写出 %d，挡掉 %d，轮转 %d）", errs, n, muted, rot)
			}
			_ = logSink.Close()
		})
	}

	// P6 B4：GM 运维指令的落地动作（notice/maint 在世界层解析，关服与热表只有 main 能做）。
	mgr.SetOpsHooks(world.OpsHooks{
		ReloadSpec: func() error {
			old := spec.Get().Digest
			if err := spec.Load(*dir); err != nil { // 校验失败不替换旧快照（dataspec 口径）
				return err
			}
			ns := spec.Get()
			logger.Printf("数值表热重载：%s → %s（classes=%d monsters=%d items=%d）", old, ns.Digest,
				len(ns.Classes.Class), len(ns.Monsters.Monster), len(ns.Items.Item))
			logger.Printf("WARN 热重载只影响后续按表现算的部分：已生成的怪物/地形仍是建图期快照，要全量生效请重启")
			return nil
		},
		Snapshot: func(label string) { doSnap(label) },
		// P6 C4 封禁管理面：ban <账号名> / unban <账号名>。
		// 顺序钉死：先写账号表（落盘、重启仍在）再踢在线端——反了会出现"踢完到写盘之间重新登进来"。
		// 踢人复用顶号链路（挂起实体=进度落盘 → kick reason=3 → gracefulFIN），审计自动落 kind=kick。
		Ban: func(name string, on bool) (string, error) {
			if accts == nil {
				return "", fmt.Errorf("未启用账号表（开发模式没有账号可封）")
			}
			rec, err := accts.SetBanned(name, on)
			if err != nil {
				if err == account.ErrUnknown {
					return "", fmt.Errorf("没有账号 %q（封禁只作用于已注册账号；挡陌生人用邀请码白名单）", name)
				}
				return "", err
			}
			kicked := false
			if on {
				kicked = online.Kick(rec.Name, 3, "账号已被封禁（有误请联系管理员）")
			}
			if al != nil {
				al.Ev("ban", rec.Display, map[string]any{"on": on, "kicked": kicked})
			}
			switch {
			case on && kicked:
				return fmt.Sprintf("已封禁 %s 并踢下线（kick reason=3）；解封前重登进不来", rec.Display), nil
			case on:
				return fmt.Sprintf("已封禁 %s（当前不在线）；解封前重登进不来", rec.Display), nil
			default:
				return fmt.Sprintf("已解封 %s：原口令与 token 恢复可用", rec.Display), nil
			}
		},
		Shutdown: func() error {
			go func() {
				time.Sleep(400 * time.Millisecond) // 让 kick 帧真的发出去再收进程
				graceful("gm maint")
				os.Exit(0)
			}()
			return nil
		},
	})
	if *motd != "" {
		// P6 C0-2：公告里可以写 {addr}，开服时替换成对外地址。省掉"改了域名忘改公告"这一类
		// 全靠人记住的事故——公告是玩家唯一会照抄的字符串，抄错就是"你们服务器连不上"。
		txt := *motd
		if strings.Contains(txt, "{addr}") {
			if publicAddr == "" {
				logger.Printf("WARN 公告里的 {addr} 无值可替换（监听口绑通配且未配 -public-addr）：该位置留空，玩家会看到一句断话")
			}
			txt = strings.ReplaceAll(txt, "{addr}", publicAddr)
		}
		mgr.SetMotd(txt)
		logger.Printf("登录公告：%s", world.SanitizeNotice(txt))
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	graceful("signal")
}

func splitKeys(s string) []string {
	var out []string
	for _, k := range strings.Split(s, ",") {
		if k = strings.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	return out
}
