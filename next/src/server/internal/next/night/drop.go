package night

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"
)

func OpenHunt(zone string) bool {
	return openZone[zone] && zone != "tower.camp" && !strings.HasSuffix(zone, ".center")
}

// Grant 是击杀后直接入包的一件。Bind 0 不绑，BindStarter 绑定。
type Grant struct {
	Tpl         int
	Bind        int
	Grade, Plus int
}

// Basis 是首夜掷值，落在 0..9999。同一输入重复得到同一值。
// 字节是小端 cid、eid、tick，再接 kind 的原文。取摘要前四字节对 10000 取余。
// 这不是 rules.Roll；品质/幸运权重表已接（luck.go RollGear/FinalBP），
// 掷值域换 rules.Roll 仍按后续任务。
func Basis(cid int64, eid uint32, tick int, kind string) int {
	var buf [20]byte
	binary.LittleEndian.PutUint64(buf[0:], uint64(cid))
	binary.LittleEndian.PutUint32(buf[8:], eid)
	binary.LittleEndian.PutUint64(buf[12:], uint64(uint(tick)))
	sum := sha256.Sum256(append(buf[:], kind...))
	return int(binary.BigEndian.Uint32(sum[:4]) % 10000)
}

// KillGrants 按已约定的首夜表出币和物品，装备/药行走 luck.go 的权重表。
// 装备行通权重 300/10000（精英 3000/10000），命中后 RollGear 按 FinalBP 掷品质；
// 保留品质和青色子型。调用方调整职业与需求等级。普通怪另有一次互斥药掷（PotRowBP）：
// 1200 生命、800 法力、其余空。精英不掷药。
// 币在 40 级后每级加 5。精英五倍。组队分币由调用方处理。
func KillGrants(elite bool, level, job, gearRoll, qualRoll, potRoll, luck int) (coin int, items []Grant) {
	if level < 1 {
		level = 1
	}
	if level > 200 {
		level = 200
	}
	coin = 100 + 20*min(40, level) + 5*max(0, level-40)
	if elite {
		coin *= 5
	}
	if job >= 1 && job <= 5 {
		if grade, ok := RollGrade(gearRoll, qualRoll, elite, luck); ok {
			items = append(items, Grant{Tpl: Gear(job, 1), Grade: grade})
		}
	}
	if elite || potRoll < 0 {
		return coin, items
	}
	switch {
	case potRoll < PotRowBP[0]:
		items = append(items, Grant{Tpl: 2100000 + potTier(level), Bind: 1})
	case potRoll < PotRowBP[0]+PotRowBP[1]:
		items = append(items, Grant{Tpl: 2100010 + potTier(level), Bind: 1})
	}
	return coin, items
}

func potTier(level int) int {
	switch {
	case level >= 110:
		return 3
	case level >= 40:
		return 2
	default:
		return 1
	}
}
