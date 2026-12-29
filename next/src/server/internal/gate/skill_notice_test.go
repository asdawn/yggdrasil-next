package gate

import (
	"strings"
	"testing"

	"reliquia/server/internal/contract"
	"reliquia/server/internal/next/progress"
	"reliquia/server/internal/wire"
)

// The player sees the newly enabled slot in SELF before any message.
func checkSkillNotice(t *testing.T, n *nxConn, mask byte, want string) {
	t.Helper()
	var seen, ended bool
	var got []string
	for len(n.out) > 0 {
		f, _, err := wire.Decode(<-n.out)
		if err != nil {
			t.Fatal(err)
		}
		switch f.ID {
		case wire.MsgSelf:
			fields, _ := wire.Parse(f.Body)
			slots, _ := u8(wire.FieldMap(fields)[32])
			if slots != mask {
				t.Fatal("visible skills", slots, mask)
			}
			seen = true
		case wire.MsgEnd:
			ended = true
		case wire.MsgText:
			fields, _ := wire.Parse(f.Body)
			m := wire.FieldMap(fields)
			cid, ok := qOf(m, 3)
			name, _ := wire.Str(m[5])
			text, _ := wire.Str(m[6])
			if !seen || !ended || !ok || cid != 0 || name != "技能" {
				t.Fatal("premature or wrong notice", name, text)
			}
			got = append(got, text)
		}
	}
	if !seen || !ended || len(got) > 1 {
		t.Fatal("incomplete snapshot or duplicate notice", seen, ended, got)
	}
	if want == "" && len(got) > 0 || want != "" && (len(got) == 0 || !strings.Contains(got[0], want)) {
		t.Fatalf("level %d mask %d notice %v expected %q", n.act.level, mask, got, want)
	}
}

func TestHeroSkillNotice(t *testing.T) {
	n, other := heroFieldFixture(t)
	checkSkillNotice(t, n, 1, "")
	add := func(goal int) {
		t.Helper()
		a := n.act
		diff := progress.Total(goal) - progress.Total(a.level) - a.training.XP
		if !n.trainField(progress.Reward{XP: (diff + 1) / 2}, nil, nil) || a.level != goal {
			t.Fatal("hero XP", goal, a.training)
		}
	}
	add(9)
	checkSkillNotice(t, n, 1, "")
	add(10)
	checkSkillNotice(t, n, 9, "第4招")
	n.writeSnapshot()
	checkSkillNotice(t, n, 9, "")
	add(30)
	checkSkillNotice(t, n, 15, "第2、3招")
	add(140)
	checkSkillNotice(t, n, 63, "第5、6招")
	if len(other.out) != 0 {
		t.Fatal("private notice leaked")
	}
}

func TestBookAndProofSkillNotice(t *testing.T) {
	_, _, players := mazeFixture(t)
	n := players[0]
	a := n.act
	show := func(level int, mask byte, notice string) {
		t.Helper()
		a.level = level
		n.writeSnapshot()
		checkSkillNotice(t, n, mask, notice)
	}
	a.hunt.Book2 = true
	show(9, 1, "")
	show(10, 3, "第2招")
	show(20, 3, "")
	a.hunt.Book3 = true
	show(20, 7, "") // client shows the book receipt
	show(140, 7, "")
	a.advances = 32
	show(140, 7, "")
	a.advances |= 16
	show(140, 55, "第5、6招")
	show(140, 55, "")
	n.offered &^= contract.BitFieldUI
	a.hunt.Book4 = true
	show(141, 0, "")
}
