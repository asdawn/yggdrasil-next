// notice.go — P6 B4：系统公告与维护倒计时。
//
// 为什么单独一条 notice 帧：公告、登录 MOTD、维护倒计时在玩家眼里都是"服务器有话对我说"，
// 差别只在停留方式（toast/横幅/弹窗/常驻）。做三条消息=客户端三套 UI + 固件三处解码，
// 掌机端 1.9MB 固件预算经不起这种膨胀，所以一条帧带 style。
//
// 纪律：
//   - 公告是"尽力送达"，不进队列保证：走的是各 session 自己的写锁，慢客户端不拖别人（B2 的分层投递口径）。
//   - 维护倒计时必须让在线的人看见"还剩几秒"，最后 kick(2) 收尾——
//     突然掉线和"知道要被踢"是两种体验，前者只会让人以为是服务器烂。
//   - 世界层的 maint 不自己 os.Exit：关服动作只有 main 做得对（存盘、快照、审计收尾），
//     这里通过 OpsHooks 交回去。
package world

import (
	"strconv"
	"strings"
	"time"

	"reliquia/server/internal/gen"
)

// 公告 style（与 proto.toml 0x8004 注释一致；客户端 messages_gen.gd 同源常量）。
const (
	NoticeToast    uint8 = 1 // 右下短时
	NoticeBanner   uint8 = 2 // 屏幕上方横幅
	NoticeDialog   uint8 = 3 // 居中弹窗
	NoticeMaintain uint8 = 4 // 维护倒计时（HUD 常驻）
)

// noticeMaxRunes 公告正文上限（比聊天宽，但仍截：一条帧撑到几 KB 会咬到固件包缓冲）。
const noticeMaxRunes = 240

// OpsHooks P6 B4：main 注入的运维动作。GM 指令在世界层解析，但"重载表/做快照/关服退出"
// 只有 main 有那些对象；世界层只负责喊，具体动作由钩子完成并回执。
type OpsHooks struct {
	ReloadSpec func() error       // GM reloadspec
	Snapshot   func(label string) // GM snap
	Shutdown   func() error       // maint 到点后的收尾（关 gate→存盘→快照→退出）
	// Ban P6 C4：GM ban/unban 的落地动作（改账号表 + 在线即踢 reason=3）。
	// world 是叶子层不认识 account/agent，由 main 注入闭包；返回给 GM 看的人话回执。
	Ban func(name string, on bool) (string, error)
}

// maintMilestones 倒计时播报点（秒）：到这些剩余秒数时各播一次，避免每秒刷屏。
var maintMilestones = []int{600, 300, 120, 60, 30, 10, 5, 4, 3, 2, 1}

// SetOpsHooks 注入运维钩子（nil 字段=该指令回"未启用"）。
func (mg *Manager) SetOpsHooks(h OpsHooks) {
	mg.mu.Lock()
	mg.ops = h
	mg.mu.Unlock()
}

// opsHooks 取钩子。
func (mg *Manager) opsHooks() OpsHooks {
	mg.mu.Lock()
	h := mg.ops
	mg.mu.Unlock()
	return h
}

// SetMotd 登录公告文本（-motd）。进场后单发给该玩家（见 agent.onCharEnter）。
func (mg *Manager) SetMotd(s string) {
	mg.mu.Lock()
	mg.motd = strings.TrimSpace(s)
	mg.mu.Unlock()
}

// Motd 当前登录公告（空=不发）。
func (mg *Manager) Motd() string {
	mg.mu.Lock()
	s := mg.motd
	mg.mu.Unlock()
	return s
}

// SanitizeNotice 剥控制字符 + 截断（复用聊天那套口径，公告同样来自玩家可见输入）。
func SanitizeNotice(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == 0x7f || (r < 0x20 && r != '\n') {
			continue
		}
		b.WriteRune(r)
	}
	t := strings.TrimSpace(strings.ReplaceAll(b.String(), "\n", " "))
	if len([]rune(t)) > noticeMaxRunes {
		t = string([]rune(t)[:noticeMaxRunes])
	}
	return t
}

