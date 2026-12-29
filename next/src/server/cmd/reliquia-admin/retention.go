// retention.go — P6 C4 Go/No-Go：留存/完成率看盘（只读）。
//
// 为什么放 admin 不放服务端：这三个数是"隔天回来看"的运营口径，不是 5s 指标行的实时口径；
// 数据源全在盘上（audit-*.jsonl 的 kind=login + char_*.json 的 level），停不停服都能跑。
// 口径：
//   - 日活 = 当天有 login 事件的去重角色数（login 只在进场成功那一个点落，见 agent.onCharEnter）；
//   - 次日回访(D1) = 首登日 d0 的玩家里，d0+1 也有 login 的占比；只有 d0+1 ≤ 数据最后一天才算分母，
//     否则"今天新来的人"会把留存率假性拉低（他们还没机会回访）；
//   - 1→30 完成率 = 角色档 level≥30 的占比（内测目标线 30 级，见 TODO Go/No-Go 判据）。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"reliquia/server/internal/audit"
)

func runRetention(db string) {
	fs, err := audit.Files(db)
	if err != nil {
		fmt.Fprintf(os.Stderr, "流水目录读不了（%s）：%v\n", db, err)
		os.Exit(1)
	}
	// logins[who小写] = 去重日期集合；日活按天去重角色。
	logins := map[string]map[string]bool{}
	days := map[string]map[string]bool{}
	lastDay := ""
	nLogin := 0
	for _, p := range fs {
		es, _, err := audit.Load(p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "流水 %s 读失败：%v\n", p, err)
			os.Exit(1)
		}
		for _, e := range es {
			if e.Kind != "login" || len(e.Ts) < 10 {
				continue
			}
			nLogin++
			day := e.Ts[:10] // "2006-01-02T…" 前 10 位=UTC 日期
			who := strings.ToLower(e.Who)
			if logins[who] == nil {
				logins[who] = map[string]bool{}
			}
			logins[who][day] = true
			if days[day] == nil {
				days[day] = map[string]bool{}
			}
			days[day][who] = true
			if day > lastDay {
				lastDay = day
			}
		}
	}
	fmt.Printf("流水 %s：login 事件 %d 条，独立角色 %d 个，覆盖 %d 天（最后 %s）\n",
		db, nLogin, len(logins), len(days), lastDayOrNone(lastDay))

	// 日活表（按天升序）。
	ds := make([]string, 0, len(days))
	for d := range days {
		ds = append(ds, d)
	}
	sort.Strings(ds)
	fmt.Println("\n日活（当天有 login 的去重角色）：")
	for _, d := range ds {
		fmt.Printf("  %s  %d 人\n", d, len(days[d]))
	}

	// D1：首登日 d0，d0+1 也来才算回访；d0+1 > lastDay 的排除出分母。
	var cohort, retained int
	for _, set := range logins {
		d0 := firstDay(set)
		next := nextDay(d0)
		if next > lastDay {
			continue // 还没到能回访的日子，不进分母
		}
		cohort++
		if set[next] {
			retained++
		}
	}
	fmt.Printf("\n次日回访 D1：%d/%d", retained, cohort)
	if cohort > 0 {
		fmt.Printf(" = %.0f%%", float64(retained)*100/float64(cohort))
	}
	fmt.Println("（首登次日来过的占比；首登日+1 晚于数据末日的玩家不计入分母）")

	// 1→30：角色档 level 分布。
	cf, err := filepath.Glob(filepath.Join(db, "char_*.json"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "角色档枚举失败：%v\n", err)
		os.Exit(1)
	}
	sort.Strings(cf)
	total, ge30 := 0, 0
	lvHist := map[int]int{}
	for _, f := range cf {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var ch struct {
			Level int `json:"level"`
		}
		if json.Unmarshal(b, &ch) != nil {
			continue
		}
		total++
		lvHist[ch.Level]++
		if ch.Level >= 30 {
			ge30++
		}
	}
	fmt.Printf("\n1→30 完成率：%d/%d", ge30, total)
	if total > 0 {
		fmt.Printf(" = %.0f%%", float64(ge30)*100/float64(total))
	}
	fmt.Println("（角色档 level≥30 占比；档=现存角色，注销过的不在分母里）")
	lvs := make([]int, 0, len(lvHist))
	for l := range lvHist {
		lvs = append(lvs, l)
	}
	sort.Ints(lvs)
	var parts []string
	for _, l := range lvs {
		parts = append(parts, fmt.Sprintf("Lv%d×%d", l, lvHist[l]))
	}
	if len(parts) > 0 {
		fmt.Println("等级分布：", strings.Join(parts, " "))
	}
	if nLogin == 0 {
		fmt.Println("\n注：没有 login 事件=这份流水早于 C4 版本（login 事件是本次新加的），留存数从新版本起服后开始积累。")
	}
}

func lastDayOrNone(d string) string {
	if d == "" {
		return "（无）"
	}
	return d
}

func firstDay(set map[string]bool) string {
	first := ""
	for d := range set {
		if first == "" || d < first {
			first = d
		}
	}
	return first
}

// nextDay "2006-01-02" 的次日（解析失败返回空串，D1 计算里自然落不进分子）。
func nextDay(d string) string {
	t, err := time.Parse("2006-01-02", d)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, 1).Format("2006-01-02")
}
