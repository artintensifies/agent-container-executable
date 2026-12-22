package openapi

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportOpenAPIYAML(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"client/capabilities", "client/adapters", "client/protocols", "server/identity", "server/authorization", "server/credentials", "server/policies", "assets"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil { t.Fatal(err) }
	}
	if err := os.WriteFile(filepath.Join(root, "acx.toml"), []byte("name = \"sample\"\nformat_version = 1\n"), 0644); err != nil { t.Fatal(err) }
	spec := filepath.Join(root, "openapi.yaml")
	content := "openapi: 3.0.3\ninfo:\n  title: Sample\n  version: 1.0.0\nservers:\n  - url: https://api.example.test\npaths:\n  /health:\n    get:\n      operationId: getHealth\n      summary: Health check\n"
	if err := os.WriteFile(spec, []byte(content), 0644); err != nil { t.Fatal(err) }
	if err := Import(root, spec); err != nil { t.Fatal(err) }
	raw, err := os.ReadFile(filepath.Join(root, "acx.openapi.json")); if err != nil { t.Fatal(err) }
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil { t.Fatal(err) }
	if doc["openapi"] != "3.0.3" { t.Fatalf("unexpected OpenAPI version: %v", doc["openapi"]) }
	for _, rel := range []string{"agent.yaml", "connections.yaml", "capabilities.yaml", "policies.yaml"} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil { t.Errorf("expected generated architecture file %s: %v", rel, err) }
	}
	entry, err := os.ReadFile(filepath.Join(root, "client", "capabilities", "main.go")); if err != nil { t.Fatal(err) }
	if len(entry)==0 { t.Fatal("generated MCP entry point is empty") }
	if !strings.Contains(string(entry), "policyMiddleware(mcpHandler)") || !strings.Contains(string(entry), "capabilityEnabled(op.name)") || !strings.Contains(string(entry), "connectionBaseURL()") || !strings.Contains(string(entry), "apiToken()") { t.Fatal("generated MCP runtime is missing capability, connection or policy enforcement") }
	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = root
	if output, err := tidy.CombinedOutput(); err != nil { t.Fatalf("generated module tidy failed: %v\n%s", err, output) }
	cmd := exec.Command("go", "build", "-o", filepath.Join(root, "acx-test"), "./client/capabilities")
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil { t.Fatalf("generated MCP application did not compile: %v\n%s", err, output) }
}

func TestImportRejectsUnsupportedVersion(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "acx.toml"), []byte("name = \"sample\""), 0644); err != nil { t.Fatal(err) }
	spec := filepath.Join(root, "openapi.json")
	if err := os.WriteFile(spec, []byte(`{"openapi":"2.0","paths":{"/health":{"get":{}}}}`), 0644); err != nil { t.Fatal(err) }
	if err := Import(root, spec); err == nil { t.Fatal("expected unsupported OpenAPI version error") }
}
