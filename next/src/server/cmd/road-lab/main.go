// Local, ephemeral playtest. Godot sends controller state only. The Go
// process owns every tick and exits with its client. No accounts or saves.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"reliquia/server/internal/sim/road"
)

type command struct {
	Practice                      bool
	Kit                           int
	Paused                        bool
	DX, DY                        int
	Held, Interact, Special, Tech bool
}

type snapshot struct {
	Practice bool
	road.State
	Events []road.Event
	Paused bool
	Round  int
}

func serve(c net.Conn) error {
	defer c.Close()
	done := make(chan struct{})
	defer close(done)
	controls := make(chan command, 8)
	go func() {
		defer close(controls)
		sc := bufio.NewScanner(io.LimitReader(c, 1<<30))
		sc.Buffer(make([]byte, 512), 512)
		for sc.Scan() {
			var cmd command
			if json.Unmarshal(sc.Bytes(), &cmd) != nil {
				return
			}
			select {
			case controls <- cmd:
			case <-done:
				return
			}
		}
	}()
	clock := time.NewTicker(time.Second / 20)
	defer clock.Stop()
	var state snapshot
	var held road.Input
	enc := json.NewEncoder(c)
	for {
		select {
		case cmd, ok := <-controls:
			if !ok {
				return nil
			}
			if _, ok := road.StartKit(cmd.Kit); ok {
				rate := 20
				if cmd.Practice {
					rate = 12
				}
				clock.Reset(time.Second / time.Duration(rate))
				state = snapshot{Practice: cmd.Practice, State: road.NewField(road.Config{Kit: cmd.Kit}), Round: state.Round + 1}
				held = road.Input{ID: 1}
			} else {
				state.Paused = cmd.Paused
				held = road.Input{ID: 1, DX: cmd.DX, DY: cmd.DY, Held: cmd.Held, Interact: cmd.Interact, Special: !cmd.Paused && (held.Special || cmd.Special), Tech: !cmd.Paused && (held.Tech || cmd.Tech)}
				if cmd.Paused && state.Round != 0 {
					state.Players[0].Charge = 0
					state.Players[0].Work = 0
				}
			}
		case <-clock.C:
			if state.Round == 0 {
				continue
			}
			state.Events = nil
			if !state.Paused && !state.Done {
				state.Events = road.StepField(&state.State, []road.Input{held})
				held.Special, held.Tech = false, false
			}
			if err := c.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
				return err
			}
			if err := enc.Encode(state); err != nil {
				return err
			}
		}
	}
}
func launch() error {
	practice := flag.Bool("practice", false, "start with 60 percent training speed")
	kit := flag.Int("kit", 1, "verification kit 1–6")
	verify := flag.Bool("verify", false, "headless live-client smoke test")
	client := flag.String("client", "../client", "Godot project directory")
	bin := flag.String("godot", "godot", "Godot executable")
	flag.Parse()
	project, err := filepath.Abs(*client)
	if err != nil {
		return err
	}
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer ln.Close()
	args := []string{"--path", project, "res://lab/RoadField.tscn", "--", fmt.Sprintf("--port=%d", ln.Addr().(*net.TCPAddr).Port)}
	if *practice {
		args = append(args, "--practice")
	}
	if *verify {
		args = append([]string{"--headless"}, args...)
		args = append(args, "--verify", fmt.Sprintf("--kit=%d", *kit))
	}
	cmd := exec.Command(*bin, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	connected := make(chan net.Conn)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		c, e := ln.Accept()
		if e != nil {
			return
		}
		select {
		case connected <- c:
		case <-stop:
			c.Close()
		}
	}()
	select {
	case err := <-exited:
		return fmt.Errorf("Godot quit before connecting (%v)", err)
	case <-time.After(20 * time.Second):
		cmd.Process.Kill()
		<-exited
		return errors.New("Godot connection timed out")
	case c := <-connected:
		ln.Close()
		go func() {
			if e := serve(c); e != nil {
				log.Print(e)
			}
		}()
		return <-exited
	}
}
func main() {
	if err := launch(); err != nil {
		log.Fatal(err)
	}
}
