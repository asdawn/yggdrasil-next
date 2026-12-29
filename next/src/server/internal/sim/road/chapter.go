package road

// Chapter is per character and survives travel. An escort in flight deliberately
// belongs to the current controller instead. Bronze cannot be sold or traded.
type Chapter struct {
	Revision, Steps, Bronze, Vaults, Best uint32
	Forged, Tempered, Socket              byte
}

const (
	Letter uint32 = 1 << iota
	Rumour
	Bread
	Bell
	Report
	Axle
	Scout
	Cache
	Home
	Watch
)

const (
	AcceptLetter byte = 16 + iota
	AskInn
	Bake
	ReturnBell
	FileReport
	MendAxle
	BuyRed
	BuyBlue
	Carry
	Deliver
	Dig
	Reunion
	Commend
	Supper
	Forge
	Fit    = Forge + 3
	Temper = Fit + 3
	Unfit  = Temper + 3
)

func (c *Chapter) Earn(n uint32) {
	c.Bronze += min(n, 9999-c.Bronze)
	c.Revision++
}

// A change must be legal against the stored flags even when the request
// came from a client with an out-of-date quest log.
func (p *Progress) Advance(action byte) bool {
	c := &p.Chapter
	if action >= Forge {
		return c.Work(action)
	}
	var step uint32
	gain := uint32(1)
	switch action {
	case AcceptLetter:
		step = Letter
	case AskInn:
		step, gain = Rumour, 0
	case Bake:
		if p.Sites&1 == 0 {
			return false
		}
		step = Bread
	case ReturnBell:
		if c.Steps&Letter == 0 || p.Sites&2 == 0 {
			return false
		}
		step, gain = Bell, 2
	case FileReport:
		if p.Flags&WellCleared == 0 || c.Steps&Letter == 0 || (p.Flags&Driver == 0 && c.Steps&Bell == 0) {
			return false
		}
		step, gain = Report, 2
	case MendAxle:
		if p.Sites&4 == 0 {
			return false
		}
		step = Axle
	case Deliver:
		step, gain = Scout, 2
	case Dig:
		if c.Steps&Rumour == 0 || p.Sites&4 == 0 {
			return false
		}
		step, gain = Cache, 3
	case Reunion:
		if p.Flags&Driver == 0 || c.Steps&Letter == 0 {
			return false
		}
		step = Home
	case Commend:
		if p.Flags&Campfire == 0 {
			return false
		}
		step = Watch
	case BuyRed, BuyBlue:
		if c.Bronze == 0 {
			return false
		}
		c.Bronze--
		c.Revision++
		return true
	default:
		return false
	}
	if c.Steps&step != 0 {
		return false
	}
	c.Steps |= step
	c.Earn(gain)
	return true
}
