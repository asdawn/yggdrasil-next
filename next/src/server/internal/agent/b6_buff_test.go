// b6_buff_test.go — P6 B6-4 消耗品与增益的网络侧锚点（曲线与闸门在 world/b6_buff_test.go 钉死）。
//
// 端到端只看三件事，它们必须走真连接才成立：
// ① 治疗走的是 **self_update**（不是 char_info）——只盯 char_info 会永远读成"喝了没反应"；
// ② 增益帧 0x108F 真能编解码并到端（src/kind/val/时长），且面板随 char_info 重发；
// ③ 到期由服务端推 remain=0 收尾并让面板回落（客户端倒计时只是视觉，不是裁决）。
//
// 取证走 GM use / GM hurt / GM buff expire 三条：窗口版右键受前台锁（B6-3 教训），
// 且"靠怪打出血口"不稳定——造伤口与喝药都必须是确定性指令。
package agent_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"reliquia/server/internal/gen"
)

func itemID(t *testing.T, key string) uint16 {
	t.Helper()
	var spec dataspecLoader
	s := spec.load(t)
	for i := range s.Get().Items.Item {
		if it := &s.Get().Items.Item[i]; it.Key == key {
			return uint16(it.ID)
		}
	}
	t.Fatalf("items.toml 缺 %s（本锚用真行，不能凭空造 id）", key)
	return 0
}

// giveSlot 发一件东西并回它落到的背包格（give 之后 bag_delta 是唯一可靠的落格证据）。
func giveSlot(t *testing.T, c *client, key string, qty int) int {
	t.Helper()
	id := itemID(t, key)
	gmOf(c, "give "+key+" 0 "+strconv.Itoa(qty))
	_, m := c.waitFor(3*time.Second, func(mid uint16, x any) bool {
		bd, ok := x.(*gen.BagDelta)
		return ok && mid == gen.MsgBagDelta && bd.Zone == 0 && bd.ItemId == id
	})
	if m == nil {
		t.Fatalf("give %s 后没收到 bag_delta", key)
	}
	return int(m.(*gen.BagDelta).Slot)
}

