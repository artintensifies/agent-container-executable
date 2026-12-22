package nextjs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitGeneratesOpenAPIAndPolicy(t *testing.T) {
	root := t.TempDir()
	pkg := `{"dependencies":{"next":"15.0.0"}}`
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(pkg), 0644); err != nil { t.Fatal(err) }
	route := filepath.Join(root, "app", "api", "health", "route.ts")
	if err := os.MkdirAll(filepath.Dir(route), 0755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(route, []byte("export async function GET() { return Response.json({ ok: true }) }"), 0644); err != nil { t.Fatal(err) }

	if err := Init(root); err != nil { t.Fatal(err) }
	acxDir := filepath.Join(root, ".acx")
	for _, rel := range []string{"acx.toml", "acx.openapi.json", "openapi.generated.json", "agent.yaml", "connections.yaml", "capabilities.yaml", "policies.yaml", "go.mod", "client/capabilities/main.go"} {
		if _, err := os.Stat(filepath.Join(acxDir, rel)); err != nil { t.Errorf("expected generated file %s: %v", rel, err) }
	}
	policy, err := os.ReadFile(filepath.Join(acxDir, "policies.yaml"))
	if err != nil { t.Fatal(err) }
	if !strings.Contains(string(policy), "protect-delete") { t.Fatal("default destructive-operation policy missing") }
	runtimeSource, err := os.ReadFile(filepath.Join(acxDir, "client", "capabilities", "main.go"))
	if err != nil { t.Fatal(err) }
	if !strings.Contains(string(runtimeSource), "authMiddleware(policyMiddleware(mcpHandler))") { t.Fatal("generated runtime does not enforce policies") }
}

func TestInitPrefersExistingOpenAPI(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"devDependencies":{"next":"15.0.0"}}`), 0644); err != nil { t.Fatal(err) }
	spec := `{"openapi":"3.1.0","info":{"title":"Existing","version":"1.0.0"},"paths":{"/health":{"get":{"operationId":"health"}}}}`
	if err := os.WriteFile(filepath.Join(root, "openapi.json"), []byte(spec), 0644); err != nil { t.Fatal(err) }
	if err := Init(root); err != nil { t.Fatal(err) }
	raw, err := os.ReadFile(filepath.Join(root, ".acx", "acx.openapi.json"))
	if err != nil { t.Fatal(err) }
	if !strings.Contains(string(raw), "Existing") { t.Fatal("existing OpenAPI document was not imported") }
}


func TestInitDetectsBetterAuthMCPWithoutImplicitlyForwardingBearer(t *testing.T) {
	root := t.TempDir()
	pkg := `{"dependencies":{"next":"16.0.0","better-auth":"1.4.0","@better-auth/mcp":"1.4.0"}}`
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(pkg), 0644); err != nil { t.Fatal(err) }
	route := filepath.Join(root, "app", "api", "organizations", "route.ts")
	if err := os.MkdirAll(filepath.Dir(route), 0755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(route, []byte("export async function GET() { return Response.json({ ok: true }) }"), 0644); err != nil { t.Fatal(err) }
	authFile := filepath.Join(root, "src", "lib", "auth.ts")
	if err := os.MkdirAll(filepath.Dir(authFile), 0755); err != nil { t.Fatal(err) }
	authSource := `import { mcp } from "@better-auth/mcp";
export const auth = betterAuth({ plugins: [mcp({ resource: "https://api.example.com/mcp" })] });`
	if err := os.WriteFile(authFile, []byte(authSource), 0644); err != nil { t.Fatal(err) }

	if err := Init(root); err != nil { t.Fatal(err) }
	connections, err := os.ReadFile(filepath.Join(root, ".acx", "connections.yaml"))
	if err != nil { t.Fatal(err) }
	if !strings.Contains(string(connections), "forward_incoming_bearer: false") {
		t.Fatalf("Better Auth MCP detection must not implicitly enable token forwarding: %s", connections)
	}
	runtimeSource, err := os.ReadFile(filepath.Join(root, ".acx", "client", "capabilities", "main.go"))
	if err != nil { t.Fatal(err) }
	for _, expected := range []string{"incomingAuthorization", "verifyBetterAuthToken", "oauthMetadataHandler", "safeCustomHeader", "ACX tool call started"} {
		if !strings.Contains(string(runtimeSource), expected) { t.Errorf("generated runtime missing %q", expected) }
	}
}

func TestSetupBetterAuthConfiguresOAuthResourceForExistingProject(t *testing.T) {
	root := t.TempDir()
	pkg := `{"dependencies":{"next":"16.0.0","better-auth":"1.4.0","@better-auth/mcp":"1.4.0"}}`
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(pkg), 0644); err != nil { t.Fatal(err) }
	route := filepath.Join(root, "app", "api", "health", "route.ts")
	if err := os.MkdirAll(filepath.Dir(route), 0755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(route, []byte("export async function GET() { return Response.json({ ok: true }) }"), 0644); err != nil { t.Fatal(err) }
	if err := Init(root); err != nil { t.Fatal(err) }
	authFile := filepath.Join(root, "src", "lib", "auth.ts")
	if err := os.MkdirAll(filepath.Dir(authFile), 0755); err != nil { t.Fatal(err) }
	authSource := `import { mcp } from "@better-auth/mcp";
export const auth = betterAuth({ plugins: [mcp({ resource: "https://api.example.com/mcp" })] });`
	if err := os.WriteFile(authFile, []byte(authSource), 0644); err != nil { t.Fatal(err) }

	if err := SetupBetterAuth(root, "https://auth.example.com/api/auth", "https://api.example.com/mcp", []string{"openid", "profile"}); err != nil { t.Fatal(err) }
	connections, err := os.ReadFile(filepath.Join(root, ".acx", "connections.yaml"))
	if err != nil { t.Fatal(err) }
	for _, expected := range []string{"issuer: https://auth.example.com/api/auth", "audience: https://api.example.com/mcp", "jwks_url: https://auth.example.com/api/auth/jwks", "forward_incoming_bearer: false", "acx:execute"} {
		if !strings.Contains(string(connections), expected) { t.Errorf("OAuth resource configuration missing %q: %s", expected, connections) }
	}
	if _, err := os.Stat(filepath.Join(root, "ACX_BETTER_AUTH_SETUP.md")); err != nil { t.Fatal("expected generated Better Auth setup guide:", err) }
	helper, err := os.ReadFile(filepath.Join(root, "src", "lib", "acx-auth.ts"))
	if err != nil { t.Fatal("expected generated ACX identity verifier:", err) }
	if !strings.Contains(string(helper), "hasAcxIdentityHeaders") || !strings.Contains(string(helper), "verifyAcxIdentity") { t.Fatal("generated identity verifier must support fail-closed assertion detection") }
	envFile, err := os.ReadFile(filepath.Join(root, ".env.local"))
	if err != nil { t.Fatal(err) }
	if !strings.Contains(string(envFile), "ACX_IDENTITY_SHARED_SECRET=") || !strings.Contains(string(envFile), "ACX_MCP_RESOURCE=https://api.example.com/mcp") { t.Fatalf("ACX environment configuration missing: %s", envFile) }
}
