// P6 B2 连接治理：每连接入站限流（总量 + chat/move 小门）与"先丢后断"计数。
//
// 口径：桶只在 Session 读循环单线程内访问，所以不加锁；用 nano 时间戳惰性补币，
// 不引第三方依赖（掌机固件将来要对齐同一组参数，见 dataspec [rate] 的讨论）。
// 零值 Options = 不限流（开发期与既有单测的行为不变）。
package agent

import (
	"fmt"
	"math"
	"time"
)

// bucket 令牌桶。rate<=0 表示这道门关闭（allow 恒真）。
type bucket struct {
	rate float64 // 每秒补币
	cap_ float64 // burst 上限（也=初始币量）
	tok  float64
	last int64 // unix nano
}

func newBucket(rate float64, burst int) bucket {
	b := bucket{rate: rate}
	b.cap_ = math.Max(rate, float64(burst))
	b.tok = b.cap_
	return b
}

func (b *bucket) allow(now time.Time) bool {
	if b.rate <= 0 {
		return true
	}
	n := now.UnixNano()
	if b.last == 0 {
		b.last = n
		b.tok = b.cap_
		return true
	}
	if d := n - b.last; d > 0 {
		b.tok += float64(d) / 1e9 * b.rate
		if b.tok > b.cap_ {
			b.tok = b.cap_
		}
		b.last = n
	}
	if b.tok < 1 {
		return false
	}
	b.tok--
	return true
}

// dropWatch 滚动窗口内的丢弃计数：返回 true 表示"该断了"（先丢后断的断）。
type dropWatch struct {
	window time.Duration
	limit  int
	start  time.Time
	n      int
}

func (w *dropWatch) hit(now time.Time) bool {
	if w.limit <= 0 {
		return false // 只丢不断
	}
	if w.window <= 0 {
		w.window = time.Minute
	}
	if now.Sub(w.start) > w.window {
		w.start, w.n = now, 0
	}
	w.n++
	return w.n > w.limit
}

// gateIdx 三道门的索引（数组而不是三个字段，便于日志与 B4 指标遍历）。
const (
	gateMain = iota
	gateChat
	gateMove
	gateN
)

var gateName = [gateN]string{"msg", "chat", "move"}

// connStats 每连接治理计数（B4 指标行 / 事故回查用）。
type connStats struct {
	recv     uint64 // 收到的帧总数
	dropped  [gateN]uint64
	unknown  uint64 // 未知/下行伪装的 msgID
	bad      uint64 // TLV 体越界
	panics   uint64 // 被 recover 吞掉的 panic 次数
	authFail uint64 // 认证失败（口令错/账号不存在）累计
}

func (c connStats) String() string {
	return fmt.Sprintf("recv=%d drop=%d/%d/%d unknown=%d bad=%d panic=%d authfail=%d",
		c.recv, c.dropped[gateMain], c.dropped[gateChat], c.dropped[gateMove], c.unknown, c.bad, c.panics, c.authFail)
}

// logThrottled 同一标签最多每 5s 一行：压测/攻击场景下，告警本身不能变成第二个 DoS。
// 返回是否真的落了一行（单测据此断言"有留痕"）。
// 表挂在 Session 上（只被该连接的读循环碰，无锁）：进程级 map 会让不同 gate 的同名
// sess#1 互相顶掉日志——单测里就是这么把"畸形帧"留痕吃掉的。
func (s *Session) logThrottled(key, format string, args ...any) bool {
	if s.log == nil {
		return false
	}
	if s.noise == nil {
		s.noise = map[string]int64{}
	}
	now := time.Now().UnixNano()
	if last, ok := s.noise[key]; ok && time.Duration(now-last) < 5*time.Second {
		return false
	}
	s.noise[key] = now
	if len(s.noise) > 64 { // 垃圾流量会造新 key，封顶并清过期项
		for k, t := range s.noise {
			if time.Duration(now-t) > time.Minute {
				delete(s.noise, k)
			}
		}
	}
	s.log.Printf(format, args...)
	return true
}
