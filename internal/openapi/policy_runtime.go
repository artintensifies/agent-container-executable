package openapi

// policyRuntimeSource is appended to generated API containers. It enforces
// the developer-authored YAML policy before an MCP tool call reaches the API.
const policyRuntimeSource = `
var activeAgent map[string]any
var activeConnections map[string]any
var capabilityConfig = map[string]bool{}
var capabilityConfigLoaded bool

var activePolicy = map[string]any{
	"default": map[string]any{"enabled": true, "effect": "allow"},
	"rules": []any{},
}

func init() {
	agentRaw, agentErr := os.ReadFile("agent.yaml")
	if agentErr == nil {
		if err := yaml.Unmarshal(agentRaw, &activeAgent); err != nil { fatal(fmt.Errorf("parse agent.yaml: %w", err)) }
	} else if !os.IsNotExist(agentErr) { fatal(fmt.Errorf("read agent.yaml: %w", agentErr)) }

	connectionRaw, connectionErr := os.ReadFile("connections.yaml")
	if connectionErr == nil {
		if err := yaml.Unmarshal(connectionRaw, &activeConnections); err != nil { fatal(fmt.Errorf("parse connections.yaml: %w", err)) }
	} else if !os.IsNotExist(connectionErr) { fatal(fmt.Errorf("read connections.yaml: %w", connectionErr)) }

	capabilityRaw, capabilityErr := os.ReadFile("capabilities.yaml")
	if capabilityErr == nil {
		capabilityConfigLoaded = true
		var parsedCapabilities map[string]any
		if err := yaml.Unmarshal(capabilityRaw, &parsedCapabilities); err != nil { fatal(fmt.Errorf("parse capabilities.yaml: %w", err)) }
		if str(parsedCapabilities["version"]) != "1.0" { fatal(fmt.Errorf("unsupported capabilities version %q", str(parsedCapabilities["version"]))) }
		for _, rawCapability := range arr(parsedCapabilities["capabilities"]) {
			capability := obj(rawCapability)
			name := str(capability["name"])
			if name == "" { fatal(fmt.Errorf("capability name is required")) }
			enabled := true
			if value, ok := capability["enabled"].(bool); ok { enabled = value }
			capabilityConfig[name] = enabled
		}
	} else if !os.IsNotExist(capabilityErr) { fatal(fmt.Errorf("read capabilities.yaml: %w", capabilityErr)) }

	raw, err := os.ReadFile("policies.yaml")
	if err != nil {
		if !os.IsNotExist(err) { fatal(fmt.Errorf("read policies.yaml: %w", err)) }
		return
	}
	var parsed map[string]any
	if err := yaml.Unmarshal(raw, &parsed); err != nil { fatal(fmt.Errorf("parse policies.yaml: %w", err)) }
	if str(parsed["version"]) != "1.0" { fatal(fmt.Errorf("unsupported policy version %q", str(parsed["version"]))) }
	defaults := obj(parsed["default"])
	if defaults == nil { defaults = map[string]any{}; parsed["default"] = defaults }
	if defaults["enabled"] == nil { defaults["enabled"] = true }
	if defaults["effect"] == nil { defaults["effect"] = "deny" }
	effect := str(defaults["effect"])
	if effect != "allow" && effect != "deny" { fatal(fmt.Errorf("invalid default policy effect %q", effect)) }
	for _, rawRule := range arr(parsed["rules"]) {
		rule := obj(rawRule)
		ruleEffect := str(rule["effect"])
		if ruleEffect != "allow" && ruleEffect != "deny" { fatal(fmt.Errorf("policy rule %q has invalid effect %q", str(rule["id"]), ruleEffect)) }
	}
	activePolicy = parsed
}

func policyMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost { next(w, r); return }
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil { http.Error(w, "unable to read MCP request", http.StatusBadRequest); return }
		var request map[string]any
		if json.Unmarshal(raw, &request) == nil && str(request["method"]) == "tools/call" {
			params := obj(request["params"])
			name := str(params["name"])
			if err := authorizeCapability(name, identityFromContext(r.Context())); err != nil {
				if strings.HasPrefix(err.Error(), "insufficient_scope:") {
					scopes := strings.TrimSpace(strings.TrimPrefix(err.Error(), "insufficient_scope:"))
					w.Header().Set("WWW-Authenticate", "Bearer error=\"insufficient_scope\", scope=\""+scopes+"\"")
					writeJSON(w, http.StatusForbidden, rpcError(request["id"], -32003, "Insufficient scope"))
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{
					"jsonrpc":"2.0", "id":request["id"],
					"result":map[string]any{"isError":true,"content":[]any{map[string]any{"type":"text","text":"ACX policy denied execution: "+err.Error()}}},
				})
				return
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		next(w, r)
	}
}

func agentName() string {
	if name := str(activeAgent["name"]); name != "" { return name }
	return "acx-openapi-runtime"
}

func agentVersion() string {
	if version := str(activeAgent["version"]); version != "" { return version }
	return "0.3.0"
}

func connectionBaseURL() string {
	connections := obj(activeConnections["connections"])
	api := obj(connections["api"])
	return str(api["base_url"])
}

func connectionAuthEnv(field, fallback string) string {
	connections := obj(activeConnections["connections"])
	api := obj(connections["api"])
	auth := obj(api["auth"])
	if value := str(auth[field]); value != "" { return value }
	return fallback
}

func apiToken() string { return os.Getenv(connectionAuthEnv("bearer_token_env", "ACX_API_TOKEN")) }
func apiKey() string { return os.Getenv(connectionAuthEnv("api_key_env", "ACX_API_KEY")) }


func capabilityEnabled(name string) bool {
	if capabilityConfigLoaded {
		enabled, ok := capabilityConfig[name]
		if !ok || !enabled { return false }
	}
	defaults := obj(activePolicy["default"])
	if enabled, ok := defaults["enabled"].(bool); ok && !enabled { return false }
	for i := range operations {
		op := operations[i]
		if op.name != name { continue }
		for _, rawRule := range arr(activePolicy["rules"]) {
			rule := obj(rawRule)
			if policyRuleMatches(rule, op) {
				if enabled, ok := rule["enabled"].(bool); ok && !enabled { return false }
			}
		}
		break
	}
	return true
}

func authorizeCapability(name string, identity *acxIdentity) error {
	if !capabilityEnabled(name) { return fmt.Errorf("capability %q is disabled by capability or policy configuration", name) }
	defaults := obj(activePolicy["default"])
	if enabled, ok := defaults["enabled"].(bool); ok && !enabled { return fmt.Errorf("capabilities are disabled by default policy") }
	var selected *operation
	for i := range operations { if operations[i].name == name { selected = &operations[i]; break } }
	if selected == nil { return fmt.Errorf("unknown capability %q", name) }
	for _, rawRule := range arr(activePolicy["rules"]) {
		rule := obj(rawRule)
		if !policyRuleMatches(rule, *selected) { continue }
		ruleID := str(rule["id"])
		if enabled, ok := rule["enabled"].(bool); ok && !enabled { return fmt.Errorf("capability disabled by rule %q", ruleID) }
		if str(rule["effect"]) == "deny" { return fmt.Errorf("denied by rule %q", ruleID) }
		constraints := obj(rule["constraints"])
		requiredScopes := stringList(constraints["required_scopes"])
		if len(requiredScopes) == 0 { requiredScopes = stringList(rule["required_scopes"]) }
		if !hasRequiredScopes(identity, requiredScopes) { return fmt.Errorf("insufficient_scope:%s", strings.Join(requiredScopes, " ")) }
		if required, ok := constraints["require_authentication"].(bool); ok && required && identity == nil && apiToken() == "" && apiKey() == "" {
			return fmt.Errorf("rule %q requires API authentication credentials", ruleID)
		}
		return nil
	}
	if str(defaults["effect"]) == "deny" { return fmt.Errorf("denied by default policy") }
	return nil
}

func policyRuleMatches(rule map[string]any, op operation) bool {
	capabilities := obj(rule["capabilities"])
	names := stringList(capabilities["names"])
	methods := stringList(capabilities["methods"])
	paths := stringList(capabilities["paths"])
	if len(names)+len(methods)+len(paths) == 0 { return false }
	if len(names) > 0 && !containsPolicyValue(names, op.name) { return false }
	if len(methods) > 0 && !containsPolicyValue(methods, op.method) { return false }
	if len(paths) > 0 && !containsPolicyValue(paths, op.path) { return false }
	return true
}

func stringList(value any) []string {
	out := []string{}
	for _, item := range arr(value) { if s, ok := item.(string); ok { out = append(out, s) } }
	return out
}

func containsPolicyValue(values []string, value string) bool {
	for _, candidate := range values { if strings.EqualFold(candidate, value) { return true } }
	return false
}
`
