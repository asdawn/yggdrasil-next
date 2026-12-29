package night

// Shift 整点、半点发车，提前五分钟预告。
func Shift(minute int) (warn, spawn bool) {
	switch minute {
	case 25, 55:
		return true, false
	case 0, 30:
		return false, true
	default:
		return false, false
	}
}

// Escort 至少一车抵达才成功。两段或关键救援给整箱，一段只有段奖，失败仍留已得段奖。
func Escort(arrived int, segments int, rescue bool) (success, fullBox, segment bool) {
	success = arrived >= 1
	segment = segments >= 1
	fullBox = success && (segments >= 2 || rescue)
	return success, fullBox, segment
}

// Shuttle 成功后免费搭乘 20 分钟。没参战的已登记乘客没有箱子。
// Once 同一班次只发一次。重启看到旧编号就不再发。
func Once(seen map[int]bool, shift int) bool {
	if seen[shift] {
		return false
	}
	seen[shift] = true
	return true
}

func Shuttle(success, registered, fought bool) (ride, box bool) {
	if !success || !registered {
		return false, false
	}
	return true, fought
}
