package night

// Skill 描述各职业的单次施法和多段命中。
// Reach 是格的千分之一。Coeff 为 0 的招式只扣蓝和冷却，不打伤害。
// Wind 是前摇拍：接受按下 b 到生效 e=b+Wind（C03 §1 行语法「前/后/CD」的前段）。
// Rec 是后摇拍：主动作锁到 e+Rec，已生效后摇不因移动清除（C03 §1/§2）。
// Segs 是伤害段相对 e 的偏移拍，默认 @0；多段招每段独立结算（C03 §1）。
// Kind/R1/R2/Cap 是范围形状：Kind 0 点单体、1 圆（R1 半径）、2 线（R1 长、R2 半宽），
// Cap 是人数上限（C03 §1「形状/人数」列，1 格=1000）。扇与热共鸣不在这一行里。
type Skill struct {
	ID    int
	Job   int
	No    int
	Reach int
	CD    int
	MP    int
	Coeff int
	Wind  int
	Rec   int
	Segs  []int
	Kind  int
	R1    int
	R2    int
	Cap   int
}

// seg0 是单段 @0。调用方不得改动共享切片。
var seg0 = []int{0}

// C03 §3.2. Embers use the direct fireball's committed power. These
// secondary ticks neither train the skill nor lock the caster.
const (
	LeapStrike    = 103
	Fireball      = 201
	IceFall       = 204
	FrostNova     = 206
	EmberCoeff    = 1800
	EmberInterval = 20
	EmberCount    = 2
)

// IndependentGround identifies C03's committed meteor and arrow shower.
// Channelled skills can also lock a centre, but still occupy the caster.
func IndependentGround(skill int) bool { return skill == 203 || skill == 302 }

// LocksArea reports a target-centred area fixed at commit. Delayed strikes
// and subsequent volleys keep that centre even if the selected enemy moves.
func (s Skill) LocksArea() bool {
	switch s.ID {
	case 207, 202, 203, 204, 205, 302, 306, 402, 403, 405, 406, 504, 602, 603, 604, 605, 606:
		return true
	}
	return false
}

// TargetReach is the distance of a valid click. For an attack centred on
// the caster, the clicked enemy must also be within the damage radius.
func (s Skill) TargetReach() int {
	if (s.Kind == KindCircle || s.Kind == KindArc) && s.ID != 103 && !s.LocksArea() && s.R1 > 0 {
		return min(s.R1, s.Reach)
	}
	return s.Reach
}

