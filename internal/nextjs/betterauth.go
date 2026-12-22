package nextjs

import (
	"fmt"
	"os"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type BetterAuthIntegration struct {
	AuthFile string
	Issuer   string
	Resource string
	Scopes   []string
}

var (
	mcpCallPattern      = regexp.MustCompile("(?s)\\bmcp\\s*\\(\\s*\\{(.*?)\\}\\s*\\)")
	resourcePattern    = regexp.MustCompile("\\bresource\\s*:\\s*([A-Za-z_$][A-Za-z0-9_$]*|[\"'][^\"']+[\"'])")
	scopePattern       = regexp.MustCompile("\\bscopes\\s*:\\s*([A-Za-z_$][A-Za-z0-9_$]*|\\[[^\\]]*\\])")
	constStringPattern = regexp.MustCompile("(?s)const\\s+([A-Za-z_$][A-Za-z0-9_$]*)\\s*=\\s*(.*?);")
	envFallbackPattern = regexp.MustCompile("process\\.env\\.([A-Za-z_][A-Za-z0-9_]*)\\s*\\?\\?\\s*[\"']([^\"']+)[\"']")
	arrayPattern       = regexp.MustCompile("(?s)const\\s+([A-Za-z_$][A-Za-z0-9_$]*)\\s*=\\s*\\[(.*?)\\]")
	stringPattern      = regexp.MustCompile("[\"']([^\"']+)[\"']")
	spreadPattern      = regexp.MustCompile("\\.\\.\\.([A-Za-z_$][A-Za-z0-9_$]*)")
	basePathPattern    = regexp.MustCompile("basePath\\s*:\\s*[\"']([^\"']+)[\"']")
)

func DetectBetterAuth(root string) (*BetterAuthIntegration, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	authFile, source, err := findBetterAuthConfig(root)
	if err != nil {
		return nil, err
	}
	if authFile == "" || !mcpCallPattern.MatchString(source) {
		return nil, nil
	}

	env := readProjectEnv(root)
	integration := &BetterAuthIntegration{AuthFile: authFile}
	integration.Resource = resolveACXResource(env)
	integration.Scopes = resolveMCPScopes(source)
	integration.Issuer = resolveBetterAuthIssuer(source, env)

	if integration.Resource == "" {
		return nil, fmt.Errorf("Better Auth MCP plugin was found in %s, but its resource URL could not be resolved; set LAZULI_ADMIN_MCP_RESOURCE or ACX_AUTH_RESOURCE", authFile)
	}
	if integration.Issuer == "" {
		return nil, fmt.Errorf("Better Auth MCP plugin was found in %s, but its public issuer could not be resolved; set BETTER_AUTH_URL or ACX_AUTH_ISSUER", authFile)
	}
	if err := validateOAuthURL("issuer", integration.Issuer); err != nil {
		return nil, err
	}
	if err := validateOAuthURL("resource", integration.Resource); err != nil {
		return nil, err
	}
	return integration, nil
}

func ConfigureBetterAuth(root, acxDir string) (*BetterAuthIntegration, error) {
	integration, err := DetectBetterAuth(root)
	if err != nil || integration == nil {
		return integration, err
	}
	if err := generateNextMCPProxy(root); err != nil {
		return nil, err
	}
	if err := writeProjectEnvValue(root, "ACX_MCP_RESOURCE", integration.Resource); err != nil {
		return nil, err
	}
	if err := patchBetterAuthResource(integration.AuthFile, integration.Resource, sourceScopesExpression(integration.AuthFile)); err != nil {
		return nil, err
	}
	connectionPath := filepath.Join(acxDir, "connections.yaml")
	raw, err := os.ReadFile(connectionPath)
	if err != nil {
		return nil, fmt.Errorf("read ACX connections.yaml: %w", err)
	}
	var document map[string]any
	if err := yaml.Unmarshal(raw, &document); err != nil {
		return nil, fmt.Errorf("parse ACX connections.yaml: %w", err)
	}
	authConfig, _ := document["auth"].(map[string]any)
	if authConfig == nil {
		authConfig = map[string]any{}
		document["auth"] = authConfig
	}
	setDefault := func(key string, value any) {
		if _, exists := authConfig[key]; !exists {
			authConfig[key] = value
		}
	}
	setDefault("provider", "better-auth")
	setDefault("issuer", integration.Issuer)
	setDefault("resource", integration.Resource)
	setDefault("scopes", integration.Scopes)
	setDefault("forward_bearer_token", true)

	encoded, err := yaml.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("encode ACX connections.yaml: %w", err)
	}
	if err := os.WriteFile(connectionPath, encoded, 0644); err != nil {
		return nil, fmt.Errorf("write ACX OAuth configuration: %w", err)
	}
	return integration, nil
}


