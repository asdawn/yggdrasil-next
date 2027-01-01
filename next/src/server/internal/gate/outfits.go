package gate

import (
	"math/rand/v2"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/attire"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/nxstore"
)

// The item identity survives moves, repair, sockets and enhancement. Roll
// from that identity, never from the current owner, slot or revision.
type traits struct{ luck, steal, life, mana, reduce, reflect, stun int }

func traitsFor(h nxstore.Holding) traits {
	if h.IID <= 0 || h.Plain || h.Tpl < 1000000 || h.Tpl >= 2000000 {
		return traits{}
	}
	r := rand.New(rand.NewPCG(uint64(h.IID), uint64(h.Tpl)))
	roll := func() int {
		if r.IntN(100) < 5 {
			return 1 + r.IntN(5)
		}
		return 0
	}
	return traits{r.IntN(3), roll(), roll(), roll(), roll(), roll(), roll()}
}
func (t traits) packed() uint32 {
	return uint32(t.luck | t.steal<<3 | t.life<<6 | t.mana<<9 | t.reduce<<12 | t.reflect<<15 | t.stun<<18)
}

type outfitBonus struct {
	traits
	suit  attire.Suit
	noven int
}

func (o *outfitBonus) add(h nxstore.Holding) {
	if attire.Noven(h.Tpl) {
		o.noven |= 1 << (h.Tpl - 1090001)
	}
	t := traitsFor(h)
	o.luck += t.luck
	o.steal += t.steal
	o.life += t.life
	o.mana += t.mana
	o.reduce += t.reduce
	o.reflect += t.reflect
	o.stun += t.stun
	if p, ok := attire.Get(h.Tpl); ok {
		o.suit.Add(p, h.Plus)
	}
}

// Apply once after gathering only intact, wearable pieces.
func (o *outfitBonus) activate() {
	if o.noven == 7 {
		o.reduce += 3
	}
	b := o.suit.Special()
	o.luck += b.Luck
	o.steal += b.Steal
	o.life += b.Life
	o.mana += b.Mana
	o.reduce += b.Reduce
	o.reflect += b.Reflect
	o.stun += b.Stun
}

func (a *actor) recoverGear(now int) bool {
	if a.hp <= 0 || now < a.gearPulse || (a.gearStats.life == 0 && a.gearStats.mana == 0) {
		return false
	}
	if a.gearPulse == 0 {
		a.gearPulse = now + 5*contract.TickHz
		return false
	}
	a.gearPulse = now + 5*contract.TickHz
	hp, mp := a.hp, a.mp
	a.hp = min(a.maxHP, a.hp+a.maxHP*a.gearStats.life/100)
	a.mp = min(a.maxMP, a.mp+a.maxMP*a.gearStats.mana/100)
	return hp != a.hp || mp != a.mp
}

// Only primary strikes proc. Reflections and ongoing burns never trigger
// more hits. Use actual health lost to exclude shields and overkill.
func (a *actor) contact(m *night.MobActor, hit landHit, damage, now int) {
	if hit.dmg <= 0 || damage <= 0 {
		return
	}
	if a.gearStats.steal > 0 && a.hp > 0 {
		a.hp = min(a.maxHP, a.hp+max(1, damage*a.gearStats.steal/100))
	}
	if !hit.killed && a.gearStats.stun > 0 && !m.WorldBoss && !respawnObjective(m) && night.Basis(a.cid, hit.eid, now, "gear.stun") < a.gearStats.stun*100 {
		m.CancelAttack()
		m.StunUntil = now + contract.TickHz
	}
}
func avoids(cid int64, index, now, chance int) bool {
	return chance > 0 && night.Basis(cid, uint32(index+1), now, "gear.defence") < chance*100
}

type retaliation struct {
	index, raw int
	life       *night.MobLife
	parry      bool
}

func (n *nxConn) suffer(total int, sources []retaliation, blocked bool) {
	a := n.act
	before, percent := a.hp, a.gearStats.reflect
	n.hurt(total)
	lost := before - a.hp
	if total <= 0 || lost <= 0 || percent == 0 {
		return
	}
	for _, src := range sources {
		if blocked && src.parry {
			continue
		}
		dmg := max(1, lost*percent*src.raw/(100*total))
		a.embers = append(a.embers, ember{target: uint32(src.index + 1), life: src.life, zone: a.zoneKey, reflection: dmg, at: int(n.s.cap.Tick())})
	}
}
