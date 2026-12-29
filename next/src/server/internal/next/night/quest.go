package night

// Hunt 同时数魔兽和兽牙，互不代替。
type Hunt struct {
	Beasts int
	Fangs  int
	Book2  bool
	Book3  bool
	Book4  bool
	Choice string
}

func (h *Hunt) Beast()      { h.Beasts++ }
func (h *Hunt) Fang()       { h.Fangs++ }
func (h *Hunt) Ready() bool { return h.Beasts >= 10 && h.Fangs >= 5 }

// ChooseKit 在站定和走动里选一件，并发第二本。
func (h *Hunt) ChooseKit(which string) bool {
	if h.Book2 || (which != "stand" && which != "move") || !h.Ready() {
		return false
	}
	h.Choice = which
	h.Book2 = true
	return true
}

// Third 路口或护送只给一次第三本。
func (h *Hunt) Third(event string) bool {
	if h.Book3 || (event != "clear" && event != "escort") {
		return false
	}
	h.Book3 = true
	return true
}

// Fourth 西井回城交付第四本，重复事件不再给。
// Pay 确认前不扣 AQUA。小瓶生命药是 100。
func Pay(coins, price int, confirmed bool) (int, bool) {
	if !confirmed || price < 0 || coins < price {
		return coins, false
	}
	return coins - price, true
}

func (h *Hunt) Fourth() bool {
	if h.Book4 {
		return false
	}
	h.Book4 = true
	return true
}
