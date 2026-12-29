// probe.go — P6 C0-3 探活的命令行面：一条命令跑一轮，状态落文件，给 cron/计划任务用。
//
// 退出码：0=本轮全过，1=有链路失败（含刚触发事故那次），2=探活自己配错了。
// 这么定是为了"任何非 0 都该有人看"，而不是让事故藏在退出码的差别里；
// 至于是第几次失败，看 -probe-state 与事故文件，不看退出码。
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"reliquia/server/internal/probe"
)

type probeOpts struct {
	url     string
	user    string
	pass    string
	dial    string
	tlsDial string
	state   string
	alert   string
	need    int
	repeat  int
	webhook string
	chat    bool
	timeout time.Duration
	verbose bool
}

func registerProbeFlags(fs *flag.FlagSet) *probeOpts {
	p := &probeOpts{}
	fs.BoolVar(&p.verbose, "probe", false, "跑一轮探活（给定时任务用；失败退出码 1）")
	fs.StringVar(&p.url, "probe-url", "", "探活：运维口 /healthz，例 http://127.0.0.1:7778/healthz")
	fs.StringVar(&p.user, "probe-user", "", "探活：运维口账号（非回环绑定时 /healthz 也要鉴权）")
	fs.StringVar(&p.pass, "probe-pass", "", "探活：运维口令")
	fs.StringVar(&p.dial, "probe-dial", "", "探活：玩家侧 TCP 地址，例 1.2.3.4:7777（运维口绑回环时尤其要配）")
	fs.StringVar(&p.tlsDial, "probe-tls-dial", "", "探活：TLS 握手地址，例 1.2.3.4:7789（只测通不通，不校验证书可信）")
	fs.StringVar(&p.state, "probe-state", "server/logs/probe.state.json", "探活：连败计数文件（cron 没内存态，靠它数到 3）")
	fs.StringVar(&p.alert, "probe-alert", "", "探活：事故行落的独立文件（空=计数文件同名的 .alert.log）")
	fs.IntVar(&p.need, "probe-need", 3, "探活：连续失败几次算事故（默认 3，防一次抖动就喊人）")
	fs.IntVar(&p.repeat, "probe-repeat", 0, "事故期间每隔几次失败再喊一次（0=只在到阈值时喊一次）")
	fs.StringVar(&p.webhook, "probe-webhook", "", "探活：通知地址（空=只写文件；企业微信/钉钉/飞书机器人或 Slack 都行）")
	fs.BoolVar(&p.chat, "probe-chat", false, "通知体用 msgtype/text/content 形状（企业微信、钉钉、飞书选这个）")
	fs.DurationVar(&p.timeout, "probe-timeout", 5*time.Second, "每条链路的超时")
	return p
}

// runProbe 跑一轮并打印一行结论。失败时把明细也带出来，让人在 cron 邮件里一眼看到是哪条链路。
func (p *probeOpts) runProbe() {
	r, err := probe.Check(probe.Options{
		URL: p.url, User: p.user, Pass: p.pass,
		Dial: p.dial, TLSDial: p.tlsDial,
		Timeout: p.timeout, Need: p.need, Repeat: p.repeat,
		State: p.state, AlertLog: p.alert,
		Webhook: p.webhook, Chat: p.chat,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "探活没能进行：%v\n", err)
		os.Exit(2)
	}
	stamp := time.Now().UTC().Format("2006-01-02 15:04:05Z")
	tag := "OK"
	switch {
	case !r.OK && r.Alerted:
		tag = "ALERT"
	case !r.OK:
		tag = "FAIL"
	case r.Cleared:
		tag = "BACK"
	}
	fmt.Printf("%s %s 连败%d %s\n", stamp, tag, r.Streak, joinDetail(r))
	if r.WebhookOK != nil {
		if *r.WebhookOK {
			fmt.Println("  通知已发出")
		} else {
			fmt.Println("  通知没发出去：看事故文件里的 WARN 行，可能要换 -probe-chat 形状")
		}
	}
	if !r.OK {
		// 长原因只进 stdout（cron 邮件/日志里给人抄细节），事故文件与通知由
		// internal/probe 按 rune 截断后写，避免手机第一屏全是 connectex。
		fmt.Printf("  原因：%s\n  事故文件：%s\n", r.Problem, p.alertFile())
		os.Exit(1)
	}
}

func (p *probeOpts) alertFile() string {
	if p.alert != "" {
		return p.alert
	}
	return p.state + ".alert.log"
}

func joinDetail(r *probe.Result) string {
	out := ""
	for i, d := range r.Detail {
		if i > 0 {
			out += " | "
		}
		out += d
	}
	return out
}
