package progress

// Solo floor levels follow the encounter atlas. C01's first clear rewards
// include the cost of learning each floor. On a repeat the short checkpoint
// route to the top has only two enemies, so keep its old 4+1 kill budget.
// Other repeat floors pay at least four normal kills or their mandatory
// wave, whichever is larger. Optional horn reinforcements do not count.
var towerFloors = [...]struct{ level, first, repeat int }{
	{87, 6, 4}, {91, 6, 4}, {93, 15, 8}, {96, 10, 4}, {99, 8, 4},
	{102, 15, 4}, {105, 8, 4}, {108, 10, 4}, {112, 15, 4}, {116, 24, 5},
}

const TowerHeight = len(towerFloors)

// TowerXP is the personal amount before training applies the character's
// track. At these levels every base is divisible by all level-gap divisors.
func TowerXP(level, floor int, first bool) int {
	if floor < 1 || floor > TowerHeight {
		return 0
	}
	f := towerFloors[floor-1]
	weight := f.repeat
	if first {
		weight = f.first
	}
	return weight * FieldXP(level, f.level, false)
}
