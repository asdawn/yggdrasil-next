package progress

// MainAxis indexes Axes (strength, dexterity, vitality, spirit).
func MainAxis(job int) (int, bool) {
	switch job {
	case 1:
		return 0, true
	case 2, 4, 6:
		return 3, true
	case 3, 5:
		return 1, true
	}
	return 0, false
}

func MainAttack(job int, naked, effective Axes, eq int) (int, bool) {
	i, ok := MainAxis(job)
	if !ok {
		return 0, false
	}
	return Attack(naked[i]+effective[i], eq), true
}
