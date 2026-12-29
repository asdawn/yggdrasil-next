// P6 C0-1：本地 TLS 证书签发（reliquia-admin -mkcert）。
//
// 为什么放进 admin 而不是新建一个二进制：导表脚本/README 已经列了 reliquia-admin 是
// "出事时和部署时用的小手"，再加一个 goBins 条目只是多一个要维护的构建目标。
package main

import (
	"fmt"
	"os"
	"strings"

	"reliquia/server/internal/selfcert"
)

// runMkcert 签一套 ca.crt / server.crt / server.key 并打印下一步怎么用。
// 默认**不覆盖**已有证书：静默换证书会造成"客户端钉的是旧锚，服务器已是新叶"，
// 那种故障比签不出来难查得多。
func runMkcert(hostsCSV, dir string, days int, force bool) {
	hosts := splitCSV(hostsCSV)
	if len(hosts) == 0 {
		fmt.Fprintln(os.Stderr, "需要 -mkcert-host（至少一个主机名或 IP）")
		os.Exit(2)
	}
	certPath, keyPath, caPath := dir+"/server.crt", dir+"/server.key", dir+"/ca.crt"
	if !force {
		for _, p := range []string{certPath, keyPath, caPath} {
			if _, err := os.Stat(p); err == nil {
				fmt.Printf("已存在 %s —— 不覆盖（要重签加 -mkcert-force；换完记得把 ca.crt 发给客户端）\n", p)
				return
			}
		}
	}
	b, err := selfcert.Generate(hosts, days)
	if err != nil {
		fmt.Fprintf(os.Stderr, "签证书失败：%v\n", err)
		os.Exit(1)
	}
	if err := b.Write(dir); err != nil {
		fmt.Fprintf(os.Stderr, "写证书失败：%v\n", err)
		os.Exit(1)
	}
	fmt.Printf("本地证书已生成（SAN=%s，叶证书到期 %s）：\n", strings.Join(hosts, ", "), b.NotAfter.Format("2006-01-02"))
	fmt.Printf("  %s  ← 服务端 -tls-cert\n", b.CertPath)
	fmt.Printf("  %s  ← 服务端 -tls-key（0600，别提交进仓库）\n", b.KeyPath)
	fmt.Printf("  %s  ← 客户端钉扎（--tls-ca=），发给玩家或打进资源包\n", b.CAPath)
	first := hosts[0] // 玩家 --host 就填这个名字：SAN 里没有的名字一定握手失败
	fmt.Printf("起服：reliquia-server -tls-listen 0.0.0.0:7789 -tls-cert %s -tls-key %s -public-addr %s:7789\n",
		b.CertPath, b.KeyPath, first)
	fmt.Printf("客户端：ReliquiaPC.exe -- --host=%s --tls-port=7789 --tls --tls-ca=%s\n", first, b.CAPath)
	fmt.Println("说明：`--` 之后才是客户端读的参数（Godot 把它前面的当引擎参数）；" +
		"--host 必须是上面 SAN 里的某一个，否则客户端只会拿到\"握手失败\"。对外部署见 deploy/README.md。")
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
