package m0

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/wire"
)

// The pure test resolves both hit and dodge. Here each real spawn must also
// acquire a target and publish its warning in the appropriate zone.
func TestTacticsOnline(t *testing.T) {
	db, dir := openDB(t)
	srv := listen(t, mustPack(t), dir)
	defer srv.Close()
	c := dial(t, srv.Addr())
	defer c.Close()
	helloOffer(t, c, contract.SupportedCaps)
	writeRead(t, c, wire.MsgReg, authBody("scout", "secret"))
	readFrame(t, c)
	rec := writeRead(t, c, wire.MsgCreate, createBody(strings.Repeat("7", 32), "斥候", 1, 1, 1, 1))
	cid := fieldQ(t, rec.Body, 6)
	for _, tc := range []struct {
		zone       string
		x, y, move int
	}{
		{"grassland.farm", 47, 48, night.Flank}, {"grassland.farm", 47, 16, night.Forage},
		{"grassland.quarry", 407, 32, night.Scales}, {"grassland.quarry", 431, 48, night.Dive},
		{"grassland.quarry", 429, 16, night.Stones}, {"cave.well", 23, 32, night.Web},
		{"cave.well", 44, 49, night.Silk}, {"cave.well", 71, 32, night.Pillar},
	} {
		parent, _, _ := strings.Cut(tc.zone, ".")
		if err := db.SavePlace(cid, parent, tc.x, tc.y, 0, 0); err != nil {
			t.Fatal(err)
		}
		writeFrame(t, c, wire.MsgSelect, 1, selectBody(cid, 0, false))
		pres := waitID(t, c, wire.MsgPresence)
		scene := fieldU32(t, pres.Body, 5)
		waitMapCell(t, c, parent, tc.x, tc.y)
		found := false
		deadline := time.Now().Add(3 * time.Second)
		for !found && time.Now().Before(deadline) {
			f := waitID(t, c, wire.MsgMobView)
			if fieldU32(t, f.Body, 1) != scene || fieldStr(t, f.Body, 3) != tc.zone {
				t.Fatal("other scene", tc)
			}
			fields := fieldMap(t, f.Body)
			for i := byte(0); i < fieldU8(t, f.Body, 4); i++ {
				row, ok := wire.Str(fields[5+i])
				v := strings.Split(row, ",")
				if !ok || len(v) != 15 {
					t.Fatal("bad projection", row)
				}
				if v[10] == strconv.Itoa(tc.move) && v[5] != "0" {
					found = true
					t.Log(tc.zone, v[9], v[5])
					break
				}
			}
		}
		if !found {
			t.Fatal("no tell", tc)
		}
		writeFrame(t, c, wire.MsgLeave, 1, qBody(3, cid))
		waitID(t, c, wire.MsgPresence)
	}
}
