package nextjs

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/artintensifies/acx/internal/openapi"
	"gopkg.in/yaml.v3"
)

var (
	appMethodRE = regexp.MustCompile(`(?im)\bexport\s+(?:(?:async)\s+)?(?:function\s+|(?:const|let|var)\s+)(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\b`)
	pagesMethodRE = regexp.MustCompile(`(?im)(?:req|request)\.method\s*(?:===|==)\s*["'](GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)["']|case\s+["'](GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)["']`)
)

func Init(root string) error {
	root, err := filepath.Abs(root)
	if err != nil { return err }
	if err := verifyNextProject(root); err != nil { return err }

	acxDir := filepath.Join(root, ".acx")
	if _, err := os.Stat(acxDir); err == nil {
		return fmt.Errorf("ACX directory already exists: %s; refusing to overwrite it", acxDir)
	} else if !os.IsNotExist(err) { return fmt.Errorf("inspect ACX directory: %w", err) }
	if err := os.MkdirAll(acxDir, 0755); err != nil { return fmt.Errorf("create .acx directory: %w", err) }

	name := filepath.Base(root)
	manifest := fmt.Sprintf("name = %q\nformat_version = 1\nprotocol = \"mcp\"\ndescription = \"Next.js application MCP container\"\n\n[client]\nentrypoint = \"client/capabilities\"\n", name)
	if err := os.WriteFile(filepath.Join(acxDir, "acx.toml"), []byte(manifest), 0644); err != nil {
		_ = os.RemoveAll(acxDir)
		return fmt.Errorf("write ACX manifest: %w", err)
	}

	specPath, err := findOpenAPI(root)
	if err != nil {
		_ = os.RemoveAll(acxDir)
		return err
	}
	if specPath == "" {
		document, count, err := generateOpenAPI(root)
		if err != nil {
			_ = os.RemoveAll(acxDir)
			return err
		}
		if count == 0 {
			_ = os.RemoveAll(acxDir)
			return fmt.Errorf("no Next.js API routes were discovered; add app/api/**/route.ts or pages/api/** handlers, or provide openapi.json")
		}
		specPath = filepath.Join(acxDir, "openapi.generated.json")
		raw, err := json.MarshalIndent(document, "", "  ")
		if err != nil { _ = os.RemoveAll(acxDir); return err }
		if err := os.WriteFile(specPath, raw, 0644); err != nil {
			_ = os.RemoveAll(acxDir)
			return fmt.Errorf("write generated OpenAPI document: %w", err)
		}
		fmt.Printf("Generated OpenAPI from %d Next.js API operations.\n", count)
	} else {
		fmt.Printf("Using existing OpenAPI document: %s\n", specPath)
	}

	if err := openapi.Import(acxDir, specPath); err != nil {
		_ = os.RemoveAll(acxDir)
		return err
	}
	if detectBetterAuthMCP(root) {
		fmt.Println("Detected Better Auth MCP. Configure ACX resource verification with 'acx auth setup better-auth --issuer <issuer> --resource <public-mcp-url>'.")
	} else if detectBetterAuth(root) {
		fmt.Println("Better Auth detected, but @better-auth/mcp is not configured. Run acx auth setup better-auth to generate the required OAuth integration guide.")
	}
	policies := `version: "1.0"

# Capabilities are registered by default. Rules control execution.
default:
  enabled: true
  effect: allow

rules:
  # Destructive operations are discovered and visible, but denied until explicitly allowed.
  - id: protect-delete
    effect: deny
    capabilities:
      methods: [DELETE]
`
	if err := os.WriteFile(filepath.Join(acxDir, "policies.yaml"), []byte(policies), 0644); err != nil {
		_ = os.RemoveAll(acxDir)
		return fmt.Errorf("write default policies: %w", err)
	}
	fmt.Printf("Initialized Next.js ACX project in %s\n", filepath.Join(root, ".acx"))
	fmt.Println("API base URL defaults to http://127.0.0.1:3000; override with ACX_API_BASE_URL.")
	fmt.Println("Next: acx dev")
	return nil
}

