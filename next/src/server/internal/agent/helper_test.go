package agent_test

import (
	"io"
	"log"
	"path/filepath"
	"testing"

	"reliquia/server/internal/dataspec"
)

// dataspecLoader 加载仓库 dataspec/ 真实表（M0 集成测试不造假数据）。
type dataspecLoader struct{ s dataspec.Store }

func (d *dataspecLoader) load(t *testing.T) *dataspec.Store {
	t.Helper()
	if err := d.s.Load(filepath.Join(repoRoot(), "settings", "dataspec")); err != nil {
		t.Fatalf("dataspec: %v", err)
	}
	return &d.s
}

func testLogger() *log.Logger { return log.New(io.Discard, "", 0) }
