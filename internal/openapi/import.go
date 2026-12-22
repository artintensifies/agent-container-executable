package openapi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

var methods = map[string]bool{
	"get": true, "post": true, "put": true, "patch": true,
	"delete": true, "head": true, "options": true,
}

// Import reads an OpenAPI 3.x JSON/YAML document and turns the project into an
// API-backed MCP application. Credentials are deliberately not copied.
func Import(projectDir, specPath string) error {
	if _, err := os.Stat(filepath.Join(projectDir, "acx.toml")); err != nil {
		return fmt.Errorf("not an ACX project: %w", err)
	}
	raw, err := os.ReadFile(specPath)
	if err != nil { return fmt.Errorf("read OpenAPI specification: %w", err) }
	var document map[string]any
	ext := strings.ToLower(filepath.Ext(specPath))
	if ext == ".json" {
		if err := json.Unmarshal(raw, &document); err != nil { return fmt.Errorf("parse OpenAPI JSON: %w", err) }
	} else {
		if err := yaml.Unmarshal(raw, &document); err != nil { return fmt.Errorf("parse OpenAPI YAML: %w", err) }
	}
	version, _ := document["openapi"].(string)
	if !strings.HasPrefix(version, "3.0.") && !strings.HasPrefix(version, "3.1.") {
		return fmt.Errorf("unsupported OpenAPI version %q; ACX currently supports OpenAPI 3.0 and 3.1", version)
	}
	paths, ok := document["paths"].(map[string]any)
	if !ok || len(paths) == 0 { return fmt.Errorf("OpenAPI document has no paths") }
	count := 0
	for _, rawItem := range paths {
		item, ok := rawItem.(map[string]any)
		if !ok { continue }
		for method, rawOperation := range item {
			if !methods[strings.ToLower(method)] { continue }
			if _, ok := rawOperation.(map[string]any); ok { count++ }
		}
	}
	if count == 0 { return fmt.Errorf("OpenAPI document contains no supported HTTP operations") }
	existingEnabled := map[string]bool{}
	capabilityPath := filepath.Join(projectDir, "capabilities.yaml")
	if existingRaw, readErr := os.ReadFile(capabilityPath); readErr == nil {
		var existing map[string]any
		if err := yaml.Unmarshal(existingRaw, &existing); err != nil { return fmt.Errorf("parse existing capabilities.yaml: %w", err) }
		if entries, ok := existing["capabilities"].([]any); ok {
			for _, rawEntry := range entries {
				entry, ok := rawEntry.(map[string]any); if !ok { continue }
				name, _ := entry["name"].(string)
				enabled, hasEnabled := entry["enabled"].(bool)
				if name != "" && hasEnabled { existingEnabled[name] = enabled }
			}
		}
	} else if !os.IsNotExist(readErr) { return fmt.Errorf("read existing capabilities.yaml: %w", readErr) }
	capabilities := []any{}
	for route, rawItem := range paths {
		item, ok := rawItem.(map[string]any)
		if !ok { continue }
		for method, rawOperation := range item {
			if !methods[strings.ToLower(method)] { continue }
			op, ok := rawOperation.(map[string]any)
			if !ok { continue }
			name, _ := op["operationId"].(string)
			if name == "" { name = strings.ToLower(method)+"_"+strings.Trim(route, "/"); name = strings.NewReplacer("/", "_", "{", "", "}", "").Replace(name) }
			name = strings.NewReplacer(" ", "_", "-", "_", ".", "_").Replace(name)
			enabled := true
			if configured, ok := existingEnabled[name]; ok { enabled = configured }
			capabilities = append(capabilities, map[string]any{"name":name, "method":strings.ToUpper(method), "path":route, "enabled":enabled, "description":op["summary"]})
		}
	}
	normalized, err := json.MarshalIndent(document, "", "  ")
	if err != nil { return fmt.Errorf("normalize OpenAPI document: %w", err) }
	if err := os.WriteFile(filepath.Join(projectDir, "acx.openapi.json"), normalized, 0644); err != nil {
		return fmt.Errorf("write normalized OpenAPI document: %w", err)
	}
	entry := filepath.Join(projectDir, "client", "capabilities", "main.go")
	if err := os.MkdirAll(filepath.Dir(entry), 0755); err != nil { return fmt.Errorf("create generated runtime directory: %w", err) }
	source := strings.Replace(runtimeSource, "\t\"time\"\n)", "\t\"time\"\n\n\t\"gopkg.in/yaml.v3\"\n)", 1)
source = strings.Replace(source, "\t\"bytes\"\n", "\t\"bytes\"\n\t\"crypto\"\n\t\"crypto/ecdsa\"\n\t\"crypto/hmac\"\n\t\"crypto/ed25519\"\n\t\"crypto/elliptic\"\n\t\"crypto/rsa\"\n\t\"crypto/sha256\"\n\t\"encoding/base64\"\n\t\"math/big\"\n\t\"sort\"\n\t\"sync\"\n", 1)
source = strings.Replace(source, "mux.HandleFunc(\"/mcp\", mcpHandler)", "mux.HandleFunc(\"/.well-known/oauth-protected-resource\", oauthMetadataHandler)\n\tmux.HandleFunc(\"/.well-known/oauth-protected-resource/\", oauthMetadataHandler)\n\tmux.HandleFunc(\"/mcp\", authMiddleware(policyMiddleware(mcpHandler)))", 1)
	source = strings.Replace(source, "for _,op:=range operations { tools=append(tools,toolDefinition(op)) }", "for _,op:=range operations { if capabilityEnabled(op.name) { tools=append(tools,toolDefinition(op)) } }", 1)
	source = strings.Replace(source, `"name":"acx-openapi-runtime","version":"0.3.0"`, `"name":agentName(),"version":agentVersion()`, 1)
	source = strings.Replace(source, `baseURL = strings.TrimRight(os.Getenv("ACX_API_BASE_URL"), "/")`, `baseURL = strings.TrimRight(os.Getenv("ACX_API_BASE_URL"), "/")
	if baseURL == "" { baseURL = strings.TrimRight(connectionBaseURL(), "/") }`, 1)
source = strings.Replace(source, `if len(servers) > 0 { baseURL = strings.TrimRight(str(obj(servers[0])["url"]), "/") }`, `if len(servers) > 0 { baseURL = strings.TrimRight(str(obj(servers[0])["url"]), "/") }
		if baseURL == "" { baseURL = connectionBaseURL() }`, 1)
	source = strings.Replace(source, `if token:=os.Getenv("ACX_API_TOKEN"); token!=""`, `if token:=apiToken(); token!=""`, 1)
	source = strings.Replace(source, `if key:=os.Getenv("ACX_API_KEY"); key!=""`, `if key:=apiKey(); key!=""`, 1)
	source += "\n" + policyRuntimeSource + "\n" + authRuntimeSource
	if err := os.WriteFile(entry, []byte(source), 0644); err != nil {
		return fmt.Errorf("write API runtime entry point: %w", err)
	}
	module := filepath.Join(projectDir, "go.mod")
	if _, err := os.Stat(module); os.IsNotExist(err) {
		if err := os.WriteFile(module, []byte("module acx.local/acx-container\n\ngo 1.23\n"), 0644); err != nil {
			return fmt.Errorf("write project go.mod: %w", err)
		}
	}
	moduleRaw, err := os.ReadFile(module)
	if err != nil { return fmt.Errorf("read project go.mod: %w", err) }
	if !strings.Contains(string(moduleRaw), "gopkg.in/yaml.v3") {
		moduleRaw = append(moduleRaw, []byte("\nrequire gopkg.in/yaml.v3 v3.0.1\n")...)
		if err := os.WriteFile(module, moduleRaw, 0644); err != nil { return fmt.Errorf("add YAML policy dependency: %w", err) }
	}
	info, _ := document["info"].(map[string]any)
	title, _ := info["title"].(string)
	if title == "" { title = filepath.Base(filepath.Clean(projectDir)) }
	description, _ := info["description"].(string)
	agentVersion, _ := info["version"].(string)
	if agentVersion == "" { agentVersion = "1.0.0" }
	agent := map[string]any{"format_version":"1.0", "name":title, "version":agentVersion, "protocol":"mcp", "description":description}
	agentRaw, err := yaml.Marshal(agent)
	if err != nil { return fmt.Errorf("encode agent manifest: %w", err) }
	agentPath := filepath.Join(projectDir, "agent.yaml")
	if _, statErr := os.Stat(agentPath); os.IsNotExist(statErr) {
		if err := os.WriteFile(agentPath, agentRaw, 0644); err != nil { return fmt.Errorf("write agent manifest: %w", err) }
	} else if statErr != nil { return fmt.Errorf("inspect agent manifest: %w", statErr) }
	serverURL := ""
	if servers, ok := document["servers"].([]any); ok && len(servers) > 0 { if server, ok := servers[0].(map[string]any); ok { serverURL, _ = server["url"].(string) } }
	connection := map[string]any{"version":"1.0", "connections":map[string]any{"api":map[string]any{"type":"http", "base_url":serverURL, "auth":map[string]any{"bearer_token_env":"ACX_API_TOKEN", "api_key_env":"ACX_API_KEY", "forward_incoming_bearer":false}}}}
	connectionRaw, err := yaml.Marshal(connection)
	if err != nil { return fmt.Errorf("encode connection manifest: %w", err) }
	connectionPath := filepath.Join(projectDir, "connections.yaml")
	if _, statErr := os.Stat(connectionPath); os.IsNotExist(statErr) {
		if err := os.WriteFile(connectionPath, connectionRaw, 0644); err != nil { return fmt.Errorf("write connection manifest: %w", err) }
	} else if statErr != nil { return fmt.Errorf("inspect connection manifest: %w", statErr) }
	sort.Slice(capabilities, func(i, j int) bool {
		left, _ := capabilities[i].(map[string]any)
		right, _ := capabilities[j].(map[string]any)
		return fmt.Sprint(left["name"]) < fmt.Sprint(right["name"])
	})
	capabilityRaw, err := yaml.Marshal(map[string]any{"version":"1.0", "capabilities":capabilities})
	if err != nil { return fmt.Errorf("encode capabilities manifest: %w", err) }
	if err := os.WriteFile(filepath.Join(projectDir, "capabilities.yaml"), capabilityRaw, 0644); err != nil { return fmt.Errorf("write capabilities manifest: %w", err) }
	policyPath := filepath.Join(projectDir, "policies.yaml")
	if _, err := os.Stat(policyPath); os.IsNotExist(err) {
		defaultPolicy := "version: \"1.0\"\n\ndefault:\n  enabled: true\n  effect: allow\n\nrules:\n  - id: protect-delete\n    effect: deny\n    capabilities:\n      methods: [DELETE]\n"
		if err := os.WriteFile(policyPath, []byte(defaultPolicy), 0644); err != nil { return fmt.Errorf("write default policies: %w", err) }
	}
	fmt.Printf("Imported OpenAPI %s: %d operations\n", version, count)
	fmt.Println("Generated MCP tools from supported HTTP operations.")
	fmt.Println("YAML policies are enforced before API execution.")
	fmt.Println("Set ACX_API_BASE_URL only to override connections.yaml; provide upstream credentials through configured environment variables or an explicitly enabled auth bridge.")
	return nil
}
