package gate

import (
	"maps"
	"testing"

	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/sim"
)

func TestCooperationShares(t *testing.T) {
	for _, tc := range []struct {
		name    string
		jobs    []int
		parties map[int64]int64
		killer  int
		peers   xpShares
	}{
		{"solo", []int{1}, map[int64]int64{1: 0}, 1000, nil},
		{"same job", []int{1, 1}, map[int64]int64{1: 0, 2: 0}, 800, xpShares{2: 410}},
		{"mixed jobs", []int{1, 2}, map[int64]int64{1: 0, 2: 0}, 800, xpShares{2: 664}},
		{"one party", []int{1, 2}, map[int64]int64{1: 10, 2: 10, 3: 10, 4: 0}, 800, xpShares{2: 332, 3: 332}},
		{"other map excluded", []int{1, 2, 3}, map[int64]int64{1: 0, 2: 0}, 800, xpShares{2: 664}},
		// 4 attackers and 2 jobs give floor(1000*1.1^6)=1771.
		// The killer's party, a second team and one solo share 971.
		{"two teams and solo", []int{1, 1, 2, 2}, map[int64]int64{1: 10, 2: 20, 3: 20, 4: 0, 5: 10, 6: 20, 7: 30}, 800, xpShares{2: 108, 3: 108, 4: 324, 5: 324, 6: 107}},
		{"three jobs", []int{1, 2, 3}, map[int64]int64{1: 0, 2: 0, 3: 0}, 800, xpShares{2: 485, 3: 486}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits := attackers{}
			for i, job := range tc.jobs {
				hits[int64(i+1)] = contribution{job: job}
			}
			var peers xpShares
			last := splitXP(1000, 1, hits, tc.parties, &peers)
			if last != tc.killer || !maps.Equal(peers, tc.peers) {
				t.Fatalf("last=%d shares=%v", last, peers)
			}
		})
	}
	var shares xpShares
	if got := splitXP(137, 1, attackers{1: {job: 1}, 2: {job: 1}}, map[int64]int64{1: 0, 2: 0}, &shares); got != 110 || shares[2] != 55 {
		t.Fatal(got, shares)
	}
}

func TestCooperationRecipients(t *testing.T) {
	n, member, outsider := clericParty(t)
	s, a := n.s, n.act
	b, c := member.act, outsider.act
	n.noteLocked()
	hit := landHit{level: a.level, hits: attackers{a.cid: {job: a.job}, c.cid: {job: c.job}}}
	// A helper outside the party and a non-attacking teammate on the same
	// map both receive XP. Another floor, road or held seat cannot receive it.
	check := func(eligible ...int64) {
		t.Helper()
		var got, want xpShares
		last := s.killXP(a, hit, &got)
		ids := map[int64]int64{a.cid: s.parties.partyOf(a.cid)}
		for _, id := range eligible {
			ids[id] = s.parties.partyOf(id)
		}
		expected := splitXP(progress.FieldXP(a.level, hit.level, false), a.cid, hit.hits, ids, &want)
		if last != expected || !maps.Equal(got, want) {
			t.Fatal("recipient mismatch", last, got, expected, want)
		}
	}
	check(b.cid, c.cid)
	member.roadID = 1
	member.noteLocked()
	check(c.cid)
	member.roadID = 0
	member.noteLocked()
	c.mapKey = "cave"
	outsider.noteLocked()
	check(b.cid)
	c.mapKey = a.mapKey
	outsider.noteLocked()
	// Large hit ledgers take the population-dependent saturation path.
	for i := int64(10000); i < 10200; i++ {
		hit.hits[i] = contribution{job: 4}
	}
	check(b.cid, c.cid)
	s.dir.DropConn(member.conn)
	check(c.cid)
}

func TestCooperationWindow(t *testing.T) {
	s := &NxServer{}
	a, b, c := &actor{cid: 7, job: 1}, &actor{cid: 8, job: 2}, &actor{cid: 9, job: 3}
	s.recordHit(1, a, 48, false)
	s.recordHit(1, b, 59, false)
	s.recordHit(1, a, 60, false)
	s.recordHit(2, b, 100, false)
	h := s.recordHit(1, c, 100, true)
	if len(h) != 2 || h[7].tick != 60 || h[9].job != 3 || len(s.hitRoster[2]) != 1 || s.hitRoster[1] != nil {
		t.Fatal(h, s.hitRoster)
	}
	if h := s.recordHit(1, c, 101, true); len(h) > 1 {
		t.Fatal("prior spawn leaked", h)
	}
	c.climb = &towerRun{}
	s.recordHit(2, c, 102, false)
	if len(s.hitRoster[2]) != 1 {
		t.Fatal("private tower hit polluted public spawn")
	}
}

func TestCooperationAreaKill(t *testing.T) {
	s := &NxServer{cap: new(sim.Capital)}
	s.mobs = []night.MobActor{night.Encounter("grassland.farm", "狱卒", 'M', 3, 0, false, 21, 22)}
	a := &actor{cid: 7, job: 1, sex: 1, level: 1, mapKey: "grassland", zoneKey: "grassland.farm", x: 21, y: 22}
	if h := s.strikeOne(a, night.B, 0, false, 1); h.killed || h.dmg <= 0 {
		t.Fatal(h)
	}
	a.cid, a.job, a.weaponBonus = 8, 2, 1000
	hits := s.strikeSet(a, night.B, 5000, night.Shape{Kind: night.KindCircle, R1: 2000, Cap: 5}, 0)
	if len(hits) != 1 || !hits[0].killed || len(hits[0].hits) != 2 || len(s.hitRoster) > 0 {
		t.Fatal(hits)
	}
}
