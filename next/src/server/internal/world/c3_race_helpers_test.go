package world

// P6 C3 -race 修：地图 actor 每拍都在写实体的 X/Y/HP/char.*，
// 测试协程在外面裸读（waitFor 轮询、dist 量距、直接断言字段）全是 DATA RACE。
// 规矩统一成一条：**要看现场，就进 actor 看**——fn 丢进 cmdCall 同步执行再回来。
//
//	fn 里禁止 t.Fatal/t.Fatalf（非测试协程）；要断言就把值拷出来，回测试协程再判。

import (
	"testing"
	"time"
)

// actorGet 把 fn 丢进地图 actor 同步执行（无 t 版：waitFor/waitWorld 轮询闭包里用）。
// 返回 false = actor 已停或 1s 没回执（轮询语境下当作"条件还没成立"继续等即可）。
// pvpMap 这类手工图不起 actor（cmds=nil）：本来就是测试单线程，直接内联跑。
func actorGet(m *Map, fn func(*Map)) bool {
	if m.cmds == nil {
		fn(m)
		return true
	}
	reply := make(chan error, 1)
	return m.postWait(cmd{kind: cmdCall, fn0: fn, reply: reply}, time.Second) == nil
}

// inActor 同 actorGet，但用在测试正文：拿不到回执直接 Fatal（actor 死了后面全没意义）。
func inActor(t *testing.T, m *Map, fn func(*Map)) {
	t.Helper()
	if !actorGet(m, fn) {
		t.Fatalf("inActor(%s)：actor 1s 内没回执（已停或饱和）", m.Key)
	}
}
