package gate

import (
	"testing"

	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

// Multiple committed rewards can be waiting on the same connection lock.
// A level delta says nothing about how many transactions advanced char_rev.
func TestPartyLevelRevision(t *testing.T) {
	for _, tc := range []struct {
		name   string
		levels []int
		own    bool
	}{
		{"single_large_award", []int{4}, false},
		{"two_pending_awards", []int{2, 4}, false},
		{"personal_hit_before_notices", []int{2, 4}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, players := mazeFixture(t)
			striker, mate := players[0], players[1]
			a := mate.act
			for _, player := range players {
				who, err := db.Person(player.act.cid)
				if err != nil {
					t.Fatal(err)
				}
				tr, err := db.Training(player.act.cid)
				if err != nil {
					t.Fatal(err)
				}
				player.act.level, player.act.training, player.act.charRev = who.Level, tr, who.CharRev
				updateLimits(player.act)
				player.act.hp, player.act.mp = player.act.maxHP, player.act.maxMP
			}
			want := a.charRev + int64(len(tc.levels))
			var waiting []killSide
			last := a.level
			for _, lv := range tc.levels {
				side := killSide{xp: xpShares{a.cid: progress.Total(lv) - progress.Total(last)}}
				if !striker.trainField(progress.Reward{Practice: true}, side.xp, nil) {
					t.Fatal("share rejected")
				}
				waiting = append(waiting, side)
				last = lv
			}
			if tc.own && !mate.trainField(progress.Reward{Practice: true}, nil, nil) {
				t.Fatal("own practice")
			}
			for i := len(waiting) - 1; i >= 0; i-- {
				s.refreshContributors(waiting[i])
			}
			seen := leapFrame(t, mate, wire.MsgSelf)
			rev, ok := qOf(seen, 9)
			stored, err := db.Person(a.cid)
			if err != nil || a.level != last || stored.CharRev != want || !ok || rev != want || a.charRev != want {
				t.Errorf("level %d, want revision %d, stored %d, actor %d, SELF.9 %d, error %v", a.level, want, stored.CharRev, a.charRev, rev, err)
			}
			mate.onStats(statRequest(a, 2, progress.Axes{1}))
			axes, err := db.Axes(a.cid)
			if err != nil || axes != [4]int{1} || a.invested != axes {
				t.Fatal("point after team XP", axes, a.invested, err)
			}
		})
	}
}
