// next-server 只开迈锡尼。名册进出之后可以在城里走动，并到看板看猎证。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
)

func main() {
	world := flag.String("world", "next", "世界名，须与数据库记录一致")
	specDir := flag.String("dataspec", "", "next 规则包绝对路径")
	maps := flag.String("maps", "royalia", "本进程开放的地图，M0 只能是 royalia")
	addr := flag.String("listen", "127.0.0.1:54321", "游戏口，默认只听本机")
	saveDir := flag.String("savedb", "", "SQLite 文件存档根，旧启动器单独传此选项时使用 SQLite")
	storeKind := flag.String("store", "postgres", "存储后端 postgres 或 sqlite")
	httpAddr := flag.String("http", "", "健康检查地址，空则不开")
	initDB := flag.Bool("init", false, "在空库或新目录中初始化世界，拒绝覆盖")
	overlay := flag.String("terrain3d", "", "王都立体地形 JSON，省略时沿用平面规则")
	flag.Parse()

	explicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "store" {
			explicit = true
		}
	})
	if !explicit && *saveDir != "" {
		*storeKind = "sqlite"
	}
	if *storeKind != "postgres" && *storeKind != "sqlite" {
		fatalf("未知存储后端 %q", *storeKind)
	}
	if *storeKind == "postgres" && *saveDir != "" {
		fatalf("-savedb 仅适用于 sqlite")
	}
	root := repo.Root()
	if *specDir == "" {
		*specDir = filepath.Join(root, "settings", "dataspec_next")
	}
	absSpec, err := filepath.Abs(*specDir)
	if err != nil {
		fatalf("dataspec: %v", err)
	}
	pack, err := dataspec.CompileNext(absSpec)
	if err != nil {
		fatalf("规则包: %v", err)
	}
	if *maps != pack.SpawnMap {
		fatalf("-maps=%s，开放图是 %s", *maps, pack.SpawnMap)
	}
	var db *nxstore.DB
	switch *storeKind {
	case "postgres":
		db, err = nxstore.OpenPostgres(os.Getenv("YGG_POSTGRES_DSN"), *world, pack.Items, *initDB)
	case "sqlite":
		if *saveDir == "" {
			*saveDir = filepath.Join(root, "savedb")
		}
		absSave, e := filepath.Abs(*saveDir)
		if e != nil {
			fatalf("savedb: %v", e)
		}
		if *initDB {
			if e = nxstore.Init(absSave, *world); e != nil {
				fatalf("init: %v", e)
			}
		}
		db, err = nxstore.OpenWithItems(absSave, *world, pack.Items)
	}
	if err != nil {
		fatalf("存档: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serveWorld(ctx, db, *storeKind, gate.NxConfig{
		World: *world, Maps: *maps, Addr: *addr, HTTPAddr: *httpAddr,
		Pack: pack, Terrain3D: *overlay,
	}); err != nil {
		fatalf("%v", err)
	}
	log.Print("next-server 已停止，存档连接已关闭")
}

// Own the database until the listener, players and final saves have drained.
// Return errors to main so fatalf cannot skip either cleanup.
func serveWorld(ctx context.Context, db *nxstore.DB, kind string, cfg gate.NxConfig) (err error) {
	defer func() {
		if e := db.Close(); e != nil {
			err = errors.Join(err, fmt.Errorf("关闭存档: %w", e))
		}
	}()
	cfg.Dir = directory.New(db)
	srv, err := gate.ListenNx(cfg)
	if err != nil {
		return fmt.Errorf("监听: %w", err)
	}
	defer func() {
		if e := srv.Close(); e != nil {
			err = errors.Join(err, fmt.Errorf("关闭世界: %w", e))
		}
	}()
	health := ""
	if bound := srv.HealthAddr(); bound != "" {
		health = " 健康=" + bound
	}
	log.Printf("next-server 世界=%s 图=%s 听=%s 规则=%s 地点=%d 存储=%s%s",
		cfg.World, cfg.Pack.SpawnMap, srv.Addr(), cfg.Pack.RulesDigest[:16], len(cfg.Pack.Places), kind, health)
	if db.LeaseLost() == nil {
		<-ctx.Done()
		return nil
	}
	timer := time.NewTicker(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-db.LeaseLost():
			return errors.New("PostgreSQL 会话已丢失，世界停止，请检查数据库后重启")
		case <-timer.C:
			// A normal stop must not cancel the PostgreSQL session while
			// players still need it to persist their last position.
			probe, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := db.ProbeLease(probe)
			cancel()
			if err != nil && err != context.DeadlineExceeded {
				return errors.New("PostgreSQL 会话检查失败，世界停止，请检查数据库后重启")
			}
		}
	}
}

func fatalf(f string, args ...any) {
	fmt.Fprintf(os.Stderr, "next-server: "+f+"\n", args...)
	os.Exit(1)
}
