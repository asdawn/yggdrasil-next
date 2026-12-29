package progress

import "testing"

func TestRestoration(t *testing.T) {
	start := Training{Level: 1}
	kill := Reward{Practice: true, SkillNo: 1, XP: FieldXP(1, 1, false)}
	regular, hero := start.Earn(kill, false), start.Earn(kill, true)
	if regular.Level != 2 || regular.XP != 0 || regular.Job != 1 || regular.Gear != 1 || regular.Skills[0] != 1 {
		t.Fatalf("ordinary %+v", regular)
	}
	if hero.Level != 2 || hero.XP != 110 || hero.Job != 2 || hero.Gear != 2 || hero.Skills[0] != 2 || Budget(hero.Level) != 5 {
		t.Fatalf("hero %+v", hero)
	}
	hero = hero.Earn(Reward{XP: 5, Practice: true}, true)
	if hero.Level != 3 || hero.XP != 0 || Rank(hero.Level) != 1 || hero.Job != 4 || hero.Gear != 4 || hero.Skills[0] != 2 {
		t.Fatalf("basic %+v", hero)
	}
	end := Training{Level: 199, XP: Need(199) - 1, Job: 11999, Gear: 2999, Skills: [6]int{1499}}
	full := end.Earn(kill, true)
	if full.Level != 200 || full.XP != 0 || full.Job != 12000 || full.Gear != 3000 || full.Skills[0] != 1500 || full.Earn(kill, true) != full {
		t.Fatalf("cap %+v", full)
	}
	if FieldXP(1, 1, true) != 440 || FieldXP(1, 26, false) != 0 || FieldXP(27, 1, true) != 0 || FieldXP(12, 1, false) != 55 {
		t.Fatal("field rates")
	}
}

func TestLateFieldExperience(t *testing.T) {
	for _, tc := range []struct{ player, mob, rate int }{
		{138, 147, 80}, {139, 145, 80}, {145, 139, 80}, {140, 146, 96}, {146, 140, 96},
		{178, 172, 96}, {179, 172, 92}, {180, 172, 88}, {181, 172, 84}, {182, 172, 80},
		{177, 187, 50}, {178, 187, 84}, {179, 187, 88}, {180, 187, 92}, {181, 187, 96}, {182, 187, 100},
		{190, 200, 50}, {191, 200, 84}, {200, 191, 84}, {200, 190, 80}, {200, 189, 50},
		{175, 200, 0}, {174, 200, 0}, {200, 175, 20}, {200, 174, 0},
	} {
		for _, elite := range []bool{false, true} {
			raw := 100 + 10*tc.mob
			if elite {
				raw *= 4
			}
			if got, want := FieldXP(tc.player, tc.mob, elite), raw*tc.rate/100; got != want {
				t.Errorf("player=%d mob=%d elite=%v got %d want %d", tc.player, tc.mob, elite, got, want)
			}
		}
	}
}

func TestLateFieldAdvance(t *testing.T) {
	kill := Reward{XP: FieldXP(180, 187, false), Practice: true, SkillNo: 2}
	start := Training{Level: 180, XP: Need(180) - 2*kill.XP + 1}
	ordinary, hero := start.Earn(kill, false), start.Earn(kill, true)
	if ordinary.Level != 180 || ordinary.XP != start.XP+kill.XP || hero.Level != 181 || hero.XP != 1 || hero.Gear != 2 || hero.Job != 2 || hero.Skills[1] != 2 {
		t.Fatalf("ordinary %+v hero %+v", ordinary, hero)
	}
	var carry Tenths
	x := Training{Level: 180}
	for range 10 {
		x = x.EarnJobless(kill, &carry)
	}
	if x.XP != kill.XP || x.Gear != 1 || x.Job != 1 || x.Skills[1] != 1 || carry != (Tenths{}) {
		t.Fatalf("jobless %+v carry %+v", x, carry)
	}
}
