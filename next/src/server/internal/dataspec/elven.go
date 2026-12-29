package dataspec

// ElvenRow.Order indexes the immutable lexicon, never client-provided item IDs.
type ElvenRow struct {
	ID         int
	Name, Stat string
	Value      int
	PairStat   string
	PairValue  int
	Fee        int
	Order      []int
}

const (
	FirstElven = 2100101
	FirstCharm = 2100131
	LastCharm  = 2100136
)

// ElvenFormula matches the entire sequence (six bits per nonzero letter).
// Reject unknown letters, prefixes, suffixes and mismatched output quotes.
func ElvenFormula(pattern int64, output int, fee int64) ([]int, bool) {
	if output < FirstElven || output > LastCharm {
		return nil, false
	}
	row := elvenTable[output-FirstElven+6]
	if row.ID != output || fee != int64(row.Fee) {
		return nil, false
	}
	var want int64
	ids := make([]int, len(row.Order))
	for i, n := range row.Order {
		want = want<<6 | int64(n+1)
		ids[i] = elvenTable[n].ID
	}
	return ids, pattern == want
}

func ElvenCharm(tpl int) (string, int) {
	if tpl < FirstCharm || tpl > LastCharm {
		return "", 0
	}
	row := elvenTable[tpl-FirstElven+6]
	return row.Stat, row.Value
}

func elvenFit(r NextRuneRules, base int, holes []int) (RuneLayout, bool) {
	i := holes[0] - FirstElven
	if i < 0 || i >= FirstCharm-FirstElven || len(holes) > 2 {
		return RuneLayout{}, false
	}
	group := [...]string{"bow", "shield", "focus"}[i%6/2]
	if locked := groupForBase(r, base); locked != "" && locked != group {
		return RuneLayout{}, false
	}
	main := elvenTable[6+i]
	out := RuneLayout{Group: group, Stats: map[string]int{main.Stat: main.Value}}
	if len(holes) == 2 {
		partner := elvenTable[6+(i^1)]
		if holes[1] != partner.ID {
			return RuneLayout{}, false
		}
		out.Stats[partner.Stat] += partner.Value
		if i%2 == 0 {
			out.Combo = main.Name + "·" + partner.Name
			out.Stats[main.PairStat] += main.PairValue
		}
	}
	return out, true
}