func verifyNextProject(root string) error {
	raw, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil { return fmt.Errorf("Next.js project not found: package.json is missing in %s", root) }
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil { return fmt.Errorf("parse package.json: %w", err) }
	if _, ok := pkg.Dependencies["next"]; !ok {
		if _, ok := pkg.DevDependencies["next"]; !ok { return fmt.Errorf("package.json does not declare Next.js") }
	}
	return nil
}

func findOpenAPI(root string) (string, error) {
	candidates := []string{
		"openapi.json", "openapi.yaml", "openapi.yml",
		"swagger.json", "swagger.yaml", "swagger.yml",
		"docs/openapi.json", "docs/openapi.yaml", "docs/openapi.yml",
		"public/openapi.json", "public/openapi.yaml", "public/openapi.yml",
		"api/openapi.json", "api/openapi.yaml", "api/openapi.yml",
	}
	for _, rel := range candidates {
		p := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Stat(p)
		if err == nil && info.Mode().IsRegular() { return p, nil }
		if err != nil && !os.IsNotExist(err) { return "", fmt.Errorf("inspect OpenAPI candidate %s: %w", p, err) }
	}
	return "", nil
}

func generateOpenAPI(root string) (map[string]any, int, error) {
	paths := map[string]any{}
	total := 0
	roots := []struct { path string; kind string }{
		{filepath.Join(root, "app", "api"), "app"},
		{filepath.Join(root, "src", "app", "api"), "app"},
		{filepath.Join(root, "pages", "api"), "pages"},
		{filepath.Join(root, "src", "pages", "api"), "pages"},
	}
	seen := map[string]bool{}
	for _, item := range roots {
		if seen[item.path] { continue }; seen[item.path] = true
		if _, err := os.Stat(item.path); os.IsNotExist(err) { continue } else if err != nil { return nil, 0, err }
		err := filepath.WalkDir(item.path, func(file string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil { return walkErr }
			if entry.IsDir() { return nil }
			ext := strings.ToLower(filepath.Ext(file))
			if ext != ".ts" && ext != ".tsx" && ext != ".js" && ext != ".jsx" { return nil }
			base := strings.TrimSuffix(filepath.Base(file), ext)
			if item.kind == "app" && base != "route" { return nil }
			rel, err := filepath.Rel(item.path, file); if err != nil { return err }
			route := routePath(rel, item.kind)
			if route == "" { return nil }
			source, err := os.ReadFile(file); if err != nil { return err }
			methods := discoverMethods(string(source), item.kind)
			if len(methods) == 0 { return nil }
			for _, method := range methods {
				op := map[string]any{
					"operationId": operationName(method, route),
					"summary": fmt.Sprintf("Next.js %s %s", method, route),
					"responses": map[string]any{"200": map[string]any{"description": "Response schema not inferred by static discovery", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "additionalProperties": true, "x-acx-schema-confidence": "unknown"}}}}},
					"x-acx-discovery": map[string]any{"source": filepath.ToSlash(rel), "method": "static-analysis", "confidence": "inferred"},
				}
				params := pathParameters(route)
				if len(params) > 0 { op["parameters"] = params }
				if method == "POST" || method == "PUT" || method == "PATCH" {
					op["requestBody"] = map[string]any{"required": false, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type":"object", "additionalProperties":true, "x-acx-schema-confidence":"unknown"}}}}
				}
				pathItem, _ := paths[route].(map[string]any)
				if pathItem == nil { pathItem = map[string]any{} }
				pathItem[strings.ToLower(method)] = op
				paths[route] = pathItem
				total++
			}
			return nil
		})
		if err != nil { return nil, 0, fmt.Errorf("scan Next.js API routes: %w", err) }
	}
	if total == 0 { return map[string]any{}, 0, nil }
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{"title": filepath.Base(root)+" API", "version":"1.0.0", "description":"OpenAPI contract generated by ACX from Next.js API route discovery."},
		"servers": []any{map[string]any{"url":"http://127.0.0.1:3000"}},
		"paths": paths,
	}, total, nil
}

