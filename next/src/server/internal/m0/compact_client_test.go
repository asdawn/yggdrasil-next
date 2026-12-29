package m0

import (
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
	"reliquia/server/internal/wire"
)

// Fixed wire offers from ESP and CUI. Neither negotiates a multi-cell bag.
// CUI requires an exact rules digest. The ESP checks page order, map size,
// terrain bytes and the separate 3D digest even with a read-only data pack.
func TestCompactClientSnapshot(t *testing.T) {
	const esp, cui = 0x1e21017f, 0x1e31017f
	db, dir := openDB(t)
	pack := mustPack(t)
	terrain := filepath.Join(repo.Root(), "settings", "terrain3d", "royalia.json")
	raw, err := os.ReadFile(terrain)
	if err != nil {
		t.Fatal(err)
	}
	elevation := fmt.Sprintf("%x", sha256.Sum256(raw))
	s, err := gate.ListenNx(gate.NxConfig{
		World: "next", Maps: "royalia", Addr: "127.0.0.1:0", Pack: pack, Dir: dir, Terrain3D: terrain,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	for _, tc := range []struct {
		account, name, key string
		caps               uint32
		x                  int
	}{
		{"esp_town", "营地甲", "royalia", esp, 48},
		{"cui_town", "营地乙", "royalia", cui, 48},
		{"esp_hunt", "营地丙", "wasteland", esp, 776},
		{"cui_hunt", "营地丁", "grassland", cui, 392},
	} {
		t.Run(tc.account, func(t *testing.T) {
			c := dial(t, s.Addr())
			defer c.Close()
			ready := helloOffer(t, c, tc.caps)
			if fieldU16(t, ready, 2) != 2 || fieldU32(t, ready, 4) != tc.caps || fieldStr(t, ready, 5) != pack.RulesDigest {
				t.Fatal("incompatible handshake")
			}
			if f := writeRead(t, c, wire.MsgReg, authBody(tc.account, "secret")); f.ID != wire.MsgAuthOK {
				t.Fatal("registration", f.ID)
			}
			readFrame(t, c)
			create := createBody("12341234123412341234123412341234", tc.name, 1, 1, 1, 1)
			rec := writeRead(t, c, wire.MsgCreate, create)
			if rec.ID != wire.MsgReceipt {
				t.Fatal("creation", rec.ID)
			}
			cid := fieldQ(t, rec.Body, 6)
			if p, err := db.Person(cid); err != nil || p.Satchel || p.Level != 1 {
				t.Fatal("initial character", p, err)
			}
			if tc.key != "royalia" {
				if err := db.SavePlace(cid, tc.key, tc.x, 32, 0, 0); err != nil {
					t.Fatal(err)
				}
				for i := range 96 {
					if _, stored, err := db.PickDrop(cid, nxstore.FieldDrop{Tpl: 1061001, Grade: 1}); err != nil || stored != (i >= 48) {
						t.Fatal("pickup", i, stored, err)
					}
				}
			}
			pres := writeRead(t, c, wire.MsgSelect, selectBody(cid, 0, false))
			if pres.ID != wire.MsgPresence {
				t.Fatal("selection", pres.ID)
			}
			verifyCompactPages(t, c, pack, tc.key, tc.x, elevation, cid, fieldU32(t, pres.Body, 5))
		})
	}
}

func verifyCompactPages(t *testing.T, c net.Conn, pack *dataspec.NextPack, key string, x int, elevation string, cid int64, scene uint32) {
	t.Helper()
	start := waitID(t, c, wire.MsgBegin)
	pages := fieldU16(t, start.Body, 10)
	batch := fieldU32(t, start.Body, 5)
	if fieldStr(t, start.Body, 15) != pack.RulesDigest {
		t.Fatal("changed rules")
	}
	var cells [4]int
	var fields, bytes int
	var mapSeen, selfSeen, objectiveSeen bool
	for i := range pages {
		f := readFrame(t, c)
		fs := fieldMap(t, f.Body)
		if fieldU32(t, f.Body, 1) != scene || fieldQ(t, f.Body, 3) != cid || fieldU32(t, f.Body, 5) != batch || fieldU16(t, f.Body, 6) != i {
			t.Fatal("page sequence", f.ID, i)
		}
		if len(f.Body) > 1024 || len(fs) > 64 {
			t.Fatal("client limits", f.ID, len(fs), len(f.Body))
		}
		fields, bytes = max(fields, len(fs)), max(bytes, len(f.Body))
		switch f.ID {
		case wire.MsgScene:
			grid := pack.Terrain[key]
			if fieldStr(t, f.Body, 7) != key || fieldU16(t, f.Body, 17) != grid.W || fieldU16(t, f.Body, 18) != grid.H ||
				fieldStr(t, f.Body, 19) != pack.TerrainSHA["terrain/"+key+".terrain"] || fieldU16(t, f.Body, 13)/4 != x {
				t.Fatal("terrain", key)
			}
			if key == "royalia" && fieldStr(t, f.Body, 26) != elevation {
				t.Fatal("town elevation")
			}
			mapSeen = true
		case wire.MsgSelf:
			if fs[64].Val != nil || fieldQ(t, f.Body, 7) != cid {
				t.Fatal("character or bag format")
			}
			selfSeen = true
		case wire.MsgCell:
			box := fieldQ(t, f.Body, 7)
			if box > 0 && box <= 3 {
				cells[box]++
			}
			if fieldQ(t, f.Body, 11) <= 0 || fieldQ(t, f.Body, 13) <= 0 {
				t.Fatal("cell identity")
			}
		case wire.MsgObjective:
			objectiveSeen = true
		case wire.MsgEntity:
		default:
			t.Fatal("unknown page", f.ID)
		}
	}
	end := readFrame(t, c)
	if end.ID != wire.MsgEnd || !mapSeen || !selfSeen || !objectiveSeen || fieldU16(t, end.Body, 8) != pages || fieldU32(t, end.Body, 5) != batch {
		t.Fatal("incomplete snapshot", end.ID, pages)
	}
	if cells[nxstore.BoxEquip] != 2 || key != "royalia" && (cells[nxstore.BoxBag] != 48 || cells[nxstore.BoxLocker] != 48) {
		t.Fatal("missing equipment or overflow", cells)
	}
	t.Logf("%s cells=%v pages=%d max_fields=%d max_bytes=%d rules=%s", key, cells, pages, fields, bytes, pack.RulesDigest[:12])
}
