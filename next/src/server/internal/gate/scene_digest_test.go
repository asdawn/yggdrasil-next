package gate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

func TestSceneTerrainDigest(t *testing.T) {
	p := atlasPack(t)
	s := &NxServer{pack: p, mazes: make(map[int64]*mazeEvent)}
	n := &nxConn{s: s, offered: contract.SupportedCaps}
	check := func(a *actor, raw []byte, mask string) {
		t.Helper()
		n.act = a
		fields, err := wire.Parse(sceneBody(n, a, 0))
		if err != nil {
			t.Fatal(err)
		}
		m := wire.FieldMap(fields)
		sum := sha256.Sum256(raw)
		got, _ := wire.Str(m[19])
		if want := hex.EncodeToString(sum[:]); got != want {
			t.Fatalf("%s SCENE.19=%s, want %s", a.mapKey, got, want)
		}
		if got, _ := wire.Str(m[38]); got != mask {
			t.Fatal("unexpected mask", a.mapKey, got)
		}
	}
	for _, item := range p.Atlas {
		path := "terrain/" + item.Key + ".terrain"
		raw := p.FileBytes[path]
		sum := sha256.Sum256(raw)
		if len(raw) == 0 || p.TerrainSHA[path] != hex.EncodeToString(sum[:]) {
			t.Fatal("missing or wrong verified terrain digest", path)
		}
		check(&actor{mapKey: item.Key}, raw, "")
	}

	// Each floor uses its prefab mask. Noa's key also matches mazeKey,
	// but its mask must never be replaced by the one for prefab zero.
	for i, prefab := range p.Mazes {
		e := &mazeEvent{MazeEvent: nxstore.MazeEvent{ID: int64(i + 1), Plan: fmt.Sprint(i)}}
		s.mazes[e.ID] = e
		a := &actor{mapKey: e.key(1), maze: mazeVisit{ID: e.ID, Floor: 1}}
		check(a, []byte(prefab.Mask), prefab.Mask)
	}
	check(&actor{mapKey: noaMap, maze: mazeVisit{ID: noaVisit}}, []byte(p.Temple.Mask), p.Temple.Mask)

	// A second pack without precomputed metadata must not see the first
	// pack's cached digest. Exercise the raw fallback and default map.
	other := *p
	other.TerrainSHA = nil
	raw := []byte("different test terrain")
	other.FileBytes = map[string][]byte{"terrain/royalia.terrain": raw}
	s.pack = &other
	check(&actor{}, raw, "")
	check(&actor{mapKey: "unknown"}, nil, "")
}
