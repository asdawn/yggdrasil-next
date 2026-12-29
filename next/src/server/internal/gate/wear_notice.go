package gate

import (
	"fmt"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

const (
	wearHealthy = iota
	wearLow
	wearBroken
)

type wearReport [12]struct {
	iid   int64
	state int
}

// Compare completed snapshots of the same equipped instance. Login, a
// deliberate swap, and wear on a stowed weapon cannot warn about its replacement.
func (seen *wearReport) update(rows []nxstore.Holding) string {
	var current wearReport
	freeMain := false
	for _, h := range rows {
		if h.Container != nxstore.BoxEquip || h.Slot <= 0 || h.Slot >= len(current) || h.IID <= 0 || h.MaxDur <= 0 {
			continue
		}
		item := &current[h.Slot]
		item.iid = h.IID
		if h.Dur > h.MaxDur/10 {
			continue
		}
		fee, ok := repairFee(h)
		if !ok {
			continue
		}
		item.state = wearLow
		if h.Dur == 0 {
			item.state = wearBroken
		}
		if h.Slot == 1 && fee == 0 {
			freeMain = true
		}
	}
	// Death can cost durability on every slot at once. Group equal warnings
	// and give broken items priority over low ones.
	var state, first, second, count int
	for slot, item := range current {
		prev := seen[slot]
		if item.iid != prev.iid || item.state <= prev.state || item.state < state {
			continue
		}
		if item.state > state {
			state, first, count = item.state, slot, 0
		}
		count++
		if count == 2 {
			second = slot
		}
	}
	*seen = current
	if state == wearHealthy {
		return ""
	}
	names := [...]string{"", "主手", "副手", "头部", "胸甲", "手套", "护腿", "靴子", "左戒", "右戒", "纹章", "披风"}
	label := names[first]
	if count == 2 {
		label += "和" + names[second]
	} else if count > 2 {
		label = fmt.Sprintf("%s等%d件装备", label, count)
	}
	message := label + "耐久已降至10%以下。"
	if state == wearBroken {
		message = label + "已损坏。"
		if first == 1 {
			message += "主手熟练度暂停增长。"
		}
	}
	if first == 1 && count == 1 && freeMain {
		return message + "铁匠可免费修理。"
	}
	return message + "可找铁匠修理。"
}

func (n *nxConn) notifyWear(rows []nxstore.Holding) {
	const required = contract.BitFieldUI | contract.BitItems
	if n.offered&required != required || n.act.job == 90 {
		return
	}
	if msg := n.act.wear.update(rows); msg != "" {
		n.act.wearNoticeBatch = n.act.batch
		n.write(wire.MsgText, textBody(n.act.scene, 0, "耐久", msg))
	}
}
