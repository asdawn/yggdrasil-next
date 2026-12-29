package gate

import "testing"

func TestM1ZonesAndGates(t *testing.T) {
	if zoneAt("cave", 216, 32) != "cave.gallery" {
		t.Fatal("回廊应开放")
	}
	if zoneAt("cave", 8, 32) != "cave.well" || zoneAt("grassland", 392, 32) != "grassland.quarry" {
		t.Fatal("前四区")
	}
	if zoneAt("frostvalley", 8, 32) == "" {
		t.Fatal("雪山应开放")
	}
	to, ok := gateTo("royalia", 49, 55)
	if !ok || to.toMap != "grassland" || to.toX != 8 || to.toY != 32 {
		t.Fatalf("狮子门 %+v %v", to, ok)
	}
	to, ok = gateTo("grassland", 5, 32)
	if !ok || to.toMap != "royalia" || to.toX != 48 || to.toY != 52 {
		t.Fatalf("回城 %+v", to)
	}
	if _, ok := gateTo("royalia", 48, 28); ok {
		t.Fatal("出生点不是门")
	}
}