// 伤害段相对生效拍计算。流星在 @20，箭雨在 @0,10,20，火球余焰独立结算。
// 技能表只初始化一次，避免每次查表和发送角色快照时重复构造技能及分段。
var fieldSkills = map[int]Skill{
	101:  {ID: 101, Job: 1, No: 1, Reach: 1750, CD: 18, MP: 300, Coeff: 13500, Wind: 4, Rec: 5, Segs: seg0},
	102:  {ID: 102, Job: 1, No: 2, Reach: 2000, CD: 42, MP: 410, Coeff: 14900, Wind: 6, Rec: 7, Segs: seg0, Kind: 1, R1: 2000, Cap: 6},
	103:  {ID: 103, Job: 1, No: 3, Reach: 4000, CD: 52, MP: 430, Coeff: 16500, Wind: 6, Rec: 6, Segs: seg0, Kind: 1, R1: 1500, Cap: 4},
	104:  {ID: 104, Job: 1, No: 4, Reach: 3000, CD: 140, MP: 700, Coeff: 12000, Wind: 3, Rec: 5, Segs: seg0, Kind: 1, R1: 3000, Cap: 6},
	105:  {ID: 105, Job: 1, No: 5, Reach: 3500, CD: 66, MP: 620, Coeff: 21000, Wind: 6, Rec: 6, Segs: seg0, Kind: 1, R1: 3200, Cap: 7},
	106:  {ID: 106, Job: 1, No: 6, Reach: 3000, CD: 100, MP: 900, Coeff: 16500, Wind: 7, Rec: 7, Segs: []int{0, 6}, Kind: 1, R1: 2900, Cap: 7},
	201:  {ID: 201, Job: 2, No: 1, Reach: 6000, CD: 20, MP: 380, Coeff: 13200, Wind: 5, Rec: 5, Segs: seg0},
	202:  {ID: 202, Job: 2, No: 2, Reach: 5000, CD: 45, MP: 500, Coeff: 18768, Wind: 4, Rec: 6, Segs: seg0, Kind: 1, R1: 1500, Cap: 4},
	203:  {ID: 203, Job: 2, No: 3, Reach: 6000, CD: 90, MP: 950, Coeff: 28560, Wind: 8, Rec: 6, Segs: []int{20}, Kind: 1, R1: 2000, Cap: 8},
	204:  {ID: 204, Job: 2, No: 4, Reach: 5000, CD: 68, MP: 700, Coeff: 19856, Wind: 7, Rec: 6, Segs: seg0, Kind: 1, R1: 2000, Cap: 6},
	205:  {ID: 205, Job: 2, No: 5, Reach: 6000, CD: 76, MP: 770, Coeff: 12300, Wind: 6, Rec: 6, Segs: []int{0, 8}, Kind: 1, R1: 2100, Cap: 7},
	206:  {ID: 206, Job: 2, No: 6, Reach: 4000, CD: 92, MP: 850, Coeff: 27300, Wind: 5, Rec: 6, Segs: seg0, Kind: 1, R1: 3500, Cap: 8},
	301:  {ID: 301, Job: 3, No: 1, Reach: 6000, CD: 18, MP: 340, Coeff: 12800, Wind: 4, Rec: 5, Segs: seg0, Kind: 2, R1: 6000, R2: 500, Cap: 4},
	302:  {ID: 302, Job: 3, No: 2, Reach: 6000, CD: 70, MP: 780, Coeff: 6800, Wind: 6, Rec: 6, Segs: []int{0, 10, 20}, Kind: 1, R1: 2000, Cap: 6},
	303:  {ID: 303, Job: 3, No: 3, Reach: 7000, CD: 38, MP: 500, Coeff: 14200, Wind: 4, Rec: 7, Segs: seg0},
	304:  {ID: 304, Job: 3, No: 4, Reach: 3000, CD: 90, MP: 550, Coeff: 13500, Wind: 1, Rec: 3, Segs: seg0},
	305:  {ID: 305, Job: 3, No: 5, Reach: 7000, CD: 52, MP: 530, Coeff: 18800, Wind: 6, Rec: 5, Segs: seg0, Kind: 2, R1: 7000, Cap: 5, R2: 650},
	306:  {ID: 306, Job: 3, No: 6, Reach: 6500, CD: 90, MP: 800, Coeff: 8600, Wind: 5, Rec: 6, Segs: []int{0, 5, 10}, Kind: 1, R1: 1900, Cap: 6},
	401:  {ID: 401, Job: 4, No: 1, Reach: 5000, CD: 20, MP: 360, Coeff: 13000, Wind: 5, Rec: 5, Segs: seg0},
	402:  {ID: 402, Job: 4, No: 2, Reach: 5000, CD: 48, MP: 540, Coeff: 16900, Wind: 5, Rec: 6, Segs: seg0, Kind: 1, R1: 1600, Cap: 5},
	403:  {ID: 403, Job: 4, No: 3, Reach: 5000, CD: 72, MP: 690, Coeff: 10400, Wind: 6, Rec: 6, Segs: []int{0, 6}, Kind: 1, R1: 2000, Cap: 6},
	404:  {ID: 404, Job: 4, No: 4, Reach: 4000, CD: 100, MP: 760, Coeff: 19000, Wind: 4, Rec: 6, Segs: seg0, Kind: 1, R1: 3000, Cap: 6},
	405:  {ID: 405, Job: 4, No: 5, Reach: 5000, CD: 65, MP: 700, Coeff: 21500, Wind: 6, Rec: 6, Segs: seg0, Kind: 1, R1: 2100, Cap: 6},
	406:  {ID: 406, Job: 4, No: 6, Reach: 5000, CD: 92, MP: 850, Coeff: 25000, Wind: 6, Rec: 7, Segs: seg0, Kind: 1, R1: 2300, Cap: 8},
	501:  {ID: 501, Job: 5, No: 1, Reach: 1750, CD: 16, MP: 300, Coeff: 12700, Wind: 3, Rec: 5, Segs: seg0},
	502:  {ID: 502, Job: 5, No: 2, Reach: 2200, CD: 45, MP: 440, Coeff: 14800, Wind: 4, Rec: 5, Segs: seg0, Kind: 1, R1: 2200, Cap: 6},
	503:  {ID: 503, Job: 5, No: 3, Reach: 4000, CD: 54, MP: 470, Coeff: 15600, Wind: 3, Rec: 6, Segs: seg0, Kind: 2, R1: 4000, Cap: 4, R2: 650},
	504:  {ID: 504, Job: 5, No: 4, Reach: 3000, CD: 65, MP: 600, Coeff: 9500, Wind: 4, Rec: 6, Segs: []int{0, 5}, Kind: 1, R1: 2000, Cap: 6},
	505:  {ID: 505, Job: 5, No: 5, Reach: 2200, CD: 62, MP: 590, Coeff: 19800, Wind: 4, Rec: 6, Segs: seg0, Kind: 1, R1: 2200, Cap: 6},
	506:  {ID: 506, Job: 5, No: 6, Reach: 3000, CD: 89, MP: 760, Coeff: 12200, Wind: 5, Rec: 6, Segs: []int{0, 5}, Kind: 1, R1: 2800, Cap: 7},
	601:  {ID: 601, Job: 6, No: 1, Reach: 5000, CD: 21, MP: 340, Coeff: 6800, Wind: 4, Rec: 5, Segs: []int{0, 5}},
	602:  {ID: 602, Job: 6, No: 2, Reach: 5200, CD: 46, MP: 520, Coeff: 17100, Wind: 4, Rec: 6, Segs: seg0, Kind: 1, R1: 1600, Cap: 5},
	603:  {ID: 603, Job: 6, No: 3, Reach: 4500, CD: 77, MP: 690, Coeff: 20800, Wind: 5, Rec: 5, Segs: seg0, Kind: 1, R1: 2200, Cap: 6},
	604:  {ID: 604, Job: 6, No: 4, Reach: 5000, CD: 65, MP: 620, Coeff: 18900, Wind: 5, Rec: 6, Segs: seg0, Kind: 1, R1: 2100, Cap: 6},
	605:  {ID: 605, Job: 6, No: 5, Reach: 5500, CD: 70, MP: 700, Coeff: 11500, Wind: 5, Rec: 6, Segs: []int{0, 7}, Kind: 1, R1: 2100, Cap: 7},
	606:  {ID: 606, Job: 6, No: 6, Reach: 5700, CD: 90, MP: 830, Coeff: 22700, Wind: 6, Rec: 7, Segs: seg0, Kind: 1, R1: 2400, Cap: 8},
	9001: {ID: 9001, Job: 90, No: 1, Reach: 1750, CD: 18, MP: 300, Coeff: 8500, Wind: 3, Rec: 6, Segs: []int{0, 4}},
	9002: {ID: 9002, Job: 90, No: 2, Reach: 3800, CD: 46, MP: 400, Coeff: 17500, Wind: 4, Rec: 6, Segs: seg0, Kind: 2, R1: 3800, Cap: 5, R2: 650},
	9003: {ID: 9003, Job: 90, No: 3, Reach: 2400, CD: 53, MP: 470, Coeff: 18400, Wind: 4, Rec: 6, Segs: seg0, Kind: 1, R1: 2300, Cap: 5},
	9004: {ID: 9004, Job: 90, No: 4, Reach: 2500, CD: 60, MP: 560, Coeff: 21000, Wind: 5, Rec: 6, Segs: seg0, Kind: KindArc, R1: 2500, Cap: 6},
	9005: {ID: 9005, Job: 90, No: 5, Reach: 2500, CD: 70, MP: 680, Coeff: 24300, Wind: 4, Rec: 6, Segs: seg0, Kind: 1, R1: 2500, Cap: 6},
	9006: {ID: 9006, Job: 90, No: 6, Reach: 3200, CD: 97, MP: 850, Coeff: 14900, Wind: 6, Rec: 7, Segs: []int{0, 6}, Kind: 1, R1: 3000, Cap: 7},
}