func SetupBetterAuth(root string) (*BetterAuthIntegration, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	acxDir := filepath.Join(absolute, ".acx")
	projectRoot := absolute
	if filepath.Base(absolute) == ".acx" {
		acxDir = absolute
		projectRoot = filepath.Dir(absolute)
	}
	if _, err := os.Stat(filepath.Join(acxDir, "acx.toml")); err != nil {
		return nil, fmt.Errorf("ACX project not found; run `acx nextjs` first")
	}
	integration, err := ConfigureBetterAuth(projectRoot, acxDir)
	if err != nil {
		return nil, err
	}
	if integration == nil {
		return nil, fmt.Errorf("no Better Auth MCP provider detected; configure Better Auth with the @better-auth/mcp plugin first")
	}
	return integration, nil
}

func findBetterAuthConfig(root string) (string, string, error) {
	candidates := []string{
		"src/lib/auth.ts", "src/lib/auth.js", "src/lib/auth.tsx",
		"lib/auth.ts", "lib/auth.js", "lib/auth.tsx",
		"src/auth.ts", "src/auth.js", "auth.ts", "auth.js",
		"src/server/auth.ts", "server/auth.ts",
	}
	for _, relative := range candidates {
		path := filepath.Join(root, filepath.FromSlash(relative))
		raw, err := os.ReadFile(path)
		if err == nil {
			source := string(raw)
			if strings.Contains(source, "betterAuth") && mcpCallPattern.MatchString(source) {
				return path, source, nil
			}
		} else if !os.IsNotExist(err) {
			return "", "", fmt.Errorf("read Better Auth config %s: %w", path, err)
		}
	}

	var foundPath, foundSource string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", ".next", ".acx", "node_modules", "dist", "build", "out", "coverage", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		name := strings.ToLower(entry.Name())
		if name != "auth.ts" && name != "auth.js" && name != "auth.tsx" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		source := string(raw)
		if strings.Contains(source, "betterAuth") && mcpCallPattern.MatchString(source) {
			if foundPath != "" {
				return fmt.Errorf("multiple Better Auth MCP configs found: %s and %s; keep one canonical auth config or configure ACX_AUTH_ISSUER and ACX_AUTH_RESOURCE explicitly", foundPath, path)
			}
			foundPath, foundSource = path, source
		}
		return nil
	})
	if err != nil {
		return "", "", fmt.Errorf("search Better Auth configuration: %w", err)
	}
	return foundPath, foundSource, nil
}

func readProjectEnv(root string) map[string]string {
	values := map[string]string{}
	for _, name := range []string{".env.local", ".env.development.local", ".env", ".env.example"} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.TrimPrefix(line, "export ")
			key, value, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key, value = strings.TrimSpace(key), strings.TrimSpace(value)
			if key == "" || value == "" {
				continue
			}
			if _, exists := values[key]; exists {
				continue
			}
			if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
				value = value[1 : len(value)-1]
			} else if index := strings.Index(value, " #"); index >= 0 {
				value = strings.TrimSpace(value[:index])
			}
			values[key] = value
		}
	}
	for _, key := range []string{"BETTER_AUTH_URL", "AUTH_URL", "NEXT_PUBLIC_APP_URL", "LAZULI_ADMIN_MCP_RESOURCE", "ACX_AUTH_ISSUER", "ACX_AUTH_RESOURCE", "ACX_MCP_RESOURCE", "ACX_PUBLIC_URL", "NEXT_PUBLIC_APP_URL"} {
		if value, ok := os.LookupEnv(key); ok && strings.TrimSpace(value) != "" {
			values[key] = strings.TrimSpace(value)
		}
	}
	return values
}

func resolveMCPResource(source string, env map[string]string) string {
	if value := env["ACX_AUTH_RESOURCE"]; value != "" {
		return value
	}
	match := mcpCallPattern.FindStringSubmatch(source)
	if len(match) < 2 {
		return env["LAZULI_ADMIN_MCP_RESOURCE"]
	}
	resourceMatch := resourcePattern.FindStringSubmatch(match[1])
	if len(resourceMatch) < 2 {
		return env["LAZULI_ADMIN_MCP_RESOURCE"]
	}
	return resolveStringExpression(source, resourceMatch[1], env)
}

