package profile

import (
	"os"
	"path/filepath"
	"testing"

	"reliquia/server/internal/repo"
)

func TestResolveLegacyDefault(t *testing.T) {
	root := repo.Root()
	ds := filepath.Join(root, "settings", "dataspec")
	cfg, err := Resolve(Flags{
		Profile:  "",
		Dataspec: ds,
		Maps:     "royalia,grassland",
		Listen:   "127.0.0.1:7777",
		HTTP:     "127.0.0.1:7778",
		Store:    "json",
		SaveDB:   "server/savedb",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profile != Legacy {
		t.Fatalf("profile=%s", cfg.Profile)
	}
	if cfg.Maps[0] != "royalia" {
		t.Fatalf("spawn=%v", cfg.Maps)
	}
}

func TestResolveLegacyRejectsNextFlags(t *testing.T) {
	root := repo.Root()
	ds := filepath.Join(root, "settings", "dataspec")
	_, err := Resolve(Flags{
		Profile:  Legacy,
		Dataspec: ds,
		Maps:     "royalia",
		World:    "qa01",
		Visited:  VisitedFromFlag("world"),
	})
	if err == nil {
		t.Fatal("expected reject -world on legacy")
	}
}

func TestResolveNextDigestOnly(t *testing.T) {
	root := repo.Root()
	ds := filepath.Join(root, "settings", "dataspec_next")
	cfg, err := Resolve(Flags{
		Profile:    Next,
		Dataspec:   ds,
		DigestOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.World != "" || cfg.SaveDB != "" {
		t.Fatalf("digest-only 不应带 world/save: %+v", cfg)
	}
}

func TestResolveNextRejectsLegacyDataspec(t *testing.T) {
	root := repo.Root()
	ds := filepath.Join(root, "settings", "dataspec")
	_, err := Resolve(Flags{
		Profile:    Next,
		Dataspec:   ds,
		DigestOnly: true,
	})
	if err == nil {
		t.Fatal("next 不得指向旧 dataspec")
	}
}

func TestResolveNextRejectsLegacySaveLayout(t *testing.T) {
	root := repo.Root()
	ds := filepath.Join(root, "settings", "dataspec_next")
	tmp := t.TempDir()
	// 伪造旧库痕迹
	if err := os.WriteFile(filepath.Join(tmp, "reliquia.db"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Resolve(Flags{
		Profile:  Next,
		World:    "qa01",
		Dataspec: ds,
		Maps:     "royalia",
		Listen:   "127.0.0.1:19777",
		HTTP:     "127.0.0.1:19778",
		Store:    "sqlite",
		SaveDB:   tmp,
		InitNext: true,
	})
	if err == nil {
		t.Fatal("含 reliquia.db 应拒绝")
	}
}

func TestResolveNextRequiresWorld(t *testing.T) {
	root := repo.Root()
	ds := filepath.Join(root, "settings", "dataspec_next")
	_, err := Resolve(Flags{
		Profile:  Next,
		Dataspec: ds,
		Maps:     "royalia",
		Listen:   "127.0.0.1:19777",
		HTTP:     "127.0.0.1:19778",
		Store:    "sqlite",
		SaveDB:   t.TempDir(),
		InitNext: true,
	})
	if err == nil {
		t.Fatal("缺 world 应拒绝")
	}
}
