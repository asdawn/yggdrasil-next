package gate

const (
	comboAvailable byte = 1 << 3
	sheathTicks         = 50
)

// Keep the short shield separate so its expiry cannot erase a cleric's
// protection or the original smoke barrier. Spend the timed shield first.
type sheathShield struct {
	left, until int
}

func (g *sheathShield) expire(now int) bool {
	if g.left == 0 || now < g.until {
		return false
	}
	*g = sheathShield{}
	return true
}

func (g *sheathShield) grant(now, amount int) {
	g.expire(now)
	if amount > 0 && amount >= g.left {
		*g = sheathShield{left: amount, until: now + sheathTicks}
	}
}

func (g *sheathShield) absorb(now, damage int) int {
	g.expire(now)
	blocked := min(g.left, damage)
	g.left -= blocked
	return damage - blocked
}

func (a *actor) shieldTotal(now int) int {
	if now >= a.sheath.until {
		return a.barrier
	}
	return a.barrier + a.sheath.left
}
