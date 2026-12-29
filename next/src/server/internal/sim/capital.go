// Package sim 是 M0 的王都空转：20 Hz，不跑战斗。
package sim

import (
	"sync/atomic"
	"time"
)

type Capital struct {
	tick atomic.Uint64
	stop chan struct{}
}

func Start() *Capital {
	c := &Capital{stop: make(chan struct{})}
	go func() {
		t := time.NewTicker(time.Second / 20)
		defer t.Stop()
		for {
			select {
			case <-c.stop:
				return
			case <-t.C:
				c.tick.Add(1)
			}
		}
	}()
	return c
}

func (c *Capital) Tick() uint64 { return c.tick.Load() }

func (c *Capital) Stop() { close(c.stop) }
