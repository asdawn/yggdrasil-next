package progress

// Training 保存本级经验和原始熟练值。Skills 按本职招式编号 1…6 存，
// 不随快捷栏调序。PC 当前每职一个主手门类。
type Training struct {
	Level, XP int
	Job, Gear int
	Skills    [6]int
	Noa       byte
}

const (
	NoaBlessed byte = 1
	Jobless    byte = 2
)

// Tenths carries independent partial rewards across battles and reconnects.
type Tenths struct {
	XP, Hits, Gear int
	Skills         [6]int
}

func (t Training) EarnJobless(r Reward, carry *Tenths) Training {
	xp := carry.XP + max(0, r.XP)
	carry.XP = xp % 10
	if r.Practice {
		practice := func(part, value *int, kind string) {
			*part = (*part + 1) % 10
			if *part == 0 {
				*value = min(masteryAt[kind][5], *value+1)
			}
		}
		practice(&carry.Hits, &t.Job, "job")
		if !r.Unarmed {
			practice(&carry.Gear, &t.Gear, "gear")
		}
		if i := r.SkillNo - 1; i >= 0 && i < len(t.Skills) {
			practice(&carry.Skills[i], &t.Skills[i], "skill")
		}
	}
	return t.Earn(Reward{XP: xp / 10}, false)
}

// Reward 只收服务器核定的个人份额。命中多段只在第一段有效命中时练习，
// 每个实际击杀的经验仍然分别计入。普攻 SkillNo=0。
type Reward struct {
	XP       int
	Practice bool
	SkillNo  int
	Unarmed  bool // 出手时主手为空或已损坏，只影响主手熟练度。
}

func (t Training) Earn(r Reward, hero bool) Training {
	rate := 1
	if hero {
		rate = 2
	}
	if r.Practice {
		t.Job = min(masteryAt["job"][5], t.Job+rate)
		if !r.Unarmed {
			t.Gear = min(masteryAt["gear"][5], t.Gear+rate)
		}
		if i := r.SkillNo - 1; i >= 0 && i < len(t.Skills) {
			t.Skills[i] = min(masteryAt["skill"][5], t.Skills[i]+rate)
		}
	}
	if r.XP > 0 {
		out := Advance(Char{Level: t.Level, XP: t.XP}, []Gain{{XP: r.XP * rate}})
		t.Level, t.XP = out.Char.Level, out.Char.XP
	}
	return t
}

// FieldXP 按 C01 与 S01 在个人恢复倍率前结算。
func FieldXP(level, mob int, elite bool) int {
	base := 100 + 10*mob
	if elite {
		base *= 4
	}
	switch d := level - mob; {
	case level >= 5 && level <= 34 && d >= -3 && d <= 3:
		// 鼓励前往同级区域。先结算个人基础值，再应用英灵恢复倍率。
		return base * 5 / 4
	case d < -24 || d > 25:
		return 0
	case d < -14 || d > 15:
		return base / 5
	case d < -9 || d > 10:
		return base / 2
	case level >= 140 && mob >= 140 && (d < -5 || d > 5):
		// 塔尔塔罗斯相邻猎区的主力怪可差 15 级。双方都到 140
		// 级后，超出同级带每级少 4%，原有越级和灰名边界照旧。
		beyond := max(d, -d) - 5
		return base * (100 - 4*beyond) / 100
	case d < -5 || d > 5:
		return base * 4 / 5
	default:
		return base
	}
}
