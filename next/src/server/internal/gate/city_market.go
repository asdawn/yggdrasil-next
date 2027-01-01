package gate

import (
	"fmt"
	"math/rand/v2"
	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/attire"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
	"time"
)

const marketPage = 0x528d

// The same five-minute bucket is visible to every player and survives a restart.
// A fresh request re-derives the complete offer, never trusting the client price.
func cityStock(city string, epoch int64, level int) []nxstore.CityOrder {
	var rows []nxstore.CityOrder
	add := func(tpl, price int) { rows = append(rows, nxstore.CityOrder{Tpl: tpl, Price: int64(price)}) }
	switch city {
	case "arcana":
		add(nxstore.GemLife, 12000)
		add(nxstore.GemSoul, 36000)
		add(nxstore.GemHarmony, 108000)
		add(nxstore.LifeJewel, 24000)
		for i := 0; i < 5; i++ {
			price := 6000
			for rank := 1; rank <= 5; rank++ {
				add(2010000+i*10+rank, price)
				price *= 4
			}
		}
		for i := 0; i < 5; i++ {
			for rank := 1; rank < 5; rank++ {
				tpl := 2010000 + i*10 + rank
				rows = append(rows, nxstore.CityOrder{Input: tpl, Tpl: tpl + 1, Price: int64(1000 * rank)})
			}
		}
		for book := 2; book <= 4; book++ {
			if bookLevel(book) <= 60 {
				rows = append(rows, nxstore.CityOrder{Tpl: 2200030 + book, Book: book, Price: int64(1000 * bookLevel(book))})
			}
		}
	case "sylvan":
		return nil
	case "royalia":
		rng := rand.New(rand.NewPCG(uint64(epoch), 0x41515541))
		families := []int{1001, 1002, 1003, 1004, 1005, 1021, 1022, 1023, 1031, 1032, 1033, 1034, 1035, 1041, 1042, 1043, 1044, 1045, 1051, 1052, 1053, 1054, 1055}
		for _, index := range rng.Perm(len(families))[:6] {
			lv, grade, plus := 1+rng.IntN(200), 5+rng.IntN(3), rng.IntN(7)
			id := families[index]*1000 + lv
			if len(rows) == 0 {
				index := rng.IntN(53)
				if index >= 50 {
					id = 1090001 + index - 50
				} else {
					id = attire.Legend(200, index)
				}
				grade = attire.NamedGrade(rng.IntN(10000))
				lv = id % 1000
				if attire.Noven(id) {
					lv = 1
				}
			}
			if len(rows) == 1 {
				id = attire.Standard(1+rng.IntN(5), 1+rng.IntN(2), 20*(1+rng.IntN(10)), rng.IntN(5))
				lv = id % 1000
			}
			rows = append(rows, nxstore.CityOrder{Tpl: id, Grade: grade, Plus: plus, Price: int64((300000+lv*6000)*(grade-4) + plus*30000)})
		}
		rare := []int{2000011, 2000012, 2000007, 2000009, 2010005, 2010015, 2010025, 2010035, 2010045}
		for _, i := range rng.Perm(len(rare))[:3] {
			add(rare[i], 480000+rng.IntN(61)*10000)
		}
	}
	return rows
}

func bookLevel(book int) int { return (book - 1) * 10 }

func (n *nxConn) market(r itemRequest) bool {
	a := n.act
	reject := func(code int) bool { n.write(wire.MsgReject, rejectBody(0, nil, code, 0, 0)); return false }
	if a.hp <= 0 || a.layer != 0 || n.roadID != 0 || a.maze.ID != 0 || a.climb != nil {
		return reject(contract.CodeRange)
	}
	remoteBook := a.mapKey == "arcana" && n.s.nearSite(a.x, a.y, "arcana.potion")
	near := cheb(a.x, a.y, 48, 36) <= 3
	if !near && !remoteBook {
		return reject(contract.CodeRange)
	}
	now := time.Now().Unix()
	stamp := int64(1)
	if a.mapKey == "royalia" {
		stamp = now / 300
	}
	stock := cityStock(a.mapKey, stamp, a.level)
	if len(stock) == 0 {
		return reject(contract.CodeRange)
	}
	if r.verb == 24 {
		// Individual fields fit the wire's byte-length prefix. Each stock page
		// holds at most 18 offers, irrespective of locale.
		for start := 0; start < len(stock); start += 18 {
			end := min(len(stock), start+18)
			var b wire.Builder
			b.U32(1, a.scene)
			b.Q(2, stamp)
			b.U16(4, uint16(300-now%300))
			b.U8(5, byte(start))
			b.U8(6, byte(len(stock)))
			for i, o := range stock[start:end] {
				_ = b.Str(byte(10+i), fmt.Sprintf("%d,%d,%d,%d,%d,%d,%d", o.Tpl, o.Price, o.Grade, o.Plus, o.Input, o.Book, o.Bless))
			}
			data, err := b.Bytes()
			if err != nil {
				return reject(contract.CodeFormat)
			}
			n.write(marketPage, data)
		}
		return false
	}
	if r.q22 != stamp || int(r.srcSlot) >= len(stock) {
		return reject(contract.CodeQuote)
	}
	order := stock[r.srcSlot]
	if !near && (!remoteBook || order.Book == 0) {
		return reject(contract.CodeRange)
	}
	if order.Price != int64(r.dstSlot) || r.q16 != a.walletRev || r.bagRev != a.bagRev {
		return reject(contract.CodeRevision)
	}
	if order.Book > 0 && (a.job != 2 || a.level < bookLevel(order.Book) || bookLevel(order.Book) > 60) {
		return reject(contract.CodeUnmet)
	}
	if order.Bless != 0 && (order.Bless < 10 || r.revision != int64(order.Bless)) {
		return reject(contract.CodeUnmet)
	}
	order.Wallet = r.q16
	order.Bag = r.bagRev
	if err := n.s.dir.CityTrade(n.aid, a.cid, n.conn, order); err != nil {
		return reject(shopCode(err))
	}
	if err := n.loadPurse(a.cid); err != nil {
		return reject(contract.CodeClosed)
	}
	switch order.Book {
	case 2:
		a.hunt.Book2, a.hunt.Choice = true, "stand"
	case 3:
		a.hunt.Book3 = true
	case 4:
		a.hunt.Book4 = true
	}
	n.writeSnapshot()
	msg := "交易成功，物品已放入行囊。"
	if order.Book > 0 {
		msg = "已获得魔法书并学会技能。"
	} else if order.Input > 0 {
		msg = "三枚同阶宝石已合成一枚高阶宝石。"
	}
	n.write(wire.MsgText, textBody(a.scene, 0, "城镇", msg))
	return false
}