func discoverMethods(source, kind string) []string {
	found := map[string]bool{}
	if kind == "app" {
		for _, match := range appMethodRE.FindAllStringSubmatch(source, -1) { if len(match)>1 { found[strings.ToUpper(match[1])] = true } }
	} else {
		for _, match := range pagesMethodRE.FindAllStringSubmatch(source, -1) {
			for i:=1; i<len(match); i++ { if match[i]!="" { found[strings.ToUpper(match[i])] = true } }
		}
	}
	methods := make([]string, 0, len(found)); for method := range found { methods = append(methods, method) }
	sort.Strings(methods)
	return methods
}

func routePath(rel, kind string) string {
	rel = filepath.ToSlash(rel)
	ext := filepath.Ext(rel)
	rel = strings.TrimSuffix(rel, ext)
	if kind == "app" { if rel == "route" { rel = "" } else { rel = strings.TrimSuffix(rel, "/route") } }
	if kind == "pages" && (rel == "index" || strings.HasSuffix(rel, "/index")) { rel = strings.TrimSuffix(rel, "index"); rel = strings.TrimSuffix(rel, "/") }
	if kind == "pages" && rel == "index" { rel = "" }
	parts := strings.Split(rel, "/")
	if kind == "app" {
		filtered := make([]string, 0, len(parts))
		for _, part := range parts {
			if part == "" || (strings.HasPrefix(part, "(") && strings.HasSuffix(part, ")")) || strings.HasPrefix(part, "@") { continue }
			filtered = append(filtered, part)
		}
		parts = filtered
	}
	for i, part := range parts {
		if strings.HasPrefix(part, "[[...") && strings.HasSuffix(part, "]]") { parts[i] = "{" + strings.TrimSuffix(strings.TrimPrefix(part, "[[..."), "]]") + "}" 
		} else if strings.HasPrefix(part, "[...") && strings.HasSuffix(part, "]") { parts[i] = "{" + strings.TrimSuffix(strings.TrimPrefix(part, "[..."), "]") + "}"
		} else if strings.HasPrefix(part, "[") && strings.HasSuffix(part, "]") { parts[i] = "{" + strings.TrimSuffix(strings.TrimPrefix(part, "["), "]") + "}" }
	}
	clean := strings.Trim(strings.Join(parts, "/"), "/")
	if kind == "app" { clean = "api/" + clean } else { clean = "api/" + clean }
	if clean == "api/" { return "/api" }
	return "/" + clean
}

func pathParameters(route string) []any {
	out := []any{}
	for _, segment := range strings.Split(strings.Trim(route, "/"), "/") {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			name := strings.TrimSuffix(strings.TrimPrefix(segment, "{"), "}")
			out = append(out, map[string]any{"name":name, "in":"path", "required":true, "schema":map[string]any{"type":"string"}})
		}
	}
	return out
}

func operationName(method, route string) string {
	name := strings.ToLower(method) + "_" + strings.Trim(route, "/")
	name = strings.NewReplacer("/", "_", "{", "", "}", "", "-", "_", ".", "_").Replace(name)
	return name
}


