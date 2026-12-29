// P6 B5 验收：版本闸门与更新通道。
// 判据口径（TODO_内测版本.md B5）：旧包连新服要拿到**明确文案**，而不是卡在建立角色或无限重连；
// 同时不能把不带版本自报的开发包/robot/冒烟/掌机固件一起锁死。
package agent_test

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/agent"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/gen"
	"reliquia/server/internal/tlv"
	"reliquia/server/internal/world"
)

// startGateB5 开发模式（无账号表）+ 可改 agent.Options：闸门只看 hello，不需要 world 参与。
func startGateB5(t *testing.T, s *dataspec.Store, tune func(*agent.Options)) (string, func()) {
	t.Helper()
	opts := agent.Options{AllowGM: true, BuildVer: "test"}
	if tune != nil {
		tune(&opts)
	}
	mgr := world.NewManager(world.ManagerOptions{
		Spec: s, Keys: []string{"elfwood"}, SaveDir: t.TempDir(), Logger: testLogger(),
	})
	g, err := gate.Listen("127.0.0.1:0", s, mgr, opts, testLogger())
	if err != nil {
		mgr.StopAll()
		t.Fatal(err)
	}
	return g.Addr(), func() { g.Close(); mgr.StopAll() }
}

func helloVer(t *testing.T, addr, cred, digest, asset string) *client {
	t.Helper()
	c := dial(t, addr, cred)
	c.send(gen.MsgHello, &gen.Hello{
		ProtoVer: uint16(gen.ProtoVer), Platform: 0, Tier: 0, Cred: cred,
		SpecDigest: digest, AssetVer: asset,
	})
	return c
}

// wantEOF 闸门必须"说完就挂"：旧包若挂在半开连接上，表现和"连不上"没区别。
func wantEOF(t *testing.T, c *client) {
	t.Helper()
	c.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, _, _, err := tlv.ReadFrame(c.conn); !errors.Is(err, io.EOF) {
		t.Fatalf("闸门后期望 EOF（farewell 已 CloseWrite），实际 err=%v", err)
	}
}

// TestB5StaleDigestRejected 上报了 digest 且与本进程不符 → 0x8005（reason=2 + 更新地址）+ err33 + 断连。
func TestB5StaleDigestRejected(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, stop := startGateB5(t, s, func(o *agent.Options) {
		o.RequireDigest = true
		o.UpdateURL = "http://dl.example.test/reliquia/"
	})
	defer stop()

	c := helloVer(t, addr, "stale", "deadbeefdeadbeef", "")
	id, m := c.waitFor(time.Second, func(id uint16, _ any) bool { return id == gen.MsgRedirectUpdate })
	if id != gen.MsgRedirectUpdate {
		t.Fatal("没等到 redirect_update")
	}
	ru := m.(*gen.RedirectUpdate)
	if ru.Reason != 2 {
		t.Errorf("reason=%d，期望 2（数值表）", ru.Reason)
	}
	if ru.ManifestUrl != "http://dl.example.test/reliquia/" {
		t.Errorf("manifest_url=%q", ru.ManifestUrl)
	}
	if !strings.Contains(ru.Detail, "数值表版本不符") || !strings.Contains(ru.Detail, s.Get().Digest) {
		t.Errorf("detail 没把两边摘要说清楚：%q", ru.Detail)
	}
	_, e := c.waitFor(time.Second, func(id uint16, _ any) bool { return id == gen.MsgError })
	errMsg := e.(*gen.Error)
	if errMsg.Code != gen.ErrUpdateNeeded {
		t.Errorf("err code=%d，期望 %d", errMsg.Code, gen.ErrUpdateNeeded)
	}
	wantEOF(t, c)
}

// TestB5UnknownVersionPasses 空 digest/空 asset = 开发包与工具端，只记日志不拒（否则自测链路全断）。
func TestB5UnknownVersionPasses(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, stop := startGateB5(t, s, func(o *agent.Options) {
		o.RequireDigest = true
		o.RequireAsset = true
		o.AssetVer = "aaaa1111bbbb"
	})
	defer stop()

	c := helloVer(t, addr, "devbuild", "", "")
	c.waitFor(time.Second, func(id uint16, _ any) bool { return id == gen.MsgWelcome })
	c.send(gen.MsgCharEnter, &gen.CharEnter{Name: "DevBuild", Class: 1})
	c.waitFor(time.Second, func(id uint16, _ any) bool { return id == gen.MsgEntitySelf })
}

