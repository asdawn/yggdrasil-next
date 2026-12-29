// Package selfcert 生成"本地 CA + 服务端叶证书"（P6 C0-1 传输安全）。
//
// 为什么不直接调系统的 mkcert/openssl：这条链有三个消费方（服务端 -tls-cert、
// 客户端 TLSOptions.client(ca) 钉扎、以及 gate 的自动化测试），必须**同一份实现**
// 产出一模一样的形状，否则会出现"测试绿、手起的服务端证书客户端不认"这种半天查不动的事。
// 也不引入外部二进制——导出脚本在 CI/别人机器上要能一条命令跑通。
//
// 两个刻意的设计：
//  1. 出 CA + 叶证书两段，而不是一张自签叶证书。mbedTLS（Godot 侧）按"信任锚 + 链校验"
//     工作，把叶证书当锚去验自己只在部分实现里侥幸通过；CA 签叶是标准形状，
//     也顺带让"证书被换掉"这件事在客户端表现为校验失败而不是静默接受。
//  2. 叶证书必须带 SAN。只有 CN 的证书在 Go 1.15+ 与 mbedTLS 3 里都不再被当作主机名，
//     浏览器/引擎都会拒——这是"自签一定能用"这个说法最常见的破口。
package selfcert

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 位长取 2048：本地链 1 年有效，2048 足够且 Godot 内置 mbedTLS 默认配置对
// RSA-3072/4096 的验签也支持，但握手更慢、导出包里的体积没好处。
const (
	bits     = 2048
	caDays   = 3650 // CA 长一些：换叶证书不该逼客户端重钉锚
	leafDays = 825  // 与 iOS/Android 对公网证书的上限同数量级，提醒我们"这迟早要换"
)

// Bundle 是一套可直接落盘的三件（PEM）。
type Bundle struct {
	CAPath   string // 客户端钉扎用（ca.crt）
	CertPath string // 服务端用（server.crt）
	KeyPath  string // 服务端用（server.key，0600）

	CA, Cert, Key []byte
	Hosts         []string
	NotAfter      time.Time
}

// Generate 为 hosts（DNS 名或 IP 均可）签一套 CA+叶证书。
// days<=0 用默认 825 天叶证书寿命。
func Generate(hosts []string, days int) (*Bundle, error) {
	if len(hosts) == 0 {
		return nil, fmt.Errorf("selfcert: 至少一个主机名/IP（SAN 为空的话客户端一定验不过）")
	}
	if days <= 0 {
		days = leafDays
	}
	dns, ips, err := splitHosts(hosts)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()

	caKey, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return nil, fmt.Errorf("selfcert CA 私钥: %w", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: "reliquia local CA", Organization: []string{"Reliquia"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Duration(caDays) * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("selfcert CA 自签: %w", err)
	}

	leafKey, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return nil, fmt.Errorf("selfcert 叶私钥: %w", err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: dns0(ips, dns), Organization: []string{"Reliquia"}},
		NotBefore:    now.Add(-time.Hour), // 时钟略偏差不至于当场判过期（本地链，1h 宽容）
		NotAfter:     now.Add(time.Duration(days) * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dns,
		IPAddresses:  ips,
	}
	caParsed, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, fmt.Errorf("selfcert 回读 CA: %w", err)
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caParsed, &leafKey.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("selfcert 签叶证书: %w", err)
	}

	return &Bundle{
		CA:    pemEncode("CERTIFICATE", caDER),
		Cert:  pemEncode("CERTIFICATE", leafDER),
		Key:   pemEncode("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(leafKey)),
		Hosts: hosts,
		// 报告日期用叶证书（CA 到 10 年，玩家/运维关心的都是"这张什么时候过期"）
		NotAfter: leafTmpl.NotAfter,
	}, nil
}

// Write 落盘到 dir（不存在则建），文件名固定 ca.crt / server.crt / server.key。
// 私钥 0600：这是能冒充服务器的东西，和账号表同级别。
func (b *Bundle) Write(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("selfcert 建目录: %w", err)
	}
	b.CAPath = filepath.Join(dir, "ca.crt")
	b.CertPath = filepath.Join(dir, "server.crt")
	b.KeyPath = filepath.Join(dir, "server.key")
	if err := os.WriteFile(b.CAPath, b.CA, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(b.CertPath, b.Cert, 0o644); err != nil {
		return err
	}
	return os.WriteFile(b.KeyPath, b.Key, 0o600)
}

// Pool 把 CA 装进 x509 证书池（测试里客户端用它验服务端，替代"钉文件"这条路径）。
func (b *Bundle) Pool() (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(b.CA) {
		return nil, fmt.Errorf("selfcert: CA PEM 无法解析进证书池")
	}
	return pool, nil
}

func pemEncode(t string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: t, Bytes: der})
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		// crypto/rand 在正常平台上不会失败；真失败时继续跑下去会签出一张序列号可预测的证书，
		// 那比"起不来"更糟，所以这里 panic 让调用方以 error 形式接住（main 里是 -mkcert 直接崩）。
		panic("selfcert: 随机序列号失败: " + err.Error())
	}
	return n
}

// splitHosts 把 "127.0.0.1" / "localhost" / "game.example.com" 分成 SAN 的两类。
// 认不出的字符串一律按 DNS 名交给 x509 去报错，不在这里自己拼 IP 解析规则。
func splitHosts(hosts []string) (dns []string, ips []net.IP, err error) {
	for _, h := range hosts {
		// 从命令行/配置文件粘进来的值常带空白，先 trim 再判（" localhost " 不该变成报错）
		h = strings.TrimSpace(h)
		if h == "" {
			continue
		}
		if h2, _, e := strings.Cut(h, "%"); e {
			h = strings.TrimSpace(h2) // IPv6 zone id 对我们没意义，剥掉
		}
		// "127.0.0.1:7777" 这种带端口的写法太常见（和 -listen 同值传进来），先剥掉
		if host, _, e := net.SplitHostPort(h); e == nil && host != "" {
			h = host
		}
		if ip := net.ParseIP(h); ip != nil {
			ips = append(ips, ip)
			continue
		}
		if !isDynName(h) {
			return nil, nil, fmt.Errorf("selfcert: %q 既不是 IP 也不是合法 DNS 名", h)
		}
		dns = append(dns, h)
	}
	if len(dns) == 0 && len(ips) == 0 {
		return nil, nil, fmt.Errorf("selfcert: 主机名列表解析后为空")
	}
	return dns, ips, nil
}

// isDynName 粗校验：字母数字、点、连字符、下划线（本地链用不到 punycode/通配）。
func isDynName(s string) bool {
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '-' || r == '_':
		default:
			return false
		}
	}
	return len(s) > 0
}

func first(xs []string) string {
	if len(xs) == 0 {
		return ""
	}
	return xs[0]
}

// dns0 只为 CN 好看一点；真正的判定在 SAN。
func dns0(ips []net.IP, dns []string) string {
	if d := first(dns); d != "" {
		return d
	}
	if len(ips) > 0 {
		return ips[0].String()
	}
	return "reliquia"
}
