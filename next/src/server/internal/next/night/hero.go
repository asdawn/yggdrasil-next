package night

// Offer 是内测英灵是否可建。关表时拒绝，开表也不收客户端报的等级和装备。
type Offer struct {
	Enabled bool
}

func (o Offer) Create(track, tpl, clientLevel int) (job, level, rank int, ok bool) {
	profile, ok := Heroes[tpl]
	if !o.Enabled || track != 2 || !ok {
		return 0, 0, 0, false
	}
	return profile.Job, 1, 0, true
}

type Hero struct {
	Name, City  string
	Job, Weapon int
}

var Heroes = map[int]Hero{
	16: {"拉丝媞雅拉", "royalia", 90, 1090001},
	35: {"史黛拉·霍华德", "arcana", 2, 1003001},
	38: {"阿库娅", "arcana", 4, 1004001},
	39: {"厄里斯", "arcana", 4, 1004001},
}

// Recall 死亡后 60 秒才能确认。123456 死，183455 拒绝，183456 可以。
func Recall(deathMs, nowMs int64) bool {
	return nowMs >= deathMs+60000
}

// Parry 看回锋窗。e+2 完美，e+3 普通，e+10 过期。
func Parry(land, now int) string {
	if now < land || now >= land+10 {
		return "过期"
	}
	if now < land+3 {
		return "完美"
	}
	return "普通"
}

// PinOpen 在生效后 80 拍内。e+79 还在，e+80 关掉。
func PinOpen(land, now int) bool {
	return now >= land && now < land+80
}

// SlashMark 两段只积一次。只中第二段也是一点。
func SlashMark(first, second bool) int {
	if first || second {
		return 1
	}
	return 0
}
