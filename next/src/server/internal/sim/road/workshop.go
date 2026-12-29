package road

// Combat inserts are permanent unlocks. Only one can be seated. Crafting
// seats it immediately, while swapping never costs a second time.
func (c *Chapter) Work(action byte) bool {
	if action < Forge || action > Unfit {
		return false
	}
	if action == Unfit {
		if c.Socket == 0 {
			return false
		}
		c.Socket = 0
	} else {
		slot := (action-Forge)%3 + 1
		mask := byte(1 << (slot - 1))
		switch {
		case action < Fit:
			price := uint32(slot) + 1
			if c.Forged&mask != 0 || c.Bronze < price {
				return false
			}
			c.Bronze -= price
			c.Forged |= mask
			c.Socket = slot
		case action < Temper:
			if c.Forged&mask == 0 || c.Socket == slot {
				return false
			}
			c.Socket = slot
		default:
			if c.Steps&(Report|Scout|Axle) == 0 || c.Bronze < 3 || c.Forged&mask == 0 || c.Tempered&mask != 0 {
				return false
			}
			c.Bronze -= 3
			c.Tempered |= mask
		}
	}
	c.Revision++
	return true
}

func (p *Actor) socket(c Chapter) {
	if c.Socket < 1 || c.Socket > 3 || c.Forged&(1<<(c.Socket-1)) == 0 {
		return
	}
	p.Insert = c.Socket
	p.Grade = 1
	if c.Tempered&(1<<(c.Socket-1)) != 0 {
		p.Grade++
	}
	switch p.Insert {
	case 1:
		p.Stride -= 2
	case 2:
		p.Kit.Power -= 3
	case 3:
		p.Ember = true
		p.Kit.Power -= 6 - 2*p.Grade
	}
}

func (p *Actor) techDuration() int {
	if p.Insert == 2 {
		return TechniqueCooldown - 10 - 20*p.Grade
	}
	return TechniqueCooldown
}

func (p *Actor) takeHit(events *[]Event) {
	if p.HP == 1 && p.Ember {
		p.Ember = false
		*events = append(*events, Event{"ember", p.ID, 1})
		return
	}
	p.HP--
}
