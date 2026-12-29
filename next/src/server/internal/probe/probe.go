// Package probe — P6 C0-3 探活：把"/healthz 有 503 语义但没人调用"变成"连续失败会留痕、会喊人"。
//
// 形态：一次性的 Check（不常驻），给 cron / systemd timer / 计划任务每分钟调一次，
// 连败计数落在 -probe-state 文件里。为什么不做常驻守护：常驻进程自己死了就没人探活了，
// 而调度器死了在 `systemctl list-timers` 里一眼看得见；内测期这点体量的状态放文件最省心。
//
// 三条链路（后两条可选，配了才测）：
//
//	HTTP  GET  /healthz      进程活着 + 没在停服中（503 也算失败）
//	TCP dial  <host:port>    玩家侧的端口真在监听（运维口绑回环时尤其需要）
//	TLS dial  <host:port>    TLS 握手过得去（只看通不通，不校验证书——证书问题让玩家抱怨）
//
// 通知口径：连续 Need 次失败才动手（默认 3，避免一次网络抖动就半夜喊人），
// 触发时写一行 ERROR 到独立文件（默认与 state 同目录的 probe-alert.log）+
// 可选 POST webhook。达到阈值后默认不再重复喊，除非设了 Repeat。
package probe

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Options 一次探活的全部输入。
type Options struct {
	URL      string // 例 http://127.0.0.1:7778/healthz（空=不测 HTTP）
	User     string // 运维口口令（非回环绑定时 /healthz 也要鉴权）
	Pass     string
	Dial     string        // 例 1.2.3.4:7777（空=不测）
	TLSDial  string        // 例 1.2.3.4:7789（空=不测）
	Timeout  time.Duration // 每条链路的超时，默认 5s
	Need     int           // 连续失败几次算事故，默认 3
	Repeat   int           // 事故期间每隔几次失败重复喊一次，0=不重复
	State    string        // 连败计数文件（必给）
	AlertLog string        // 事故行落地的独立文件（空=State+".alert.log"）
	Webhook  string        // 空=不发通知
	Chat     bool          // webhook 体用 msgtype/text/content 形状（企业微信/钉钉/飞书）
	Now      func() time.Time
}

// Result 一次探活的结果（也是 cron 的输出与退出码依据）。
type Result struct {
	OK        bool     // 本轮三条链路是否全过
	Detail    []string // 每条链路一行：healthz ok(200) / tcp 1.2.3.4:7777 refused
	Streak    int      // 当前连续失败轮数（成功后归零）
	Alerted   bool     // 本轮是否触发了事故通知
	Cleared   bool     // 本轮是否从事故中恢复
	Problem   string   // 失败原因摘要（成功为空）
	WebhookOK *bool    // 通知是否发出（nil=本轮没发通知）
}

// state 是 State 文件的磁盘格式。字段少到可以直接 cat 看，出事故时不需要工具。
type state struct {
	Streak    int       `json:"streak"`
	LastOK    time.Time `json:"last_ok"`
	LastFail  time.Time `json:"last_fail"`
	LastAlert time.Time `json:"last_alert"`
	Reason    string    `json:"reason"`
	FirstFail time.Time `json:"first_fail"`
}

func (o *Options) fill() {
	if o.Timeout <= 0 {
		o.Timeout = 5 * time.Second
	}
	if o.Need <= 0 {
		o.Need = 3
	}
	if o.AlertLog == "" && o.State != "" {
		o.AlertLog = o.State + ".alert.log"
	}
	if o.Now == nil {
		o.Now = time.Now
	}
}

