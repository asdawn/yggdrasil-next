// Package progress 是 C01 的纯函数。不读连接、地图或存档。
package progress

// Axes 顺序是力、敏、体、灵。
type Axes [4]int

// Char 是等级和本级经验。Seen 记下已经结算过的击杀证明。
type Char struct {
	Level int
	XP    int
	Seen  map[string]bool
}

// Gain 是一次去重后的经验。同一 Proof 再来不前进。
type Gain struct {
	Proof string
	XP    int
}

// Result 是一次结算。Crossed 按升序列出新达到的等级。
type Result struct {
	Char      Char
	Crossed   []int
	Accepted  int
	Truncated int
}

var (
	need  [201]int
	total [201]int
)

func init() {
	for l := 1; l <= 199; l++ {
		need[l] = (100 + 10*l) * killCount(l)
		total[l+1] = total[l] + need[l]
	}
}

func killCount(l int) int {
	switch {
	case l <= 9:
		return 1 + (l-1)/3
	case l <= 34:
		return 4 + (l-10)/2
	case l <= 79:
		d := l - 35
		return 17 + d + d*d/40
	case l <= 139:
		d := l - 80
		return 110 + 3*d + d*d/20
	default:
		d := l - 140
		// Keep the Lv140 anchor. A gentler tail avoids a second full
		// hour of identical farming for each of the final levels.
		return 470 + 3*d + d*d/52
	}
}

// Need 是升到下一级所需。200 级为 0。
func Need(level int) int {
	if level < 1 || level > 200 {
		return 0
	}
	return need[level]
}

// Total 是到达该级时累计经验。1 级为 0。
func Total(level int) int {
	if level < 1 {
		return 0
	}
	if level > 200 {
		return total[200]
	}
	return total[level]
}

// Start 是阶 s 的起始等级，s 从 0 到 90。
func Start(rank int) int {
	if rank < 0 {
		return 1
	}
	if rank > 90 {
		rank = 90
	}
	return 1 + (199*rank)/90
}

// Rank 取 start 不超过等级的最大阶。
func Rank(level int) int {
	if level < 1 {
		return 0
	}
	best := 0
	for s := 1; s <= 90; s++ {
		if Start(s) <= level {
			best = s
		}
	}
	return best
}

// Budget 是到该级为止的自由点上限。每级 5，满级 995。
func Budget(level int) int {
	if level < 1 {
		return 0
	}
	if level > 200 {
		level = 200
	}
	return 5 * (level - 1)
}

// Advance 把经验加进人物。超过满级累计的部分记为截断，不进余额。
func Advance(before Char, gains []Gain) Result {
	cur := before
	cur.Seen = copySeen(before.Seen)
	var out Result
	level := cur.Level
	if level < 1 {
		level = 1
	}
	xp := cur.XP
	for _, g := range gains {
		if g.Proof != "" && cur.Seen[g.Proof] {
			continue
		}
		if g.Proof != "" {
			cur.Seen[g.Proof] = true
		}
		if g.XP <= 0 || level >= 200 {
			out.Truncated += max(g.XP, 0)
			continue
		}
		room := Total(200) - (Total(level) + xp)
		take := g.XP
		if take > room {
			out.Truncated += take - room
			take = room
		}
		out.Accepted += take
		x := Total(level) + xp + take
		newL := levelOf(x)
		for l := level + 1; l <= newL; l++ {
			out.Crossed = append(out.Crossed, l)
		}
		level = newL
		xp = x - Total(newL)
	}
	cur.Level = level
	cur.XP = xp
	out.Char = cur
	return out
}

func levelOf(x int) int {
	if x >= Total(200) {
		return 200
	}
	l := 1
	for n := 2; n <= 200; n++ {
		if Total(n) <= x {
			l = n
			continue
		}
		break
	}
	return l
}

func copySeen(in map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k, v := range in {
		out[k] = v
	}
	return out
}

// 男在前，女在后。每级自动点，四位依次是力敏体灵，和为 5。
var autoStep = [7][2]Axes{
	1: {{2, 1, 1, 1}, {2, 0, 2, 1}},
	2: {{1, 1, 1, 2}, {0, 2, 1, 2}},
	3: {{1, 2, 1, 1}, {0, 2, 2, 1}},
	4: {{0, 1, 2, 2}, {1, 1, 1, 2}},
	5: {{2, 2, 0, 1}, {1, 2, 1, 1}},
	6: {{0, 2, 1, 2}, {1, 1, 1, 2}},
}

var luck0 = [7][2]int{
	1: {9, 10},
	2: {10, 9},
	3: {10, 9},
	4: {11, 10},
	5: {9, 10},
	6: {10, 11},
}

// Origin holds level-one axes, a bound secondary item and the favoured skill.
// Bonus is a percent change to damage (positive) or cooldown (negative).
type Origin struct {
	Base                    Axes
	Tpl, Slot, Skill, Bonus int
}

