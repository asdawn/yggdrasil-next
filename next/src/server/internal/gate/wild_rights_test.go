package gate

import (
	"reliquia/server/internal/next/attire"
	"slices"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func throneFight(t *testing.T) (*NxServer, []*nxConn, int) {
	t.Helper()
	s, _, p := mazeFixture(t)
	for i := range s.mobs {
		m := &s.mobs[i]
		if !m.WorldBoss || m.Zone != "wasteland.throne" {
			continue
		}
		for _, n := range p {
			a := n.act
			a.level, a.hunt.Beasts = 190, 2
			a.x, a.y, a.mapKey, a.zoneKey = m.X, m.Y, parentOf(m.Zone), m.Zone
			n.noteLocked()
		}
		return s, p, i
	}
	t.Fatal("throne unavailable")
	return nil, nil, 0
}

func checkRights(t *testing.T, s *NxServer, it groundItem, cid int64, age int64, want byte) {
	t.Helper()
	n := &actor{scene: 1, cid: cid, mapKey: it.MapKey}
	pid := s.parties.partyOf(cid)
	now := it.Land + age
	f, err := wire.Parse(dropBody(n, &it, pid, now))
	if err != nil {
		t.Fatal(err)
	}
	row := wire.FieldMap(f)
	priority, ok := u8(row[15])
	until, _ := qOf(row, 16)
	bound := int64(ownerOnlyTicks)
	if age >= ownerOnlyTicks {
		bound = partyFreeTicks
	}
	if age >= partyFreeTicks {
		bound = groundLifeTick
	}
	if !ok || priority != want || it.available(cid, pid, now) != (want != 4) || until != (it.Land+bound)*1000/contract.TickHz {
		t.Errorf("cid %d owner %d age %d priority %d expected %d available %v boundary %d", cid, it.Owner, age, priority, want, it.available(cid, pid, now), until)
	}
}

func TestWildFirstHitAndPartySnapshot(t *testing.T) {
	s, p, index := throneFight(t)
	first, last := p[0].act, p[1].act
	m := &s.mobs[index]
	act := func(id int64, verb byte, peer int64) {
		t.Helper()
		if _, code := s.parties.act(id, "hunter", verb, peer); code != 0 {
			t.Fatal("party", id, verb, code)
		}
	}
	const early, late int64 = 300, 400
	act(first.cid, 1, 0)
	act(first.cid, 2, early)
	act(early, 3, 0)
	if h := s.resolveHit(first, m, index, m.HP/2+1); h.dmg == 0 || h.killed {
		t.Fatal("phase 1")
	}
	act(early, 5, 0)
	act(first.cid, 2, late)
	act(late, 3, 0)
	s.parties.disconnect(first.cid)
	// Neither who is currently connected nor the short XP window transfers
	// first claim on a still living public boss.
	delete(s.hitRoster, index)
	hit := s.resolveHit(last, m, index, m.HP)
	if !hit.killed {
		t.Fatal("phase 2")
	}
	side := p[1].payKill(hit)
	counted := map[int]int{}
	for _, it := range side.drops {
		if it.Tpl != 2000004 && it.Tpl != 2000011 {
			continue
		}
		counted[it.Tpl]++
		checkRights(t, s, it, first.cid, 0, 1)
		checkRights(t, s, it, last.cid, 99, 4)
		checkRights(t, s, it, early, 99, 4)
		checkRights(t, s, it, early, 100, 2)
		checkRights(t, s, it, late, 199, 4)
		checkRights(t, s, it, first.cid, 199, 1)
		checkRights(t, s, it, last.cid, 200, 3)
		if _, code := s.takeGround(it.ID, it.Rev, late, s.parties.partyOf(late), it.MapKey, it.X, it.Y, int(it.Land+199)); code != contract.CodeOwner {
			t.Fatal("late joiner", code)
		}
		if _, code := s.takeGround(it.ID, it.Rev, early, 0, it.MapKey, it.X, it.Y, int(it.Land+199)); code != 0 {
			t.Fatal("frozen member", code)
		}
		if _, code := s.takeGround(it.ID, it.Rev, last.cid, 0, it.MapKey, it.X, it.Y, int(it.Land+200)); code != contract.CodeMissing {
			t.Fatal("duplicate pickup", code)
		}
	}
	if counted[2000004] != 1 || counted[2000011] != 1 {
		t.Fatal("boss extras", counted)
	}
	for _, it := range s.ground {
		if it.Coin > 0 && it.Owner != last.cid {
			t.Fatal("private AQUA", it)
		}
	}
}

func TestWildPersonalStarterMilestones(t *testing.T) {
	s, p, i := throneFight(t)
	first, finisher := p[0].act, p[1].act
	m := &s.mobs[i]
	s.resolveHit(first, m, i, 1)
	finisher.hunt.Beasts = 1
	side := p[1].payKill(s.resolveHit(finisher, m, i, m.HP))
	personal := 0
	for _, it := range side.drops {
		if it.Tpl == nxstore.GemLife || it.Tpl == night.Gear(1, min(finisher.level+1, m.Level)) || it.Tpl == attire.Standard(finisher.job, finisher.sex, min(finisher.level, m.Level), 1) {
			if it.Owner != finisher.cid {
				t.Fatal("lost starter milestone", it)
			}
			personal++
		}
	}
	if personal != 3 {
		t.Fatal("expected starter weapon, chest and life gem", side.drops)
	}
}

func TestWildLifeAndDelayedHits(t *testing.T) {
	s, p, i := throneFight(t)
	m, opener, other := &s.mobs[i], p[0].act, p[1].act
	if h := s.resolveHit(other, m, i, 0); h.first != nil || s.firstHit[i] != nil {
		t.Fatal("a miss reserved loot")
	}
	opener.runes.luck = 31
	h := s.resolveHit(opener, m, i, 1)
	if h.first == nil || h.first.luck != fieldLuck(opener) {
		t.Fatal("opening luck", h.first)
	}
	opener.runes.luck = 0
	original := h.first
	pulse := ember{zone: m.Zone, life: m.Life(), target: uint32(i + 1), power: other.strikePower()}
	// Healing as part of the same fight does not restart the loot claim.
	m.HP = m.Max
	m.Chasing = true
	if h = s.resolveHit(other, m, i, 1); h.first != original || h.first.luck == fieldLuck(opener) {
		t.Fatal("lost original luck")
	}
	m.HP = 1
	if h = s.strikeEmber(other, pulse); !h.killed || h.first != original || s.firstHit[i] != nil {
		t.Fatal("late finisher", h)
	}
	m.Tick(100000, -100, -100, 0, true, nil)
	if m.HP != m.Max {
		t.Fatal("boss did not respawn", m.HP, m.Max)
	}
	if h = s.strikeEmber(other, pulse); h.dmg != 0 || s.firstHit[i] != nil {
		t.Fatal("old burn claimed new boss")
	}
	if h = s.resolveHit(other, m, i, 1); h.first.owner != other.cid {
		t.Fatal("respawn retained claim")
	}
	stale := h.first.life
	m.Chasing = true
	m.Disengage(nil)
	m.HP = m.Max
	if h = s.resolveHit(opener, m, i, m.HP); !h.killed || h.first.owner != opener.cid || h.first.life == stale || len(h.hits) > 1 {
		t.Fatal("old engagement crossed reset", h)
	}
}

func TestWildSoloGetsNoLateTeam(t *testing.T) {
	s, p, i := throneFight(t)
	a, b := p[0].act, p[1].act
	m := &s.mobs[i]
	s.resolveHit(a, m, i, 1)
	joinBossParty(t, s, a, b)
	hit := s.resolveHit(a, m, i, m.HP)
	side := p[0].payKill(hit)
	if len(side.drops) == 0 {
		t.Fatal("no loot")
	}
	for _, it := range side.drops {
		checkRights(t, s, it, a.cid, 0, 1)
		checkRights(t, s, it, b.cid, 100, 4)
		checkRights(t, s, it, b.cid, 199, 4)
		checkRights(t, s, it, b.cid, 200, 3)
	}
}

func TestWildRewardSource(t *testing.T) {
	s, p, i := throneFight(t)
	a, b := p[0].act, p[1].act
	a.job, a.level, a.sex = 3, 92, 2
	a.runes.luck = 280
	m := &s.mobs[i]
	original := s.resolveHit(a, m, i, 1).first
	saved := *a
	a.job, a.level, a.runes.luck = 1, 200, 0
	h := s.resolveHit(b, m, i, m.HP)
	if h.first != original || original.job != 3 || original.level != 92 {
		t.Fatal("not the original source")
	}
	// Compare normal equipment rolls to the original character, not the
	// current job, wallet or equipment of the last attacker.
	b.level = saved.level
	weapon := 0
	for tick := 0; tick < 200; tick++ {
		_, want := fieldRewards(&saved, m.Level, true, h.eid, tick)
		roll := fieldRoll{first: h.first}
		_, got := roll.rewards(b, m.Level, true, h.eid, tick)
		if len(got) != len(want) {
			t.Fatal("changed yield", tick, got, want)
		}
		for j, g := range got {
			if g != want[j] {
				t.Fatal("changed template or grade", tick, g, want[j])
			}
			if g.Tpl == night.Gear(2, 93) {
				weapon++
			}
		}
	}
	if weapon == 0 {
		t.Fatal("no opening class equipment sampled")
	}
}

func TestWildHeroFirstKillGetsPersonalSword(t *testing.T) {
	hero, hunter := heroFieldFixture(t)
	s, first, last := hero.s, hunter.act, hero.act
	first.hunt.Beasts = 14
	last.recordBeast()
	if last.level != 1 || last.hunt.Beasts != 1 || last.job != contract.HeroJob {
		t.Fatal("hero fixture")
	}
	// Find a non-plain roll while the fixture's world tick is held at zero.
	for i := range s.mobs {
		_, items := fieldRewards(first, 5, false, uint32(i+1), 0)
		if len(items) == 0 || items[0].Tpl != night.Gear(1, 5) || (items[0].Grade <= 1 && items[0].Plus == 0) {
			continue
		}
		want := items[0]
		m := &s.mobs[i]
		*m = leapMob(25, 32)
		m.Level = 5
		s.resolveHit(first, m, i, 1)
		hit := s.resolveHit(last, m, i, m.HP)
		if !hit.killed || hit.first == nil || hit.first.owner != first.cid {
			t.Fatal("bad claim", hit)
		}
		var weapons, gems int
		for _, it := range hero.payKill(hit).drops {
			switch it.Tpl {
			case night.Gear(1, 2):
				weapons++
				checkRights(t, s, it, last.cid, 0, 1)
				checkRights(t, s, it, first.cid, 0, 4)
				if it.Grade != 1 || it.Plus != 0 {
					t.Fatal("first weapon", it, want)
				}
			case nxstore.GemLife:
				gems++
				checkRights(t, s, it, last.cid, 0, 1)
			}
		}
		if weapons != 1 || gems != 1 {
			t.Fatal("drop count", weapons, gems)
		}
		return
	}
	t.Fatal("no non-plain weapon sampled")
}

func TestWildHeroFinisherSamples(t *testing.T) {
	weapon := func(items []night.Grant) night.Grant {
		for _, g := range items {
			if _, _, ok := weaponInfo(g.Tpl); ok {
				return g
			}
		}
		return night.Grant{}
	}
	hero := actor{job: contract.HeroJob, cid: 2, level: 1, sex: 2}
	hero.hunt.Beasts = 14 // ordinary kill outside the personal milestones
	for _, elite := range []bool{false, true} {
		var weapons, changed int
		for job := 1; job <= 5; job++ {
			first := actor{job: job, cid: 1, level: 10, sex: 1}
			first.hunt.Beasts = 14
			claim := &huntClaim{job: job, owner: first.cid, level: first.level, luck: fieldLuck(&first)}
			for tick := range 1000 {
				eid := uint32(job)
				_, want := fieldRewards(&first, 10, elite, eid, tick)
				_, got := (&fieldRoll{first: claim}).rewards(&hero, 10, elite, eid, tick)
				expected := weapon(want)
				if expected.Tpl != 0 {
					weapons++
				}
				if weapon(got) != expected {
					changed++
				}
			}
		}
		t.Logf("elite=%t rolls=5000 weapons=%d changed=%d", elite, weapons, changed)
		if changed > 0 || weapons == 0 {
			t.Error("weapon parity", elite, changed)
		}
	}
}

func TestWildStarterGearStillPlain(t *testing.T) {
	for job := 1; job <= 5; job++ {
		a := actor{job: job, cid: 2, level: 1, sex: 1}
		a.hunt.Beasts = 1
		for _, first := range []*huntClaim{nil, {job: 90, owner: 1, level: 1}, {job: 3, owner: 1, level: 10}} {
			for tick := range 100 {
				roll := fieldRoll{first: first}
				_, items := roll.rewards(&a, 5, true, 1, tick)
				gear := 0
				for i, g := range items {
					if g.Tpl >= 2000000 {
						continue
					}
					gear++
					if g.Grade != 1 || g.Plus != 0 || first != nil && !slices.Contains(roll.personal, i) {
						t.Fatal(job, tick, g, roll.personal)
					}
				}
				if gear != 2 {
					t.Fatal("expected starter weapon and armour", job, items)
				}
			}
		}
	}
}

func TestWildClaimLevelForMaterials(t *testing.T) {
	s, _, p := mazeFixture(t)
	first, last := p[0].act, p[1].act
	for i := range s.mobs {
		m := &s.mobs[i]
		if !m.Elite || m.Zone != "cave.gallery" {
			continue
		}
		for _, a := range []*actor{first, last} {
			a.mapKey, a.zoneKey, a.x, a.y = parentOf(m.Zone), m.Zone, m.X, m.Y
			a.hunt.Beasts = 14 // no personal milestone
		}
		for _, d := range []int{0, 25, 26, -24, -25} {
			first.level, last.level = m.Level+d, m.Level
			if d >= -24 && d <= 25 {
				last.level += 40
			}
			saved := *first
			s.resolveHit(first, m, i, 1)
			first.level = last.level // the opener changes level before the kill
			h := s.resolveHit(last, m, i, m.HP)
			if !h.killed || h.first == nil || h.first.level != saved.level {
				t.Fatal("missing claim", h)
			}
			var mismatches, scraps, gems, runes, powder int
			base, _ := night.KillGrants(true, m.Level, last.job, night.B, 0, 0, 0)
			for tick := 0; tick < 1000; tick++ {
				_, want := fieldRewards(&saved, m.Level, true, h.eid, tick)
				roll := fieldRoll{first: h.first}
				coin, items := roll.rewards(last, m.Level, true, h.eid, tick)
				if !slices.Equal(items, want) {
					mismatches++
				}
				expected := fieldCoin(base, last.level, m.Level)
				if len(items) > 0 {
					expected = 0
				}
				if coin != expected || len(roll.personal) != 0 {
					t.Fatal("changed coin or milestone", coin, roll.personal)
				}
				for _, g := range items {
					switch g.Tpl {
					case nxstore.RecipeScrap:
						scraps++
					case nxstore.GemLife, nxstore.GemSoul, nxstore.GemHarmony:
						gems++
					case 2000031, 2000032, 2000033, 2000034, 2000035, 2000036:
						runes++
					case nxstore.RunePowder:
						powder++
					}
				}
			}
			t.Logf("%s Lv%d opener=%d finisher=%d scraps=%d gems=%d runes=%d powder=%d differences=%d/1000", m.Name, m.Level, saved.level, last.level, scraps, gems, runes, powder, mismatches)
			if mismatches > 0 || (scraps > 0) != (d >= -24 && d <= 25) {
				t.Error("finisher changed the public loot")
			}
			m.Tick(100000, -100, -100, 0, true, nil)
		}
		return
	}
	t.Fatal("gallery elite missing")
}

func TestWildMixedLevelPersonalRewards(t *testing.T) {
	finisher := actor{job: 1, cid: 2, level: 10, sex: 1, zoneKey: "grassland.ravine"}
	first := &huntClaim{owner: 1, job: 1, level: 50}
	for _, tc := range []struct{ kill, want int }{
		{1, nxstore.GemLife}, {4, 2000033}, {6, 2100011}, {9, 2000034},
	} {
		finisher.hunt.Beasts = tc.kill
		for tick := range 100 {
			roll := fieldRoll{first: first}
			_, items := roll.rewards(&finisher, 10, true, 1, tick)
			var materials []int
			for i, it := range items {
				if it.Tpl < 2000000 {
					continue
				}
				if !slices.Contains(roll.personal, i) {
					t.Fatal("unearned random material", tc, it)
				}
				materials = append(materials, it.Tpl)
			}
			want := []int{tc.want}
			if tc.kill == 4 || tc.kill == 9 {
				want = append(want, nxstore.RunePowder)
			}
			if !slices.Equal(materials, want) {
				t.Fatal("finisher milestone", tc, materials)
			}
		}
	}
}

func TestWildHuntRewardsAndDuplicates(t *testing.T) {
	s, p, i := throneFight(t)
	a, b := p[0].act, p[1].act
	m := &s.mobs[i]
	first := s.resolveHit(a, m, i, 1).first
	for _, k := range []int{4, 6, 9, 10, 20, 80} {
		b.level = 10
		b.hunt.Beasts = k
		roll := fieldRoll{first: first}
		_, items := roll.rewards(b, 10, false, 1, 50)
		got := map[int]int{}
		for _, j := range roll.personal {
			got[items[j].Tpl]++
		}
		switch k {
		case 80:
			if got[attire.Standard(b.job, b.sex, 10, 0)] != 1 {
				t.Fatal("no personal replacement armour", got)
			}
		case 4, 9:
			if got[2000008] != 1 || got[2000033]+got[2000034] != 1 {
				t.Fatal("starter rune", k, got)
			}
		case 6:
			if got[2100011] != 1 {
				t.Fatal("small blue", got)
			}
		default:
			tpl := night.Gear(1, 10)
			if k%20 == 0 {
				tpl = night.Gear(21, 10)
			}
			if got[tpl] != 1 {
				t.Fatal("weapon", k, tpl, got)
			}
		}
	}
	// One random and one milestone potion can share the same template.
	// Only the second one belongs to the killer.
	b.hunt.Beasts = 6
	for tick := 0; tick < 1000; tick++ {
		roll := fieldRoll{first: first}
		_, items := roll.rewards(b, 10, false, 1, tick)
		if len(items) >= 2 && items[0].Tpl == 2100011 && items[1].Tpl == 2100011 {
			if len(roll.personal) != 1 || roll.personal[0] != 1 {
				t.Fatal("merged rights", items, roll.personal)
			}
			return
		}
	}
	t.Fatal("did not sample duplicate potion")
}

func TestWildListBoundaries(t *testing.T) {
	s, p, _ := throneFight(t)
	a, b := p[0].act, p[1].act
	joinBossParty(t, s, a, b)
	item := groundItem{MapKey: a.mapKey, X: a.x, Y: a.y, Tpl: 1001190, Grade: 5, Plus: 4}
	item.protect(s.claimAt(a, nil))
	s.parties.leave(b.cid)
	for i := 0; i < 12; i++ {
		s.spawnGround(item, 0)
	}
	setAge := func(age int64) {
		for i := range s.ground {
			s.ground[i].Land = -age
			s.ground[i].Until = groundLifeTick - age
		}
	}
	check := func(n *nxConn, want byte) {
		t.Helper()
		n.sendGroundLocked()
		if want == 0 {
			if len(n.out) != 0 {
				t.Fatal("unexpected ground list")
			}
			return
		}
		fs := leapFrame(t, n, wire.MsgGroundList)
		if size, ok := u8(fs[3]); !ok || size != 12 || len(fs) != 51 {
			t.Fatal("missing rows or optional fields", size, len(fs))
		}
		for i := byte(0); i < 12; i++ {
			pri, ok := u8(fs[16+i])
			grade, _ := u8(fs[32+i])
			plus, _ := u8(fs[48+i])
			if !ok || pri != want || grade != 5 || plus != 4 {
				t.Fatal("row", i, pri, want, grade, plus)
			}
		}
	}
	setAge(99)
	check(p[0], 1)
	check(p[1], 0)
	setAge(100)
	check(p[0], 0) // owner remains priority 1, so no duplicate
	check(p[1], 2)
	setAge(199)
	check(p[1], 0)
	setAge(200)
	check(p[0], 3)
	check(p[1], 3)
	setAge(groundLifeTick)
	p[1].sendGroundLocked()
	if n, ok := u8(leapFrame(t, p[1], wire.MsgGroundList)[3]); !ok || n != 0 {
		t.Fatal("expired list", n)
	}
}
