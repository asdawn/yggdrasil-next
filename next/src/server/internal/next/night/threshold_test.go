package night

import "testing"

func TestWellExactThresholds(t *testing.T) {
	for hp, want := range map[int]string{7001: "open", 7000: "drag", 3501: "drag", 3500: "echo", 3100: "echo", 0: "open"} {
		if got := Phase("open", hp, 10000); got != want {
			t.Errorf("%d %s", hp, got)
		}
	}
	if Phase("echo", 8200, 10000) != "echo" {
		t.Fatal("regression")
	}
}
