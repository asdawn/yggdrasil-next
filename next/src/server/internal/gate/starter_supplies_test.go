package gate

import (
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/wire"
)

func TestStarterSuppliesEligibility(t *testing.T) {
	s, db, players := mazeFixture(t)
	n := players[0]
	a := n.act
	n.loadPurse(a.cid)
	if !a.starterPending {
		t.Fatal("no opening entitlement")
	}
	visible := func(want bool) {
		t.Helper()
		fields, err := wire.Parse(sceneBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		v, _ := u8(wire.FieldMap(fields)[45])
		if (v&32 != 0) != want {
			t.Fatal("service", a.mapKey, v, n.offered)
		}
	}
	reject := func(scene, target uint32, want uint16) {
		t.Helper()
		var b wire.Builder
		b.U32(1, scene)
		b.U32(2, a.seq+1)
		b.U32(3, target)
		b.U8(4, 16)
		body, _ := b.Bytes()
		n.onInteract(body)
		if code, _ := wire.U16(leapFrame(t, n, wire.MsgReject)[3]); code != want {
			t.Fatal("rejection", code, want)
		}
		if bag, pending, err := db.BagStatus(a.cid); err != nil || !pending || bag != 1 {
			t.Fatal("lost entitlement", bag, pending, err)
		}
	}
	visible(false)
	reject(a.scene, 0, contract.CodeRange)
	for _, key := range []string{"royalia", "sylvan", "arcana"} {
		a.mapKey, a.zoneKey = key, key+".center"
		visible(true)
	}
	for _, mask := range []uint32{contract.BitCombat, contract.BitFieldUI, contract.BitItems} {
		n.offered = contract.SupportedCaps &^ mask
		visible(false)
		reject(a.scene, 0, contract.CodeClosed)
	}
	n.offered = contract.SupportedCaps
	a.layer = 1
	visible(false)
	reject(a.scene, 0, contract.CodeRange)
	a.layer = 0
	a.hp = 0
	visible(false)
	reject(a.scene, 0, contract.CodeRange)
	a.hp = a.maxHP
	reject(a.scene+1, 0, contract.CodeScene)
	reject(a.scene, 42, contract.CodeFormat)
	if taken, err := s.dir.Select(n.aid, a.cid, 0, true, 77); err != nil || !taken.OK {
		t.Fatal("takeover", taken, err)
	}
	reject(a.scene, 0, contract.CodeOwner)
	if _, granted, err := s.dir.ClaimStarterSupplies(n.aid, a.cid, 77); err != nil || !granted {
		t.Fatal("new owner", granted, err)
	}
}
