package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTestACXProject(t *testing.T, root string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "client", "capabilities"), 0755); err != nil { t.Fatal(err) }
	manifest := "name = \"test-app\"\nformat_version = 1\nprotocol = \"mcp\"\n[client]\nentrypoint = \"client/capabilities\"\n"
	if err := os.WriteFile(filepath.Join(root, "acx.toml"), []byte(manifest), 0644); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "client", "capabilities", "main.go"), []byte("package main\nfunc main() {}\n"), 0644); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module test.local/acx\n\ngo 1.23\n"), 0644); err != nil { t.Fatal(err) }
}

func TestDefaultBuildOutputForNestedNextJSProject(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "client")
	acxDir := filepath.Join(root, ".acx")
	writeTestACXProject(t, acxDir)

	got, err := defaultBuildOutput(root)
	if err != nil { t.Fatal(err) }
	want := filepath.Join(parent, "client.acx")
	if got != want { t.Fatalf("defaultBuildOutput() = %q, want %q", got, want) }
}

func TestDefaultBuildOutputPreservesNativeProjectDefault(t *testing.T) {
	root := t.TempDir()
	writeTestACXProject(t, root)

	got, err := defaultBuildOutput(root)
	if err != nil { t.Fatal(err) }
	if got != "" { t.Fatalf("defaultBuildOutput() = %q, want empty so packager uses native project default", got) }
}
