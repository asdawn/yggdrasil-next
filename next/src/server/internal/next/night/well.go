package night

// Phase 按生命比例走拖拽和回声。一次伤害只迁移到最终阶段。
func Phase(before string, hp, max int) string {
	if max <= 0 || hp <= 0 {
		return before
	}
	scaled := int64(hp) * 100
	if scaled <= int64(max)*35 {
		return "echo"
	}
	if scaled <= int64(max)*70 {
		if before == "echo" {
			return "echo"
		}
		return "drag"
	}
	if before == "" {
		return "open"
	}
	return before
}

// Routes 单人同时一路，多人至多两路。
func Routes(party int) int {
	if party <= 1 {
		return 1
	}
	return 2
}

// Wipe 灭团保留已拾物和已完成委托，不重发进门补给。
func Wipe(picked, questDone, supplies int) (keepPick, keepQuest, nextSupplies int) {
	return picked, questDone, 0
}

// Basket 每次出发给一篓，取走后不再发，下次出发才再给。
type Basket struct {
	have bool
}

func (b *Basket) Depart() { b.have = true }

func (b *Basket) Take() bool {
	if !b.have {
		return false
	}
	b.have = false
	return true
}
