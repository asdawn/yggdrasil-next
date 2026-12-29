package main

import (
	"fmt"
	"os"

	"path/filepath"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/next/night"
	"reliquia/server/internal/repo"
)

func main() {
	root := repo.Root() + "/settings/dataspec_next"
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	if err := dataspec.WritePublicFiles(root); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	mobPath := filepath.Join(root, "..", "maps", "mobs.txt")
	if err := night.WriteMobTable(mobPath); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("wrote public terrain, sites, and", mobPath)
}
