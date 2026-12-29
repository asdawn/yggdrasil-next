package main

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/nxstore"
	"reliquia/server/internal/repo"
)

func TestServeWorldReleasesSaveLock(t *testing.T) {
	settings := filepath.Join(repo.Root(), "settings")
	pack, err := dataspec.CompileNext(filepath.Join(settings, "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	save := t.TempDir()
	if err := nxstore.Init(save, "next"); err != nil {
		t.Fatal(err)
	}
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	cfg := gate.NxConfig{
		World: "next", Maps: pack.SpawnMap, Pack: pack,
		Terrain3D: filepath.Join(settings, "terrain3d", "royalia.json"),
		Addr:      "127.0.0.1:0", HTTPAddr: busy.Addr().String(),
	}
	// An early stop can arrive during startup. A bind failure must still be
	// reported, and must not prevent the next process opening the same world.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	start := func() error {
		db, err := nxstore.OpenWithItems(save, cfg.World, cfg.Pack.Items)
		if err != nil {
			t.Fatal(err)
		}
		return serveWorld(ctx, db, "sqlite", cfg)
	}
	if err := start(); err == nil || !strings.Contains(err.Error(), cfg.HTTPAddr) {
		t.Fatal("missing health conflict", err)
	}
	cfg.HTTPAddr = "127.0.0.1:0"
	if err := start(); err != nil {
		t.Fatal("startup after conflict", err)
	}
	cfg.HTTPAddr = ""
	if err := start(); err != nil {
		t.Fatal("restart after stop", err)
	}
}