// TestB5MatchingVersionPasses 同批导出（digest/asset 都对）必须一路进到世界里。
func TestB5MatchingVersionPasses(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, stop := startGateB5(t, s, func(o *agent.Options) {
		o.RequireDigest = true
		o.RequireAsset = true
		o.AssetVer = "aaaa1111bbbb"
	})
	defer stop()

	c := helloVer(t, addr, "fresh", strings.ToUpper(s.Get().Digest), "aaaa1111bbbb") // 大小写不敏感
	c.waitFor(time.Second, func(id uint16, _ any) bool { return id == gen.MsgWelcome })
	c.send(gen.MsgCharEnter, &gen.CharEnter{Name: "Fresh", Class: 1})
	c.waitFor(time.Second, func(id uint16, _ any) bool { return id == gen.MsgEntitySelf })
}

// TestB5GateOffByDefault 闸门默认关：digest 不符也放行（仓库开发态不能被自己锁住）。
func TestB5GateOffByDefault(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, stop := startGateB5(t, s, nil)
	defer stop()

	c := helloVer(t, addr, "off", "0000000000000000", "whatever")
	c.waitFor(time.Second, func(id uint16, _ any) bool { return id == gen.MsgWelcome })
}

// TestB5StaleAssetRejected 资源指纹不符 → reason=3。数值表没变但换过贴图的老包走这一条。
func TestB5StaleAssetRejected(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, stop := startGateB5(t, s, func(o *agent.Options) {
		o.RequireAsset = true
		o.AssetVer = "newassets"
	})
	defer stop()

	c := helloVer(t, addr, "oldart", s.Get().Digest, "oldassets")
	_, m := c.waitFor(time.Second, func(id uint16, _ any) bool { return id == gen.MsgRedirectUpdate })
	ru := m.(*gen.RedirectUpdate)
	if ru.Reason != 3 || !strings.Contains(ru.Detail, "资源包版本不符") {
		t.Fatalf("reason=%d detail=%q", ru.Reason, ru.Detail)
	}
	_, e := c.waitFor(time.Second, func(id uint16, _ any) bool { return id == gen.MsgError })
	if code := e.(*gen.Error).Code; code != gen.ErrUpdateNeeded {
		t.Errorf("err=%d，期望 %d", code, gen.ErrUpdateNeeded)
	}
	wantEOF(t, c)
}

// TestB5WelcomeRealValues welcome 的 asset_ver 不再是硬编码 "m0"，并带更新地址（客户端据此弹窗）。
func TestB5WelcomeRealValues(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, stop := startGateB5(t, s, func(o *agent.Options) {
		o.AssetVer = "c0ffee0c0fee"
		o.UpdateURL = "http://dl.example.test/beta"
	})
	defer stop()

	c := helloVer(t, addr, "show", "", "")
	_, m := c.waitFor(time.Second, func(id uint16, _ any) bool { return id == gen.MsgWelcome })
	w := m.(*gen.Welcome)
	if w.AssetVer != "c0ffee0c0fee" {
		t.Errorf("asset_ver=%q，期望 -asset-ver 的真值", w.AssetVer)
	}
	if w.UpdateUrl != "http://dl.example.test/beta" {
		t.Errorf("update_url=%q", w.UpdateUrl)
	}
	if w.SpecDigest != s.Get().Digest {
		t.Errorf("spec_digest=%q != %q", w.SpecDigest, s.Get().Digest)
	}
}

// TestB5ProtoVerKeepsErr1AndAddsRedirect proto 不符沿用 err1（老端只认它），同时给 0x8005 带地址。
func TestB5ProtoVerKeepsErr1AndAddsRedirect(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, stop := startGateB5(t, s, func(o *agent.Options) { o.UpdateURL = "http://dl.example.test/x" })
	defer stop()

	c := dial(t, addr, "ancient")
	c.send(gen.MsgHello, &gen.Hello{ProtoVer: 999, Cred: "ancient"})
	_, m := c.waitFor(time.Second, func(id uint16, _ any) bool { return id == gen.MsgRedirectUpdate })
	if r := m.(*gen.RedirectUpdate); r.Reason != 1 || r.ManifestUrl == "" {
		t.Fatalf("reason=%d url=%q", r.Reason, r.ManifestUrl)
	}
	_, e := c.waitFor(time.Second, func(id uint16, _ any) bool { return id == gen.MsgError })
	if code := e.(*gen.Error).Code; code != gen.ErrProtoVer {
		t.Errorf("err=%d，期望保持 %d（老端的清 token 分支按码写死）", code, gen.ErrProtoVer)
	}
	wantEOF(t, c)
}
