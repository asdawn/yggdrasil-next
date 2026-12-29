package road

// Only resolved actions count. Holding a key, standing nearby or consuming
// a cooldown alone never grants personal loot.
type Credit struct {
	Damage, Counters, Objectives int
}

func (c Credit) Earned() bool {
	return c.Damage >= 12 || c.Counters > 0 || c.Objectives > 0
}

func SummarizeFor(s State, cid int) Outcome {
	o := Summarize(s)
	for _, p := range s.Players {
		if p.ID == cid {
			o.Credit = p.Credit
			break
		}
	}
	return o
}

// Each bit unlocks one job-specific piece at the smith. The two exploration
// pieces are independent of victory and can be found on a pacifist route.
func (o Outcome) Finds() byte {
	if !o.Won || !o.Credit.Earned() {
		return 0
	}
	if o.Well.Stage != "" {
		got := byte(16)
		if o.Well.Rescue == Saved {
			got |= 32
		}
		if o.Well.Open {
			got |= 64
		}
		return got
	}
	got := byte(1)
	if o.Cart == 2 {
		got |= 2
	}
	if o.Breaks > 0 {
		got |= 4
	}
	return got
}
