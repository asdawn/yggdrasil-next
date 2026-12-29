// job.go — P2 转职试炼状态机（jobs.toml；数值/01 §4 三表：接受→计数→交付，断线可续）。
// 进度全存 CharData（JobStage/JobState/JobKills，随角色 JSON 落盘）；
// 完成红利=经验倍率（recalc 汇总 jobs.exp_bonus）+ 二阶技能开放（useItem tier 闸门）。
package world

import (
	"strconv"
	"strings"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gen"
)

// jobDialogText 占位替换：%L 等级 / %C 职业名 / %G 目标 / %F 费用 / %K 当前计数。
func jobDialogText(tmpl string, row *dataspec.Job, clsName string, kills int) string {
	return strings.NewReplacer(
		"%L", strconv.Itoa(row.Level),
		"%C", clsName,
		"%G", strconv.Itoa(row.KillGoal),
		"%F", strconv.FormatInt(row.Fee, 10),
		"%K", strconv.Itoa(kills),
	).Replace(tmpl)
}

// sendJobDialog 计算并下发 job_dialog（npc_talk mode4 / job_op 应答共用）。
func (m *Map) sendJobDialog(e *Entity) {
	ch := e.char
	snap := m.spec.Get()
	clsName := "冒险者"
	if c := snap.ClassByID(ch.ClassID); c != nil {
		clsName = c.Name
	}
	cur := ch.Stage
	if cur < 1 {
		cur = 1
	}
	stage, state, text := uint8(cur), uint8(4), ""
	row := snap.JobForStage(cur + 1)
	last := snap.JobForStage(cur) // done 文案取当前段（无下一段时兜底）
	switch {
	case ch.JobState == 1 && ch.JobStage > 0:
		if r := snap.JobForStage(ch.JobStage); r != nil {
			stage, state, text = uint8(ch.JobStage), 2, jobDialogText(r.TextProgress, r, clsName, ch.JobKills)
			row = r
		}
	case ch.JobState == 2 && ch.JobStage > 0:
		if r := snap.JobForStage(ch.JobStage); r != nil {
			stage, state, text = uint8(ch.JobStage), 3, jobDialogText(r.TextDeliver, r, clsName, ch.JobKills)
			row = r
		}
	case row == nil:
		if last != nil {
			text = last.TextDone
		} else {
			text = "你已达最高阶段。"
		}
		state = 4
	case ch.Level < row.Level:
		stage, state, text = uint8(row.Stage), 0, jobDialogText(row.TextLock, row, clsName, ch.JobKills)
	default:
		stage, state, text = uint8(row.Stage), 1, jobDialogText(row.TextOffer, row, clsName, 0)
	}
	goal := 0
	if row != nil {
		goal = row.KillGoal
	}
	e.sink.Send(gen.MsgJobDialog, enc(&gen.JobDialog{
		Stage: stage, State: state,
		Count: uint16(ch.JobKills), Goal: uint16(goal), Text: text,
	}))
}

// onJobOp job_op：1=接受试炼 2=交付 3=查询（裁决全服务端）。
func (m *Map) onJobOp(c cmd) {
	e := m.findPlayer(c)
	if e == nil {
		return
	}
	ch := e.char
	snap := m.spec.Get()
	switch c.bagOp {
	case 3:
		m.sendJobDialog(e)
	case 1: // 接受
		if ch.JobState != 0 {
			bagErr(e, ErrJobGate, "已有进行中的试炼")
			return
		}
		target := ch.Stage + 1
		if c.jobStage > 0 {
			target = int(c.jobStage)
		}
		row := snap.JobForStage(target)
		if row == nil {
			bagErr(e, ErrJobGate, "已达最高阶段")
			return
		}
		if ch.Level < row.Level {
			bagErr(e, ErrJobGate, "等级不足（需 "+strconv.Itoa(row.Level)+"）")
			return
		}
		ch.JobStage, ch.JobState, ch.JobKills = target, 1, 0
		ch.Dirty = true
		m.sendJobDialog(e)
	case 2: // 交付
		if ch.JobState == 0 || ch.JobStage == 0 {
			bagErr(e, ErrJobGate, "没有进行中的试炼")
			return
		}
		row := snap.JobForStage(ch.JobStage)
		if row == nil {
			bagErr(e, ErrJobGate, "试炼配置缺失")
			return
		}
		if ch.JobKills < row.KillGoal {
			bagErr(e, ErrJobGate, "讨伐未完成（"+strconv.Itoa(ch.JobKills)+"/"+strconv.Itoa(row.KillGoal)+"）")
			return
		}
		if ch.Gold < row.Fee {
			bagErr(e, ErrNotEnoughGold, "转职费不足")
			return
		}
		m.addGold(e, -row.Fee, "job_fee", "stage"+strconv.Itoa(ch.JobStage))
		ch.Stage = ch.JobStage
		ch.JobStage, ch.JobState, ch.JobKills = 0, 0, 0
		ch.Dirty = true
		e.recalc(m) // expMult 随阶段更新
		e.sink.Send(gen.MsgCharInfo, enc(e.charInfoMsg()))
		e.sink.Send(gen.MsgSelfUpdate, enc(e.selfUpdate(0)))
		m.sendJobDialog(e) // 交付后应答=下一段可接受/已完成
		// P6 B3：转职=一次性不可回退的成长（+15%/+25% 经验红利、二阶装备资格），
		// 记流水并即时落盘；kill -9 之后"钱扣了没转职"这类投诉必须能自证。
		m.au.Ev("job", ch.Name, map[string]any{
			"stage": ch.Stage, "fee": row.Fee, "kills": row.KillGoal, "map": m.Key,
		})
		m.persistCritical(e, "job")
	}
}

// jobKillTick 击杀钩子（killEntity 内调用）：计数+达成即切可交付，跳变时推一次对话。
func (m *Map) jobKillTick(e *Entity) {
	ch := e.char
	if ch.JobState != 1 || ch.JobStage == 0 {
		return
	}
	ch.JobKills++
	row := m.spec.Get().JobForStage(ch.JobStage)
	if row != nil && ch.JobKills >= row.KillGoal {
		ch.JobState = 2
		m.sendJobDialog(e) // 达成提示（客户端飘字"可交付"）
	}
	ch.Dirty = true
}