// SetupBetterAuth enables pass-through of the OAuth bearer token supplied by an
// MCP client. The upstream Better Auth-protected API remains responsible for
// validating the token, its audience, scopes, and user permissions.
func SetupBetterAuth(root, issuer, resource string, scopes []string) error {
	abs, err := filepath.Abs(root)
	if err != nil { return err }
	acxDir, appRoot := abs, abs
	if filepath.Base(abs) != ".acx" {
		if _, statErr := os.Stat(filepath.Join(abs, "acx.toml")); statErr == nil { appRoot = filepath.Dir(abs) } else { acxDir = filepath.Join(abs, ".acx") }
	} else { appRoot = filepath.Dir(abs) }
	if _, err := os.Stat(filepath.Join(acxDir, "acx.toml")); err != nil { return fmt.Errorf("ACX project not found; run 'acx nextjs' first") }
	if !detectBetterAuth(appRoot) { return fmt.Errorf("Better Auth package not detected; install better-auth in the Next.js application first") }
	if issuer == "" { issuer = strings.TrimRight(os.Getenv("BETTER_AUTH_URL"), "/") }
	if resource == "" { resource = os.Getenv("ACX_MCP_RESOURCE") }
	if resource == "" { resource = "http://127.0.0.1:7000/mcp" }
	if issuer == "" { return fmt.Errorf("issuer required: pass --issuer https://your-app.com/api/auth or set BETTER_AUTH_URL") }
	issuer = normalizeBetterAuthIssuer(issuer)
	if err := validateOAuthURL(issuer, "issuer"); err != nil { return err }
	if err := validateOAuthURL(resource, "resource"); err != nil { return err }
	if len(scopes) == 0 { scopes = []string{"openid", "profile", "offline_access", "acx:execute"} }
	if !containsScope(scopes, "acx:execute") { scopes = append(scopes, "acx:execute") }

	secret, err := ensureACXIdentitySecret(appRoot)
	if err != nil { return err }
	if err := ensureEnvValue(filepath.Join(appRoot, ".env.local"), "ACX_MCP_RESOURCE", resource, true); err != nil { return err }
	helperDir := filepath.Join(appRoot, "lib")
	if _, statErr := os.Stat(filepath.Join(appRoot, "src")); statErr == nil { helperDir = filepath.Join(appRoot, "src", "lib") }
	if err := os.MkdirAll(helperDir, 0755); err != nil { return fmt.Errorf("create ACX auth helper directory: %w", err) }
	helperPath := filepath.Join(helperDir, "acx-auth.ts")
	if _, statErr := os.Stat(helperPath); os.IsNotExist(statErr) {
		if err := os.WriteFile(helperPath, []byte(acxAuthHelperSource), 0644); err != nil { return fmt.Errorf("write ACX auth helper: %w", err) }
	} else if statErr != nil { return fmt.Errorf("inspect ACX auth helper: %w", statErr) }
	_ = secret

	connectionPath := filepath.Join(acxDir, "connections.yaml")
	raw, err := os.ReadFile(connectionPath)
	if err != nil { return fmt.Errorf("read ACX connections.yaml: %w", err) }
	var document map[string]any
	if err := yaml.Unmarshal(raw, &document); err != nil { return fmt.Errorf("parse ACX connections.yaml: %w", err) }
	connections, _ := document["connections"].(map[string]any)
	if connections == nil { connections = map[string]any{}; document["connections"] = connections }
	api, _ := connections["api"].(map[string]any)
	if api == nil { api = map[string]any{}; connections["api"] = api }
	auth, _ := api["auth"].(map[string]any)
	if auth == nil { auth = map[string]any{}; api["auth"] = auth }
	auth["issuer"], auth["audience"], auth["jwks_url"], auth["scopes"] = issuer, resource, issuer+"/jwks", scopes
	auth["forward_incoming_bearer"] = false
	updated, err := yaml.Marshal(document)
	if err != nil { return fmt.Errorf("encode ACX connections.yaml: %w", err) }
	if err := os.WriteFile(connectionPath, updated, 0644); err != nil { return fmt.Errorf("write ACX connections.yaml: %w", err) }

	quotedScopes := make([]string, len(scopes))
	for i, scope := range scopes { quotedScopes[i] = fmt.Sprintf("%q", scope) }
	scopeArray := "[" + strings.Join(quotedScopes, ", ") + "]"
	setup := fmt.Sprintf(strings.Join([]string{
		"ACX + Better Auth integration",
		"",
		"ACX is the MCP protected resource server. Better Auth is the OAuth authorization server.",
		"",
		"Install @better-auth/mcp and @better-auth/cimd in the Next.js application.",
		"",
		"Add these imports to your existing Better Auth configuration:",
		"  import { jwt } from \"better-auth/plugins\";",
		"  import { mcp } from \"@better-auth/mcp\";",
		"  import { cimd } from \"@better-auth/cimd\";",
		"  import { fetchClientMetadataResource } from \"@better-auth/cimd/node\";",
		"",
		"Register these plugins in the existing plugins array:",
		"  jwt({ disableSettingJwtHeader: true }),",
		"  mcp({ loginPage: \"/sign-in\", consentPage: \"/consent\", resource: %q, scopes: %s, resources: [{ identifier: %q, name: \"ACX MCP\", allowedScopes: %s }] }),",
		"  cimd({ fetchClientMetadataResource, metadataProfile: \"mcp-2026-07-28\" }),",
		"",
		"At the Better Auth root config set disabledPaths: [\"/token\"]. Keep your existing database adapter and plugins. The resource must exactly match ACX's audience. For Prisma-backed OAuth provider schemas, run npx auth migrate or generate and apply the generated schema with your migration tool.",
		"",
		"Developer-owned pages:",
		"- /sign-in: authenticate the human user.",
		"- /consent: display the AI client and requested scopes; let the user approve or deny.",
		"",
		"Better Auth owns OAuth discovery, PKCE, authorization codes, token issuance and refresh. The page does not manually create or return a token; Claude receives the token through the OAuth token endpoint after authorization.",
		"",
		"CIMD is the recommended MCP client registration mechanism. If you must support older clients that still require Dynamic Client Registration, explicitly enable allowDynamicClientRegistration, allowUnauthenticatedClientRegistration and clientRegistrationDefaultApplicationType: infer on mcp(). Restrict default scopes and allowed resources; unauthenticated registration lets arbitrary internet clients register.",
		"",
		"ACX runtime:",
		"- Issuer: %s",
		"- MCP resource/audience: %s",
		"- JWKS: %s",
		"- Every protected tool call requires acx:execute.",
		"",
		"ACX verifies JWT signature, typ=at+jwt, issuer, audience, expiry, subject and authorized-party claim. initialize, ping and tools/list are public bootstrap operations; tools/call requires a valid access token.",
		"",
		"Per-tool scope policy example:",
		"  rules:",
		"    - id: account-read",
		"      effect: allow",
		"      capabilities:",
		"        names: [get_account]",
		"      constraints:",
		"        required_scopes: [account:read]",
		"",
		"The CLI generated src/lib/acx-auth.ts (or lib/acx-auth.ts) and added ACX_IDENTITY_SHARED_SECRET plus ACX_MCP_RESOURCE to .env.local. In your central API authentication helper, check hasAcxIdentityHeaders(headers()) before session-cookie authentication. If assertion headers are present, call verifyAcxIdentity(headers()); reject the request if verification returns null, and never fall back to a browser session. If valid, use its userId and scopes as the authenticated principal, then keep applying your application's normal membership, ownership and role checks. Do not trust X-ACX headers directly; only trust the generated verifier.",
		"",
		"ACX sends a short-lived HMAC-signed identity assertion to the API. It never forwards Claude's OAuth access token. acx dev loads .env.local automatically. In production, set the same ACX_IDENTITY_SHARED_SECRET on the ACX runtime and the Next.js server, and set ACX_MCP_RESOURCE on the Next.js server. Treat the shared secret as a server secret and never expose it to browser code.",
		"",
		"The API receives a signed ACX identity assertion, not the MCP bearer token. Existing API authentication code must explicitly verify the assertion through verifyAcxIdentity before treating it as a user. This is the app-side trust integration; ACX cannot infer application-specific ownership or business rules from OpenAPI alone.",
	}, "\n"), resource, scopeArray, resource, scopeArray, issuer, resource, issuer+"/jwks")
	setupPath := filepath.Join(appRoot, "ACX_BETTER_AUTH_SETUP.md")
	if err := os.WriteFile(setupPath, []byte(setup), 0644); err != nil { return fmt.Errorf("write Better Auth setup guide: %w", err) }
	specPath := filepath.Join(acxDir, "acx.openapi.json")
	if _, err := os.Stat(specPath); err != nil { return fmt.Errorf("ACX OpenAPI document not found: %w", err) }
	if err := openapi.Import(acxDir, specPath); err != nil { return err }
	if detectBetterAuthMCP(appRoot) { fmt.Println("Existing Better Auth MCP plugin detected.") } else { fmt.Println("Better Auth detected. Follow the generated guide to add @better-auth/mcp and its OAuth configuration.") }
	fmt.Println("Better Auth OAuth resource verification configured.")
	fmt.Printf("Issuer: %s\nMCP resource: %s\n", issuer, resource)
	fmt.Printf("Generated developer setup guide: %s\n", setupPath)
	fmt.Println("Implement sign-in and consent pages, then run 'acx dev'.")
	return nil
}

