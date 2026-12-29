package gate

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHealthListenInUse(t *testing.T) {
	world, _, _ := mazeFixture(t)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	addr := occupied.Addr().String()
	cfg := NxConfig{World: "next", Maps: world.pack.SpawnMap, Pack: world.pack, Dir: world.dir, Addr: "127.0.0.1:0", HTTPAddr: addr}
	s, err := ListenNx(cfg)
	if s != nil {
		s.Close()
		t.Fatal("game started without the requested health endpoint")
	}
	if err == nil || !strings.Contains(err.Error(), addr) {
		t.Fatal("missing health address", err)
	}
}

func TestHealthListenRestart(t *testing.T) {
	world, _, _ := mazeFixture(t)
	cfg := NxConfig{World: "next", Maps: world.pack.SpawnMap, Pack: world.pack, Dir: world.dir, Addr: "127.0.0.1:0", HTTPAddr: "127.0.0.1:0"}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	for i := range 4 {
		s, err := ListenNx(cfg)
		if err != nil {
			t.Fatal("rebind", i, err)
		}
		cfg.Addr, cfg.HTTPAddr = s.Addr(), s.HealthAddr()
		if i == 0 || i == 3 {
			err = func() error {
				r, e := client.Get("http://" + cfg.HTTPAddr + "/healthz")
				if e != nil {
					return e
				}
				defer r.Body.Close()
				body, e := io.ReadAll(io.LimitReader(r.Body, 256))
				if e != nil {
					return e
				}
				if r.StatusCode != 200 || string(body) != "ok build=next rules="+world.pack.RulesDigest+"\n" {
					return fmt.Errorf("HTTP %d body %q", r.StatusCode, body)
				}
				return nil
			}()
		}
		if closeErr := s.Close(); closeErr != nil {
			t.Fatal(i, closeErr)
		}
		if err != nil {
			t.Fatal(i, err)
		}
	}
	// A failed bind must not leave the game port occupied.
	cfg.HTTPAddr = cfg.Addr
	s, err := ListenNx(cfg)
	if s != nil {
		s.Close()
		t.Fatal("reused the game listener as HTTP")
	}
	if err == nil {
		t.Fatal("missing port conflict")
	}
	cfg.HTTPAddr = ""
	s, err = ListenNx(cfg)
	if err != nil {
		t.Fatal("game listener leaked", err)
	}
	defer s.Close()
	if s.http != nil || s.HealthAddr() != "" {
		t.Fatal("unexpected health service")
	}
}
