// reliquia-admin — P6 B3 存档运维入口（快照 / 出盘 / 回滚 / 对账 / 探活）。
//
// 为什么单独一个二进制：出事时人要做的第一件事是"停服→回滚→拉人"，
// 不该逼他记 go test 或翻 savedb 目录；也不能让运维代码躺在服务端里等 flag。
// 纪律：所有会改盘的动作都要 -yes；只给路径不给 -yes 时打印"将要做什么"。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"reliquia/server/internal/account"
	"reliquia/server/internal/audit"
	"reliquia/server/internal/store"
)

func main() {
	db := flag.String("savedb", "server/savedb", "存档目录（-store json 的 -savedb）")
	yes := flag.Bool("yes", false, "确认执行改盘操作")
	verify := flag.Bool("verify", false, "打印角色档摘要（版本/写次/等级/金币/所在图）")
	cred := flag.String("cred", "", "只看某个账号（配合 -verify / -report）")
	rep := flag.Bool("report", false, "汇总审计流水（按人净增量）")
	retention := flag.Bool("retention", false, "P6 C4 Go/No-Go 看盘：日活 / 次日回访 D1 / 1→30 完成率（只读，停不停服都能跑）")
	kind := flag.String("kind", "gold", "流水事件类型过滤（gold/enhance/jump/job/gm/kick…，逗号分隔）")
	// P6 C0-1：本地 TLS 证书（正式部署换域名证书，这条只服务"没有域名的时候也要加密"）
	mkcert := flag.Bool("mkcert", false, "生成本地 CA + 服务端证书（ca.crt 给客户端钉扎）")
	mkHosts := flag.String("mkcert-host", "localhost,127.0.0.1", "证书 SAN 主机名/IP，逗号分隔（客户端连哪个名字就必须写在里面）")
	mkDir := flag.String("mkcert-dir", "server/tls", "证书输出目录")
	mkDays := flag.Int("mkcert-days", 825, "叶证书有效天数（CA 固定 10 年，换叶不必重钉锚）")
	mkForce := flag.Bool("mkcert-force", false, "已存在也覆盖（默认不动盘上现有证书）")
	// P6 C0-3：快照出异地 + 保留策略 + 从异地回滚 + 探活（定时任务的入口都在这一个二进制里）
	bk := registerBackupFlags(flag.CommandLine)
	pb := registerProbeFlags(flag.CommandLine)
	// P6 C0-5：人工注销（停服态）。玩家来信销号、退款式请求，以及自助面坏掉时的兜底。
	closeName := flag.String("close-account", "", "注销账号：删账号记录 + 角色档（须先停服、须 -yes）")
	accountsF := flag.String("accounts", "", "账号表 JSON（空=<savedb>/accounts.json，与服务端同口径）")
	flag.Parse()

	if *mkcert {
		// 与存档无关，所以放在 -savedb 检查之前：新机器第一件事往往就是"先有证书再起服"。
		runMkcert(*mkHosts, *mkDir, *mkDays, *mkForce)
		return
	}
	if pb.verbose {
		// 同理：探活是"存档目录都不一定还在"时也要能跑的动作，且它一分钟被调一次，
		// 不该因为 -savedb 拼错就报"目录不可用"然后一路红。
		pb.runProbe()
		return
	}

	// 回滚是唯一"目录可以不存在"的入口：盘没了 savedb 自然也没了，
	// 如果这时还要求目录已在，就等于逼人手搭目录——最容易在这一步敲错路径。
	canCreate := bk.restore != "" || bk.restoreBackup != ""
	if *db == "" {
		fmt.Fprintln(os.Stderr, "需要 -savedb")
		os.Exit(2)
	}
	if _, err := os.Stat(*db); err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "存档目录不可用：%v\n", err)
			os.Exit(1)
		}
		if !canCreate {
			fmt.Fprintf(os.Stderr, "存档目录不可用：%v\n盘没了就用 -restore-backup <label|latest> -backup-dir <异地> -yes，它会新建 savedb\n", err)
			os.Exit(1)
		}
		fmt.Printf("存档目录不存在，按回滚流程新建：%s\n", *db)
	}
	done := 0

	if bk.requested() {
		done++
		bk.run(*db, *yes)
	}

	if *closeName != "" {
		done++
		runCloseAccount(*db, *accountsF, *closeName, *yes)
	}

	if *verify {
		done++
		fs, err := filepath.Glob(filepath.Join(*db, "char_*.json"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		sort.Strings(fs)
		fmt.Printf("角色档 %d 个（schema v1=当前）：\n", len(fs))
		for _, f := range fs {
			b, err := os.ReadFile(f)
			if err != nil {
				fmt.Printf("  %-22s 读取失败 %v\n", filepath.Base(f), err)
				continue
			}
			var ch struct {
				Name      string  `json:"name"`
				SchemaVer int     `json:"schema_ver"`
				Rev       uint    `json:"rev"`
				Level     int     `json:"level"`
				Gold      int64   `json:"gold"`
				MapKey    string  `json:"map_key"`
				X         float64 `json:"x"`
				Y         float64 `json:"y"`
			}
			if json.Unmarshal(b, &ch) != nil {
				fmt.Printf("  %-22s 解析失败（档已损坏，考虑 -restore）\n", filepath.Base(f))
				continue
			}
			if *cred != "" && !strings.EqualFold(ch.Name, *cred) {
				continue
			}
			flag := ""
			if ch.SchemaVer != 1 {
				flag = "  ← 旧版结构，进场时会被迁移"
			}
			fmt.Printf("  %-22s v%d rev=%-4d Lv%-3d 金%-10d 图=%s (%.0f,%.0f)%s\n",
				ch.Name, ch.SchemaVer, ch.Rev, ch.Level, ch.Gold, ch.MapKey, ch.X, ch.Y, flag)
		}
	}

	if *rep {
		done++
		kinds := strings.Split(*kind, ",")
		net, cnt, err := audit.Summarize(*db, kinds)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		}
		names := make([]string, 0, len(net))
		for n := range net {
			names = append(names, n)
		}
		sort.Strings(names)
		fmt.Printf("流水目录 %s 事件类型 %v（按人小写归组）：\n", *db, kinds)
		for _, n := range names {
			if *cred != "" && !strings.EqualFold(n, *cred) {
				continue
			}
			fmt.Printf("  %-16s 净 %+10d（%d 条）\n", n, net[n], cnt[n])
		}
		if len(names) == 0 {
			fmt.Println("  （无匹配事件）")
		}
		fmt.Println("注：净增量自 0 起算，回滚只撤存档不撤流水——对不上时按快照时点分段看。")
	}

	if *retention {
		done++
		runRetention(*db)
	}

	if done == 0 {
		flag.Usage()
		fmt.Println(`
常用三条（详见 deploy/BACKUP.md）：
  定时备份   -savedb server/savedb -snapshot -backup-dir E:/reliquia-bak
             （= 打快照 + 复制出盘 + 本机留 14 份、异地留 30 份/45 天，一条 cron 搞定）
  盘没了     -savedb server/savedb -backup-dir E:/reliquia-bak -restore-backup latest -yes
             （先停服；savedb 不存在也会新建，回滚只覆盖快照里的同名文件，不删多余的档）
  探活       -probe -probe-url http://127.0.0.1:7778/healthz -probe-dial 1.2.3.4:7777 -probe-tls-dial 1.2.3.4:7789
             -probe-user ops -probe-pass '……' -probe-webhook 'https://…' -probe-chat
             （每分钟一次；连续 3 次失败写事故文件 + 发通知，恢复再补一条；退出码 0 健康 / 1 失败）

注销账号   -savedb server/savedb -close-account '小明' -yes
             （停服后再动：在跑的进程会把内存态重新落盘，等于没注销。
               游戏内 F6 自助注销走的是同一条链，不用停服，优先让玩家自己点。）`)
	}
}

