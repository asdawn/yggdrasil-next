package selfcert

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 这套东西是"客户端能不能确信自己连的是我们的服务器"的地基，
// 所以断言全部走 Go 的严格验签路径（不是 InsecureSkipVerify），
// 也不信"自签一定可用"这种说法——SAN/基本约束/密钥用法错一个，mbedTLS 就拒。
func TestChainVerifiesAgainstPinnedCA(t *testing.T) {
	b, err := Generate([]string{"localhost", "game.example.com", "127.0.0.1", "::1"}, 60)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	blk, _ := pem.Decode(b.Cert)
	if blk == nil {
		t.Fatal("叶证书不是合法 PEM")
	}
	leaf, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	pool, err := b.Pool()
	if err != nil {
		t.Fatalf("Pool: %v", err)
	}
	caBlk, _ := pem.Decode(b.CA)
	root, err := x509.ParseCertificate(caBlk.Bytes)
	if err != nil {
		t.Fatalf("CA 解析: %v", err)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots: pool, Intermediates: x509.NewCertPool(),
		DNSName: "game.example.com", KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		t.Fatalf("按 DNS 名验链失败（客户端会看到握手错误）：%v", err)
	}
	if err := leaf.VerifyHostname("localhost"); err != nil {
		t.Errorf("SAN 未覆盖 localhost：%v", err)
	}
	if err := leaf.VerifyHostname("127.0.0.1"); err != nil {
		t.Errorf("SAN 未覆盖 127.0.0.1：%v", err)
	}
	if err := leaf.VerifyHostname("::1"); err != nil {
		t.Errorf("SAN 未覆盖 IPv6 回环：%v", err)
	}
	if err := leaf.VerifyHostname("evil.example.com"); err == nil {
		t.Error("未列进 SAN 的主机名竟然验通过（钉扎失去意义）")
	}
	// 结构本身
	if !root.IsCA || !root.BasicConstraintsValid {
		t.Error("CA 的 IsCA/BasicConstraintsValid 形状不对（缺基本约束就不会被当信任锚）")
	}
	if len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
		t.Errorf("叶证书 EKU=%v，应为仅 ServerAuth", leaf.ExtKeyUsage)
	}
	if leaf.RawSubject == nil {
		t.Error("叶证书缺 Subject")
	}
	if d := time.Until(b.NotAfter); d < 59*24*time.Hour || d > 61*24*time.Hour {
		t.Errorf("叶证书寿命 %v，与请求的 60 天不符", d)
	}
	if time.Until(root.NotAfter) < 3600*24*time.Hour {
		t.Errorf("CA 寿命太短（换叶证书会逼客户端重钉锚）：%v", root.NotAfter)
	}
}

func TestGenerateHostValidation(t *testing.T) {
	if _, err := Generate(nil, 10); err == nil {
		t.Error("空主机名列表应当报错（SAN 为空的证书客户端一定验不过）")
	}
	if _, err := Generate([]string{""}, 10); err == nil {
		t.Error("只有一个空串时也应当报错")
	}
	if _, err := Generate([]string{"bad name!"}, 10); err == nil {
		t.Error("含空格/感叹号的主机名应当报错")
	}
	// 与 -listen 同值传进来是最常见的用法，必须能吃下端口
	b, err := Generate([]string{"127.0.0.1:7789", "  localhost  "}, 10)
	if err != nil {
		t.Fatalf("带端口/空白的主机名被拒：%v", err)
	}
	blk, _ := pem.Decode(b.Cert)
	leaf, _ := x509.ParseCertificate(blk.Bytes)
	if err := leaf.VerifyHostname("localhost"); err != nil {
		t.Errorf("trim 后未落进 SAN：%v (%v)", err, leaf.DNSNames)
	}
	if err := leaf.VerifyHostname("127.0.0.1"); err != nil {
		t.Errorf("剥端口后未落进 IP SAN：%v (%v)", err, leaf.IPAddresses)
	}
}

func TestWriteProducesThreeFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	b, err := Generate([]string{"localhost"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Write(dir); err != nil {
		t.Fatalf("Write 应自建目录：%v", err)
	}
	for _, name := range []string{"ca.crt", "server.crt", "server.key"} {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("缺 %s：%v", name, err)
			continue
		}
		if st.Size() == 0 {
			t.Errorf("%s 是空文件", name)
		}
	}
	if b.CertPath != filepath.Join(dir, "server.crt") || b.KeyPath != filepath.Join(dir, "server.key") {
		t.Errorf("返回路径与约定文件名不符：%s %s", b.CertPath, b.KeyPath)
	}
	// Pool 只吃合法 PEM
	b.CA = []byte("not a certificate")
	if _, err := b.Pool(); err == nil {
		t.Error("坏 CA PEM 应当报错，而不是返回一个空池（空池=什么都验不过，或什么都放过）")
	}
}

// 命令行里传的值不能指望它是干净的：带端口、带空白、带 IPv6 zone id 都要能落进 SAN，
// 否则用户会拿到一张"连不上但没人说得清为什么"的证书。
func TestHostsWithPortsAndZones(t *testing.T) {
	b, err := Generate([]string{"localhost:7789", " ::1%eth0 ", "10.0.0.9:7789"}, 10)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	blk, _ := pem.Decode(b.Cert)
	leaf, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := leaf.VerifyHostname("localhost"); err != nil {
		t.Errorf("带端口的名字没剥干净：%v (%v)", err, leaf.DNSNames)
	}
	want := []string{"::1", "10.0.0.9"}
	for _, ip := range want {
		found := false
		for _, got := range leaf.IPAddresses {
			if got.String() == ip {
				found = true
			}
		}
		if !found {
			t.Errorf("IP SAN 缺 %s（实际 %v）", ip, leaf.IPAddresses)
		}
	}
	if err := leaf.VerifyHostname("10.0.0.9"); err != nil {
		t.Errorf("按 IP 连仍验不过：%v", err)
	}
}
