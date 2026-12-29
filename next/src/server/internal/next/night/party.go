package night

import "slices"

// 队籍保留加入顺序。断线只挂起席位，在线名单单独供战斗与收益判定使用。
type partySeat struct {
	id      string
	untilMS int64
}

type Party struct {
	Leader  string // 在线队长或代理
	Members []string
	owner   string // 正式队长，代理断线不覆盖
	seats   []partySeat
}

func (p *Party) Full() bool  { return len(p.seats) >= 5 }
func (p *Party) Empty() bool { return len(p.seats) == 0 }

// VisitHeld 只用于队伍展示，保留席位不加入在线成员列表。
func (p *Party) VisitHeld(visit func(id string, untilMS int64)) {
	for _, seat := range p.seats {
		if seat.untilMS != 0 {
			visit(seat.id, seat.untilMS)
		}
	}
}

func (p *Party) refresh() {
	p.Members = p.Members[:0]
	p.Leader = ""
	for _, seat := range p.seats {
		if seat.untilMS == 0 {
			p.Members = append(p.Members, seat.id)
			if p.Leader == "" || seat.id == p.owner {
				p.Leader = seat.id
			}
		}
	}
	if p.owner == "" {
		p.owner = p.Leader
		if p.owner == "" && !p.Empty() {
			p.owner = p.seats[0].id
		}
	}
}

func (p *Party) Join(id string) bool {
	if id == "" || p.Full() || slices.ContainsFunc(p.seats, func(s partySeat) bool { return s.id == id }) {
		return false
	}
	p.seats = append(p.seats, partySeat{id: id})
	p.refresh()
	return true
}

func (p *Party) Leave(id string) {
	p.seats = slices.DeleteFunc(p.seats, func(s partySeat) bool { return s.id == id })
	if p.owner == id {
		p.owner = ""
	}
	p.refresh()
}

// Expire 按毫秒判断，断线整 60 秒即可补位。批量释放后再按加入顺序选队长。
func (p *Party) Expire(nowMS int64) bool {
	n := len(p.seats)
	p.seats = slices.DeleteFunc(p.seats, func(s partySeat) bool {
		if s.untilMS == 0 || nowMS < s.untilMS {
			return false
		}
		if s.id == p.owner {
			p.owner = ""
		}
		return true
	})
	if n == len(p.seats) {
		return false
	}
	p.refresh()
	return true
}

func (p *Party) DisconnectAt(id string, nowMS int64) {
	p.Expire(nowMS)
	for i, s := range p.seats {
		if s.id == id && s.untilMS == 0 {
			p.seats[i].untilMS = nowMS + 60000
			p.refresh()
			return
		}
	}
}

func (p *Party) RejoinAt(id string, nowMS int64) bool {
	p.Expire(nowMS)
	for i, s := range p.seats {
		if s.id == id && s.untilMS != 0 {
			p.seats[i].untilMS = 0
			p.refresh()
			return true
		}
	}
	return false
}

// 整拍模拟仍使用 20 Hz。实服传入精确的毫秒时刻。
func (p *Party) Disconnect(id string, tick int) { p.DisconnectAt(id, int64(tick)*50) }
func (p *Party) Rejoin(id string, tick int) bool {
	return p.RejoinAt(id, int64(tick)*50)
}

// SmallRun 小本只收 1 到 3 人，超员在扣费前拒绝。
func SmallRun(n int) bool { return n >= 1 && n <= 3 }

// LockSmall 在扣费前冻结名单。超过 3 人整队拒绝。
func LockSmall(members []string) ([]string, bool) {
	if !SmallRun(len(members)) {
		return nil, false
	}
	out := make([]string, len(members))
	copy(out, members)
	return out, true
}
