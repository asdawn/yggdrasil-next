// load.go — P6 B3：流水回读（对账与"按人按时间查回"的入口）。
package audit

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Entry 一条流水（保留原始字段表，便于 kind 各自扩展而不撑爆结构体）。
type Entry struct {
	Ts     string `json:"ts"`
	Kind   string `json:"kind"`
	Who    string `json:"who"`
	Fields map[string]any
}

// Gold 取 delta（非金币事件返回 0,false）。
func (e Entry) Gold() (int64, bool) {
	v, ok := e.Fields["delta"]
	if !ok {
		return 0, false
	}
	f, ok := v.(float64) // JSON 数字统一进 float64
	return int64(f), ok
}

// Load 读一个 JSONL 文件；坏行跳过并计数（流水是尽力而为的证据链，不该因一行脏数据整体不可读）。
func Load(path string) ([]Entry, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	var out []Entry
	bad := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var raw map[string]any
		if json.Unmarshal([]byte(line), &raw) != nil {
			bad++
			continue
		}
		en := Entry{}
		if v, ok := raw["ts"].(string); ok {
			en.Ts = v
		}
		if v, ok := raw["kind"].(string); ok {
			en.Kind = v
		}
		if v, ok := raw["who"].(string); ok {
			en.Who = v
		}
		delete(raw, "ts")
		delete(raw, "kind")
		delete(raw, "who")
		en.Fields = raw
		out = append(out, en)
	}
	return out, bad, sc.Err()
}

// Files 目录下全部流水文件（按名升序=按天）。
func Files(dir string) ([]string, error) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "audit-") && strings.HasSuffix(e.Name(), ".jsonl") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

// Summarize 按 who 汇总金币增量（对账用）：返回 map[who]净增量 + 事件数。
// who 统一小写归组：经济事件记角色显示名（Driller），权限/GM 事件记账号名（driller），
// 而名字本就大小写不敏感——不归组会把同一个人拆成两行，对账时最容易被骗。
func Summarize(dir string, kinds []string) (map[string]int64, map[string]int, error) {
	fs, err := Files(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("audit: %w", err)
	}
	want := map[string]bool{}
	for _, k := range kinds {
		want[k] = true
	}
	net := map[string]int64{}
	cnt := map[string]int{}
	for _, p := range fs {
		es, _, err := Load(p)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range es {
			if !want[e.Kind] {
				continue
			}
			d, ok := e.Gold()
			if !ok {
				continue
			}
			k := strings.ToLower(e.Who)
			net[k] += d
			cnt[k]++
		}
	}
	return net, cnt, nil
}
