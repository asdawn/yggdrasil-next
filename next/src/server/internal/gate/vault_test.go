package gate

import "testing"

func TestVaultCounterRange(t *testing.T) {
	for _, town := range []string{"royalia", "arcana", "sylvan"} {
		a := &actor{mapKey: town, x: 67, y: 42, hp: 1}
		if !a.atVault() {
			t.Fatalf("counter unreachable at town boundary in %s", town)
		}
		a.y++
		if a.atVault() {
			t.Fatal("remote storage")
		}
		a.y, a.layer = 40, 1
		if a.atVault() {
			t.Fatal("another layer")
		}
		a.layer, a.hp = 0, 0
		if a.atVault() {
			t.Fatal("defeated")
		}
		a.hp, a.mapKey = 1, "grassland"
		if a.atVault() {
			t.Fatal("field")
		}
	}
}
