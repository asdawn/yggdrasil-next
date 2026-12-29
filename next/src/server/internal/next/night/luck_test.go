package night

import "testing"

// TestDropLuckCurve 照 I01 §5 的表例断言幸运曲线与 FinalBP 的逐项阈值。
func TestDropLuckCurve(t *testing.T) {
	// 表例：x=0/100/500/1000 的 Q 依次 0/1182/2755/2980。
	for _, c := range []struct{ x, q int }{{0, 0}, {100, 1182}, {500, 2755}, {1000, 2980}} {
		if got := LuckQ(c.x); got != c.q {
			t.Fatalf("LuckQ(%d)=%d 应为 %d", c.x, got, c.q)
		}
	}
	// 域 [0,1000]：越域夹住，不放行。
	if LuckQ(-5) != 0 || LuckQ(2000) != 2980 {
		t.Fatal("luck 越域应夹到 [0,1000]")
	}
	// luck=0：FinalBP 就是基础行，白为余量。
	h := QualityRowBP(false)
	if FinalBP(h, 0) != h {
		t.Fatal("luck=0 应原样返回 H 行")
	}
	// 表例：H 的 (金,蓝,绿,白) 在 x=100/500/1000 依次
	// (111,1118,2236,6535)/(127,1275,2551,6047)/(129,1298,2596,5977)。
	for _, c := range []struct {
		x    int
		want [4]int
	}{
		{100, [4]int{111, 1118, 2236, 6535}},
		{500, [4]int{127, 1275, 2551, 6047}},
		{1000, [4]int{129, 1298, 2596, 5977}},
	} {
		a := FinalBP(h, c.x)
		if [4]int{a[3], a[4], a[5], a[6]} != c.want {
			t.Fatalf("x=%d H 行 (金,蓝,绿,白)=%v 应为 %v", c.x, [4]int{a[3], a[4], a[5], a[6]}, c.want)
		}
	}
	// 遍历 0..1000 幸与 H/E 两行（I01 §8）：总和恒 10000、白 >0、零仍零、
	// 相对顶 10000a≤13000b。
	for _, elite := range []bool{false, true} {
		b := QualityRowBP(elite)
		for x := 0; x <= 1000; x++ {
			a := FinalBP(b, x)
			sum := 0
			for i := range a {
				sum += a[i]
				if b[i] == 0 && a[i] != 0 {
					t.Fatalf("elite=%v x=%d 桶 %d 零档被抬成 %d", elite, x, i, a[i])
				}
				if b[i] > 0 && 10000*a[i] > 13000*b[i] {
					t.Fatalf("elite=%v x=%d 桶 %d 越过相对顶 a=%d b=%d", elite, x, i, a[i], b[i])
				}
			}
			if sum != 10000 || a[6] <= 0 {
				t.Fatalf("elite=%v x=%d 总和 %d 白 %d", elite, x, sum, a[6])
			}
		}
	}
}

// TestDropLuckGearBounds 断言 RollGear 的命中线与品质桶边界：
// luck=0 与抬幸后的分界都照表阈值。
func TestDropLuckGearBounds(t *testing.T) {
	// 命中线（通权重）：普通 0..299，精英 0..2999；越线与负值不中。
	for _, c := range []struct {
		roll int
		el   bool
		ok   bool
	}{{299, false, true}, {300, false, false}, {2999, true, true}, {3000, true, false}, {-1, false, false}} {
		if _, got := RollGear(c.roll, 5000, c.el, 0); got != c.ok {
			t.Fatalf("RollGear(%d,elite=%v) ok=%v 应为 %v", c.roll, c.el, got, c.ok)
		}
	}
	// luck=0，H 行桶界：金 [0,100)、蓝 [100,1100)、绿 [1100,3100)、白 [3100,10000)。
	for _, c := range []struct{ r, q int }{{0, QGold}, {99, QGold}, {100, QBlue}, {1099, QBlue}, {1100, QGreen}, {3099, QGreen}, {3100, QWhite}, {9999, QWhite}} {
		if q, ok := RollGear(0, c.r, false, 0); !ok || q != c.q {
			t.Fatalf("luck=0 r=%d 品质 %d(ok=%v) 应为 %d", c.r, q, ok, c.q)
		}
	}
	// 顶幸 luck=1000，H 行 (金,蓝,绿)=(129,1298,2596)：I01 例 r=128/129 分金/蓝。
	for _, c := range []struct{ r, q int }{{128, QGold}, {129, QBlue}, {1426, QBlue}, {1427, QGreen}, {4022, QGreen}, {4023, QWhite}} {
		if q, ok := RollGear(0, c.r, false, 1000); !ok || q != c.q {
			t.Fatalf("luck=1000 r=%d 品质 %d(ok=%v) 应为 %d", c.r, q, ok, c.q)
		}
	}
	// luck=100，H 行 (金,蓝,绿)=(111,1118,2236)。
	for _, c := range []struct{ r, q int }{{110, QGold}, {111, QBlue}, {1228, QBlue}, {1229, QGreen}, {3464, QGreen}, {3465, QWhite}} {
		if q, ok := RollGear(0, c.r, false, 100); !ok || q != c.q {
			t.Fatalf("luck=100 r=%d 品质 %d(ok=%v) 应为 %d", c.r, q, ok, c.q)
		}
	}
	// luck=0，E 行 (卓,套,金,蓝,绿)=(150,100,600,1700,2200)：卓/套同为青 5。
	for _, c := range []struct{ r, q int }{{0, QCyan}, {149, QCyan}, {150, QCyan}, {249, QCyan}, {250, QGold}, {849, QGold}, {850, QBlue}, {2549, QBlue}, {2550, QGreen}, {4749, QGreen}, {4750, QWhite}} {
		if q, ok := RollGear(0, c.r, true, 0); !ok || q != c.q {
			t.Fatalf("E 行 luck=0 r=%d 品质 %d(ok=%v) 应为 %d", c.r, q, ok, c.q)
		}
	}
	// 确定性：同一输入重复得到同一结果。
	q1, ok1 := RollGear(123, 456, true, 77)
	q2, ok2 := RollGear(123, 456, true, 77)
	if q1 != q2 || ok1 != ok2 {
		t.Fatal("RollGear 应确定")
	}
	// 通权重与药行权重照 M1_掉落表。
	if GearRowBP(false) != 300 || GearRowBP(true) != 3000 {
		t.Fatal("装备行通权重不对")
	}
	if PotRowBP != [3]int{1200, 800, 8000} {
		t.Fatal("药行互斥权重不对")
	}
}