func resolveStringExpression(source, expression string, env map[string]string) string {
	expression = strings.TrimSpace(expression)
	if len(expression) >= 2 && (expression[0] == '"' || expression[0] == '\'') {
		return expression[1 : len(expression)-1]
	}
	if fallback := envFallbackPattern.FindStringSubmatch(expression); len(fallback) == 3 {
		if value := env[fallback[1]]; value != "" {
			return value
		}
		return fallback[2]
	}
	for _, match := range constStringPattern.FindAllStringSubmatch(source, -1) {
		if len(match) < 3 || match[1] != expression {
			continue
		}
		if fallback := envFallbackPattern.FindStringSubmatch(match[2]); len(fallback) == 3 {
			if value := env[fallback[1]]; value != "" {
				return value
			}
			return fallback[2]
		}
		quoted := stringPattern.FindStringSubmatch(match[2])
		if len(quoted) == 2 {
			return quoted[1]
		}
	}
	return ""
}

func resolveMCPScopes(source string) []string {
	match := mcpCallPattern.FindStringSubmatch(source)
	if len(match) < 2 {
		return nil
	}
	scopeMatch := scopePattern.FindStringSubmatch(match[1])
	if len(scopeMatch) < 2 {
		return nil
	}
	var resolve func(string, map[string]bool) []string
	resolve = func(expression string, seen map[string]bool) []string {
		expression = strings.TrimSpace(expression)
		if strings.HasPrefix(expression, "[") && strings.HasSuffix(expression, "]") {
			return parseQuotedList(expression[1 : len(expression)-1])
		}
		if seen[expression] {
			return nil
		}
		seen[expression] = true
		var values []string
		for _, array := range arrayPattern.FindAllStringSubmatch(source, -1) {
			if len(array) < 3 || array[1] != expression {
				continue
			}
			values = append(values, parseQuotedList(array[2])...)
			for _, spread := range spreadPattern.FindAllStringSubmatch(array[2], -1) {
				if len(spread) == 2 {
					values = append(values, resolve(spread[1], seen)...)
				}
			}
			break
		}
		return uniqueStrings(values)
	}
	return uniqueStrings(resolve(scopeMatch[1], map[string]bool{}))
}

func resolveBetterAuthIssuer(source string, env map[string]string) string {
	base := env["ACX_AUTH_ISSUER"]
	if base == "" {
		base = env["BETTER_AUTH_URL"]
	}
	if base == "" {
		base = env["AUTH_URL"]
	}
	if base == "" {
		base = env["NEXT_PUBLIC_APP_URL"]
	}
	if base == "" {
		if match := regexp.MustCompile("baseURL\\s*:\\s*[\"']([^\"']+)[\"']").FindStringSubmatch(source); len(match) == 2 {
			base = match[1]
		}
	}
	if base == "" {
		return ""
	}
	return normalizeIssuer(base, source)
}

func normalizeIssuer(base, source string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return ""
	}
	basePath := "/api/auth"
	if match := basePathPattern.FindStringSubmatch(source); len(match) == 2 {
		basePath = "/" + strings.Trim(match[1], "/")
	}
	if strings.HasSuffix(base, basePath) {
		return base
	}
	return base + basePath
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func parseQuotedList(value string) []string {
	matches := stringPattern.FindAllStringSubmatch(value, -1)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if len(match) == 2 {
			out = append(out, match[1])
		}
	}
	return uniqueStrings(out)
}

func validateOAuthURL(label, value string) error {
	parsed, err := url.Parse(value)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("invalid Better Auth OAuth %s URL %q", label, value)
	}
	if parsed.Scheme == "https" {
		return nil
	}
	host := strings.ToLower(parsed.Hostname())
	if parsed.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1") {
		return nil
	}
	return fmt.Errorf("Better Auth OAuth %s must use HTTPS; HTTP is allowed only for loopback development URLs", label)
}


func resolveACXResource(env map[string]string) string {
	if value := strings.TrimSpace(env["ACX_MCP_RESOURCE"]); value != "" {
		return value
	}
	origin := strings.TrimSpace(env["ACX_PUBLIC_URL"])
	if origin == "" {
		candidates := []string{env["NEXT_PUBLIC_APP_URL"], env["BETTER_AUTH_URL"], env["AUTH_URL"]}
		for _, candidate := range candidates {
			if strings.HasPrefix(strings.ToLower(candidate), "https://") {
				origin = candidate
				break
			}
		}
		if origin == "" {
			for _, candidate := range candidates {
				if strings.TrimSpace(candidate) != "" {
					origin = candidate
					break
				}
			}
		}
	}
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	origin = strings.TrimSuffix(origin, "/api/auth")
	if origin == "" {
		return ""
	}
	return origin + "/api/acx/mcp"
}

