package night

import "testing"

// 形状纯函数口径抄 C03 §1/§5：圆按中心距离平方，线按非负前向投影再垂距平方，
// 距离升序、同距 EID 升序，先截人数再判命中。全整数、确定性。
func TestShapePickCircleLine(t *testing.T) {
	circ := Shape{Kind: KindCircle, R1: 2000, Cap: 2}
	cands := []Cand{
		{Eid: 3, X: 10000, Y: 12000}, // 距离 2 格内
		{Eid: 1, X: 12000, Y: 10000}, // 同距，EID 小者先
		{Eid: 2, X: 13000, Y: 10000}, // 圆外（3>2）
		{Eid: 4, X: 10000, Y: 11000}, // 最近
	}
	got := circ.Pick(10000, 10000, 0, cands)
	if len(got) != 2 || got[0].Eid != 4 || got[1].Eid != 1 {
		t.Fatalf("圆命中集错：%v", got)
	}
	// 圆边界：dx=2,dy=0 在 r=2000（2 格）内；dx=2,dy=1 距离平方 5>4 出圈。
	b := circ.Pick(0, 0, 0, []Cand{{Eid: 7, X: 2000, Y: 0}, {Eid: 8, X: 2000, Y: 1000}})
	if len(b) != 1 || b[0].Eid != 7 {
		t.Fatalf("圆边界错：%v", b)
	}

	line := Shape{Kind: KindLine, R1: 6000, R2: 500, Cap: 4}
	// 朝东（dir=2）：前向 6 格、半宽 0.5 格的闭矩形。
	lc := []Cand{
		{Eid: 1, X: 5000, Y: 0},    // 走廊中
		{Eid: 2, X: -3000, Y: 0},   // 身后，前向投影负
		{Eid: 3, X: 5000, Y: 1000}, // 垂距 1 格 > 半宽
		{Eid: 4, X: 7000, Y: 0},    // 超长
		{Eid: 5, X: 6000, Y: 0},    // 端点含
	}
	got = line.Pick(0, 0, 2, lc)
	if len(got) != 2 || got[0].Eid != 1 || got[1].Eid != 5 {
		t.Fatalf("线命中集错：%v", got)
	}
	// 斜向（dir=1 NE）：投影按未归一向量折算，(3,3) 在走廊、(3,-3) 不在。
	got = line.Pick(0, 0, 1, []Cand{{Eid: 9, X: 3000, Y: 3000}, {Eid: 10, X: 3000, Y: -3000}})
	if len(got) != 1 || got[0].Eid != 9 {
		t.Fatalf("斜向线错：%v", got)
	}
	// 截人数：cap=2 时第三个被截。
	got = Shape{Kind: KindCircle, R1: 9000, Cap: 2}.Pick(0, 0, 0, []Cand{{Eid: 1, X: 1000, Y: 0}, {Eid: 2, X: 2000, Y: 0}, {Eid: 3, X: 3000, Y: 0}})
	if len(got) != 2 || got[1].Eid != 2 {
		t.Fatalf("截人数错：%v", got)
	}
	// 确定性：同输入两次一致。
	a1 := circ.Pick(10000, 10000, 4, cands)
	a2 := circ.Pick(10000, 10000, 4, cands)
	if len(a1) != len(a2) {
		t.Fatal("不确定性")
	}
}

func TestSelectedAreaOrder(t *testing.T) {
	for _, tt := range []struct {
		name             string
		kind, x, y, want int
	}{
		{"circle", KindCircle, 3000, 0, 3},
		{"arc", KindArc, 2000, 1000, 3},
		{"moved_out", KindCircle, 3000, 1, 1},
		{"behind", KindArc, -1000, 0, 1},
		{"piercing", KindLine, 3000, 0, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sh := Shape{Kind: tt.kind, R1: 3000, R2: 500, Cap: 2}
			c := []Cand{{Eid: 1, X: 1000}, {Eid: 2, X: 2000}, {Eid: 3, X: tt.x, Y: tt.y, Selected: true}}
			got := sh.Pick(0, 0, 2, c)
			if len(got) != 2 || int(got[0].Eid) != tt.want || (tt.want == 3 && got[1].Eid != 1) || (tt.want == 1 && got[1].Eid != 2) {
				t.Fatal(got)
			}
		})
	}
}

func TestDirTo(t *testing.T) {
	cases := []struct{ x, y, want int }{
		{0, 3, 0}, {2, 2, 1}, {3, 0, 2}, {2, -2, 3}, {0, -3, 4}, {-2, -2, 5}, {-3, 0, 6}, {-2, 2, 7},
		{1, 5, 0}, {5, 1, 2}, {0, 0, 0},
	}
	for _, c := range cases {
		if g := DirTo(0, 0, c.x, c.y); g != c.want {
			t.Fatalf("DirTo(%d,%d)=%d 想 %d", c.x, c.y, g, c.want)
		}
	}
}

// 十二行的后摇与形状逐项对 C03 §3 原表（前/后/CD 与形状/人数列）。
func TestSkillRecShapeTable(t *testing.T) {
	want := map[int]Skill{
		101: {Wind: 4, Rec: 5, Kind: KindPoint},
		102: {Wind: 6, Rec: 7, Kind: KindCircle, R1: 2000, Cap: 6},
		103: {Wind: 6, Rec: 6, Kind: KindCircle, R1: 1500, Cap: 4},
		104: {Wind: 3, Rec: 5, Kind: KindCircle, R1: 3000, Cap: 6},
		201: {Wind: 5, Rec: 5, Kind: KindPoint},
		202: {Wind: 4, Rec: 6, Kind: KindCircle, R1: 1500, Cap: 4},
		203: {Wind: 8, Rec: 6, Kind: KindCircle, R1: 2000, Cap: 8},
		204: {Wind: 7, Rec: 6, Kind: KindCircle, R1: 2000, Cap: 6},
		301: {Wind: 4, Rec: 5, Kind: KindLine, R1: 6000, R2: 500, Cap: 4},
		302: {Wind: 6, Rec: 6, Kind: KindCircle, R1: 2000, Cap: 6},
		303: {Wind: 4, Rec: 7, Kind: KindPoint},
		304: {Wind: 1, Rec: 3, Kind: KindPoint},
	}
	for id, w := range want {
		s, ok := SkillOf(id)
		if !ok {
			t.Fatalf("缺 %d", id)
		}
		if s.Wind != w.Wind || s.Rec != w.Rec || s.Kind != w.Kind || s.R1 != w.R1 || s.R2 != w.R2 || s.Cap != w.Cap {
			t.Fatalf("%d 行抄错：%+v 想 %+v", id, s, w)
		}
	}
}
