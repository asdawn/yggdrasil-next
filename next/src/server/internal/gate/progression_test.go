package gate

import (
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
	"reliquia/server/internal/sim"
)

func TestClientMobRoster(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repo.Root(), "settings", "maps", "mobs.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(b), "\r\n", "\n") != night.RenderMobs() {
		t.Fatal("client roster diverged from the authoritative spawn list")
	}
}

// Keep the published area links (including landing cells) in sync with the
// actual server. Ordinary walking may use neighbouring cells at the gates.
func TestAtlasCrossings(t *testing.T) {
	f, err := os.Open(filepath.Join(repo.Root(), "doc", "world", "crossings.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil || len(rows) != len(crossings)+1 {
		t.Fatal(len(rows), err)
	}
	want := map[string]bool{}
	for _, g := range crossings {
		want[fmt.Sprintf("%s,%d,%d,%s,%d,%d", g.from, g.x, g.y, g.dest.toMap, g.dest.toX, g.dest.toY)] = true
	}
	for _, row := range rows[1:] {
		key := strings.Join(row, ",")
		if !want[key] {
			t.Errorf("unrecognised or duplicate crossing %s", key)
		}
		delete(want, key)
	}
	if len(want) > 0 {
		t.Fatalf("unlisted crossings %v", want)
	}
}

// Walkability, basic hits, XP, training, skill gates and storage. Movement,
// retaliation, cooldowns and respawn delays are deliberately not timed here.
func TestStarterProgression(t *testing.T) {
	pack, err := dataspec.CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		name, town, field string
		job, sex, weapon  int
	}{
		{"paladin", "royalia", "grassland", 1, 1, 1001001},
		{"mage", "arcana", "shadowmoor", 2, 1, 1003001},
		{"archer", "sylvan", "greenmarch", 3, 2, 1002001},
		{"priest", "royalia", "grassland", 4, 2, 1004001},
		{"nightblade", "sylvan", "greenmarch", 5, 1, 1005001},
		{"swordswoman", "royalia", "grassland", 1, 2, 1001001},
		{"hero", "royalia", "grassland", 90, 2, 1090001},
	} {
		t.Run(r.name, func(t *testing.T) {
			root := t.TempDir()
			if err := nxstore.Init(root, "next"); err != nil {
				t.Fatal(err)
			}
			open := func() *nxstore.DB {
				db, err := nxstore.Open(root, "next")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { db.Close() })
				return db
			}
			db := open()
			account, err := db.Register("starter", nxstore.HashPass("test"))
			if err != nil {
				t.Fatal(err)
			}
			p := nxstore.Person{Name: r.name, Track: contract.TrackNormal, Job: r.job, Look: r.job, Sex: r.sex, MapKey: r.town, Level: 1}
			if r.job == 90 {
				p.Track, p.Look = contract.TrackHero, 16
			}
			op := make([]byte, 16)
			op[0] = byte(r.job)
			person, err := db.CreatePerson(account.AID, op, op, p, r.weapon, 1)
			if err != nil {
				t.Fatal(err)
			}
			s := &NxServer{pack: pack, cap: &sim.Capital{}, dir: directory.New(db)}
			s.primeMobs()
			a := &actor{cid: person.CID, job: r.job, sex: r.sex, level: 1, training: progress.Training{Level: 1}}
			out, err := s.dir.Select(account.AID, a.cid, 0, false, 1)
			if err != nil || !out.OK {
				t.Fatal(out, err)
			}
			n := &nxConn{s: s, act: a, aid: account.AID, conn: 1}
			if learnedMask(a) != 1 {
				t.Fatal("unexpected skills at birth")
			}
			ten, attacks := 0, 0
			for a.level < 20 && a.hunt.Beasts < 300 {
				idx, gap := -1, 4
				for i, m := range s.mobs {
					if m.Elite || parentOf(m.Zone) != r.field || !night.OpenHunt(m.Zone) {
						continue
					}
					if d := max(m.Level-a.level, a.level-m.Level); d < gap {
						idx, gap = i, d
					}
				}
				if idx < 0 {
					t.Fatalf("no target within three levels of %d", a.level)
				}
				m := s.mobs[idx]
				a.mapKey, a.zoneKey, a.x, a.y = r.field, m.Zone, m.X-1, m.Y
				if _, ok := route(s.terrain(r.field), 8, 32, a.x, a.y, r.field); !ok || campAt(r.field, a.x, a.y) {
					t.Fatalf("cannot approach %s at %d,%d", m.Name, m.X, m.Y)
				}
				for hits := 1; ; hits++ {
					dmg, _, killed, elite, level, _, _ := s.strike(a, night.B, 0, false, uint32(idx+1))
					if dmg <= 0 || hits > 150 {
						t.Fatalf("level %d cannot defeat %s level %d", a.level, m.Name, m.Level)
					}
					attacks++
					reward := progress.Reward{Practice: true}
					if killed {
						a.recordBeast()
						reward.XP = progress.FieldXP(a.level, level, elite)
						n.saveTrail()
					}
					tr, err := s.dir.Train(a.cid, reward)
					if err != nil {
						t.Fatal(err)
					}
					if a.setTraining(tr) && (a.hp != a.maxHP || a.mp != a.maxMP) {
						t.Fatal("no refill on level up")
					}
					if killed {
						break
					}
				}
				s.mobs[idx] = m
				if r.job != 90 && a.hunt.Ready() && !a.hunt.Book2 {
					if _, code := n.claimHuntBook(2); code != contract.CodeRange {
						t.Fatal("claimed in field")
					}
					for _, slot := range []int{2, 3} {
						a.mapKey, a.x, a.y = r.town, boardX-1, boardY
						if slot == 3 {
							a.mapKey, a.x, a.y = "grassland", 240, 32
						}
						before := a.hunt
						db.Hook = func() error { return errors.New("interrupted claim") }
						_, code := n.claimHuntBook(slot)
						db.Hook = nil
						if code == 0 || before != a.hunt {
							t.Fatal("interrupted claim unlocked a skill")
						}
						stored, code := n.claimHuntBook(slot)
						if _, replay := n.claimHuntBook(slot); stored || code != 0 || replay != contract.CodeClaimed {
							t.Fatalf("book %d claim %d", slot, code)
						}
						tpl, _ := pack.BookTemplate(a.job, slot)
						if _, _, err := db.ClaimHuntBook(a.cid, slot, tpl); err == nil {
							t.Fatal("stale request granted a duplicate book")
						}
						holds, err := db.Holdings(a.cid)
						if err != nil {
							t.Fatal(err)
						}
						count := 0
						for _, h := range holds {
							if h.Tpl == tpl {
								count += h.Qty
							}
						}
						if count != 1 {
							t.Fatalf("book %d quantity %d", slot, count)
						}
					}
				}
				if a.level >= 10 && ten == 0 {
					ten = a.hunt.Beasts
				}
				want := byte(1)
				if a.level >= 10 {
					if r.job == 90 {
						want |= 8
					} else {
						want |= 2
					}
				}
				if a.level >= 20 && r.job == 90 {
					want |= 2
				}
				if a.level >= 20 && r.job != 90 {
					want |= 4
				}
				if learnedMask(a) != want {
					t.Fatalf("level %d mask %d, want %d", a.level, learnedMask(a), want)
				}
			}
			if a.level != 20 || ten == 0 {
				t.Fatalf("ended at level %d", a.level)
			}
			twenty := a.hunt.Beasts
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db = open()
			s.dir = directory.New(db)
			// Reopening the world discards live seats. The finisher needs a
			// current controller before a public objective can be credited.
			out, err = s.dir.Select(n.aid, a.cid, 0, false, n.conn)
			if err != nil || !out.OK {
				t.Fatal("reselect", out, err)
			}
			n.act = &actor{cid: a.cid, job: a.job, sex: a.sex, scene: out.Scene}
			n.loadTrail()
			tr, err := db.Training(a.cid)
			if err != nil || tr != a.training || n.act.hunt != a.hunt {
				t.Fatalf("reopen %v %+v %+v", err, tr, n.act.hunt)
			}
			n.act.setTraining(tr)
			if learnedMask(n.act) != learnedMask(a) {
				t.Fatal("lost skills after reload")
			}
			// Exercise the two real elite triggers, not just the skill masks.
			if r.job != 90 {
				a = n.act
				earned, err := db.Train(a.cid, progress.Reward{XP: progress.Total(145) - progress.Total(tr.Level) - tr.XP})
				if err != nil || earned.Level != 145 {
					t.Fatal("elite level", earned, err)
				}
				a.setTraining(earned)
				a.hunt.Book4 = true
				for _, goal := range []struct {
					name string
					want byte
				}{{"破门兽", 31}, {"深海守卫", 63}} {
					found := false
					for i, m := range s.mobs {
						if m.Name != goal.name || !m.Elite {
							continue
						}
						a.mapKey, a.zoneKey = parentOf(m.Zone), m.Zone
						a.x, a.y = m.X, m.Y
						hit := s.strikeOne(a, night.B*1000, 0, false, uint32(i+1))
						if !hit.killed || !hit.elite {
							t.Fatal("cannot finish", m.Name)
						}
						a.recordBeast()
						side := n.payKill(hit)
						// Verify the proof transaction before an ordinary trail
						// update could mask a missing award in the database.
						want := int(goal.want) & 48
						if _, _, _, kit, err := db.Trail(a.cid); err != nil || kit&48 != want {
							t.Fatal("missing committed proof", goal.name, kit, want, err)
						}
						if m.Name == "深海守卫" {
							reward := false
							for _, drop := range side.drops {
								if drop.Tpl == 2000004 && drop.Owner == a.cid {
									reward = true
								}
							}
							if !reward {
								t.Fatal("missing boss reward")
							}
						}
						n.saveTrail()
						found = true
						break
					}
					if !found || learnedMask(a) != goal.want {
						t.Fatal("elite trigger", goal.name, learnedMask(a))
					}
				}
				a.advances |= 64 | 128 | 256
				n.saveTrail()
				n.act = &actor{cid: a.cid, job: a.job, sex: a.sex, level: a.level}
				n.loadTrail()
				if learnedMask(n.act) != 63 || n.act.checkpoint() != 10 {
					t.Fatal("lost tower progress or mastery")
				}
			}
			t.Logf("Lv10 %d kills, Lv20 %d kills, %d attacks", ten, twenty, attacks)
		})
	}
}

