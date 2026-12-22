package nextjs

import (
	"encoding/json"
	"fmt"
	"os"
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
		fmt.Println("Detected Better Auth MCP. Use 'acx auth setup better-auth' only when the upstream API accepts the same resource-bound OAuth token; otherwise use OAuth token exchange.")
	} else if detectBetterAuth(root) {
		fmt.Println("Better Auth detected, but its MCP OAuth plugin was not found. Agent OAuth forwarding is not enabled.")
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
func SetupBetterAuth(root string) error {
	abs, err := filepath.Abs(root)
	if err != nil { return err }
	acxDir := abs
	appRoot := abs
	if filepath.Base(abs) != ".acx" {
		if _, statErr := os.Stat(filepath.Join(abs, "acx.toml")); statErr == nil {
			appRoot = filepath.Dir(abs)
		} else {
			acxDir = filepath.Join(abs, ".acx")
		}
	} else {
		appRoot = filepath.Dir(abs)
	}
	if _, err := os.Stat(filepath.Join(acxDir, "acx.toml")); err != nil {
		return fmt.Errorf("ACX project not found; run this command from the Next.js project root or its .acx directory")
	}
	if !detectBetterAuthMCP(appRoot) {
		return fmt.Errorf("Better Auth MCP plugin configuration was not detected; expected an auth configuration importing @better-auth/mcp and registering mcp({...})")
	}
	if err := setIncomingBearerForwarding(acxDir); err != nil { return err }
	specPath := filepath.Join(acxDir, "acx.openapi.json")
	if _, err := os.Stat(specPath); err != nil { return fmt.Errorf("ACX OpenAPI document not found: %w", err) }
	if err := openapi.Import(acxDir, specPath); err != nil { return err }
	fmt.Println("Better Auth OAuth bearer forwarding enabled.")
	fmt.Println("WARNING: the upstream API must intentionally accept the same resource-bound token issued for this MCP resource.")
	fmt.Println("ACX forwards the token per request; it does not store it. Use OAuth token exchange when the downstream API has a different audience.")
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
