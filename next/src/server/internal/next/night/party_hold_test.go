package night

import (
	"slices"
	"testing"
)

func TestPartyOrderAfterReconnect(t *testing.T) {
	var p Party
	if p.Join("") || !p.Join("a") || !p.Join("b") || !p.Join("c") || p.Join("b") {
		t.Fatal("invalid admission")
	}
	p.DisconnectAt("a", 101)
	p.DisconnectAt("b", 102)
	if p.Leader != "c" || p.Join("b") || !p.RejoinAt("b", 103) || p.Leader != "b" || !slices.Equal(p.Members, []string{"b", "c"}) {
		t.Fatal("acting leader ignores join order", p)
	}
	p.DisconnectAt("b", 104)
	p.DisconnectAt("a", 105) // 重复断线不续保。
	if p.RejoinAt("a", 60101) || p.Leader != "c" || !p.RejoinAt("b", 60103) || p.Leader != "c" {
		t.Fatal("original expired, earliest online member should become permanent", p)
	}
	p.Leave("c")
	if p.Leader != "b" || !p.Join("a") || p.Leader != "b" {
		t.Fatal("former leader stole authority", p)
	}
	p.DisconnectAt("b", 70000)
	p.DisconnectAt("a", 70001)
	if !p.Expire(130000) || p.Leader != "" || p.Empty() || !p.RejoinAt("a", 130000) || p.Leader != "a" {
		t.Fatal("nominal leader lost", p)
	}
}
