package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverPackageInDir(t *testing.T) {
	dir := t.TempDir()
	if _, err := discoverPackageInDir(dir); err == nil { t.Fatal("expected error when no package exists") }

	first := filepath.Join(dir, "first.acx")
	if err := os.WriteFile(first, []byte("placeholder"), 0600); err != nil { t.Fatal(err) }
	got, err := discoverPackageInDir(dir)
	if err != nil { t.Fatal(err) }
	if got != first { t.Fatalf("got %q, want %q", got, first) }

	second := filepath.Join(dir, "second.acx")
	if err := os.WriteFile(second, []byte("placeholder"), 0600); err != nil { t.Fatal(err) }
	if _, err := discoverPackageInDir(dir); err == nil { t.Fatal("expected error when multiple packages exist") }
}
