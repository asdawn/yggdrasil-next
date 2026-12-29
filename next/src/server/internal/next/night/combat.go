package night

// B 是 C02 的万分底。
const B = 10000

func mul(v, bp int) int {
	return v * bp / B
}

// Raw 是尚未进防御的直接段。满热重击把倍率再加上 9000。
func Raw(attack, coeff int) int {
	return attack * coeff / B
}

// Resist 是物理减伤万分。甲 30、等级 22 时为 909。
func Resist(armor, attackerLevel int) int {
	den := armor + 80 + 10*attackerLevel
	if den <= 0 {
		return 0
	}
	r := armor * B / den
	if r > 7500 {
		return 7500
	}
	return r
}

// HitChance 夹在 500 和 9500。
func HitChance(aLevel, tLevel, hitBonus, evade int) int {
	h := 9000 + 60*(aLevel-tLevel) + hitBonus - evade
	if h < 500 {
		return 500
	}
	if h > 9500 {
		return 9500
	}
	return h
}

// Strike 按 C02 的顺序出伤。spread 用注入的浮动万分，不暴不挡时传 10000。
func Strike(attack, coeff, armor, level, spread int, crit, front, blocked bool) int {
	return ResolveStrike(Raw(attack, coeff), armor, level, spread, crit, front, blocked)
}

// ResolveStrike starts after C02's step 3. The caller can apply direct
// skill gains to the rounded base damage before spread, crit and defence.
func ResolveStrike(x, armor, level, spread int, crit, front, blocked bool) int {
	c := B
	if crit {
		c = 15000
	}
	b := B
	if front && blocked {
		b = 5000
	}
	return mul(mul(mul(mul(x, spread), c), b), B-Resist(armor, level))
}

// Mob 是同级普通怪。m=22 时生命 500、甲 30、攻击 108。
func Mob(m int) (hp, armor, attack int) {
	a0 := 30 + 10*m
	return 2 * a0, 8 + m, 20 + 4*m
}

// Ready 是冷却结束拍。101 在 e=100、冷却 18 时，117 还不能，118 可以。
func Ready(land, cd int) int { return land + cd }

type Heat struct{ V int }

func (h *Heat) add(n int) {
	h.V += n
	if h.V > 100 {
		h.V = 100
	}
}

// Hit 记普攻或战士技能的首中热量。
func (h *Heat) Hit(skill int) {
	switch skill {
	case 0:
		h.add(10)
	case 101:
		h.add(20)
	case 102:
		h.add(16)
	case 103:
		h.add(18)
	case 105:
		h.add(22)
	}
}

// Submit 在满热时先清再决定重击或战吼盾。
func (h *Heat) Submit(skill int) (bonus int, shout bool) {
	if h.V < 100 {
		return 0, false
	}
	if skill == 101 || skill == 105 {
		h.V = 0
		return 9000, false
	}
	if skill == 104 {
		h.V = 0
		return 0, true
	}
	return 0, false
}

// Pots 是三组药。满血不扣血药，满蓝不扣法药，冷却中都不扣。HP 冷却 100 拍，MP 冷却 80 拍，分开计。
type Pots struct {
	HP, MP, Warm       int
	HPUntil, MPUntil   int
	WarmUntil          int
	Life, Mana, Resist int
}

// Potion follows C02. Different sizes within a group share one cooldown.
type Potion struct {
	Group          byte
	Restore, Price int
}

func PotionOf(tpl int) (Potion, bool) {
	switch {
	case tpl >= 2100001 && tpl <= 2100003:
		tier := tpl - 2100001
		return Potion{1, [...]int{132, 800, 2400}[tier], [...]int{100, 400, 1000}[tier]}, true
	case tpl >= 2100011 && tpl <= 2100013:
		tier := tpl - 2100011
		return Potion{2, [...]int{60, 240, 600}[tier], [...]int{100, 400, 1000}[tier]}, true
	}
	return Potion{}, false
}

func (p *Pots) Drink(now, limit, tpl int) bool {
	pot, ok := PotionOf(tpl)
	if !ok {
		return false
	}
	value, stock, until, cooldown := &p.Life, &p.HP, &p.HPUntil, 100
	if pot.Group == 2 {
		value, stock, until, cooldown = &p.Mana, &p.MP, &p.MPUntil, 80
	}
	if *value >= limit || now < *until || *stock <= 0 {
		return false
	}
	*stock--
	*value += min(limit-*value, pot.Restore)
	*until = now + cooldown
	return true
}

func (p *Pots) DrinkHP(now, maxHP int) bool { return p.Drink(now, maxHP, 2100001) }
func (p *Pots) DrinkMP(now, maxMP int) bool { return p.Drink(now, maxMP, 2100011) }

func (p *Pots) DrinkWarm(now int) bool {
	if now < p.WarmUntil || p.Warm <= 0 {
		return false
	}
	p.Warm--
	p.Resist = 300
	p.WarmUntil = now + 1200
	return true
}
