// The PC distribution embeds the local authoritative server. Closing the game
// closes the listener, so there is no detached background service.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/directory"
	"reliquia/server/internal/gate"
	"reliquia/server/internal/nxstore"
)

// The Windows preview uses a separate save directory, selected at build time.
var saveProfile = "PC-Beta-3D"

func main() {
	check := flag.String("check", "", "临时世界自检 world-1 / world-2 / world-3 / world-4 / world-5 / world-11 / world-90 / legend-90..93 / world-duo / world-runes 或二维回归")
	listen := flag.String("listen", "127.0.0.1:0", "本机服务地址")
	flag.Parse()
	if err := run(*check, *listen); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(check, listen string) (err error) {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	root := filepath.Dir(exe)
	if err = os.Chdir(root); err != nil {
		return err
	}
	project := filepath.Join(root, "src", "client")
	worldJob, worldCheck := map[string]string{
		"world-1": "1", "world-2": "2", "world-3": "3", "world-4": "4", "world-5": "5", "world-11": "11", "world-90": "90",
		"world-duo": "1", "world-runes": "1",
		"legend-90": "90", "legend-91": "91", "legend-92": "92", "legend-93": "93",
	}[check]
	// Launch the 3D world by default. Only legacy protocol checks use a flat map.
	terrain := filepath.Join(project, "maps", "royalia.json")
	if check != "" && !worldCheck {
		terrain = ""
	}
	restart := check == "entrance" || (worldCheck && check != "world-duo" && !strings.HasPrefix(check, "legend-"))
	var data string
	log := io.Writer(os.Stdout)
	if check != "" {
		data, err = os.MkdirTemp("", "reliquia-beta-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(data)
		listen = "127.0.0.1:0"
	} else {
		base, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		data = filepath.Join(base, "Reliquia", saveProfile)
		if err = os.MkdirAll(data, 0700); err != nil {
			return err
		}
		f, openErr := os.OpenFile(filepath.Join(data, "launcher.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if openErr != nil {
			return openErr
		}
		defer f.Close()
		log = f
		defer func() {
			if err != nil {
				fmt.Fprintln(f, time.Now(), err)
			}
		}()
	}
	pack, err := dataspec.CompileNext(filepath.Join(root, "settings", "dataspec_next"))
	if err != nil {
		return err
	}
	save := filepath.Join(data, "world")
	if _, err = os.Stat(filepath.Join(save, "next.root")); os.IsNotExist(err) {
		if _, statErr := os.Stat(filepath.Join(save, "world.sqlite")); !os.IsNotExist(statErr) {
			return fmt.Errorf("存档标记缺失，请检查 %s", save)
		}
		if err = nxstore.Init(save, "next"); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	for pass := 0; pass < 2; pass++ {
		err = func() error {
			db, err := nxstore.OpenWithItems(save, "next", pack.Items)
			if err != nil {
				return err
			}
			defer db.Close()
			if err = db.Backup(data); err != nil {
				return err
			}
			srv, err := gate.ListenNx(gate.NxConfig{World: "next", Maps: pack.SpawnMap, Addr: listen, Pack: pack, Dir: directory.New(db), Terrain3D: terrain})
			if err != nil {
				return err
			}
			defer srv.Close()
			addr := srv.Addr()
			fmt.Fprintln(log, time.Now(), "本地世界", addr)
			args := []string{"--path", project}
			ctx := context.Background()
			marker := ""
			if check != "" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 300*time.Second)
				defer cancel()
				args = append(args, "--headless")
				if !worldCheck {
					args = append(args, "--script")
				}
			}
			switch check {
			case "":
				args = append(args, "--", "--server="+addr)
			case "legend-90", "legend-91", "legend-92", "legend-93":
				args = append(args, "--", "--server="+addr, "--verify-online", "--legends", "--job="+worldJob)
				marker = "WINDOWS LEGEND PASS"
			case "world-1", "world-2", "world-3", "world-4", "world-5", "world-11", "world-90", "world-duo", "world-runes":
				args = append(args, "--", "--server="+addr, "--verify-online", "--package-check", "--job="+worldJob)
				marker = "3D ONLINE PASS"
				switch {
				case pass == 1:
					args = append(args, "--check-restored")
					marker = "3D RESTORE PASS"
				case check == "world-duo":
					args = append(args, "--duo")
					marker = "3D DUO PASS"
				case check == "world-runes":
					args = append(args, "--runes")
				}
			case "entrance", "mouse":
				marker = "Entrance PASS"
				args = append(args, "res://tests/entrance.gd", "--", "--server="+addr)
				if check == "mouse" {
					args = append(args, "--mouse")
					marker = "Mouse PASS"
				}
				if pass == 1 {
					args = append(args, "--resume")
				}
			case "party", "duo":
				marker = "Party PASS"
				args = append(args, "res://lab/party_expedition.gd", "--", addr)
				if check == "duo" {
					args = append(args, "--duo")
				}
			case "vault":
				marker = "Online PASS"
				args = append(args, "res://lab/local_expedition.gd", "--", addr, "3", "--verify-vault")
			default:
				return fmt.Errorf("unknown check %q", check)
			}
			client := exec.CommandContext(ctx, filepath.Join(root, "bin", "Godot.exe"), args...)
			var output bytes.Buffer
			client.Stdout = log
			if check != "" {
				client.Env = append(os.Environ(), "APPDATA="+data, "LOCALAPPDATA="+data)
				client.Stdout = io.MultiWriter(log, &output)
			}
			client.Stderr = client.Stdout
			if err = client.Run(); err != nil {
				return err
			}
			if check != "" && (!bytes.Contains(output.Bytes(), []byte(marker)) || bytes.Contains(output.Bytes(), []byte("ERROR:"))) {
				return fmt.Errorf("%s verification failed", check)
			}
			return nil
		}()
		if err != nil || !restart {
			return err
		}
		// Restart from a restored backup for the second login.
		if pass == 0 {
			db, err := nxstore.OpenWithItems(save, "next", pack.Items)
			if err != nil {
				return err
			}
			err = db.Backup(data)
			if closeErr := db.Close(); closeErr != nil {
				return closeErr
			}
			if err != nil {
				return err
			}
			save = filepath.Join(data, "restore")
			if err = os.Mkdir(save, 0700); err != nil {
				return err
			}
			if err = os.WriteFile(filepath.Join(save, "next.root"), []byte("next\n"), 0600); err != nil {
				return err
			}
			if err = os.Rename(filepath.Join(data, "before-start.sqlite"), filepath.Join(save, "world.sqlite")); err != nil {
				return err
			}
		}
	}
	return nil
}
