// Package careers defines the next five-class ruleset. It has no access to
// accounts, saves or the network. Keys identify stages, never player IDs.
package careers

import (
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/next/progress"
)

type Model struct {
	Key, Name, Base, Style string
	Tier, Job              int
	Passive                string
	Bonus                  [4]int // additive percent of attack, max HP, max MP and armor
}

type Path struct {
	Stages [3]string
	Tactic string
}

type Lesson struct {
	night.Skill
	Name, Effect string
	Level        int
}

type school struct {
	key, name, city, weapon, resource string
	plan                              progress.Axes
	spells                            [4][2]string
}

var schools = [...]school{
	{"warrior", "战士", "迈锡尼", "单剑", "热忱 · 贴身命中积累，重击或防守消耗", progress.Axes{3, 0, 2, 0}, [4][2]string{
		{"裂斩", "正面斩击，起手积攒热忱。"}, {"旋风扫", "横扫周围，优先在敌人聚拢时出手。"},
		{"跃斩", "向落点突进并打击周围目标。"}, {"战吼", "震击附近敌人，获得短时护盾。嘲讽受伤的普通怪物 2 秒，不改变已开始的攻击。"}}},
	{"mage", "魔法师", "奥瑟兰", "短杖", "共鸣 · 同系连击叠层，换系释放", progress.Axes{0, 0, 2, 3}, [4][2]string{
		{"火球", "命中后第 1、2 秒各附加一次 18% 余焰伤害。"}, {"雷爆", "在选定位置释放闪电，打击小群敌人。"},
		{"流星", "锁定落点，前摇结束一秒后陨星坠落。"}, {"冰陨", "以寒冰覆盖目标区域，适合阻断追击。"}}},
	{"archer", "弓手", "艾露森", "猎弓", "专注 · 站定蓄力，射击与侧移消耗", progress.Axes{0, 3, 2, 0}, [4][2]string{
		{"穿云箭", "直线贯穿前后排。"}, {"箭雨", "向同一片区域连续落下三波箭矢。"},
		{"凝神射击", "远距离瞄准优先目标。"}, {"风之步", "迅速变换射角，短暂保护自身。"}}},
	{"monk", "修士", "迈锡尼", "权杖", "圣能 · 命中与有效救助积蓄，强化祝福", progress.Axes{0, 0, 2, 3}, [4][2]string{
		{"圣击", "以自然光辉打击单体目标。"}, {"守护契约", "震击敌群并保护邻近队友。"},
		{"净水", "两道水波冲刷同一区域，支援近旁队友。"}, {"庇护", "展开屏障，同时对周围敌人造成伤害。"}}},
	{"assassin", "刺客", "艾露森", "影刃", "连击 · 交替命中积点，追击或续毒消耗", progress.Axes{0, 3, 2, 0}, [4][2]string{
		{"划影", "快速近身打击，开始连击。"}, {"烟幕", "向周围撒下烟幕，借机绕到目标侧面。"},
		{"错步", "沿选定直线切入，划过沿途敌人。"}, {"追记", "对标记区域进行两次连续追击。"}}},
}

// Format deliberately matches night.Skill: 20 ticks/s and 10,000 basis
// points. Multi-hit coefficient is per hit. Effects describe combat intent.
// The projection computes only the explicit segments, not conditional procs.
type promotion struct {
	parent, key, name, style, passive string
	bonus                             [4]int
	lesson                            Lesson
	tactic                            string
	plan                              progress.Axes
}

func spell(id int, name, text string, reach, cd, mana, coeff, wind, rec, kind, radius, width, cap int, offsets ...int) Lesson {
	return Lesson{Skill: night.Skill{ID: id, Reach: reach, CD: cd, MP: mana, Coeff: coeff, Wind: wind, Rec: rec, Kind: kind, R1: radius, R2: width, Cap: cap, Segs: offsets}, Name: name, Effect: text}
}

