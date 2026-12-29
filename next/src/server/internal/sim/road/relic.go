package road

// A character can bind one of eight finds alongside their road tool.
// No effect is applied twice when a controller resumes a seat.
type Relic struct {
	Name, Trade                                     string
	Power, Interval, Reach, Window, Cooldown, Speed int
}

var relics = [3][8]Relic{
	{
		{"狮鬃铆钉", "裂斩 +5，硬直 +0.20 秒", 5, 4, 0, 0, 0, 0},
		{"车轮护手", "格挡 +0.30 秒，步速 −2", 0, 0, 0, 6, 0, -2},
		{"破栏长柄", "剑距 +60，裂斩 −4", -4, 0, 60, 0, 0, 0},
		{"麦芒剑穗", "步速 +3，格挡 −0.15 秒", 0, 0, 0, -3, 0, 3},
		{"蛛牙刃", "硬直 −0.15 秒，剑距 −22", 0, -3, -22, 0, 0, 0},
		{"守夜扣", "格挡冷却 −1 秒，裂斩 −3", -3, 0, 0, 0, -20, 0},
		{"断碑剑格", "反击 +20，格挡 −0.20 秒", 0, 0, 0, -4, 0, 0},
		{"井卫铁环", "格挡 +0.20 秒，剑距 +28，硬直 +0.20 秒", 0, 4, 28, 4, 0, 0},
	},
	{
		{"铜火芯", "火球 +5，硬直 +0.25 秒", 5, 5, 0, 0, 0, 0},
		{"驭雷戒", "雷爆冷却 −1.5 秒，火球 −3", -3, 0, 0, 0, -30, 0},
		{"裂木焦枝", "射程 −340，火球 +4", 4, 0, -340, 0, 0, 0},
		{"穗灯", "步速 +3，雷爆冷却 +1 秒", 0, 0, 0, 0, 20, 3},
		{"蛛丝引信", "硬直 −0.15 秒，火球 −4", -4, -3, 0, 0, 0, 0},
		{"灯匠琥珀", "雷爆保留一层火，冷却 +1.5 秒", 0, 0, 0, 0, 30, 0},
		{"回声棱镜", "每层火加成 +2，初伤 −4", -4, 0, 0, 0, 0, 0},
		{"井底青焰", "火球 +3，冷却 −0.5 秒，步速 −3", 3, 0, 0, 0, -10, -3},
	},
	{
		{"角弓弦", "满弓 +9，硬直 +0.35 秒", 9, 7, 0, 0, 0, 0},
		{"缰绳腕扣", "诱导冷却 −1 秒，满弓 −5", -5, 0, 0, 0, -20, 0},
		{"穿木箭", "诱导箭 +15，硬直 +0.20 秒", 0, 4, 0, 0, 0, 0},
		{"麦秆羽", "步速 +3，满弓 −5", -5, 0, 0, 0, 0, 3},
		{"蛛丝弦", "半蓄至未满弓 +7，满弓 −9", -9, 0, 0, 0, 0, 0},
		{"车夫扳指", "诱导只需 8 拍，冷却 +1 秒", 0, 0, 0, 0, 20, 0},
		{"石封坠", "满弓 +6，步速 −3", 6, 0, 0, 0, 0, -3},
		{"井风翎", "硬直 −0.10 秒，步速 +2，冷却 +1.5 秒", 0, -2, 0, 0, 30, 2},
	},
}

func Catalog(job int) [8]Relic {
	if job < 1 || job > 3 {
		return [8]Relic{}
	}
	return relics[job-1]
}

func (p *Actor) bind(slot byte) {
	if slot < 1 || slot > 8 {
		return
	}
	r := Catalog(p.Kit.Job)[slot-1]
	p.Relic = slot
	p.Kit.Power += r.Power
	p.Kit.Interval += r.Interval
	p.Kit.Reach += r.Reach
	p.Kit.GuardWindow += r.Window
	p.Kit.Cooldown += r.Cooldown
	p.Stride = r.Speed
}

func (p *Actor) parryPower() int {
	bonus := 0
	if p.Insert == 1 {
		bonus = 7 + 7*p.Grade
	}
	if p.Relic == 7 {
		return 34 + bonus
	}
	return 14 + bonus
}
