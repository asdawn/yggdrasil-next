package night

// Gear 是 I01 的模板号 1000000+1000k+L。
func Gear(k, level int) int { return 1000000 + 1000*k + level }

const (
	slotMain = 1
	slotOff  = 2
	slotBoot = 7
	goldBoot = 1073022
)

// Piece 是一件样品。双手占副手，弓才能配箭袋。
type Piece struct {
	Tpl     int
	Armor   int
	Bound   bool
	TwoHand bool
	Bow     bool
	Quiver  bool
}

// Pack 是 48 格和 11 个装备槽。
type Pack struct {
	Bag   [48]*Piece
	Equip [12]*Piece
}

func (p *Pack) free() int {
	n := 0
	for i := range p.Bag {
		if p.Bag[i] == nil {
			n++
		}
	}
	return n
}

// Wear 从背包穿到槽。满包时能和原槽交换；卸下没格子则整笔不动。
func (p *Pack) Wear(from, slot int) bool {
	if from < 0 || from >= 48 || slot < 1 || slot > 11 || p.Bag[from] == nil {
		return false
	}
	item := p.Bag[from]
	if item.Quiver && slot == slotOff && (p.Equip[slotMain] == nil || !p.Equip[slotMain].Bow) {
		return false
	}
	old := p.Equip[slot]
	var off *Piece
	if item.TwoHand && slot == slotMain {
		off = p.Equip[slotOff]
	}
	need := 0
	if old != nil {
		need++
	}
	if off != nil {
		need++
	}
	if p.free()+1 < need {
		return false
	}
	p.Bag[from] = nil
	p.Equip[slot] = item
	if item.Tpl == goldBoot {
		item.Bound = true
	}
	if item.TwoHand && slot == slotMain {
		p.Equip[slotOff] = &Piece{Tpl: item.Tpl, TwoHand: true}
	}
	if old != nil {
		p.put(old)
	}
	if off != nil {
		p.put(off)
	}
	return true
}

func (p *Pack) put(it *Piece) {
	for i := range p.Bag {
		if p.Bag[i] == nil {
			p.Bag[i] = it
			return
		}
	}
}

// Fill 把背包塞满，用来测交换。
func (p *Pack) Fill(tpl int) {
	for i := range p.Bag {
		if p.Bag[i] == nil {
			p.Bag[i] = &Piece{Tpl: tpl}
		}
	}
}
