package nextjs

import (
	"fmt"
	"os"
	"net/url"
	"path/filepath"
	"regexp"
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
	integration.Resource = resolveMCPResource(source, env)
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
	for _, key := range []string{"BETTER_AUTH_URL", "AUTH_URL", "NEXT_PUBLIC_APP_URL", "LAZULI_ADMIN_MCP_RESOURCE", "ACX_AUTH_ISSUER", "ACX_AUTH_RESOURCE"} {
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
