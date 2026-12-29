// Export the standalone career preview. No world is opened.
package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"

	"reliquia/server/internal/next/careers"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("go run ./cmd/career-atlas <atlas.json>")
	}
	doc, err := careers.Catalog()
	if err != nil {
		log.Fatal(err)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		log.Fatal(err)
	}
	out := os.Args[1]
	if err = os.MkdirAll(filepath.Dir(out), 0755); err != nil {
		log.Fatal(err)
	}
	if err = os.WriteFile(out, append(data, '\n'), 0644); err != nil {
		log.Fatal(err)
	}
	log.Printf("%d stages / %d builds / %d levels", len(doc.Models), len(doc.Cards), len(doc.TotalXP))
}
