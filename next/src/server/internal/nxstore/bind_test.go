package nxstore

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 契约 §二第 5 条：起装（starter）角色绑定、不可变现。移交接口必须拒绝。
func TestMoveHoldingRejectsBoundStarter(t *testing.T) {
	dir := t.TempDir()
	if err := Init(dir, "next"); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir, "next")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	a, err := db.Register("alpha", HashPass("secret"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.Register("beta", HashPass("secret"))
	if err != nil {
		t.Fatal(err)
	}
	opA := make([]byte, 16)
	opA[0] = 1
	opB := make([]byte, 16)
	opB[0] = 2
	ra, err := db.CreatePerson(a.AID, opA, opA, Person{Name: "甲", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	rb, err := db.CreatePerson(b.AID, opB, opB, Person{Name: "乙", Track: 1, Look: 1, Sex: 1, Job: 1, Level: 1, MapKey: "royalia"}, 1001001, 1)
	if err != nil {
		t.Fatal(err)
	}
	ha, err := db.Holdings(ra.CID)
	if err != nil || len(ha) != 1 {
		t.Fatalf("起装 %+v %v", ha, err)
	}
	if ha[0].Bind != BindStarter {
		t.Fatalf("起装应记角色绑定 bind=%d", ha[0].Bind)
	}

	// 移交他人：ErrBound，本人持有不变。
	_, err = db.MoveHolding(a.AID, opA, opA, ha[0].IID, rb.CID, 1)
	if !errors.Is(err, ErrBound) {
		t.Fatalf("绑定起装移交他人应回 ErrBound，实得 %v", err)
	}
	// 移交自己（换持有人到本账号另一角色）同样拒绝。
	_, err = db.MoveHolding(a.AID, opA, opA, ha[0].IID, ra.CID, 1)
	if !errors.Is(err, ErrBound) {
		t.Fatalf("绑定起装移交自己也应回 ErrBound，实得 %v", err)
	}
	after, err := db.Holdings(ra.CID)
	if err != nil || len(after) != 1 || after[0].IID != ha[0].IID || after[0].Rev != 1 || after[0].Bind != BindStarter {
		t.Fatalf("拒绝后本人持有应不变 %+v %v", after, err)
	}
	// 被拒的移交不得留下回执（opA 是创建回执，允许存在；移交用独立 op 验证）。
	moveOp := make([]byte, 16)
	moveOp[0] = 3
	if _, found, err := db.FindReceipt(a.AID, moveOp); err != nil || found {
		t.Fatalf("被拒移交不应有回执 found=%v err=%v", found, err)
	}

	// 非绑定虚拟物仍可移交，回执机制不受影响。
	v, err := db.GrantHolding(ra.CID, 9000001, 2)
	if err != nil {
		t.Fatal(err)
	}
	if v.Bind != 0 {
		t.Fatalf("虚拟物应无绑定 bind=%d", v.Bind)
	}
	rec, err := db.MoveHolding(a.AID, moveOp, moveOp, v.IID, rb.CID, 1)
	if err != nil {
		t.Fatalf("虚拟物移交 %v", err)
	}
	if rec.Status != 1 {
		t.Fatalf("回执状态 %d", rec.Status)
	}
	hb, err := db.Holdings(rb.CID)
	if err != nil || len(hb) != 2 {
		t.Fatalf("接收方持有 %+v %v", hb, err)
	}
	moved := false
	for _, h := range hb {
		if h.IID == v.IID && h.Rev == 2 && h.CID == rb.CID {
			moved = true
		}
	}
	if !moved {
		t.Fatalf("虚拟物应已移交 %+v", hb)
	}
}

// 旧 M0 库（holding 无 bind 列）打开时补列，既有行按起装记绑定。
func TestOpenMigratesHoldingBind(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "next.root"), []byte("next\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", filepath.Join(dir, "world.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE holding (
  iid INTEGER PRIMARY KEY,
  cid INTEGER NOT NULL,
  tpl INTEGER NOT NULL,
  slot INTEGER NOT NULL,
  rev INTEGER NOT NULL
)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO holding(iid,cid,tpl,slot,rev) VALUES(1,1,1001001,1,1)`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir, "next")
	if err != nil {
		t.Fatalf("旧库应能打开并补列：%v", err)
	}
	t.Cleanup(func() { db.Close() })
	var bind int
	if err := db.sql.QueryRow(`SELECT bind FROM holding WHERE iid=1`).Scan(&bind); err != nil {
		t.Fatalf("补列失败 %v", err)
	}
	if bind != BindStarter {
		t.Fatalf("既有 M0 持有行都是起装，应记绑定 bind=%d", bind)
	}
}
