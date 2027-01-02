package gate

import (
	"reliquia/server/internal/directory"
	"reliquia/server/internal/wire"
	"testing"
)

func TestSkillHUD(t *testing.T) {
	a := actor{job: 3, level: 1, maxMP: 115, casting: true, castCD: 18}
	read := func(now int) map[byte]wire.Field {
		t.Helper()
		var b wire.Builder
		a.putSkills(&b, now)
		body, err := b.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		fields, err := wire.Parse(body)
		if err != nil {
			t.Fatal(err)
		}
		return wire.FieldMap(fields)
	}
	start := read(50)
	if left, ok := wire.U16(start[41]); !ok || left != 0 {
		t.Fatal("windup should not start a cooldown")
	}
	if cost, ok := wire.U32(start[43]); !ok || cost != 4 {
		t.Fatal("piercing arrow cost", cost)
	}
	if cost, ok := wire.U32(start[46]); !ok || cost != 7 {
		t.Fatal("wind step cost", cost)
	}
	a.casting, a.castNext = false, 72
	for now, want := range map[int]uint16{54: 18, 55: 17, 72: 0, 90: 0} {
		row := read(now)
		got, ok := wire.U16(row[41])
		total, valid := wire.U16(row[42])
		if !ok || !valid || got != want || total != 18 {
			t.Fatalf("tick %d: %d / %d", now, got, total)
		}
	}
	a.job = 90
	hero := read(91)
	// Moon Arc costs 5.6% of 115 MP, rounded up after modifiers.
	if cost, ok := wire.U32(hero[46]); !ok || cost != 7 {
		t.Fatal("hero fourth slot", cost)
	}
}

func TestVisibleWeaponGrade(t *testing.T) {
	a := &actor{}
	seat := directory.Seat{MapKey: "cave", Outfit: directory.Outfit{Templates: [6]uint32{1001040}, Offhand: 1011001, Grade: 6, Plus: 15, Armour: [6]uint8{1, 2, 3, 4, 5, 12}}}
	for _, formation := range []bool{false, true} {
		fs, err := wire.Parse(entityBody(a, 0, seat, formation))
		if err != nil {
			t.Fatal(err)
		}
		m := wire.FieldMap(fs)
		if !formation {
			if m[27].Val != nil || m[28].Val != nil || m[21].Val != nil || m[34].Val != nil || m[36].Val != nil {
				t.Fatal("appearance not negotiated")
			}
			continue
		}
		if offhand, ok := wire.U32(m[36]); !ok || offhand != seat.Outfit.Offhand {
			t.Fatal("offhand template", offhand)
		}
		for i, plus := range seat.Outfit.Armour {
			if value, ok := u8(m[byte(29+i)]); !ok || value != plus {
				t.Fatal("armour enhancement", i, value)
			}
		}
		if id, ok := wire.U32(m[21]); !ok || id != 1001040 || len(m[27].Val) != 1 || m[27].Val[0] != 6 || len(m[28].Val) != 1 || m[28].Val[0] != 15 {
			t.Fatal(m)
		}
	}
}

func TestLegendCloakSnapshot(t *testing.T) {
	outfit := directory.Outfit{Legend: 16, Broken: 4, Cloak: 1090003}
	outfit.Armour[5] = 12
	fs, err := wire.Parse(entityBody(&actor{}, 0, directory.Seat{MapKey: "cave", Outfit: outfit}, true))
	if err != nil {
		t.Fatal(err)
	}
	m := wire.FieldMap(fs)
	for tag, want := range map[byte]byte{34: 16, 37: 12, 38: 4} {
		if got, ok := u8(m[tag]); !ok || got != want {
			t.Fatal(tag, got, want)
		}
	}
	if id, ok := wire.U32(m[39]); !ok || id != outfit.Cloak {
		t.Fatal("cloak", id)
	}
}

func TestOffhandRemovalSnapshot(t *testing.T) {
	for _, area := range []string{"cave", ""} {
		fs, err := wire.Parse(entityBody(&actor{}, 0, directory.Seat{MapKey: area}, true))
		if err != nil {
			t.Fatal(err)
		}
		m := wire.FieldMap(fs)
		if area == "" {
			if m[36].Val != nil {
				t.Fatal("off-screen row exposed an outfit")
			}
		} else if id, ok := wire.U32(m[36]); !ok || id != 0 {
			t.Fatal("missing explicit empty offhand")
		}
	}
}
