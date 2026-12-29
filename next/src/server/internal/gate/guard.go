package gate

import (
	"reliquia/server/internal/contract"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/wire"
)

const guardRecipe byte = 5 // I02 reserves 4 for enhancement

func (n *nxConn) guardEnabled(a *actor) bool {
	return n.harmonyEnabled(a) && a.job != contract.HeroJob
}

func (n *nxConn) harmonyEnabled(a *actor) bool {
	const required = contract.BitItems | contract.BitFieldUI
	return n.offered&required == required && a.mapKey == "royalia" && (a.job >= 1 && a.job <= 5 || a.job == contract.HeroJob)
}

func (n *nxConn) smithRecipeEnabled(a *actor, recipe int64) bool {
	if recipe == nxstore.HarmonyRecipe || recipe == nxstore.PatternRecipe || nxstore.RuneRecipe(recipe) {
		return n.harmonyEnabled(a)
	}
	return n.guardEnabled(a) && nxstore.GuardTpl(recipe) != 0
}

func guardCostBody(a *actor, pos int, cost nxstore.GuardCost) []byte {
	var b wire.Builder
	putP(&b, a, 0)
	b.Q(7, a.quote)
	b.U16(9, uint16(pos))
	b.U32(10, uint32(cost.Tpl))
	b.U32(11, uint32(cost.Qty))
	b.U32(12, uint32(cost.Have))
	b.U8(13, uint8(cost.Bind))
	out, _ := b.Bytes()
	return out
}