// Check 跑一轮探活并处理"第几次失败/是否恢复"的状态机。
// 返回的 error 只表示"探活本身没法进行"（配置错、state 写不了），
// 服务不可用不是 error——那是 Result.OK=false。
func Check(o Options) (*Result, error) {
	o.fill()
	if o.State == "" {
		return nil, fmt.Errorf("probe: 需要 -probe-state（连败计数得落盘，否则 cron 每次都算第一次）")
	}
	if o.URL == "" && o.Dial == "" && o.TLSDial == "" {
		return nil, fmt.Errorf("probe: 一条链路都没配（-probe-url / -probe-dial / -probe-tls-dial）")
	}

	r := &Result{OK: true}
	var probs []string
	for _, c := range o.checks() {
		line, bad := c(&o)
		r.Detail = append(r.Detail, line)
		if bad != "" {
			r.OK = false
			probs = append(probs, bad)
		}
	}
	r.Problem = strings.Join(probs, "; ")

	st, err := load(o.State)
	if err != nil {
		return nil, err
	}
	now := o.Now()
	if r.OK {
		if st.Streak >= o.Need {
			r.Cleared = true
			d := fmt.Sprintf("RECOVERED 服务恢复，中断约 %s（%d 轮失败）：%s",
				now.Sub(st.FirstFail).Round(time.Minute), st.Streak, strings.Join(r.Detail, " | "))
			_ = appendLine(o.AlertLog, now, d)
			r.WebhookOK = notify(&o, "【遗迹传说】"+d)
		}
		st.Streak, st.LastOK, st.Reason = 0, now, ""
		r.Streak = 0
		return r, save(o.State, st)
	}

	st.Streak++
	if st.Streak == 1 || st.FirstFail.IsZero() {
		// 老计数文件没这个字段时，别把"中断约"算成几万年
		st.FirstFail = now
	}
	st.LastFail, st.Reason = now, r.Problem
	if st.Streak == o.Need || (o.Repeat > 0 && st.Streak > o.Need && (st.Streak-o.Need)%o.Repeat == 0) {
		head := fmt.Sprintf("ERROR 连续失败 %d 次", st.Streak)
		if st.Streak > o.Need {
			head = fmt.Sprintf("ERROR 仍在失败（累计 %d 次，阈值 %d）", st.Streak, o.Need)
		}
		d := fmt.Sprintf("%s：目标 %s　原因：%s　最后成功：%s",
			head, o.targets(), clip(r.Problem, 200), fmtWhen(st.LastOK))
		r.Alerted = true
		st.LastAlert = now
		_ = appendLine(o.AlertLog, now, d)
		r.WebhookOK = notify(&o, "【遗迹传说】"+d)
	}
	r.Streak = st.Streak
	return r, save(o.State, st)
}

type checkFn func(o *Options) (line string, bad string)

func (o *Options) checks() []checkFn {
	var out []checkFn
	if o.URL != "" {
		out = append(out, httpCheck)
	}
	if o.Dial != "" {
		out = append(out, tcpCheck)
	}
	if o.TLSDial != "" {
		out = append(out, tlsCheck)
	}
	return out
}

func (o *Options) targets() string {
	var t []string
	for _, s := range []string{o.URL, o.Dial, o.TLSDial} {
		if s != "" {
			t = append(t, s)
		}
	}
	return strings.Join(t, " ")
}

// httpCheck /healthz：200=活，503=进程在但正在停服，401=口令不对（也算失败，
// 因为监控挂了就等于没监控），其余一律失败。读 body 只为把 build/online 带进日志。
func httpCheck(o *Options) (string, string) {
	req, err := http.NewRequest(http.MethodGet, o.URL, nil)
	if err != nil {
		return "healthz 地址不对: " + o.URL, "healthz URL 非法: " + err.Error()
	}
	if o.User != "" || o.Pass != "" {
		req.SetBasicAuth(o.User, o.Pass)
	}
	cl := &http.Client{Timeout: o.Timeout}
	resp, err := cl.Do(req)
	if err != nil {
		return "healthz 连不上", fmt.Sprintf("healthz 请求失败: %v", err)
	}
	defer resp.Body.Close()
	body := make([]byte, 256)
	n, _ := resp.Body.Read(body)
	txt := strings.TrimSpace(string(body[:n]))
	switch {
	case resp.StatusCode == http.StatusOK:
		return "healthz ok " + txt, ""
	case resp.StatusCode == http.StatusServiceUnavailable:
		return "healthz 503 " + txt, "healthz 503（进程在停服中或没就绪）"
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return fmt.Sprintf("healthz %d", resp.StatusCode),
			fmt.Sprintf("healthz %d：运维口令不对或没配（监控等于没接上，请核对 -http-user/-http-pass）", resp.StatusCode)
	default:
		return fmt.Sprintf("healthz %d %s", resp.StatusCode, txt), fmt.Sprintf("healthz HTTP %d", resp.StatusCode)
	}
}