func normalizeBetterAuthIssuer(value string) string {
	value = strings.TrimRight(strings.TrimSpace(value), "/")
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || (u.Path != "" && u.Path != "/") { return value }
	u.Path = "/api/auth"
	return strings.TrimRight(u.String(), "/")
}

func containsScope(scopes []string, target string) bool { for _, scope := range scopes { if scope == target { return true } }; return false }

func ensureACXIdentitySecret(appRoot string) (string, error) {
	path := filepath.Join(appRoot, ".env.local")
	if value := strings.TrimSpace(os.Getenv("ACX_IDENTITY_SHARED_SECRET")); value != "" {
		if err := ensureEnvValue(path, "ACX_IDENTITY_SHARED_SECRET", value, true); err != nil { return "", err }
		return value, nil
	}
	if raw, err := os.ReadFile(path); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "ACX_IDENTITY_SHARED_SECRET=") {
				value := strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "ACX_IDENTITY_SHARED_SECRET=")), "\"'")
				if value != "" { return value, nil }
			}
		}
	} else if !os.IsNotExist(err) { return "", fmt.Errorf("read .env.local: %w", err) }
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil { return "", fmt.Errorf("generate ACX identity secret: %w", err) }
	value := base64.RawURLEncoding.EncodeToString(secret)
	if err := ensureEnvValue(path, "ACX_IDENTITY_SHARED_SECRET", value, false); err != nil { return "", err }
	return value, nil
}