var origins = [6][2]Origin{
	1: {{Axes{10, 10, 10, 10}, 1011001, 2, 101, 8}, // 圣骑士
		{Axes{12, 8, 13, 7}, 1043001, 5, 102, -12}}, // 剑士
	2: {{Axes{9, 8, 10, 13}, 1031001, 3, 201, 8}, // 星仪贤者
		{Axes{7, 11, 9, 13}, 1013001, 2, 202, -12}}, // 夜幕女巫
	3: {{Axes{11, 13, 9, 7}, 1012001, 2, 301, -12}, // 林径游侠
		{Axes{8, 13, 11, 8}, 1053001, 5, 302, 8}}, // 金叶猎手
	4: {{Axes{7, 9, 12, 12}, 1062001, 10, 401, 8}, // 曜阳神官
		{Axes{9, 9, 9, 13}, 1063001, 11, 402, -12}}, // 弦月神官
	5: {{Axes{12, 13, 7, 8}, 1055001, 7, 501, 8}, // 沙海隐刃
		{Axes{10, 13, 10, 7}, 1015001, 2, 502, -12}}, // 碧纱舞刃
}

func OriginOf(job, sex int) (Origin, bool) {
	if job < 1 || job >= len(origins) || sex < 1 || sex > 2 {
		return Origin{}, false
	}
	return origins[job][sex-1], true
}

// Naked 不含自由点和装备。历史职业沿用原底数。
func Naked(job, sex, level int) (Axes, bool) {
	growthJob := job
	if job == 90 { // 英灵沿用原剑系自动成长，独立保留四项 10 点的一级属性。
		growthJob = 1
	}
	step, ok := stepOf(growthJob, sex)
	if !ok || level < 1 || level > 200 {
		return Axes{}, false
	}
	out := Axes{10, 10, 10, 10}
	if profile, found := OriginOf(job, sex); found {
		out = profile.Base
	}
	for i := range out {
		out[i] += (level - 1) * step[i]
	}
	return out, true
}

// Luck 是裸幸运，不含装备和当地增益。
func Luck(job, sex, level int) (int, bool) {
	if _, ok := stepOf(job, sex); !ok || level < 1 || level > 200 {
		return 0, false
	}
	return luck0[job][sex-1] + (level-1)/2, true
}

func stepOf(job, sex int) (Axes, bool) {
	if job < 1 || job > 6 || (sex != 1 && sex != 2) {
		return Axes{}, false
	}
	return autoStep[job][sex-1], true
}

// Effective 在历史投入超过本级预算时按比例压缩。余点按余数、再按力敏体灵。
func Effective(invested Axes, level int) (effective, pending Axes, free int) {
	budget := Budget(level)
	p := invested[0] + invested[1] + invested[2] + invested[3]
	if p < 0 {
		p = 0
	}
	earned := budget
	if p <= budget {
		return invested, Axes{}, budget - p
	}
	var q Axes
	var r [4]int
	sumQ := 0
	for i := 0; i < 4; i++ {
		q[i] = invested[i] * budget / p
		r[i] = invested[i] * budget % p
		sumQ += q[i]
	}
	left := budget - sumQ
	order := []int{0, 1, 2, 3}
	for a := 0; a < 4; a++ {
		for b := a + 1; b < 4; b++ {
			if r[order[b]] > r[order[a]] || (r[order[b]] == r[order[a]] && order[b] < order[a]) {
				order[a], order[b] = order[b], order[a]
			}
		}
	}
	for n := 0; n < left; n++ {
		q[order[n]]++
	}
	for i := 0; i < 4; i++ {
		effective[i] = q[i]
		pending[i] = invested[i] - q[i]
	}
	_ = earned
	return effective, pending, 0
}

// Allocate 把历史投入改成目标值。目标不能低于已投，增量不能超过可投，无变化拒绝。
func Allocate(invested Axes, level int, target Axes) (Axes, bool) {
	_, _, free := Effective(invested, level)
	delta := 0
	for i := 0; i < 4; i++ {
		if target[i] < invested[i] {
			return invested, false
		}
		delta += target[i] - invested[i]
	}
	if delta == 0 || delta > free {
		return invested, false
	}
	return target, true
}

// CanReassign moves historical points only. Effective values can be lower
// after a level loss, and unused points still require a normal allocation.
func CanReassign(before, target Axes) bool {
	old, next := 0, 0
	for i := range before {
		if before[i] < 0 || target[i] < 0 || before[i] > Budget(200) || target[i] > Budget(200) {
			return false
		}
		old += before[i]
		next += target[i]
	}
	return old <= Budget(200) && old == next && before != target
}

var masteryAt = map[string][6]int{
	"job":   {0, 50, 250, 1000, 4000, 12000},
	"skill": {0, 10, 50, 200, 600, 1500},
	"gear":  {0, 25, 100, 400, 1200, 3000},
}

var masteryGate = [6]int{1, 10, 35, 80, 140, 180}

// MasteryTier 是数值档和等级门里较低的那一档。
func MasteryTier(kind string, value, level int) int {
	cuts, ok := masteryAt[kind]
	if !ok {
		return 0
	}
	byValue := 0
	for i := 1; i < 6; i++ {
		if value >= cuts[i] {
			byValue = i
		}
	}
	byLevel := 0
	for i := 1; i < 6; i++ {
		if level >= masteryGate[i] {
			byLevel = i
		}
	}
	if byValue < byLevel {
		return byValue
	}
	return byLevel
}

// Attack 是面板攻击。eq 已含白主手。
func Attack(main, eq int) int { return 14 + (6*main)/5 + eq }

// MaxHP 是面板生命。
func MaxHP(level, vit, eq int) int { return 184 + 36*level + 2*vit + eq }

// MaxMP 是面板法力。
func MaxMP(level, spi, eq int) int { return 92 + 6*level + spi + eq }

// Armor 是面板护甲。
func Armor(vit, eq int) int { return vit/2 + eq }
