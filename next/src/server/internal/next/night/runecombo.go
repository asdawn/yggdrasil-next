package night

// 刻纹组合只按 I01 §6.3 结算。反序没有这些效果。

// EchoPick 在箭的第二落点周围 3 格内，选没被这箭直接打中、可见且合法的一个敌人。
// 先比距离平方，再比出生键。
func EchoPick(x, y int, actors []Actor) (int, bool) {
	found := false
	bestKey := 0
	bestD := 0
	for _, a := range actors {
		if a.Direct || !a.Visible || !a.Legal {
			continue
		}
		dx := a.X - x
		dy := a.Y - y
		d := dx*dx + dy*dy
		if d > 9 {
			continue
		}
		if !found || d < bestD || (d == bestD && a.Key < bestKey) {
			found = true
			bestKey = a.Key
			bestD = d
		}
	}
	return bestKey, found
}

// EchoCoeff 是原招系数乘 4000/10000。
func EchoCoeff(base int) int { return base * 4000 / 10000 }

// ChargeTicks 用 min(h, a×h//(h+d)) 代替原来的 min(h, a)。
func ChargeTicks(h, a, d int) int {
	if h < 0 || a < 0 || h+d <= 0 {
		return 0
	}
	scaled := a * h / (h + d)
	if scaled < h {
		return scaled
	}
	return h
}

// Wind 记下一次成功箭影给下一发凝神加的拍数。未使用不叠加。
type Wind struct{ Extra int }

func (w *Wind) Fired() {
	if w.Extra == 0 {
		w.Extra = 4
	}
}

func (w *Wind) Take() int {
	n := w.Extra
	w.Extra = 0
	return n
}

// Actor 是箭影候选。Direct 表示已被这箭直接命中。
type Actor struct {
	Key     int
	X, Y    int
	Direct  bool
	Visible bool
	Legal   bool
}

// Rock 处理岩脊回响。冷却中不延反击，也不给盾。
func Rock(now, ready int, learned, inRange, hit bool, maxHP int) (extend, shield, until int) {
	if !learned || now < ready {
		return 0, 0, ready
	}
	extend = 3
	until = now + 120
	if inRange && hit {
		shield = maxHP * 300 / 10000
	}
	return extend, shield, until
}

// Tide 是潮息凝霜的释放序列。空放不推进。间隔要小于 100 拍。
type Tide struct {
	Elem string
	At   int
}

func (t *Tide) Cast(elem string, now int, committed bool) (manaBP, extraBP int) {
	manaBP, extraBP = 10000, 10000
	if !committed || elem == "" {
		return manaBP, extraBP
	}
	if t.Elem == "冰" && now-t.At < 100 {
		if elem == "冰" {
			manaBP = 8500
		} else {
			extraBP = 8000
		}
	}
	t.Elem = elem
	t.At = now
	return manaBP, extraBP
}
