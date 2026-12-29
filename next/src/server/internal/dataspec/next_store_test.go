package dataspec

import (
	"path/filepath"
	"testing"

	"reliquia/server/internal/repo"
)

func TestNextStorePublishKeepsOldOnFail(t *testing.T) {
	pack, err := CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	var st NextStore
	if err := st.Publish(pack, ""); err != nil {
		t.Fatal(err)
	}
	old := st.Pin().Pack.RulesDigest
	bad := *pack
	bad.RulesDigest = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	bad.Manifest.Release = pack.Manifest.Release + 1
	if err := st.Publish(&bad, "not-the-current-digest"); err == nil {
		t.Fatal("期望 Publish 失败")
	}
	if st.Pin().Pack.RulesDigest != old {
		t.Fatal("失败热更不应替换已 Pin 的包")
	}
}
