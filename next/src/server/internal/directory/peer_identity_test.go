package directory

import "testing"

func TestPeerIdentityAcrossSerialRange(t *testing.T) {
	d := New(nil)
	d.live[1] = &presence{CID: 1<<48 | 2, Conn: 1, Scene: 1, MapKey: "grassland", Sex: 1}
	d.live[2] = &presence{CID: 1<<48 | 258, Conn: 2, Scene: 2, MapKey: "grassland", Sex: 2}
	peers := d.Seen(0)
	if len(peers) != 2 || peers[0].EID == peers[1].EID {
		t.Fatal("aliased serials", peers)
	}
	for _, p := range peers {
		if p.EID < 1<<30 || p.EID >= 1<<31 {
			t.Fatal("outside public range", p)
		}
	}
	d.live[2].Conn = 0 // still reserved for a reconnect
	for _, at := range []uint32{0, 1 << 30, 1 << 31, 3 << 30, ^uint32(0)} {
		d.scene = at
		d.advanceSceneLocked()
		if d.scene == 0 || PeerEID(d.scene) != PeerEID(3) {
			t.Fatal("allocated held ID", at, d.scene)
		}
	}
}
