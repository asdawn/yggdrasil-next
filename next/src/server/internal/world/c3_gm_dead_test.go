// c3_gm_dead_test.go — GM level 不许留"满血行尸"（robot p2e2e flaky 的根因锚）。
//
// 背景：草原围死后 GM level 把 HP 拉满但 Dead 未清 → onActionCmd case1 的
// `if e.Dead { return }` 吞掉一切攻击/对话，机器人和 GM 玩家都表现为"活着但不响应"。
// 修法：level 撞尸体先走 respawnPlayer（回出生点、清战斗态）再补满血蓝。
// 对照口径：heal 对尸体**仍然无效**是刻意设计（P5：尸体不回血，复活走 act=9），这条也钉住。
package world

import (
	"testing"
)

func TestC3GmLevelRevivesDead(t *testing.T) {
	field := pvpMap(t, "royalia")
	e, snk := pvpEnt(t, field, "Ann", 1, 10, 10)

	// 造尸：与 applyHit 致死后的现场一致（Dead=true、HP=0）
	inActor(t, field, func(m *Map) {
		e.Dead = true
		e.HP = 0
	})

	inActor(t, field, func(m *Map) {
		m.onGmCmd(cmd{kind: cmdGm, eid: e.EID, gm: "level 80"})
	})
	inActor(t, field, func(m *Map) {
		if e.Dead {
			t.Error("GM level 后仍 Dead（满血行尸：攻击/对话会被 case1 吞）")
		}
		if e.HP != e.MaxHP || e.MP != e.MaxMP {
			t.Errorf("level 后应满血蓝：%d/%d %d/%d", e.HP, e.MaxHP, e.MP, e.MaxMP)
		}
		if e.X != field.Birth[0] || e.Y != field.Birth[1] {
			t.Errorf("复活应回出生点：(%v,%v) vs %v", e.X, e.Y, field.Birth)
		}
	})
	// 下行齐套：char_info + self_update（客户端只读 char_info 会把血条留在 0）
	if len(snk.charInfos()) == 0 {
		t.Error("level 后未下发 char_info")
	}
	if len(snk.selfs) == 0 {
		t.Error("level 复活后未下发 self_update（客户端血条不会回满）")
	}
}

func TestC3GmHealKeepsCorpseStrict(t *testing.T) {
	// 反向锚：heal 对尸体不回血（复活只走 act=9 / level），别把"尸体也能奶"改顺回来。
	field := pvpMap(t, "royalia")
	e, _ := pvpEnt(t, field, "Bob", 10, 10, 10)
	inActor(t, field, func(m *Map) {
		e.Dead = true
		e.HP = 0
	})
	inActor(t, field, func(m *Map) {
		m.onGmCmd(cmd{kind: cmdGm, eid: e.EID, gm: "heal"})
		if !e.Dead {
			t.Error("GM heal 不该复活尸体")
		}
		if e.HP != 0 {
			t.Errorf("尸体 heal 后 HP=%d，应仍为 0", e.HP)
		}
	})
}