func TestStarterSpecialties(t *testing.T) {
	for _, row := range []struct{ job, sex, tpl, skill, bonus int }{
		{1, 2, 1043001, 102, -12}, {1, 1, 1011001, 101, 8}, {2, 1, 1031001, 201, 8},
		{4, 2, 1063001, 402, -12}, {3, 2, 1053001, 302, 8}, {5, 1, 1055001, 501, 8},
	} {
		p, ok := progress.OriginOf(row.job, row.sex)
		if !ok || p.Tpl != row.tpl || p.Skill != row.skill || p.Bonus != row.bonus {
			t.Fatalf("wrong profile %+v", p)
		}
		for _, level := range []int{1, 2, 200} {
			x, ok := progress.Naked(row.job, row.sex, level)
			if !ok || x[0]+x[1]+x[2]+x[3] != 40+5*(level-1) {
				t.Fatal(row, x)
			}
		}
		a := actor{job: row.job, sex: row.sex}
		base, _ := night.SkillOf(row.skill)
		got := a.empowered(base)
		if row.bonus < 0 && got.CD != (base.CD*88+50)/100 || row.bonus > 0 && got.Coeff != base.Coeff*108/100 {
			t.Fatal(row, got)
		}
	}
	if x, ok := progress.Naked(90, 2, 1); !ok || x != (progress.Axes{10, 10, 10, 10}) {
		t.Fatal("hero", x)
	}
}