// runCloseAccount P6 C0-5 人工注销：把"游戏内注销"在停服状态下手工再做一遍。
// 留着这条不是为了替代自助口，而是接住两类走不了协议的请求：来信销号、以及自助面坏掉的兜底。
// 停服这条纪律和 -restore-backup 同源：账号表与角色档都是"内存态为准、按需落盘"，
// 服务端还活着时改盘，它下一次 flush 就把人写回来了——正好是"注销成功但第二天还能登进来"。
// 快照目录 savedb/snap 与审计流水都不动：那是备份和账本，不是可登录状态。
func runCloseAccount(db, accPath, name string, yes bool) {
	if accPath == "" {
		accPath = filepath.Join(db, "accounts.json")
	}
	charPath := filepath.Join(db, "char_"+store.NormCred(name)+".json")
	if !yes {
		fmt.Printf("将要注销（未执行，加 -yes 生效）：\n  账号表 %s 里的记录 %q\n  角色档 %s\n", accPath, name, charPath)
		fmt.Println("  保留：审计流水（账本）、savedb/snap 历史副本（备份）")
		fmt.Println("  ⚠ 先停服务端，否则进程会把账号再落回盘上")
		return
	}
	s, err := account.Open(accPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "账号表打不开（路径对不对？服务端用的是 -accounts 还是默认 <savedb>/accounts.json？）：%v\n", err)
		os.Exit(1)
	}
	rec, err := s.Delete(name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "注销失败：%v\n", err)
		os.Exit(1)
	}
	rm := "本来就没有角色档（注册后没进过世界）"
	if err := os.Remove(charPath); err == nil {
		rm = "已删除"
	} else if !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "账号记录已删，但角色档没删掉（%v）：留着它下次登录会重建账号还是孤儿档，请手工确认 %s\n", err, charPath)
		os.Exit(1)
	}
	fmt.Printf("已注销 %q（显示名 %s，口令版本 v%d）：账号记录已从 %s 移除，角色档%s\n",
		rec.Name, rec.Display, rec.TokenVer, accPath, rm)
	fmt.Println("注：昵称此后可被重新注册（与服务端内注销同口径）；审计流水里这条动作记为 close_account。")
}