func ensureEnvValue(path, key, value string, replace bool) error {
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) { return fmt.Errorf("read %s: %w", path, err) }
	lines := strings.Split(string(raw), "\n")
	found := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, key+"=") {
			found = true
			if replace { lines[i] = key+"="+value }
			break
		}
	}
	if !found { lines = append(lines, key+"="+value) }
	updated := strings.TrimRight(strings.Join(lines, "\n"), "\n")+"\n"
	if err := os.WriteFile(path, []byte(updated), 0600); err != nil { return fmt.Errorf("write %s: %w", path, err) }
	return nil
}

func validateOAuthURL(value, label string) error {
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return fmt.Errorf("%s must be HTTPS (HTTP is allowed only for localhost)", label)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" { return fmt.Errorf("%s must not contain credentials, query or fragment", label) }
	return nil
}

func detectBetterAuth(root string) bool {
	raw, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil { return false }
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if json.Unmarshal(raw, &pkg) != nil { return false }
	_, dep := pkg.Dependencies["better-auth"]
	_, dev := pkg.DevDependencies["better-auth"]
	return dep || dev
}

func detectBetterAuthMCP(root string) bool {
	if !detectBetterAuth(root) { return false }
	importRE := regexp.MustCompile(`(?m)from\s*["']@better-auth/mcp["']`)
	callRE := regexp.MustCompile(`\bmcp\s*\(`)
	found := false
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil { return walkErr }
		if entry.IsDir() {
			switch entry.Name() { case ".git", ".next", ".acx", "node_modules", "dist", "build", "coverage": return filepath.SkipDir }
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		switch ext { case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs": default: return nil }
		raw, err := os.ReadFile(path)
		if err != nil { return nil }
		source := string(raw)
		if importRE.MatchString(source) && callRE.MatchString(source) { found = true; return filepath.SkipAll }
		return nil
	})
	return found
}

func setIncomingBearerForwarding(acxDir string) error {
	path := filepath.Join(acxDir, "connections.yaml")
	raw, err := os.ReadFile(path)
	if err != nil { return fmt.Errorf("read ACX connections.yaml: %w", err) }
	var document map[string]any
	if err := yaml.Unmarshal(raw, &document); err != nil { return fmt.Errorf("parse ACX connections.yaml: %w", err) }
	connections, ok := document["connections"].(map[string]any)
	if !ok { connections = map[string]any{}; document["connections"] = connections }
	api, ok := connections["api"].(map[string]any)
	if !ok { api = map[string]any{}; connections["api"] = api }
	auth, ok := api["auth"].(map[string]any)
	if !ok { auth = map[string]any{}; api["auth"] = auth }
	auth["forward_incoming_bearer"] = true
	updated, err := yaml.Marshal(document)
	if err != nil { return fmt.Errorf("encode ACX connections.yaml: %w", err) }
	if err := os.WriteFile(path, updated, 0644); err != nil { return fmt.Errorf("update ACX connections.yaml: %w", err) }
	return nil
}
