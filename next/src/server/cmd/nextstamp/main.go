// nextstamp：为 settings/dataspec_next/manifest.toml 回填各文件 sha256。
package main

import (
	"fmt"
	"os"

	"reliquia/server/internal/dataspec"
	"reliquia/server/internal/repo"
)

func main() {
	root := repo.Root()
	dir := root + string(os.PathSeparator) + "settings" + string(os.PathSeparator) + "dataspec_next"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	if err := dataspec.StampNextManifest(dir); err != nil {
		fmt.Fprintf(os.Stderr, "nextstamp: %v\n", err)
		os.Exit(1)
	}
	pack, err := dataspec.CompileNext(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "compile after stamp: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("stamped %s\nrules=%s\ndisplay=%s\nassets=%s\n", dir, pack.RulesDigest, pack.DisplayDigest, pack.AssetsDigest)
}
