package road

const (
	Campfire byte = 1 << iota
	Shortcut
	WellCleared
	SideDoor
	Driver
)

const (
	Hook  byte = 1
	Boots byte = 2
)

// Only a completed victory can change the route. A damaged but still
// standing wagon counts as a rescue.
type Outcome struct {
	Vault        Vault
	Credit       Credit
	Well         WellState
	Won          bool
	Cart, Breaks int
}

func Summarize(s State) Outcome {
	return Outcome{Vault: s.Vault, Well: s.Well, Won: s.Done && s.Bull == 0, Cart: s.Cart, Breaks: s.Breaks}
}

func (o Outcome) UnlockRoute() byte {
	if !o.Won {
		return 0
	}
	if o.Well.Stage != "" {
		flags := byte(WellCleared)
		if o.Well.Open {
			flags |= SideDoor
		}
		if o.Well.Rescue == Saved {
			flags |= Driver
		}
		return flags
	}
	var flags byte
	if o.Cart > 0 {
		flags |= Campfire
	}
	if o.Breaks > 0 {
		flags |= Shortcut
	}
	return flags
}

type Progress struct {
	Chapter             Chapter
	Owned, Relic, Sites byte
	Pending             uint32
	SharedUntil, BagRev int64
	Flags, Tool         byte
	Equipped            bool
}

func (p Progress) ActiveTool() byte {
	if !p.Equipped {
		return 0
	}
	return p.Tool
}

func (p Actor) workTicks() int {
	switch p.Tool {
	case Hook:
		return 20
	case Boots:
		return 60
	}
	return 40
}

func (p Actor) speed(diagonal bool) int {
	speed := 12
	switch p.Tool {
	case Hook:
		speed = 10
	case Boots:
		speed = 15
	}
	speed += p.Stride
	if diagonal {
		return (speed*71 + 50) / 100
	}
	return speed
}
