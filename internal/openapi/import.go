package openapi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	normalized, err := json.MarshalIndent(document, "", "  ")
	if err != nil { return fmt.Errorf("normalize OpenAPI document: %w", err) }
	if err := os.WriteFile(filepath.Join(projectDir, "acx.openapi.json"), normalized, 0644); err != nil {
		return fmt.Errorf("write normalized OpenAPI document: %w", err)
	}
	entry := filepath.Join(projectDir, "client", "capabilities", "main.go")
	if err := os.MkdirAll(filepath.Dir(entry), 0755); err != nil { return fmt.Errorf("create generated runtime directory: %w", err) }
	source := strings.Replace(runtimeSource, "\t\"time\"\n)", "\t\"time\"\n\n\t\"gopkg.in/yaml.v3\"\n)", 1)
	source = strings.Replace(source, "mux.HandleFunc(\"/mcp\", mcpHandler)", "mux.HandleFunc(\"/mcp\", policyMiddleware(mcpHandler))", 1)
	source += "\n" + policyRuntimeSource
	if err := os.WriteFile(entry, []byte(source), 0644); err != nil {
		return fmt.Errorf("write API runtime entry point: %w", err)
	}
	module := filepath.Join(projectDir, "go.mod")
	if _, err := os.Stat(module); os.IsNotExist(err) {
		name := strings.ToLower(filepath.Base(filepath.Clean(projectDir)))
		if name == ".acx" { name = filepath.Base(filepath.Dir(filepath.Clean(projectDir))) }
		name = strings.NewReplacer(" ", "-", "_", "-", ".", "-").Replace(name)
		name = strings.Trim(name, "-")
		if name == "" || name == "." || name == string(os.PathSeparator) { name = "api" }
		if err := os.WriteFile(module, []byte("module acx.local/"+name+"\n\ngo 1.23\n"), 0644); err != nil {
			return fmt.Errorf("write project go.mod: %w", err)
		}
	}
	moduleRaw, err := os.ReadFile(module)
	if err != nil { return fmt.Errorf("read project go.mod: %w", err) }
	if !strings.Contains(string(moduleRaw), "gopkg.in/yaml.v3") {
		moduleRaw = append(moduleRaw, []byte("\nrequire gopkg.in/yaml.v3 v3.0.1\n")...)
		if err := os.WriteFile(module, moduleRaw, 0644); err != nil { return fmt.Errorf("add YAML policy dependency: %w", err) }
	}
	policyPath := filepath.Join(projectDir, "policies.yaml")
	if _, err := os.Stat(policyPath); os.IsNotExist(err) {
		defaultPolicy := "version: \"1.0\"\n\ndefault:\n  enabled: true\n  effect: allow\n\nrules:\n  - id: protect-delete\n    effect: deny\n    capabilities:\n      methods: [DELETE]\n"
		if err := os.WriteFile(policyPath, []byte(defaultPolicy), 0644); err != nil { return fmt.Errorf("write default policies: %w", err) }
	}
	fmt.Printf("Imported OpenAPI %s: %d operations\n", version, count)
	fmt.Println("Generated MCP tools from supported HTTP operations.")
	fmt.Println("YAML policies are enforced before API execution.")
	fmt.Println("Set ACX_API_BASE_URL and any required credentials before running.")
	return nil
}
