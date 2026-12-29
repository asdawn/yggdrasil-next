package m0

import (
	"strings"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestEquipmentVitalsOnEntry(t *testing.T) {
	db, dir := openDB(t)
	pack := mustPack(t)
	srv := listen(t, pack, dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	writeRead(t, c, wire.MsgReg, authBody("vitals", "secret"))
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody(strings.Repeat("c", 32), "潮汐", 1, 1, 1, 2))
	cid := fieldQ(t, rec.Body, 6)
	if _, _, err := db.GrantCoin(cid, 3000); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{2100131, 2000035, pack.Runes.Rule.Powder} {
		if _, err := db.Give(cid, id); err != nil {
			t.Fatal(err)
		}
	}
	items, err := db.Holdings(cid)
	if err != nil {
		t.Fatal(err)
	}
	var etch nxstore.Etch
	for _, h := range items {
		if h.Container == nxstore.BoxEquip && h.Slot == 1 {
			etch.Weapon, etch.WeaponRev = h.IID, h.Rev
		}
		if h.Tpl == 2000035 {
			etch.Source, etch.SourceRev, etch.Slot = h.IID, h.Rev, h.Slot
		}
	}
	if _, err := db.Engrave(cid, etch, pack.Runes); err != nil {
		t.Fatal(err)
	}
	base, _ := progress.Naked(2, 1, 1)
	maxHP := progress.MaxHP(1, base[2], 45) // 林地之誓
	maxMP := progress.MaxMP(1, base[3], 12) // 潮息
	for _, tc := range []struct{ saved, want int }{{maxHP - 3, maxHP - 3}, {1, 1}, {0, maxHP}, {maxHP + 50, maxHP}} {
		if err := db.SavePlace(cid, "royalia", 48, 28, 0, tc.saved); err != nil {
			t.Fatal(err)
		}
		writeFrame(t, c, wire.MsgSelect, 1, selectBody(cid, 0, false))
		waitID(t, c, wire.MsgPresence)
		f := waitID(t, c, wire.MsgSelf)
		hp, hMax := int(fieldU32(t, f.Body, 17)), int(fieldU32(t, f.Body, 18))
		mp, mMax := int(fieldU32(t, f.Body, 19)), int(fieldU32(t, f.Body, 20))
		if hp != tc.want || hMax != maxHP || mp != maxMP || mMax != maxMP {
			t.Errorf("saved %d: got HP %d/%d MP %d/%d, want HP %d/%d MP %d/%d", tc.saved, hp, hMax, mp, mMax, tc.want, maxHP, maxMP, maxMP)
		}
		if online := dir.Seen(0); len(online) != 1 || online[0].HP != tc.want || online[0].MaxHP != maxHP {
			t.Errorf("wrong party vitals for %d: %v", tc.saved, online)
		}
		writeFrame(t, c, wire.MsgLeave, 1, qBody(3, cid))
		waitID(t, c, wire.MsgPresence)
	}
}
