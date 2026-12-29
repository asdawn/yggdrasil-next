package night

import "testing"

func TestFocusMovementAndRelease(t *testing.T) {
	var f Focus
	row, ok := SkillOf(PiercingShot)
	if !ok || row.Kind != KindLine || f.Coeff(row.Coeff) != 18800 {
		t.Fatal("zero focus must remain usable")
	}
	for i := 1; i <= 79; i++ {
		f.Tick(i, false)
		want := min(3, i/20)
		if f.F != want || f.Coeff(row.Coeff) != 18800+1200*want {
			t.Fatal("unexpected coefficient", i, f)
		}
	}
	if f.Still != 0 {
		t.Fatal("no overflow at cap", f)
	}
	for i := 80; i < 89; i++ {
		f.Tick(i, true)
	}
	for i := 89; i < 108; i++ {
		f.Tick(i, false)
	}
	f.Tick(108, true)
	if f.F != 2 || f.Still != 0 || f.Walk != 0 {
		t.Fatal("short stops cannot reset movement loss", f)
	}
	f.Reset()
	for i := 109; i < 409; i++ {
		f.Tick(i, true)
	}
	if f != (Focus{}) {
		t.Fatal("no debt after emptying", f)
	}
}

func TestFocusBootInstance(t *testing.T) {
	var f Focus
	f.KeepBoot(27)
	for i := 1; i <= 60; i++ {
		f.Tick(i, false)
		f.KeepBoot(27)
	}
	if !f.Armed {
		t.Fatal("same boot lost guard", f)
	}
	f.KeepBoot(28)
	if f.Armed {
		t.Fatal("transfer to replacement", f)
	}
	for i := 61; i <= 90; i++ {
		f.Tick(i, i <= 70)
	}
	f.Tick(91, true)
	if f.Armed || f.GuardUntil != 111 {
		t.Fatal("arm on reaching three again", f)
	}
	f.KeepBoot(0)
	f.KeepBoot(28)
	if f.GuardUntil != 0 || f.Armed {
		t.Fatal("swap restored guard", f)
	}
	for i := 92; i <= 121; i++ {
		f.Tick(i, i <= 101)
	}
	f.Reset()
	if f.Armed || !f.Boot || f.F != 0 || f.GuardUntil != 0 {
		t.Fatal("release must clear stacks and guard", f)
	}
}
