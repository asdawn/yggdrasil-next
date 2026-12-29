package dataspec

import (
	"path/filepath"
	"testing"

	"reliquia/server/internal/repo"
)

func TestElvenLexicon(t *testing.T) {
	pack, err := CompileNext(filepath.Join(repo.Root(), "settings", "dataspec_next"))
	if err != nil {
		t.Fatal(err)
	}
	if len(elvenTable) != 42 {
		t.Fatal("expected 36 runes and six charms")
	}
	rules := pack.Runes
	seen := map[int64]bool{}
	for i, row := range elvenTable {
		if i < 6 {
			if row.ID != rules.Rune[i].ID || row.Stat != rules.Rune[i].Stat || row.Value != rules.Rune[i].Value {
				t.Fatal("changed old rune", i)
			}
			continue
		}
		var code int64
		for _, n := range row.Order {
			if n < 0 || n >= i || n >= 36 {
				t.Fatal("unreachable ingredient", row)
			}
			code = code<<6 | int64(n+1)
		}
		if seen[code] {
			t.Fatal("duplicate sequence", row)
		}
		seen[code] = true
		inputs, ok := ElvenFormula(code, row.ID, int64(row.Fee))
		if !ok || len(inputs) != len(row.Order) {
			t.Fatal("bad recipe", row)
		}
		for j, n := range row.Order {
			if inputs[j] != elvenTable[n].ID {
				t.Fatal("wrong ingredient", row)
			}
		}
		for _, p := range []int64{code >> 6, code<<6 | 1, code ^ 1, -1} {
			if _, ok := ElvenFormula(p, row.ID, int64(row.Fee)); ok {
				t.Fatal("bad code accepted", row)
			}
		}
		if _, ok := ElvenFormula(code, row.ID, 0); ok {
			t.Fatal("free craft")
		}
		if i >= 36 {
			if _, ok := rules.Fit(1, []int{row.ID}); ok {
				t.Fatal("socketed a charm")
			}
			if stat, v := ElvenCharm(row.ID); stat == "" || v == 0 {
				t.Fatal("missing charm buff")
			}
			continue
		}
		one, ok := rules.Fit(1, []int{row.ID})
		if !ok || one.Stats[row.Stat] != row.Value {
			t.Fatal("single", row)
		}
		pair, ok := rules.Fit(1, []int{row.ID, elvenTable[i^1].ID})
		if !ok || (i%2 == 0) != (pair.Combo != "") {
			t.Fatal("pair", row)
		}
		if _, ok := rules.Fit(2, []int{row.ID}); ok != (i%6 < 2) {
			t.Fatal("bow restriction", row)
		}
		for _, wrong := range []int{row.ID, elvenTable[i-6].ID, elvenTable[(i+2)%36].ID} {
			if _, ok := rules.Fit(1, []int{row.ID, wrong}); ok {
				t.Fatal("wrong tier or family", row, wrong)
			}
		}
	}
}
