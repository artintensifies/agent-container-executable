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
	if !strings.Contains(string(entry), "authMiddleware(policyMiddleware(mcpHandler))") || !strings.Contains(string(entry), "capabilityEnabled(op.name)") || !strings.Contains(string(entry), "connectionBaseURL()") || !strings.Contains(string(entry), "apiToken()") || !strings.Contains(string(entry), "agentName()") || !strings.Contains(string(entry), "verifyBetterAuthToken") || !strings.Contains(string(entry), "oauthMetadataHandler") || !strings.Contains(string(entry), "applyIdentityAssertion") || !strings.Contains(string(entry), "ensureIdentityTransportSecure") || strings.Contains(string(entry), "forwardIncomingBearer()") || !strings.Contains(string(entry), "safeCustomHeader") { t.Fatal("generated MCP runtime is missing capability, connection, policy or OAuth forwarding support") }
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

func TestImportPreservesDeveloperConfiguration(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "acx.toml"), []byte("name = \"sample\"\nformat_version = 1\n"), 0644); err != nil { t.Fatal(err) }
	spec := filepath.Join(root, "openapi.json")
	document := `{"openapi":"3.1.0","info":{"title":"Sample","version":"1.0.0"},"servers":[{"url":"http://127.0.0.1:3000"}],"paths":{"/health":{"get":{"operationId":"getHealth"}}}}`
	if err := os.WriteFile(spec, []byte(document), 0644); err != nil { t.Fatal(err) }
	if err := Import(root, spec); err != nil { t.Fatal(err) }

	customCapabilities := "version: \"1.0\"\ncapabilities:\n  - name: getHealth\n    method: GET\n    path: /health\n    enabled: false\n"
	customConnections := "version: \"1.0\"\nconnections:\n  api:\n    type: http\n    base_url: http://127.0.0.1:4321\n    auth:\n      bearer_token_env: CUSTOM_TOKEN\n"
	customAgent := "version: \"1.0\"\nname: My Custom Agent\nprotocol: mcp\n"
	customPolicy := "version: \"1.0\"\ndefault:\n  enabled: true\n  effect: deny\nrules: []\n"
	for file, data := range map[string]string{"capabilities.yaml":customCapabilities, "connections.yaml":customConnections, "agent.yaml":customAgent, "policies.yaml":customPolicy} {
		if err := os.WriteFile(filepath.Join(root, file), []byte(data), 0644); err != nil { t.Fatal(err) }
	}
	if err := Import(root, spec); err != nil { t.Fatal(err) }
	for file, want := range map[string]string{"capabilities.yaml":"enabled: false", "connections.yaml":"127.0.0.1:4321", "agent.yaml":"My Custom Agent", "policies.yaml":"effect: deny"} {
		raw, err := os.ReadFile(filepath.Join(root, file)); if err != nil { t.Fatal(err) }
		if !strings.Contains(string(raw), want) { t.Errorf("%s lost developer configuration; wanted %q in %s", file, want, string(raw)) }
	}
}
