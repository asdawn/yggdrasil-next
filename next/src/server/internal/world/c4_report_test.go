package world

// c4_report_test.go — P6 C4 反馈闭环闸门：/report 进审计流水（kind=report，带角色名与时间），
// 不进公聊频道（旁路者收不到原文）；空反馈给用法回执；普通聊天不受影响。
// 判据（TODO）：一条反馈能从日志追到角色与时间。

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reliquia/server/internal/audit"
	"reliquia/server/internal/gen"
)

type chatSink struct {
	tier uint8
	mu   sync.Mutex
	chat []string
}

func (s *chatSink) Send(id uint16, body []byte) {
	if id == gen.MsgChatPack {
		s.mu.Lock()
		s.chat = append(s.chat, string(body))
		s.mu.Unlock()
	}
}
func (s *chatSink) Tier() uint8   { return s.tier }
func (s *chatSink) SetMap(*Map)   {}
func (s *chatSink) SetEID(uint32) {}

func (s *chatSink) has(sub string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.chat {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}

func auditHas(t *testing.T, dir string, subs ...string) bool {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, en := range ents {
		if en.IsDir() || !strings.HasSuffix(en.Name(), ".jsonl") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, en.Name()))
		if err != nil {
			continue
		}
		low := strings.ToLower(string(b))
		for _, line := range strings.Split(low, "\n") {
			if !strings.Contains(line, `"kind":"report"`) {
				continue
			}
			ok := true
			for _, sub := range subs {
				if !strings.Contains(line, strings.ToLower(sub)) {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
	}
	return false
}

func TestC4ReportFeedbackLoop(t *testing.T) {
	s := loadRepoSpec(t)
	adir := t.TempDir()
	al, err := audit.New(adir)
	if err != nil {
		t.Fatal(err)
	}
	defer al.Close()
	mg := NewManager(ManagerOptions{Spec: s, Keys: []string{"royalia"}, SaveDir: t.TempDir(), Audit: al})
	defer mg.StopAll()
	m := mg.Map("royalia")

	sa, sb := &chatSink{}, &chatSink{}
	ea, err := m.EnterPlayer(sa, "Reporter", 1)
	if err != nil {
		t.Fatalf("进场：%v", err)
	}
	eb, err := m.EnterPlayer(sb, "Bystander", 1)
	if err != nil {
		t.Fatalf("进场：%v", err)
	}
	_ = eb

	m.Chat(ea.EID, 0, "/report 仙踪林掉落图标太暗看不见")
	if !waitFor(3*time.Second, func() bool {
		return auditHas(t, adir, "仙踪林掉落图标太暗看不见", "reporter")
	}) {
		t.Fatal("审计里没有 kind=report 行（或没带角色名/正文）")
	}
	if !waitFor(2*time.Second, func() bool { return sa.has("反馈已收到") }) {
		t.Fatal("反馈者没收到 SYS 回执")
	}
	time.Sleep(600 * time.Millisecond) // 冷却 500ms：下一句才不会被 err25 挡
	m.Chat(ea.EID, 0, "普通聊天你好")
	if !waitFor(2*time.Second, func() bool { return sb.has("普通聊天你好") }) {
		t.Fatal("普通聊天被 /report 分支误伤")
	}
	if sb.has("仙踪林掉落图标太暗看不见") {
		t.Fatal("反馈原文漏进了公屏")
	}
	time.Sleep(600 * time.Millisecond)
	m.Chat(ea.EID, 0, "/report   ")
	if !waitFor(2*time.Second, func() bool { return sa.has("用法：/report") }) {
		t.Fatal("空反馈没给用法回执")
	}
	if waitFor(700*time.Millisecond, func() bool {
		return auditHas(t, adir, "用法")
	}) {
		t.Fatal("空反馈也落了流水")
	}
}