// Notice 全服广播一条公告，返回收到的人数。
// 直接写各 session 的出口（Session.Send 自带写锁），不绕 actor 队列：
// 公告不该被"某张图命令队列饱和"卡住，也不该占玩家的限流额度。
func (mg *Manager) Notice(text string, style uint8, secs int) int {
	t := SanitizeNotice(text)
	if t == "" {
		return 0
	}
	if secs < 0 {
		secs = 0
	}
	if secs > 3600 {
		secs = 3600
	}
	body := enc(&gen.Notice{Style: style, Secs: uint16(secs), Text: t})
	n := 0
	for _, s := range mg.party.dirSinks() {
		s.Send(gen.MsgNotice, body)
		n++
	}
	if mg.log != nil {
		mg.log.Printf("公告 style=%d secs=%d 送达 %d 人：%s", style, secs, n, t)
	}
	return n
}

// NoticeSink 发给单个出口（登录 MOTD 用；不广播）。
func NoticeSink(s Sink, text string, style uint8, secs int) {
	if s == nil {
		return
	}
	t := SanitizeNotice(text)
	if t == "" {
		return
	}
	s.Send(gen.MsgNotice, enc(&gen.Notice{Style: style, Secs: uint16(secs), Text: t}))
}

// KickAll 全服下线（维护/关服前）。reason 走 kick 帧（2=维护），客户端据此停自动重连。
func (mg *Manager) KickAll(reason uint8, text string) int {
	n := 0
	for _, s := range mg.party.dirSinks() {
		s.Send(gen.MsgKick, enc(&gen.Kick{Reason: reason, Text: SanitizeNotice(text)}))
		n++
	}
	if mg.log != nil {
		mg.log.Printf("全服下线 reason=%d：%d 人", reason, n)
	}
	return n
}

// MaintainStart 启动维护倒计时（已在倒数则覆盖）。secs<=0 = 取消。
// 到点顺序：末条公告 → KickAll(2) → OpsHooks.Shutdown（由 main 关服）。
// 返回开始时的剩余秒数（-1=取消，-2=无钩子拒绝，其它=成功）。
func (mg *Manager) MaintainStart(secs int, why string) int {
	h := mg.opsHooks()
	if h.Shutdown == nil {
		return -2
	}
	mg.maintMu.Lock()
	if mg.maintStop != nil {
		close(mg.maintStop)
		mg.maintStop = nil
	}
	if secs <= 0 {
		mg.maintUntil = time.Time{}
		mg.maintMu.Unlock()
		if mg.log != nil {
			mg.log.Printf("维护倒计时已取消")
		}
		return -1
	}
	if secs > 3600 {
		secs = 3600 // 最长 1 小时：手滑打 99999 不该让服务器挂个 27 小时的定时器
	}
	stop := make(chan struct{})
	mg.maintStop = stop
	mg.maintUntil = time.Now().Add(time.Duration(secs) * time.Second)
	mg.maintMu.Unlock()

	text := why
	if text == "" {
		text = "服务器维护"
	}
	mg.Notice("服务器将于 "+strconv.Itoa(secs)+" 秒后维护停机："+text, NoticeMaintain, secs)
	if mg.log != nil {
		mg.log.Printf("WARN 维护倒计时开始：%ds（%s）", secs, SanitizeNotice(text))
	}
	go func(secs int, stop chan struct{}) {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		left := secs
		fired := map[int]bool{}
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				left--
				mg.maintMu.Lock()
				if mg.maintStop == stop {
					mg.maintUntil = time.Now().Add(time.Duration(left) * time.Second)
				}
				mg.maintMu.Unlock()
				for _, ms := range maintMilestones {
					if left == ms && !fired[ms] {
						fired[ms] = true
						if left > 10 {
							mg.Notice("维护倒计时 剩余 "+strconv.Itoa(left)+" 秒", NoticeMaintain, left)
						} else {
							mg.Notice("维护开始 剩余 "+strconv.Itoa(left)+" 秒，请就近下线", NoticeToast, 3)
						}
					}
				}
				if left <= 0 {
					mg.Notice("服务器维护中，请稍后再试", NoticeMaintain, 0)
					mg.KickAll(2, "服务器维护，请稍后再试")
					mg.maintMu.Lock()
					if mg.maintStop == stop {
						mg.maintStop = nil
						mg.maintUntil = time.Time{}
					}
					mg.maintMu.Unlock()
					if err := h.Shutdown(); err != nil && mg.log != nil {
						mg.log.Printf("WARN 维护收尾失败：%v", err)
					}
					return
				}
			}
		}
	}(secs, stop)
	return secs
}

