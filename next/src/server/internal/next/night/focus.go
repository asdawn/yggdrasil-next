package night

// Reach 用毫格。101 的 1.75 格是 1750，1.76 格拒绝。
func Reach(distMilli, limitMilli int) bool {
	return distMilli <= limitMilli
}

// CapTargets 超过上限的目标不进入判定。102 的上限是 6。
func CapTargets(n, cap int) int {
	if n < 0 {
		return 0
	}
	if n > cap {
		return cap
	}
	return n
}

// ResourceUnits 连续资源才乘造诣。20 点、造诣 5 得 2100。离散职业不加小数层。
func ResourceUnits(points, mastery int, continuous bool) int {
	units := points * 100
	if !continuous {
		return units
	}
	return units * (10000 + 100*mastery) / 10000
}

// Focus 是弓手站定格。穿靴在 2 升到 3 时武装，移动后保住 20 拍。
type Focus struct {
	F          int
	Still      int
	Walk       int
	Boot       bool
	Armed      bool
	GuardUntil int
	bootID     int64
}

// KeepBoot ties one movement guard to the pair that charged it. Repairing
// or replacing a broken boot at full focus cannot arm a fresh guard.
func (f *Focus) KeepBoot(id int64) {
	if id != f.bootID {
		f.Armed, f.GuardUntil = false, 0
		f.bootID = id
	}
	f.Boot = id > 0
}

// The field version pierces up to five targets and may fire uncharged.
// Previewing a line must never consume resources or change the base skill.
const PiercingShot = 305

func (f Focus) Coeff(base int) int { return base + 1200*f.F }

func (f *Focus) Reset() { *f = Focus{Boot: f.Boot, bootID: f.bootID} }

func (f *Focus) Tick(t int, moving bool) {
	if f.GuardUntil != 0 && t >= f.GuardUntil {
		f.GuardUntil = 0
	}
	if moving {
		f.Still = 0
		if f.Armed && f.GuardUntil == 0 {
			f.Armed = false
			f.GuardUntil = t + 20
			f.Walk = 0
			return
		}
		if f.GuardUntil != 0 || f.F == 0 {
			return
		}
		f.Walk++
		if f.Walk >= 10 {
			f.Walk -= 10
			f.F--
		}
		return
	}
	if f.F >= 3 {
		f.Still = 0
		return
	}
	f.Still++
	if f.Still < 20 {
		return
	}
	f.Still -= 20
	before := f.F
	f.F++
	f.Walk = 0
	if before == 2 && f.Boot {
		f.Armed = true
	}
}