// SkillOf 返回该招的数值副本。Segs 引用共享分段表，只读。
func SkillOf(id int) (Skill, bool) {
	if id == 207 {
		return Skill{ID: 207, Job: 2, No: 1, Reach: 6000, CD: 76, MP: 600, Coeff: 16000, Wind: 5, Rec: 5, Segs: seg0, Kind: KindCircle, R1: 2300, Cap: 8}, true
	}
	if id == 9007 {
		return Skill{ID: 9007, Job: 90, No: 1, Reach: 3000, CD: 12, Coeff: 10000, Wind: 3, Rec: 6, Segs: seg0}, true
	}
	row, ok := fieldSkills[id]
	return row, ok
}

// SkillKnown 只放行已经学会的招。第一招默认会。
// 第二招要 10 级和站定或走动的第二本，第三招 20 级和路口本，第四招 30 级和西井本。
func SkillKnown(job, level int, book2, book3, book4 bool, id int) bool {
	if id == 9007 || id == 207 {
		return false
	}
	row, ok := SkillOf(id)
	if !ok || row.Job != job {
		return false
	}
	if job == 90 {
		return level >= [...]int{0, 1, 20, 30, 10, 80, 140}[row.No]
	}
	switch row.No {
	case 1:
		return true
	case 2:
		return level >= gate(row.No) && book2
	case 3:
		return level >= gate(row.No) && book3
	case 4:
		return level >= gate(row.No) && book4
	case 5:
		return level >= 80
	case 6:
		return level >= 140
	default:
		return false
	}
}

func (s Skill) Cost(maxMP int) int {
	if maxMP < 1 || s.MP < 1 {
		return 0
	}
	return (maxMP*s.MP + 9999) / 10000
}