// MaintRemaining 当前维护倒计时剩余秒（0=无倒计时）。/stats 与 GM 回显都用它。
func (mg *Manager) MaintRemaining() int {
	mg.maintMu.Lock()
	u := mg.maintUntil
	mg.maintMu.Unlock()
	if u.IsZero() {
		return 0
	}
	d := time.Until(u)
	if d <= 0 {
		return 0
	}
	return int(d.Seconds() + 0.999)
}

// gmNotice / gmMaint：GM 指令入口（combat.go 的 onGmCmd 调这里）。
// 返回给 GM 的回执文本（走 chat SYS 通道，与其它 GM 指令同一反馈口径）。

func (mg *Manager) gmNotice(args []string) string {
	if len(args) < 2 {
		return "用法：notice <1|2|3> <秒> <正文>　（1=toast 2=横幅 3=弹窗）"
	}
	style := uint8(1)
	if n, err := strconv.Atoi(args[0]); err == nil && n >= 1 && n <= 4 {
		style = uint8(n)
	} else {
		return "公告样式只能是 1=toast 2=横幅 3=弹窗 4=倒计时"
	}
	secs := 8
	idx := 1
	if n, err := strconv.Atoi(args[1]); err == nil {
		secs = n
		idx = 2
	} else {
		return "停留秒数必须是数字，例：notice 2 10 十分钟后再开"
	}
	if idx >= len(args) {
		return "公告正文不能为空"
	}
	text := strings.Join(args[idx:], " ")
	n := mg.Notice(text, style, secs)
	return "公告已发送（样式 " + strconv.Itoa(int(style)) + "，送达 " + strconv.Itoa(n) + " 人）"
}

func (mg *Manager) gmMaint(args []string) string {
	if len(args) < 1 {
		if left := mg.MaintRemaining(); left > 0 {
			return "维护倒计时进行中：剩余 " + strconv.Itoa(left) + " 秒（maint 0 取消）"
		}
		return "用法：maint <秒> [原因]　0=取消倒计时"
	}
	n, err := strconv.Atoi(args[0])
	if err != nil {
		return "秒数必须是数字，例：maint 300 数据更新"
	}
	why := strings.Join(args[1:], " ")
	switch r := mg.MaintainStart(n, why); {
	case r == -2:
		return "本服务端未接入关服钩子，maint 不可用（开发单体才可关服）"
	case r == -1:
		if n == 0 {
			return "维护倒计时已取消"
		}
		return "维护倒计时参数非法（秒数需 >0）"
	default:
		return "维护倒计时开始：" + strconv.Itoa(r) + " 秒后全服下线并停机"
	}
}

func (mg *Manager) gmOps(cmd string, args []string) string {
	switch cmd {
	case "reloadspec":
		h := mg.opsHooks()
		if h.ReloadSpec == nil {
			return "数值表热重载未启用（-dataspec 未配置或钩子缺失）"
		}
		if err := h.ReloadSpec(); err != nil {
			return "数值表重载失败：" + err.Error() + "（保留旧表）"
		}
		return "数值表已热重载：" + mg.specDigest()
	case "snap":
		h := mg.opsHooks()
		if h.Snapshot == nil {
			return "快照未启用（mem/sqlite 轨或无 -savedb）"
		}
		h.Snapshot("gm")
		return "已触发存档快照（label=gm）"
	case "ban", "unban":
		// P6 C4：封禁/解封。判据"封一个号，他重登进不来且有文案"的入口在这，
		// 落地动作（账号表 + 在线踢 reason=3 + 审计）在 main 注入的钩子里。
		h := mg.opsHooks()
		if h.Ban == nil {
			return "封禁未启用（本服务端没接账号表）"
		}
		if len(args) < 1 {
			return "用法：" + cmd + " <账号名>（封禁不删档：unban 即恢复原进度与凭证）"
		}
		reply, err := h.Ban(args[0], cmd == "ban")
		if err != nil {
			return err.Error()
		}
		return reply
	}
	return ""
}

func (mg *Manager) specDigest() string {
	if sp := mg.spec.Get(); sp != nil {
		return "digest=" + sp.Digest
	}
	return "digest=?"
}

// 注：maintMu 与 Manager.mu 分开是有意为之——倒计时在别的 goroutine 里读时间戳，
// 不该和"建图/跳图"争同一把锁（Manager.mu 是 Mutex，会把 ticker 卡在建立期上）。
