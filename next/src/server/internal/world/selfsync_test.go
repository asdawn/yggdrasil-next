// selfsync_test.go — 小喵机模拟器支撑：Low 档（tier=2）无本地预测，服务端回显自己的
// entity_sync，镜头才能跟随。High/Mid 有预测，回显会造成抖动，必须保持跳过自己。
package world

import "testing"

func (s *recSink) hasSync(eid uint32) bool {
	for _, id := range s.syncs {
		if id == eid {
			return true
		}
	}
	return false
}

func TestBroadcastSyncMirrorsSelfOnlyLowTier(t *testing.T) {
	m := testMap(t)
	low := &Entity{EID: 1, Kind: KindPlayer, X: 128, Y: 128, Dir: 2, HP: 100, MaxHP: 100}
	lowSink := &recSink{tier: 2}
	low.sink = lowSink
	high := &Entity{EID: 2, Kind: KindPlayer, X: 130, Y: 128, Dir: 2, HP: 100, MaxHP: 100}
	highSink := &recSink{tier: 0}
	high.sink = highSink
	m.entities[low.EID] = low
	m.entities[high.EID] = high
	m.order = []uint32{low.EID, high.EID}

	m.broadcastSync()

	if !lowSink.hasSync(low.EID) {
		t.Fatal("Low 档应收到自己的 entity_sync（无预测端靠它跟随镜头）")
	}
	if !lowSink.hasSync(high.EID) || !highSink.hasSync(low.EID) {
		t.Fatal("他人位移的 entity_sync 不应受影响")
	}
	if highSink.hasSync(high.EID) {
		t.Fatal("High 档不应收到自己的 entity_sync（本地预测会被权威回显拉抖）")
	}
}