func sourceScopesExpression(authFile string) string {
	raw, err := os.ReadFile(authFile)
	if err != nil {
		return "[\"openid\", \"profile\", \"offline_access\"]"
	}
	match := mcpCallPattern.FindStringSubmatch(string(raw))
	if len(match) < 2 {
		return "[\"openid\", \"profile\", \"offline_access\"]"
	}
	scope := scopePattern.FindStringSubmatch(match[1])
	if len(scope) == 2 {
		return strings.TrimSpace(scope[1])
	}
	return "[\"openid\", \"profile\", \"offline_access\"]"
}

func patchBetterAuthResource(authFile, resource, scopesExpression string) error {
	original, err := os.ReadFile(authFile)
	if err != nil {
		return fmt.Errorf("read Better Auth config for patching: %w", err)
	}
	source := string(original)
	if strings.Contains(source, "identifier: acxMcpResource") {
		return nil
	}
	if !strings.Contains(source, "const acxMcpResource") {
		insertAt := strings.Index(source, "export const auth")
		if insertAt < 0 {
			insertAt = strings.Index(source, "const auth")
		}
		if insertAt < 0 {
			return fmt.Errorf("cannot safely patch %s: expected an auth declaration", authFile)
		}
		declaration := "const acxMcpResource = process.env.ACX_MCP_RESOURCE ?? " + strconv.Quote(resource) + ";\n\n"
		source = source[:insertAt] + declaration + source[insertAt:]
	}
	call := mcpCallPattern.FindStringIndex(source)
	if call == nil {
		return fmt.Errorf("cannot safely patch %s: Better Auth mcp() configuration was not found", authFile)
	}
	block := source[call[0]:call[1]]
	resourcesProperty := regexp.MustCompile("\\bresources\\s*:\\s*\\[")
	if property := resourcesProperty.FindStringIndex(block); property != nil {
		open := call[0] + property[1] - 1
		close := matchingBracket(source, open)
		if close < 0 {
			return fmt.Errorf("cannot safely patch %s: resources array is unbalanced", authFile)
		}
		insertion := "\n        { identifier: acxMcpResource, name: \"ACX MCP\", allowedScopes: " + scopesExpression + " },\n"
		previous := close - 1
		for previous > open && (source[previous] == ' ' || source[previous] == '\t' || source[previous] == '\r' || source[previous] == '\n') {
			previous--
		}
		if previous > open && source[previous] != '[' && source[previous] != ',' {
			insertion = "," + insertion
		}
		source = source[:close] + insertion + source[close:]
	} else {
		resourceProperty := regexp.MustCompile("\\bresource\\s*:\\s*[^,\\n]+,?")
		property := resourceProperty.FindStringIndex(block)
		if property == nil {
			return fmt.Errorf("cannot safely patch %s: mcp() has no resource property", authFile)
		}
		insertAt := call[0] + property[1]
		addition := "\n        resources: [{ identifier: acxMcpResource, name: \"ACX MCP\", allowedScopes: " + scopesExpression + " }],"
		source = source[:insertAt] + addition + source[insertAt:]
	}

	backupPath := authFile + ".acx.bak"
	if _, err := os.Stat(backupPath); os.IsNotExist(err) {
		if err := os.WriteFile(backupPath, original, 0644); err != nil {
			return fmt.Errorf("create Better Auth config backup: %w", err)
		}
	}
	if err := os.WriteFile(authFile, []byte(source), 0644); err != nil {
		return fmt.Errorf("update Better Auth config: %w", err)
	}
	return nil
}

func matchingBracket(source string, open int) int {
	depth := 0
	var quote byte
	escaped := false
	lineComment, blockComment := false, false
	for index := open; index < len(source); index++ {
		current := source[index]
		if lineComment {
			if current == '\n' {
				lineComment = false
			}
			continue
		}
		if blockComment {
			if current == '*' && index+1 < len(source) && source[index+1] == '/' {
				blockComment = false
				index++
			}
			continue
		}
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if current == '\\' {
				escaped = true
				continue
			}
			if current == quote {
				quote = 0
			}
			continue
		}
		if current == '/' && index+1 < len(source) {
			if source[index+1] == '/' {
				lineComment = true
				index++
				continue
			}
			if source[index+1] == '*' {
				blockComment = true
				index++
				continue
			}
		}
		if current == '"' || current == '\'' || current == 96 {
			quote = current
			continue
		}
		if current == '[' {
			depth++
		} else if current == ']' {
			depth--
			if depth == 0 {
				return index
			}
		}
	}
	return -1
}

