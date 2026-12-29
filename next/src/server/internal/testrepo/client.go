// Package testrepo locates the optional 3D checkout for cross-repository tests.
package testrepo

import (
	"os"
	"path/filepath"
	"testing"

	"reliquia/server/internal/repo"
)

// Client returns the 3D client's next directory. A missing asset or a broken
// checkout must fail the test. Only a completely absent sibling is optional.
func Client(t testing.TB) string {
	t.Helper()
	dir := filepath.Join(repo.Root(), "..", "..", "yggdrasil-client-3d")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Skip("cross-client test requires the sibling yggdrasil-client-3d checkout")
	} else if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "next")
}
