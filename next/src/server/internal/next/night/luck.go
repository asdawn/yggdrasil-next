package night

import "math/big"

// 首夜掉落的纯函数权重表。阈值逐项抄开发指导详设 I01 §4.1/§5 与 M1_掉落表：
// 通权重（装备行 300/精英 3000、药行 1200/800/8000）、装备行命中后的最终品质
// 分布（H/E 两行）、幸运的指数强递减曲线 FinalBP。全部纯函数、确定性：
// 掷值由调用方给（Basis 域掷，后续换 rules.Roll），不用墙钟随机。
// RollGear 保留六色接口，实物使用 RollGrade 区分青卓与青套。

// 品质序号照 I01 §1.2：1白/2绿/3蓝/4金/5青/6琥珀。
// 旧接口合并两种青色品质。
const (
	QWhite = 1
	QGreen = 2
	QBlue  = 3
	QGold  = 4
	QCyan  = 5
	QAmber = 6
)

// GearRowBP 是装备行的通权重（bp）：普通 hunt 300，精英 3000，其余空
// （M1_掉落表「物品」表；I01 §4.2 所有 hunt 300:H通、所有 elite 3000:E通）。
func GearRowBP(elite bool) int {
	if elite {
		return 3000
	}
	return 300
}

// PotRowBP 是普通怪药的互斥权重（bp）：1200 生命、800 法力、8000 空；
// 精英不掷此行（M1_掉落表；I01 §4.2 {1200:生命药,800:法力药,8000:空}）。
var PotRowBP = [3]int{1200, 800, 8000}

// QualityRowBP 是装备行命中后的最终品质分布（bp），按传、卓、套、金、蓝、绿、白
// 排列，逐项抄 I01 §4.1 的 H（普通）/E（精英）行。这是装备行命中后的最终分布，
// 不能把列当连乘条件概率。
func QualityRowBP(elite bool) [7]int {
	if elite {
		return [7]int{0, 150, 100, 600, 1700, 2200, 5250}
	}
	return [7]int{0, 0, 0, 100, 1000, 2000, 6900}
}

// LuckCurve 是 I01 §5 的指数强递减：curve(C,d,x)=(C×(d^x−(d−1)^x))//d^x。
// 大整数精确向下取整，不用浮点 exp。x 夹到 [0,1000]，越域输入不放行。
func LuckCurve(c, d, x int) int {
	if x <= 0 {
		return 0
	}
	if x > 1000 {
		x = 1000
	}
	dx := new(big.Int).Exp(big.NewInt(int64(d)), big.NewInt(int64(x)), nil)
	dmx := new(big.Int).Exp(big.NewInt(int64(d-1)), big.NewInt(int64(x)), nil)
	num := new(big.Int).Sub(dx, dmx)
	num.Mul(num, big.NewInt(int64(c)))
	num.Quo(num, dx)
	return int(num.Int64())
}

// LuckQ 是 I01 §5 的品质幸运 Q=curve(3000,200,x)。
// 表例：x=0/100/500/1000 依次给 0/1182/2755/2980。
func LuckQ(luck int) int { return LuckCurve(3000, 200, luck) }

// FinalBP 对一行品质分布做幸运调整（I01 §5）：对传、卓、套、金、蓝、绿各算
// a[i]=b[i]+b[i]*Q//10000，白为余量。品质只从白转移；Q≤3000 保证相对顶
// 10000a≤13000b；零仍零。
func FinalBP(b [7]int, luck int) [7]int {
	q := LuckQ(luck)
	var a [7]int
	sum := 0
	for i := 0; i < 6; i++ {
		a[i] = b[i] + b[i]*q/10000
		sum += a[i]
	}
	a[6] = 10000 - sum
	return a
}

// RollGear 先按装备行通权重判命中（gearRoll < 300，精英 < 3000），命中再按
// FinalBP(QualityRowBP,luck) 以传→卓→套→金→蓝→绿→白取首个累计值大于 qualRoll
// 的桶（I01 §1 互斥桶口径）。两枚掷值均在 0..9999，由调用方 Basis 域掷给出；
// 同一输入重复得到同一结果。返回 I01 §1.2 品质序号；未命中 ok=false。
func RollGear(gearRoll, qualRoll int, elite bool, luck int) (quality int, ok bool) {
	grade, ok := RollGrade(gearRoll, qualRoll, elite, luck)
	if !ok {
		return 0, false
	}
	if grade > 5 {
		grade--
	}
	return grade, true
}

// RollGrade returns 1..7: plain, refined, magic, rare, excellent, set, legendary.
func RollGrade(gearRoll, qualRoll int, elite bool, luck int) (int, bool) {
	if gearRoll < 0 || gearRoll >= GearRowBP(elite) {
		return 0, false
	}
	a := FinalBP(QualityRowBP(elite), luck)
	acc := 0
	for i, bp := range a {
		acc += bp
		if qualRoll < acc {
			return [7]int{7, 5, 6, 4, 3, 2, 1}[i], true
		}
	}
	return QWhite, true
}
