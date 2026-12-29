package main

import (
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/profile"
)

// runNext：B02 启动分支——编译规则包、独占存档根、运维口；游戏 gate 待 B03/B05。
func runNext(cfg profile.Config, exportDisplay string) {
	pack, err := dataspec.CompileNext(cfg.Dataspec)
	if err != nil {
		fmt.Fprintf(os.Stderr, "next dataspec: %v\n", err)
		os.Exit(1)
	}
	if exportDisplay != "" {
		if err := dataspec.ExportNextDisplay(pack, exportDisplay); err != nil {
			fmt.Fprintf(os.Stderr, "export-display: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("exported display → %s\nrules=%s\n", exportDisplay, pack.RulesDigest)
		return
	}
	if err := ensureNextMaps(pack, cfg.Maps); err != nil {
		fmt.Fprintf(os.Stderr, "next maps: %v\n", err)
		os.Exit(1)
	}
	if err := prepareNextSaveRoot(cfg, pack); err != nil {
		fmt.Fprintf(os.Stderr, "next savedb: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("reliquia-server profile=next world=%s rules=%s display=%s assets=%s maps=%s\n",
		cfg.World, pack.RulesDigest, pack.DisplayDigest, pack.AssetsDigest, strings.Join(cfg.Maps, ","))
	fmt.Printf("next: 存档根 %s 已就绪；游戏协议待 B03，进场待 B05。运维口 %s\n", cfg.SaveDB, cfg.HTTP)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "ok profile=next world=%s rules=%s ready=pack_only\n", cfg.World, pack.RulesDigest)
	})
	srv := &http.Server{Addr: cfg.HTTP, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "http: %v\n", err)
			os.Exit(1)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	_ = srv.Close()
}

func printNextDigest(dataspecDir string) {
	pack, err := dataspec.CompileNext(dataspecDir)
	if err != nil {
		fmt.Printf("digest error: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(pack.RulesDigest)
}

func ensureNextMaps(pack *dataspec.NextPack, maps []string) error {
	for _, k := range maps {
		if _, ok := pack.Maps[k]; !ok {
			return fmt.Errorf("地图 %q 不在 next 包开放清单", k)
		}
	}
	// M0：首包仅王都；多图须后续卡扩表
	if len(pack.Maps) == 1 {
		if len(maps) != 1 || maps[0] != pack.SpawnMap {
			return fmt.Errorf("M0 仅开放 %s，收到 %v", pack.SpawnMap, maps)
		}
	}
	return nil
}

func prepareNextSaveRoot(cfg profile.Config, pack *dataspec.NextPack) error {
	root := cfg.SaveDB
	if cfg.InitNext {
		if err := os.MkdirAll(root, 0o755); err != nil {
			return err
		}
	}
	for _, sub := range []string{"packs", "backups", "logs", "audit"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o755); err != nil {
			return err
		}
	}
	marker := filepath.Join(root, "next.root")
	dbPath := filepath.Join(root, "world.sqlite")
	if _, err := os.Stat(marker); err == nil {
		b, err := os.ReadFile(marker)
		if err != nil {
			return err
		}
		body := string(b)
		if !strings.Contains(body, "world="+cfg.World) {
			return fmt.Errorf("存档根已绑定其他 world（%s），拒绝写入", marker)
		}
		if !strings.Contains(body, "profile=next") {
			return fmt.Errorf("存档根缺少 next 标识：%s", marker)
		}
		return nil
	}
	if !cfg.InitNext {
		return fmt.Errorf("存档根未初始化（缺 next.root）：%s（首次加 -init-next）", root)
	}
	// 写前最后一次拒旧布局
	if _, err := os.Stat(filepath.Join(root, "reliquia.db")); err == nil {
		return fmt.Errorf("拒绝：目录含旧 reliquia.db")
	}
	if _, err := os.Stat(filepath.Join(root, "accounts.json")); err == nil {
		return fmt.Errorf("拒绝：目录含旧 accounts.json")
	}
	content := fmt.Sprintf("profile=next\nworld=%s\nrules=%s\nrelease=%d\n", cfg.World, pack.RulesDigest, pack.Manifest.Release)
	if err := os.WriteFile(marker, []byte(content), 0o644); err != nil {
		return err
	}
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		if err := os.WriteFile(dbPath, []byte{}, 0o644); err != nil {
			return err
		}
	}
	return nil
}
