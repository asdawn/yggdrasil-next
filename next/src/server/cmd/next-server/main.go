// next-server 只开迈锡尼。名册进出之后可以在城里走动，并到看板看猎证。
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
)

func main() {
	world := flag.String("world", "next", "世界名，须与 next.root 一致")
	specDir := flag.String("dataspec", "", "next 规则包绝对路径")
	maps := flag.String("maps", "royalia", "本进程开放的地图，M0 只能是 royalia")
	addr := flag.String("listen", "127.0.0.1:54321", "游戏口，默认只听本机")
	saveDir := flag.String("savedb", "", "本世界独占的存档根")
	storeKind := flag.String("store", "sqlite", "存储，M0 只接受 sqlite")
	httpAddr := flag.String("http", "", "健康检查地址，空则不开")
	initDB := flag.Bool("init", false, "空存档根写入 next.root 与 world.sqlite")
	overlay := flag.String("terrain3d", "", "王都立体地形 JSON，省略时沿用平面规则")
	flag.Parse()

	if *storeKind != "sqlite" {
		fatalf("store=%s，M0 只接受 sqlite", *storeKind)
	}
	root := repo.Root()
	if *specDir == "" {
		*specDir = filepath.Join(root, "settings", "dataspec_next")
	}
	absSpec, err := filepath.Abs(*specDir)
	if err != nil {
		fatalf("dataspec: %v", err)
	}
	if *saveDir == "" {
		*saveDir = filepath.Join(root, "savedb")
	}
	absSave, err := filepath.Abs(*saveDir)
	if err != nil {
		fatalf("savedb: %v", err)
	}
	if err := nxstore.RejectRoot(absSave); err != nil {
		fatalf("%v", err)
	}
	pack, err := dataspec.CompileNext(absSpec)
	if err != nil {
		fatalf("规则包: %v", err)
	}
	if *maps != pack.SpawnMap {
		fatalf("-maps=%s，开放图是 %s", *maps, pack.SpawnMap)
	}
	if *initDB {
		if err := nxstore.Init(absSave, *world); err != nil {
			fatalf("init: %v", err)
		}
	}
	db, err := nxstore.OpenWithItems(absSave, *world, pack.Items)
	if err != nil {
		fatalf("存档: %v", err)
	}
	defer db.Close()
	dir := directory.New(db)
	srv, err := gate.ListenNx(gate.NxConfig{
		World: *world, Maps: *maps, Addr: *addr, HTTPAddr: *httpAddr,
		Pack: pack, Dir: dir, Terrain3D: *overlay,
	})
	if err != nil {
		fatalf("监听: %v", err)
	}
	log.Printf("next-server 世界=%s 图=%s 听=%s 规则=%s 地点=%d（只构造开放图）",
		*world, pack.SpawnMap, srv.Addr(), pack.RulesDigest[:16], len(pack.Places))
	select {}
}

func fatalf(f string, args ...any) {
	fmt.Fprintf(os.Stderr, "next-server: "+f+"\n", args...)
	os.Exit(1)
}
