// store_c3_test.go — C3 补测：BlobStore 三后端（mem/json/sqlite）跑**同一套契约**。
//
// 为什么表驱动而不是各写各的：D2 双轨的卖点是"换后端不改语义"。cred 规范化、
// 未命中 (nil,false,nil)、删不存在不报错、覆盖写幂等——任何一条在某个后端悄悄不同，
// 上线切 SQLite 那天才会以"角色凭空消失/串号"的形式爆。契约先于实现被钉住。
package store

import (
	"path/filepath"
	"strings"
	"testing"
)

type backend struct {
	name string
	make func(t *testing.T) BlobStore
}

func backends() []backend {
	return []backend{
		{"mem", func(t *testing.T) BlobStore { return NewMem() }},
		{"json", func(t *testing.T) BlobStore {
			s, err := NewJSON(filepath.Join(t.TempDir(), "chars"))
			if err != nil {
				t.Fatalf("NewJSON: %v", err)
			}
			return s
		}},
		{"sqlite", func(t *testing.T) BlobStore {
			s, err := NewSQLite(filepath.Join(t.TempDir(), "chars.db"))
			if err != nil {
				t.Fatalf("NewSQLite: %v", err)
			}
			return s
		}},
	}
}

func TestC3BlobStoreContract(t *testing.T) {
	for _, b := range backends() {
		t.Run(b.name, func(t *testing.T) {
			s := b.make(t)
			defer s.Close()

			// 未命中必须是 (nil, false, nil)：found=false+err=nil 是"新号"语义，
			// 返回 err 会被调用方读成"存档坏了"而拒绝进场。
			blob, found, err := s.Load("Nobody")
			if err != nil || found || blob != nil {
				t.Fatalf("未命中应 (nil,false,nil)，得 (%v,%v,%v)", blob, found, err)
			}

			if err := s.Save("Alice", []byte(`{"name":"Alice"}`)); err != nil {
				t.Fatalf("Save: %v", err)
			}
			blob, found, err = s.Load("Alice")
			if err != nil || !found || string(blob) != `{"name":"Alice"}` {
				t.Fatalf("回读不符：%s %v %v", blob, found, err)
			}

			// 规范化等价：大小写/首尾空白是同一账号（文件名安全 + 大小写不敏感）
			if err := s.Save("  aLiCe ", []byte(`v2`)); err != nil {
				t.Fatalf("Save(norm): %v", err)
			}
			blob, _, _ = s.Load("ALICE")
			if string(blob) != "v2" {
				t.Errorf("规范化未命中同一键：%s", blob)
			}

			// 覆盖写幂等 + 空 blob 也要原样存回（调用方可能存 "{}"，空是边界不是错误）
			if err := s.Save("Alice", []byte("")); err != nil {
				t.Fatalf("Save(empty): %v", err)
			}
			blob, found, err = s.Load("Alice")
			if err != nil || !found || len(blob) != 0 {
				t.Errorf("空 blob 往返不符：len=%d found=%v err=%v", len(blob), found, err)
			}

			// 删除：存在删得掉，再删不报错（注销账号链路会重试）
			if err := s.Delete("Alice"); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			if _, found, _ := s.Load("Alice"); found {
				t.Fatal("Delete 后仍读得到")
			}
			if err := s.Delete("Alice"); err != nil {
				t.Fatalf("重复 Delete 应幂等：%v", err)
			}
		})
	}
}

func TestC3NormCredSafe(t *testing.T) {
	cases := map[string]string{
		"Alice":   "alice",
		"  bob ":  "bob",
		"a/b":     "a_b",
		`a\b`:     "a_b",
		"a..b":    "a_b",    // 目录穿越残片必须被压掉
		"../evil": "__evil", // 不含 '/'、'\'、'..' 即安全（逃出目录才是事故）
		"":        "unnamed",
		"   ":     "unnamed",
		"UA:1":    "ua_1",
		"中文号":     "中文号", // 非 ASCII 昵称保留（文件名 Windows/Linux 都收）
	}
	for in, want := range cases {
		if got := NormCred(in); got != want {
			t.Errorf("NormCred(%q)=%q，应为 %q", in, got, want)
		}
	}
}

func TestC3JsonPathContained(t *testing.T) {
	// jsonStore 的 path() 必须永远落在 dir 内——NormCred 失效时这是最后的地基检查。
	dir := filepath.Join(t.TempDir(), "chars")
	s, err := NewJSON(dir)
	if err != nil {
		t.Fatal(err)
	}
	js := s.(*jsonStore)
	for _, cred := range []string{"../evil", "..\\..\\win", "a/b/c", "....//"} {
		p := js.path(cred)
		rel, err := filepath.Rel(dir, p)
		if err != nil || strings.HasPrefix(rel, "..") {
			t.Errorf("cred %q 逃逸存盘目录：%s", cred, p)
		}
	}
	// 原子写不留 .tmp
	if err := s.Save("Ann", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Load("Ann"); err != nil {
		t.Fatal(err)
	}
	m, _ := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if len(m) != 0 {
		t.Errorf("原子写残留 .tmp：%v", m)
	}
}

func TestC3ReopenPersistence(t *testing.T) {
	// json/sqlite 重开同一目录/库必须读回（mem 无此语义，跳过）。
	dir := t.TempDir()
	js, err := NewJSON(filepath.Join(dir, "chars"))
	if err != nil {
		t.Fatal(err)
	}
	if err := js.Save("Zed", []byte("blob1")); err != nil {
		t.Fatal(err)
	}
	js.Close()
	js2, _ := NewJSON(filepath.Join(dir, "chars"))
	defer js2.Close()
	if b, found, _ := js2.Load("Zed"); !found || string(b) != "blob1" {
		t.Errorf("json 重开丢档：%s %v", b, found)
	}

	dbPath := filepath.Join(dir, "chars.db")
	sq, err := NewSQLite(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := sq.Save("Zed", []byte("blob2")); err != nil {
		t.Fatal(err)
	}
	sq.Close()
	sq2, err := NewSQLite(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer sq2.Close()
	if b, found, _ := sq2.Load("Zed"); !found || string(b) != "blob2" {
		t.Errorf("sqlite 重开丢档：%s %v", b, found)
	}
}

func TestC3EmptyArgsRejected(t *testing.T) {
	if _, err := NewJSON(""); err == nil {
		t.Error("NewJSON(\"\") 应报错（空目录=配置事故）")
	}
	if _, err := NewSQLite(""); err == nil {
		t.Error("NewSQLite(\"\") 应报错")
	}
}
