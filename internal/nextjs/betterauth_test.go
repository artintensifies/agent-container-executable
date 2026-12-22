package nextjs

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDetectBetterAuthMCP(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src", "lib"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "app"), 0755); err != nil {
		t.Fatal(err)
	}
	authSource := `import { betterAuth } from "better-auth";
import { jwt } from "better-auth/plugins";
import { mcp } from "@better-auth/mcp";

const adminMcpResource =
  process.env.LAZULI_ADMIN_MCP_RESOURCE ??
  "https://admin-mcp.example.test/mcp";
const adminScopes = ["app:read", "app:write"];
const oauthScopes = ["openid", "profile", ...adminScopes];

export const auth = betterAuth({
  plugins: [
    jwt(),
    mcp({
      resource: adminMcpResource,
      scopes: oauthScopes,
    }),
  ],
});`
	if err := os.WriteFile(filepath.Join(root, "src", "lib", "auth.ts"), []byte(authSource), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env.local"), []byte("BETTER_AUTH_URL=https://app.example.test\nLAZULI_ADMIN_MCP_RESOURCE=https://oauth-resource.example.test/mcp\n"), 0644); err != nil {
		t.Fatal(err)
	}

	got, err := DetectBetterAuth(root)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("expected Better Auth MCP integration to be detected")
	}
	if got.Issuer != "https://app.example.test/api/auth" {
		t.Fatalf("issuer = %q", got.Issuer)
	}
	if got.Resource != "https://app.example.test/api/acx/mcp" {
		t.Fatalf("resource = %q", got.Resource)
	}
	wantScopes := []string{"openid", "profile", "app:read", "app:write"}
	if !reflect.DeepEqual(got.Scopes, wantScopes) {
		t.Fatalf("scopes = %#v, want %#v", got.Scopes, wantScopes)
	}
}

func TestConfigureBetterAuthPreservesConnections(t *testing.T) {
	root := t.TempDir()
	acxDir := filepath.Join(root, ".acx")
	if err := os.MkdirAll(acxDir, 0755); err != nil {
		t.Fatal(err)
	}
	authSource := `import { betterAuth } from "better-auth";
import { mcp } from "@better-auth/mcp";
export const auth = betterAuth({
  plugins: [mcp({ resource: "https://app.example.test/mcp", scopes: ["openid", "app:read"] })],
});`
	if err := os.WriteFile(filepath.Join(root, "auth.ts"), []byte(authSource), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("BETTER_AUTH_URL=https://app.example.test\n"), 0644); err != nil {
		t.Fatal(err)
	}
	existing := "version: \"1.0\"\nconnections:\n  api:\n    type: http\n    base_url: http://127.0.0.1:3000\n"
	connectionPath := filepath.Join(acxDir, "connections.yaml")
	if err := os.WriteFile(connectionPath, []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}

	got, err := ConfigureBetterAuth(root, acxDir)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("expected Better Auth integration")
	}
	raw, err := os.ReadFile(connectionPath)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	api := document["connections"].(map[string]any)["api"].(map[string]any)
	if api["base_url"] != "http://127.0.0.1:3000" {
		t.Fatalf("existing API connection was changed: %#v", api)
	}
	auth := document["auth"].(map[string]any)
	if auth["provider"] != "better-auth" || auth["issuer"] != "https://app.example.test/api/auth" || auth["resource"] != "https://app.example.test/api/acx/mcp" || auth["forward_bearer_token"] != true {
		t.Fatalf("unexpected generated auth config: %#v", auth)
	}
	if !strings.Contains(string(raw), "app:read") {
		t.Fatalf("generated auth scopes missing: %s", raw)
	}
}

func TestDetectBetterAuthWithoutMCPReturnsNil(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "auth.ts"), []byte(`import { betterAuth } from "better-auth"; export const auth = betterAuth({});`), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := DetectBetterAuth(root)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("expected no MCP integration, got %#v", got)
	}
}

func TestInitAutoConfiguresBetterAuthMCP(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"dependencies":{"next":"16.0.0","better-auth":"1.7.0","@better-auth/mcp":"1.7.0"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	route := filepath.Join(root, "app", "api", "health", "route.ts")
	if err := os.MkdirAll(filepath.Dir(route), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(route, []byte("export async function GET() { return Response.json({ ok: true }) }"), 0644); err != nil {
		t.Fatal(err)
	}
	authSource := `import { betterAuth } from "better-auth";
import { mcp } from "@better-auth/mcp";
export const auth = betterAuth({
  plugins: [mcp({ resource: "https://app.example.test/mcp", scopes: ["openid", "app:read"] })],
});`
	if err := os.WriteFile(filepath.Join(root, "auth.ts"), []byte(authSource), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env.local"), []byte("BETTER_AUTH_URL=https://app.example.test\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := Init(root); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, ".acx", "connections.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	auth := document["auth"].(map[string]any)
	if auth["provider"] != "better-auth" || auth["issuer"] != "https://app.example.test/api/auth" || auth["resource"] != "https://app.example.test/mcp" || auth["forward_bearer_token"] != true {
		t.Fatalf("Better Auth was not configured in generated connections: %#v", auth)
	}
}
