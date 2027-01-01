// Package contract 是 M0 的值类型：能力位、错误码、名字规范。无 IO。
package contract

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	NextWire     = 2
	RosterCap    = 8
	RequiredCaps = 15 // 双字、名册、分片全量、查单
	TickHz       = 20

	BitCombat     = 1 << 4  // 5104 移动、5105 出手、5106 喝药、5109 交互
	BitItems      = 1 << 5  // 5201 物品（verb10 取柜）、5202 拾取、5204 报价、5205 确认
	BitParty      = 1 << 6  // 5301 委托、5302 组队
	BitFormation  = 1 << 21 // Private departure roster and public character IDs
	BitChapter    = 1 << 24 // Bell chapter and optional vault
	BitTraining   = 1 << 25 // nx_self 的职业、首招、主手熟练度
	BitMaze       = 1 << 28 // 野外藏宝图和共享迷宫
	BitSatchel    = 1 << 29 // 新建角色可选 10×8 多格行囊，依赖 BitItems
	BitRespawn    = 1 << 30 // 当前猎区内的首领刷新提示，依赖 BitMobView
	BitLoot       = 1 << 27 // 个人 AQUA 堆和拾取成功回执
	BitFieldUI    = 1 << 26 // 近处掉落列表、猎证进度与已学技能
	BitTechnique  = 1 << 23 // F action and individual cooldowns
	BitJournal    = 1 << 22 // Personal expedition records, discoveries and gear
	BitTactics    = 1 << 20 // Optional monster telegraphs
	BitWell       = 1 << 19 // West Well stage and tether data
	BitRoadResult = 1 << 18 // Personal route changes and expedition equipment
	BitRoad       = 1 << 17 // Lion Road private encounter
	BitObstacle   = 1 << 15 // Optional field collision sequence with tactics
	BitMobView    = 1 << 16 // 5189 full zone monster projection
	BitSocial     = 1 << 8  // 5401 附近聊天
	// SupportedCaps 是测试员这一张图会开的能力。必选仍是 15，旧握手不用带新位。
	SupportedCaps = BitRespawn | BitSatchel | BitMaze | BitObstacle | RequiredCaps | BitCombat | BitItems | BitParty | BitSocial | BitMobView | BitRoad | BitRoadResult | BitWell | BitTactics | BitFormation | BitJournal | BitTechnique | BitChapter | BitTraining | BitFieldUI | BitLoot
)

func SupportsSatchel(enabled uint32) bool {
	return enabled&(BitItems|BitSatchel) == BitItems|BitSatchel
}

const (
	BitWide = 1 << iota
	BitRoster
	BitPages
	BitQuery
)

const (
	CodeFormat   = 1001
	CodePhase    = 1002
	CodeCaps     = 1003
	CodeOwner    = 1004
	CodeName     = 1005
	CodeFull     = 1006
	CodeBusy     = 1007
	CodeRevision = 1008
	CodeDiffOp   = 1009
	CodeScene    = 1010
	CodeQuote    = 1011
	CodeSpace    = 1012
	CodeBalance  = 1013
	CodeRange    = 1014
	CodeClosed   = 1016
	CodeClaimed  = 1017
	CodeUnmet    = 1018
	CodeMissing  = 1019
	CodeLeave    = 1020
	CodeBound    = 1021 // 角色绑定物（starter 起装）不可移交，契约 §二第 5 条
)

const (
	TrackNormal  = 1
	TrackHero    = 2
	HeroTemplate = 16
	HeroJob      = 90
	StateRoster  = 0
	StateLive    = 3
	StateLeaving = 6
)

// NormLogin 折叠账号名：小写，2–16，字母数字与 _-.，内部可有单空格。
func NormLogin(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ToLower(s)
	n := utf8.RuneCountInString(s)
	if n < 2 || n > 16 {
		return "", false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '-', r == '.', r == ' ':
		default:
			return "", false
		}
	}
	if strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") {
		return "", false
	}
	return s, true
}

// NormChar 是普通角色显示名：去首尾空白，UTF-8 不超过 64 字节，1–16 个字符。
func NormChar(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = strings.Join(strings.Fields(s), " ")
	if !utf8.ValidString(s) || len(s) > 64 || len(s) == 0 {
		return "", false
	}
	n := utf8.RuneCountInString(s)
	if n < 1 || n > 16 {
		return "", false
	}
	for _, r := range s {
		if r == ' ' || r == '_' || r == '-' || r == '.' {
			continue
		}
		if unicode.Is(unicode.Han, r) || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			continue
		}
		return "", false
	}
	return s, true
}

func SplitQ(v int64) (lo, hi uint32) {
	return uint32(uint64(v) & 0xffffffff), uint32(uint64(v) >> 32)
}

func JoinQ(lo, hi uint32) int64 {
	return int64(uint64(hi)<<32 | uint64(lo))
}
