package m0

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
)

// B04/07：起装（starter 来源的主手，创建时穿在槽 1）在移交接口上必须被拒。
// 移交他人返回 CodeBound，本人持有不变，且不产生移交回执。
func TestM0StarterTransferRejected(t *testing.T) {
	db, dir := openDB(t)
	a, err := dir.Register("Alpha", "secret")
	if err != nil || !a.OK {
		t.Fatal(err)
	}
	b, err := dir.Register("Beta", "secret")
	if err != nil || !b.OK {
		t.Fatal(err)
	}
	pa, err := dir.Create(a.Account.AID, bytes16(1), 0, "甲", 1, 1, 1)
	if err != nil || !pa.OK {
		t.Fatal(err)
	}
	pb, err := dir.Create(b.Account.AID, bytes16(1), 0, "乙", 1, 1, 1)
	if err != nil || !pb.OK {
		t.Fatal(err)
	}
	ha, err := db.Holdings(pa.Person.CID)
	if err != nil || len(ha) != 2 || ha[1].Tpl != 1011001 || ha[1].Slot != 2 || ha[1].Bind != nxstore.BindStarter || ha[0].Tpl != 1001001 || ha[0].Slot != 1 || ha[0].Rev != 1 {
		t.Fatalf("战士起装 %+v %v", ha, err)
	}
	if ha[0].Bind != nxstore.BindStarter {
		t.Fatalf("起装应记角色绑定 bind=%d", ha[0].Bind)
	}

	// 移交他人：明确错误码，本人持有不变。
	deny, err := dir.Transfer(a.Account.AID, bytes16(2), ha[0].IID, pb.Person.CID, 1)
	if err != nil || deny.Code != contract.CodeBound {
		t.Fatalf("起装移交他人应回 %d，实得 code=%d err=%v", contract.CodeBound, deny.Code, err)
	}
	still, err := db.Holdings(pa.Person.CID)
	if err != nil || len(still) != 2 || still[0].IID != ha[0].IID || still[0].Rev != 1 || still[0].Bind != nxstore.BindStarter {
		t.Fatalf("拒绝后本人持有应不变 %+v %v", still, err)
	}
	gone, err := db.Holdings(pb.Person.CID)
	if err != nil || len(gone) != 2 {
		t.Fatalf("接收方不应多出一件 %+v %v", gone, err)
	}

	// 同号重放：仍拒绝，不落入回执路径。
	replay, err := dir.Transfer(a.Account.AID, bytes16(2), ha[0].IID, pb.Person.CID, 1)
	if err != nil || replay.Code != contract.CodeBound {
		t.Fatalf("重放应同拒 code=%d err=%v", replay.Code, err)
	}
	// 查单：被拒的移交没有回执。
	q, err := dir.Query(a.Account.AID, bytes16(2))
	if err != nil || q.Receipt.Status != 4 {
		t.Fatalf("被拒移交不应有回执 %+v %v", q.Receipt, err)
	}
	// 移交到本人名下另一角色同样拒绝（不可变现）。
	mage, err := dir.Create(a.Account.AID, bytes16(11), 0, "法", 1, 1, 2)
	if err != nil || !mage.OK {
		t.Fatal(err)
	}
	self, err := dir.Transfer(a.Account.AID, bytes16(3), ha[0].IID, mage.Person.CID, 1)
	if err != nil || self.Code != contract.CodeBound {
		t.Fatalf("起装移交本账号另一角色也应拒 code=%d err=%v", self.Code, err)
	}
	if still, err = db.Holdings(pa.Person.CID); err != nil || len(still) != 2 || still[0].Rev != 1 {
		t.Fatalf("再拒后持有仍应不变 %+v %v", still, err)
	}

	// 非绑定虚拟物走原移交通道，机制不受影响。
	v, err := db.GrantHolding(pa.Person.CID, 9000001, 3)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := dir.Transfer(a.Account.AID, bytes16(4), v.IID, pb.Person.CID, 1)
	if err != nil || !moved.OK {
		t.Fatalf("虚拟物移交 %v %+v", err, moved)
	}
	right, err := db.Holdings(pb.Person.CID)
	if err != nil || !holds(right, v.IID, 2) {
		t.Fatalf("虚拟物应已移交 %+v", right)
	}
}