func TestB64ConsumableAndBuffEndToEnd(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, stop := startGateMaps(t, s, t.TempDir(), "royalia") // 王都=无怪安全图：野外那一刀会把"满血"这个前提悄悄改掉
	defer stop()
	c, self := enter(t, addr, "buff_e2e", "BuffE2E", 1)
	defer c.conn.Close()
	if self.Eid == 0 {
		t.Fatal("进场没拿到 entity_self")
	}
	collect(c, 600*time.Millisecond) // 清掉进场那一推（entity_add/bag 全量）

	// ① 治疗：制造缺口 → GM use 走 bag_op 4 同一条入口 → 血涨、格子数量掉、有 toast
	gmOf(c, "heal")
	collect(c, 400*time.Millisecond)
	gmOf(c, "hurt 20")
	low := collect(c, 600*time.Millisecond).lastHP()
	if low <= 0 {
		t.Fatal("GM hurt 没回 self_update（血线取不到）")
	}
	// 先备齐两瓶再连发两次。中间收帧和加载物品表会耗掉 1200ms 的公共冷却。
	slot := giveSlot(t, c, "potion_hp_s", 1)
	c2 := giveSlot(t, c, "potion_mp_s", 1)
	collect(c, 300*time.Millisecond)
	gmOf(c, "use "+strconv.Itoa(slot))
	gmOf(c, "use "+strconv.Itoa(c2))
	after := collect(c, 900*time.Millisecond)
	if after.lastHP() <= low {
		t.Fatalf("喝药后血没涨：%d → %d（治疗只走 self_update，别去 char_info 里找）", low, after.lastHP())
	}
	if bd := after.bags; len(bd) != 1 || bd[0].Zone != 0 || int(bd[0].Slot) != slot {
		t.Fatalf("仅红药格 %d 应变化，蓝药格 %d 不应变化：%+v", slot, c2, bd)
	}
	if n := after.noticeWith("使用"); n == nil {
		t.Fatalf("喝药没 toast：%+v", after.notes)
	} else if !strings.Contains(n.Text, "HP +") {
		t.Errorf("toast 未带效果量：%q", n.Text)
	}

	// ② 冷却与拒用都"出声且不吞货"：同一时间窗内换一件蓝药也挡（公共冷却是一条）
	if e := after.hasErr(gen.ErrUseCool); e == nil {
		t.Fatalf("公共冷却没挡下第二件（换件就绕过=脚本秒回满的入口）：%+v", after.errs)
	}

	// ③ 满血喝红药 → err37（"没可回的量"），且不占冷却、不扣货
	time.Sleep(1400 * time.Millisecond) // 过 potion_cd_ms=1200
	gmOf(c, "heal")
	collect(c, 400*time.Millisecond)
	hpSlot := giveSlot(t, c, "potion_hp_s", 1)
	gmOf(c, "use "+strconv.Itoa(hpSlot))
	full := collect(c, 900*time.Millisecond)
	if e := full.hasErr(gen.ErrUseDenied); e == nil {
		t.Fatalf("满血喝药没回 err37：%+v", full.errs)
	}
	if len(full.bags) != 0 {
		t.Fatalf("被拒却下发了 bag_delta：%+v", full.bags)
	}

	// ④ 增益：buff_sync 到端 + 面板随 char_info 涨
	atk0 := -1
	if infos := collect(c, 200*time.Millisecond); len(infos.infos) > 0 {
		atk0 = infos.lastAtk()
	}
	el := giveSlot(t, c, "elixir_atk", 1)
	gmOf(c, "use "+strconv.Itoa(el))
	up := collect(c, 1000*time.Millisecond)
	b := up.lastBuff(itemID(t, "elixir_atk"))
	if b == nil {
		t.Fatalf("没收到 buff_sync 0x108F（增益上线了但端上看不见）：%+v / errs=%+v", up.bufs, up.errs)
	}
	if b.Kind != 1 || b.Val == 0 || b.DurMs < 1000 || b.RemainMs == 0 || b.RemainMs > b.DurMs {
		t.Fatalf("buff_sync 内容不对：%+v", b)
	}
	if len(up.infos) == 0 {
		t.Fatal("增益上栈后没重发 char_info（面板与真实数值会长期不一致）")
	}
	if atk0 >= 0 && int(up.infos[len(up.infos)-1].AtkMin) <= atk0 {
		t.Fatalf("攻击面板没涨：%d → %d", atk0, up.infos[len(up.infos)-1].AtkMin)
	}

	// ⑤ 到期：服务端推 remain=0 + 面板回落（不是等客户端自己数完）
	gmOf(c, "buff expire")
	done := collect(c, 1200*time.Millisecond)
	tail := done.lastBuff(itemID(t, "elixir_atk"))
	if tail == nil || tail.RemainMs != 0 {
		t.Fatalf("到期缺 remain=0 收尾帧：%+v", done.bufs)
	}
	if len(done.infos) == 0 {
		t.Fatal("到期没重发 char_info")
	}
	if atk0 >= 0 && int(done.infos[len(done.infos)-1].AtkMin) != atk0 {
		t.Fatalf("到期后攻击没回落：%d（基线 %d）", done.infos[len(done.infos)-1].AtkMin, atk0)
	}
	if n := done.noticeWith("结束"); n == nil {
		t.Errorf("到期没提示：%+v", done.notes)
	}
}

// TestB64SpdBuffChangesCadence 攻速剂端到端要真的改到出手间隔（self_update.atk_ms）——
// 这条钉的是"增益接进了 recalc 的攻速式子"，不是只写进了数组。
func TestB64SpdBuffChangesCadence(t *testing.T) {
	var spec dataspecLoader
	s := spec.load(t)
	addr, _, stop := startGateMaps(t, s, t.TempDir(), "royalia") // 王都=无怪安全图：野外那一刀会把"满血"这个前提悄悄改掉
	defer stop()
	c, _ := enter(t, addr, "buff_spd", "BuffSpd", 1)
	defer c.conn.Close()
	gmOf(c, "heal")
	base := collect(c, 700*time.Millisecond).lastAtkMs()
	if base <= 0 {
		t.Fatal("取不到进场出手间隔")
	}
	el := giveSlot(t, c, "elixir_spd", 1)
	gmOf(c, "use "+strconv.Itoa(el))
	up := collect(c, 900*time.Millisecond)
	if up.lastAtkMs() >= base {
		t.Fatalf("攻速剂没缩短出手间隔：%d → %d", base, up.lastAtkMs())
	}
	if b := up.lastBuff(itemID(t, "elixir_spd")); b == nil || b.Kind != 3 {
		t.Fatalf("攻速增益帧缺失或类型不对：%+v", up.bufs)
	}
	gmOf(c, "buff expire")
	back := collect(c, 1200*time.Millisecond)
	if back.lastAtkMs() != base {
		t.Fatalf("到期后出手间隔没回落：%d（基线 %d）", back.lastAtkMs(), base)
	}
}