func tcpCheck(o *Options) (string, string) {
	c, err := net.DialTimeout("tcp", o.Dial, o.Timeout)
	if err != nil {
		return "tcp " + o.Dial + " 失败", fmt.Sprintf("tcp %s: %v", o.Dial, err)
	}
	_ = c.Close()
	return "tcp " + o.Dial + " ok", ""
}

func tlsCheck(o *Options) (string, string) {
	c, err := net.DialTimeout("tcp", o.TLSDial, o.Timeout)
	if err != nil {
		return "tls " + o.TLSDial + " 连不上", fmt.Sprintf("tls %s 连接: %v", o.TLSDial, err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(o.Timeout))
	// InsecureSkipVerify 是故意的：探活要回答"玩家能不能连上"，证书可信与否由
	// 客户端连真名时判。这里若把它算失败，自签证书的本机部署就会天天报警。
	hc := tls.Client(c, &tls.Config{ServerName: hostOf(o.TLSDial), InsecureSkipVerify: true})
	if err := hc.Handshake(); err != nil {
		return "tls " + o.TLSDial + " 握手失败", fmt.Sprintf("tls %s 握手: %v", o.TLSDial, err)
	}
	ver := "TLS"
	if cs := hc.ConnectionState(); cs.Version != 0 {
		ver = tlsVersionName(cs.Version)
	}
	_ = hc.Close()
	return "tls " + o.TLSDial + " ok " + ver, ""
}

func hostOf(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

func tlsVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS13:
		return "TLS1.3"
	case tls.VersionTLS12:
		return "TLS1.2"
	default:
		return fmt.Sprintf("0x%04x", v)
	}
}

func load(p string) (*state, error) {
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return &state{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("probe: 读计数文件 %s：%w", p, err)
	}
	st := &state{}
	if len(bytes.TrimSpace(b)) == 0 {
		return st, nil
	}
	if err := json.Unmarshal(b, st); err != nil {
		// 计数文件被写坏不该让探活停摆：重置并继续，坏文件留一份副本。
		_ = os.Rename(p, p+".bad")
		return &state{}, nil
	}
	return st, nil
}

func save(p string, st *state) error {
	if err := os.MkdirAll(dirOf(p), 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// dirOf "a.json" → "."，"log/a.json" → "log"（防裸相对路径时 MkdirAll 拿到空串）。
func dirOf(p string) string {
	if d := filepath.Dir(p); d != "" {
		return d
	}
	return "."
}

func appendLine(logPath string, now time.Time, detail string) error {
	if logPath == "" {
		return nil
	}
	if err := os.MkdirAll(dirOf(logPath), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "%s %s\n", now.UTC().Format("2006-01-02 15:04:05Z"), detail)
	return err
}

// notify 发 webhook。Chat=false 用 {"text":…}（Slack/Discord 兼容），
// Chat=true 用 {"msgtype":"text","text":{"content":…}}（企业微信/钉钉/飞书机器人）。
// 返回 nil 表示没配 webhook；否则是 POST 是否 2xx。
func notify(o *Options, text string) *bool {
	if o.Webhook == "" {
		return nil
	}
	var body []byte
	if o.Chat {
		body, _ = json.Marshal(map[string]any{"msgtype": "text", "text": map[string]string{"content": text}})
	} else {
		body, _ = json.Marshal(map[string]any{"text": text})
	}
	cl := &http.Client{Timeout: o.Timeout}
	resp, err := cl.Post(o.Webhook, "application/json", bytes.NewReader(body))
	if err != nil {
		_ = appendLine(o.AlertLog, o.Now(), "WARN 通知发送失败："+err.Error())
		f := false
		return &f
	}
	defer resp.Body.Close()
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300
	if !ok {
		_ = appendLine(o.AlertLog, o.Now(), fmt.Sprintf("WARN 通知返回 HTTP %d（webhook 地址/机器人关键词可能要调）", resp.StatusCode))
	}
	return &ok
}

func fmtWhen(t time.Time) string {
	if t.IsZero() {
		return "从未"
	}
	return t.UTC().Format("2006-01-02 15:04Z")
}

// clip 按 rune 截断。Windows 下三条链路同时挂掉时，connectex 那串长错误拼起来
// 有 600+ 字节，塞进手机通知里第一屏全是拒绝连接；stdout 仍打全文给人抄细节。
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
