package qa

import (
	"path/filepath"
	"strings"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
	"reliquia/server/internal/wire"
)

// 复核抽查：作者报告未单列的两条线。错口令不得看到名册；未开放职业不得落库。
func TestReviewWrongPassAndClosedJob(t *testing.T) {
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := nxstore.Init(root, "next"); err != nil {
		t.Fatal(err)
	}
	store, err := nxstore.Open(root, "next")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	dir := directory.New(store)
	srv, err := gate.ListenNx(gate.NxConfig{
		World: "next", Maps: "royalia", Addr: "127.0.0.1:0", Pack: pack, Dir: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ro := openRoster(t, root)
	defer ro.Close()

	a := dial(t, srv.Addr())
	defer a.close()
	a.handshake()
	a.do(wire.MsgReg, authBody("edge_alpha", "correct-pass-0001"))
	if auth := a.recv(); auth.ID != wire.MsgAuthOK {
		t.Fatalf("注册 %04x", auth.ID)
	}
	if page := a.recv(); page.ID != wire.MsgPerson || fieldU8(t, page.Body, 6) != 0 {
		t.Fatal("注册后名册应为空")
	}

	bad := dial(t, srv.Addr())
	defer bad.close()
	bad.handshake()
	bad.do(wire.MsgLogin, authBody("edge_alpha", "wrong-pass-9999"))
	deny := bad.recv()
	if deny.ID != wire.MsgError {
		t.Fatalf("错口令应回 Error，实为 %04x", deny.ID)
	}
	if code := fieldU16(t, deny.Body, 1); code != contract.CodeOwner {
		t.Fatalf("错口令应为 1004，实为 %d", code)
	}
	if n := countRoster(t, ro, "edge_alpha"); n != 0 {
		t.Fatalf("错口令后名册应为 0 行，实为 %d", n)
	}

	opClosed := strings.Repeat("aa", 16)
	a.do(wire.MsgCreate, createBody(opClosed, "未开", 1, 1, 1, 7))
	closed := a.recv()
	if closed.ID != wire.MsgReject {
		t.Fatalf("职业 7 应回 Reject，实为 %04x", closed.ID)
	}
	if code := fieldU16(t, closed.Body, 3); code != contract.CodeClosed {
		t.Fatalf("职业 7 应为 1016，实为 %d", code)
	}
	if n := countRoster(t, ro, "edge_alpha"); n != 0 {
		t.Fatalf("拒绝后名册应仍为 0 行，实为 %d", n)
	}
	var holdings int
	if err := ro.QueryRow(`SELECT COUNT(1) FROM holding`).Scan(&holdings); err != nil {
		t.Fatal(err)
	}
	if holdings != 0 {
		t.Fatalf("拒绝后不得写入持有物，实为 %d", holdings)
	}

	opOK := strings.Repeat("bb", 16)
	a.do(wire.MsgCreate, createBody(opOK, "开职", 1, 1, 1, 1))
	okRec := a.recv()
	if okRec.ID != wire.MsgReceipt || fieldU8(t, okRec.Body, 4) != 1 {
		t.Fatalf("开放职业应成功，id=%04x", okRec.ID)
	}
	if n := countRoster(t, ro, "edge_alpha"); n != 1 {
		t.Fatalf("成功后名册应为 1 行，实为 %d", n)
	}
}