func writeProjectEnvValue(root, key, value string) error {
	path := filepath.Join(root, ".env.local")
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", path, err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		name, _, ok := strings.Cut(trimmed, "=")
		if ok && strings.TrimSpace(name) == key {
			return nil
		}
	}
	if len(raw) > 0 && raw[len(raw)-1] != '\n' {
		raw = append(raw, '\n')
	}
	raw = append(raw, []byte(key+"="+value+"\n")...)
	if err := os.WriteFile(path, raw, 0644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}


func generateNextMCPProxy(root string) error {
	appDir := ""
	for _, candidate := range []string{"src/app", "app"} {
		path := filepath.Join(root, candidate)
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			appDir = path
			break
		}
	}
	if appDir == "" {
		return fmt.Errorf("Better Auth ACX setup currently requires the Next.js App Router; no app/ or src/app/ directory was found")
	}

	proxyPath := filepath.Join(appDir, "api", "acx", "mcp", "route.ts")
	metadataPath := filepath.Join(appDir, ".well-known", "oauth-protected-resource", "api", "acx", "mcp", "route.ts")
	proxySource := strings.Join([]string{
		"// Generated by ACX. Keep this marker to allow safe idempotent updates.",
		"export const runtime = \"nodejs\";",
		"export const dynamic = \"force-dynamic\";",
		"",
		"const acxRuntimeOrigin = () => {",
		"  const value = process.env.ACX_RUNTIME_URL ?? \"http://127.0.0.1:7000\";",
		"  return value.endsWith(\"/\") ? value.slice(0, -1) : value;",
		"};",
		"",
		"async function proxy(request: Request) {",
		"  const headers = new Headers();",
		"  for (const name of [\"accept\", \"authorization\", \"content-type\", \"mcp-protocol-version\", \"mcp-session-id\", \"last-event-id\"]) {",
		"    const value = request.headers.get(name);",
		"    if (value) headers.set(name, value);",
		"  }",
		"  const body = request.method === \"GET\" || request.method === \"HEAD\" ? undefined : await request.arrayBuffer();",
		"  const upstream = await fetch(new URL(\"mcp\", acxRuntimeOrigin() + \"/\"), {",
		"    method: request.method,",
		"    headers,",
		"    body,",
		"    cache: \"no-store\",",
		"    redirect: \"manual\",",
		"  });",
		"  const responseHeaders = new Headers();",
		"  for (const name of [\"content-type\", \"cache-control\", \"www-authenticate\", \"mcp-session-id\", \"mcp-protocol-version\"]) {",
		"    const value = upstream.headers.get(name);",
		"    if (value) responseHeaders.set(name, value);",
		"  }",
		"  return new Response(upstream.body, { status: upstream.status, headers: responseHeaders });",
		"}",
		"",
		"export async function POST(request: Request) { return proxy(request); }",
		"export async function GET(request: Request) { return proxy(request); }",
		"",
	}, "\n")
	metadataSource := strings.Join([]string{
		"// Generated by ACX. Keep this marker to allow safe idempotent updates.",
		"export const runtime = \"nodejs\";",
		"export const dynamic = \"force-dynamic\";",
		"",
		"export async function GET() {",
		"  const value = process.env.ACX_RUNTIME_URL ?? \"http://127.0.0.1:7000\";",
		"  const origin = value.endsWith(\"/\") ? value.slice(0, -1) : value;",
		"  const upstream = await fetch(new URL(\".well-known/oauth-protected-resource/mcp\", origin + \"/\"), {",
		"    headers: { accept: \"application/json\" },",
		"    cache: \"no-store\",",
		"    redirect: \"manual\",",
		"  });",
		"  const headers = new Headers();",
		"  for (const name of [\"content-type\", \"cache-control\"]) {",
		"    const header = upstream.headers.get(name);",
		"    if (header) headers.set(name, header);",
		"  }",
		"  return new Response(upstream.body, { status: upstream.status, headers });",
		"}",
		"",
	}, "\n")
	if err := writeGeneratedNextFile(proxyPath, proxySource); err != nil {
		return err
	}
	if err := writeGeneratedNextFile(metadataPath, metadataSource); err != nil {
		return err
	}
	return nil
}

func writeGeneratedNextFile(path, content string) error {
	if existing, err := os.ReadFile(path); err == nil {
		if strings.Contains(string(existing), "Generated by ACX") {
			return os.WriteFile(path, []byte(content), 0644)
		}
		return fmt.Errorf("refusing to overwrite existing Next.js route %s; move it or integrate the ACX proxy manually", path)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0644)
}
