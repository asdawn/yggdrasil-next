package night

// Ground 按落地后的毫秒分归属。5 秒前归本人，10 秒前归队，之后自由。
func Ground(elapsedMs int64, asker, owner, party string, sameParty bool) bool {
	switch {
	case elapsedMs < 5000:
		return asker == owner
	case elapsedMs < 10000:
		return sameParty && party != ""
	default:
		return true
	}
}

// Race 两个同拍请求只让先到的成功。
func Race(first, second string) (string, string) {
	return first, ""
}

// Inbox 满包的个人奖进柜，取出只成功一次。
type Inbox struct {
	Items []int
	Taken map[int]bool
}

func (n *Inbox) Take(i int) bool {
	if i < 0 || i >= len(n.Items) || n.Taken[i] {
		return false
	}
	if n.Taken == nil {
		n.Taken = map[int]bool{}
	}
	n.Taken[i] = true
	return true
}