var promotions = []promotion{
	{"warrior", "swordsman", "剑士", "sword", "锋芒", [4]int{5, 2, 0, 0},
		spell(1105, "破阵连斩", "向前连斩两次，第二击沿原方向延伸。", 3400, 60, 600, 10600, 4, 6, 2, 3400, 700, 4, 0, 5), "近身追击", progress.Axes{4, 0, 1, 0}},
	{"swordsman", "oni", "剑鬼", "sword", "鬼心", [4]int{6, 1, 0, 0},
		spell(1106, "百鬼断空", "双刃对前方敌群交错斩击四次，末击收刀。", 3000, 98, 900, 8150, 5, 8, 1, 2400, 0, 5, 0, 3, 6, 10), "跃斩贴身，连斩追击，趁敌人硬直打完四段。", progress.Axes{4, 0, 1, 0}},
	{"warrior", "knight", "骑士", "knight", "铁壁", [4]int{1, 5, 0, 10},
		spell(1205, "盾墙反击", "举盾护卫两秒，向前推出盾击。", 2700, 68, 550, 18200, 3, 5, 2, 2700, 1050, 5, 0), "盾反护卫", progress.Axes{2, 0, 3, 0}},
	{"knight", "paladin", "圣骑士", "knight", "守誓", [4]int{2, 4, 0, 10},
		spell(1206, "圣裁", "展开护卫领域，以两道裁决波保护近旁同伴。", 3000, 100, 850, 14100, 6, 7, 1, 3000, 0, 7, 0, 7), "站住窄口，盾墙挡住首轮，再用圣裁覆盖队友。", progress.Axes{2, 0, 3, 0}},
	{"mage", "magister", "魔导师", "arcane", "聚能", [4]int{4, 0, 8, 0},
		spell(2105, "烈焰风暴", "两次火焰脉冲覆盖目标区。", 6000, 76, 770, 12300, 6, 6, 1, 2100, 0, 7, 0, 8), "元素叠层", progress.Axes{0, 0, 1, 4}},
	{"magister", "archmage", "魔导王", "arcane", "天象", [4]int{5, 0, 6, 0},
		spell(2106, "星界崩落", "在同一落点连续引爆火、雷、冰三枚星核。", 6500, 115, 1100, 12600, 9, 8, 1, 3000, 0, 8, 0, 6, 12), "先铺火区，趁敌人聚拢时施放星界崩落。", progress.Axes{0, 0, 1, 4}},
	{"mage", "necromancer", "亡灵法师", "undead", "葬仪", [4]int{2, 3, 5, 0},
		spell(2205, "魂契", "召来两名骨卫轮流攻击诅咒目标。重复施法刷新现有契约。", 5600, 86, 740, 5500, 6, 5, 0, 0, 0, 1, 0, 14, 28, 42), "召唤集火", progress.Axes{0, 0, 2, 3}},
	{"necromancer", "lich", "巫妖王", "undead", "寒冕", [4]int{3, 3, 4, 0},
		spell(2206, "霜墓军团", "五轮亡魂冲击诅咒区，继承施法者攻击。", 6000, 114, 990, 6900, 7, 6, 1, 2750, 0, 6, 0, 10, 20, 30, 40), "骨卫锁定精英，霜墓压制其周围的援军。", progress.Axes{0, 0, 2, 3}},
	{"archer", "shooter", "射手", "shot", "鹰眼", [4]int{5, 0, 4, 0},
		spell(3105, "贯心箭", "拉满弓弦，贯穿一条狭长射线。", 7500, 54, 530, 19100, 7, 4, 2, 7500, 430, 5, 0), "远程穿透", progress.Axes{0, 4, 1, 0}},
	{"shooter", "marksman", "神射手", "shot", "必中之矢", [4]int{5, 2, 0, 0},
		spell(3106, "天隼一矢", "蓄力后射出一支高威力穿甲箭，优先击杀后排。", 8200, 98, 850, 34400, 10, 6, 2, 8200, 420, 4, 0), "站定蓄力，让精英和护卫位于同一条射线上。", progress.Axes{0, 4, 1, 0}},
	{"archer", "ranger", "游侠", "wind", "林间步", [4]int{2, 4, 0, 4},
		spell(3205, "绊索圈", "布下绊索，半秒后触发并束缚普通敌人两秒。", 5400, 68, 520, 18300, 3, 4, 1, 2150, 0, 6, 10), "游射陷阱", progress.Axes{0, 3, 2, 0}},
	{"ranger", "windrunner", "风行者", "wind", "逐风", [4]int{4, 2, 3, 0},
		spell(3206, "逐风连射", "调整射角，连续发出四轮箭矢。", 6400, 85, 780, 7425, 3, 4, 1, 2100, 0, 6, 0, 4, 8, 12), "退到绊索另一侧，侧移避开冲锋，再回身齐射。", progress.Axes{0, 3, 2, 0}},
	{"monk", "priest", "神官", "priest", "祈愿", [4]int{2, 3, 6, 0},
		spell(4105, "晨祷", "释放光波，引导附近队友恢复施法者攻击力的 65%。", 5000, 72, 720, 18800, 6, 6, 1, 2100, 0, 6, 0), "队伍支援", progress.Axes{0, 0, 2, 3}},
	{"priest", "sunpriest", "日耀祭司", "sun", "熔光", [4]int{5, 1, 3, 0},
		spell(4106, "日轮礼赞", "灼烧四次，同区六格内队友攻击提升 6%，持续三秒。", 5800, 110, 990, 7600, 7, 7, 1, 2600, 0, 7, 0, 12, 24, 36), "晨祷稳住队伍，队友准备爆发时展开日轮。", progress.Axes{0, 0, 1, 4}},
	{"priest", "moonpriest", "月辉祭司", "moon", "潮汐", [4]int{1, 5, 6, 0},
		spell(4206, "月海圣域", "月光打击敌人两次，给六格内队友施加施法者生命上限 8% 的四秒护盾。", 5100, 104, 930, 11700, 4, 6, 1, 2700, 0, 7, 0, 10), "在首领重击前开月盾，受击后用晨祷抬血。", progress.Axes{0, 0, 3, 2}},
	{"assassin", "slayer", "暗杀者", "shadow", "藏锋", [4]int{5, 2, 0, 0},
		spell(5105, "潜影背刺", "借烟幕潜行突进，从背后命中时额外增伤 15%。", 3200, 61, 570, 19700, 3, 5, 0, 0, 0, 1, 0), "潜行刺杀", progress.Axes{0, 4, 1, 0}},
	{"slayer", "dancer", "影舞者", "shadow", "残影", [4]int{6, 1, 0, 0},
		spell(5106, "刹那影舞", "围绕目标连击五次，完成后撤回起手侧。", 2950, 95, 850, 6600, 3, 5, 1, 1650, 0, 3, 0, 3, 6, 9, 12), "烟幕绕背，背刺起手，影舞结束后错步脱身。", progress.Axes{0, 4, 1, 0}},
	{"assassin", "toxicant", "毒师", "poison", "淬毒", [4]int{3, 3, 3, 0},
		spell(5205, "蝎尾淬毒", "附着一份毒素，共五跳。再次附毒刷新持续时间。", 3100, 70, 570, 4400, 3, 4, 0, 0, 0, 1, 0, 14, 28, 42, 56), "持续毒伤", progress.Axes{0, 3, 2, 0}},
	{"toxicant", "plague", "瘟疫使者", "poison", "蚀骨", [4]int{4, 2, 4, 0},
		spell(5206, "翠雾蔓延", "释放六轮毒雾，单体也能吃满。扩散产生的毒素不能再次扩散。", 4300, 106, 850, 5480, 4, 5, 1, 2500, 0, 6, 0, 14, 28, 42, 56, 70), "先给精英挂毒，等增援聚拢再引发范围扩散。", progress.Axes{0, 3, 2, 0}},
}
