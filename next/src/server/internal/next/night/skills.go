package night

// 书号来自 items.toml。职业号是协议号，不是展开序。
var books = map[int]int{
	2200012: 102, 2200013: 103, 2200014: 104,
	2200032: 202, 2200033: 203, 2200034: 204,
	2200022: 302, 2200023: 303, 2200024: 304,
	2200042: 402, 2200043: 403, 2200044: 404,
	2200052: 502, 2200053: 503, 2200054: 504,
	2200062: 202, 2200063: 203, 2200064: 204, // legacy mage books
}

// Learn 是一个人的已学和已装。槽 1 起步，2/3/4 要等级和书，5/6 要转职。
type Learn struct {
	Job      int
	Level    int
	Known    map[int]bool
	Bar      [6]int
	Held     map[int]int
	Advanced int
}

func NewLearn(job int) Learn {
	id := job*100 + 1
	return Learn{Job: job, Level: 1, Known: map[int]bool{id: true}, Bar: [6]int{id}, Held: map[int]int{}}
}

// KeepBook 把书留在身上。等级不够不学，重复读不消耗、不涨。
func (l *Learn) KeepBook(tpl int) string {
	skill, ok := books[tpl]
	if !ok || skill/100 != l.Job {
		return "wrong"
	}
	if l.Known[skill] {
		return "again"
	}
	need := skill % 100
	if l.Level < gate(need) {
		l.Held[tpl] = 1
		return "held"
	}
	if l.Held[tpl] > 0 {
		l.Held[tpl]--
	}
	l.Known[skill] = true
	return "learned"
}

func gate(index int) int {
	switch index {
	case 2:
		return 10
	case 3:
		return 20
	case 4:
		return 30
	default:
		return 1
	}
}

// Equip 把已学技能放进槽。第五槽要一转，第六槽要二转。
func (l *Learn) Equip(slot, skill int) bool {
	if slot < 1 || slot > 6 || !l.Known[skill] || skill/100 != l.Job {
		return false
	}
	if slot >= 5 && l.Advanced < slot-4 {
		return false
	}
	if skill%100 > 1 && l.Level < gate(skill%100) {
		return false
	}
	for i := range l.Bar {
		if l.Bar[i] == skill {
			l.Bar[i] = 0
		}
	}
	l.Bar[slot-1] = skill
	return true
}
