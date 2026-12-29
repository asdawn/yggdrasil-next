package gate

import (
	"testing"

	"reliquia/server/internal/wire"
)

func TestTowerViewChanges(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	a.mapKey = "tower"
	a.changeFloor(1)
	var previous uint32
	check := func(stage string, want int) {
		t.Helper()
		prior := len(n.out)
		for tick := 0; tick < 200; tick++ {
			n.sendMobViewLocked()
			if tick == 0 && len(n.out) == prior {
				t.Fatalf("%s delayed a visible change", stage)
			}
		}
		frames, bytes := 0, 0
		for len(n.out) > 0 {
			raw := <-n.out
			f, _, err := wire.Decode(raw)
			if err != nil {
				t.Fatal(err)
			}
			if f.ID != wire.MsgMobView {
				continue
			}
			frames++
			bytes += len(raw)
			fs, err := wire.Parse(f.Body)
			if err != nil {
				t.Fatal(err)
			}
			fields := wire.FieldMap(fs)
			revision, ok := wire.U32(fields[2])
			zone, _ := wire.Str(fields[3])
			count, valid := u8(fields[4])
			if !ok || revision <= previous || !valid || zone != a.zoneKey || int(count) != want {
				t.Fatalf("%s stale frame zone=%s rev=%d count=%d", stage, zone, revision, count)
			}
			previous = revision
		}
		t.Logf("%s frames=%d bytes=%d", stage, frames, bytes)
		if frames != 1 {
			t.Errorf("%s expected a single fresh view in ten seconds, got %d", stage, frames)
		}
	}
	check("empty", 0)
	r := a.climb
	r.ready = true
	r.wave()
	check("wave", 3)
	m := &r.mobs[0]
	m.Acc++
	m.Next++
	n.sendMobViewLocked()
	if len(n.out) > 0 {
		t.Fatal("invisible monster state invalidated view")
	}
	m.X++
	check("move", 3)
	m.HP--
	check("wound", 3)
	m.Wind = 16
	check("wind", 3)
	m.AimX++
	check("aim", 3)
	m.After++
	check("after", 3)
	m.ObstacleHits++
	check("obstacle", 3)
	m.HP = 0
	check("loss", 2)
	for i := range r.mobs {
		r.mobs[i].HP = 0
	}
	check("cleared", 0)
	var req wire.Builder
	req.Q(2, 0)
	req.Q(4, a.cid)
	req.U8(6, 0)
	body, err := req.Bytes()
	if err != nil || !n.selectPlayer(body) {
		t.Fatal("reselect", err)
	}
	check("reselection", 0)
	a.changeFloor(2)
	check("new floor", 0)
}
