package openapi

// policyRuntimeSource is appended to generated API containers. It enforces
// the developer-authored YAML policy before an MCP tool call reaches the API.
const policyRuntimeSource = `
var activeAgent map[string]any
var activeConnections map[string]any
var activeAuth map[string]any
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
		activeAuth = obj(activeConnections["auth"])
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
			if err := authorizeCapability(name, r.Header.Get("Authorization")); err != nil {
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
	return "0.4.0"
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

func authorizeCapability(name, inboundAuthorization string) error {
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
		if required, ok := constraints["require_authentication"].(bool); ok && required && apiToken() == "" && apiKey() == "" && !(oauthEnabled() && inboundBearerToken(inboundAuthorization) != "") {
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

func oauthEnabled() bool {
	return str(activeAuth["provider"]) == "better-auth" && oauthIssuer() != "" && oauthResource() != ""
}

func oauthIssuer() string {
	return strings.TrimRight(str(activeAuth["issuer"]), "/")
}

func oauthResource() string {
	return str(activeAuth["resource"])
}

func oauthScopes() []string {
	return stringList(activeAuth["scopes"])
}

func forwardBearerTokenEnabled() bool {
	enabled, _ := activeAuth["forward_bearer_token"].(bool)
	return enabled
}

func oauthResourceMetadataHandler(w http.ResponseWriter, r *http.Request) {
	if !oauthEnabled() {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"resource": oauthResource(),
		"authorization_servers": []string{oauthIssuer()},
		"scopes_supported": oauthScopes(),
		"bearer_methods_supported": []string{"header"},
	})
}

func oauthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !oauthEnabled() || r.Method != http.MethodPost {
			next(w, r)
			return
		}
		authorization := strings.TrimSpace(r.Header.Get("Authorization"))
		bearer := inboundBearerToken(authorization)
		if bearer == "" || validateOAuthBearer(bearer) != nil {
			metadataURL := oauthResourceMetadataURL(r)
			challenge := fmt.Sprintf("Bearer resource_metadata=%q", metadataURL)
			if scopes := oauthScopes(); len(scopes) > 0 {
				challenge += fmt.Sprintf(", scope=%q", strings.Join(scopes, " "))
			}
			w.Header().Set("WWW-Authenticate", challenge)
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": "unauthorized",
				"error_description": "A valid, unexpired Better Auth OAuth access token for this resource is required.",
			})
			return
		}
		next(w, r)
	}
}

func inboundBearerToken(header string) string {
	parts := strings.SplitN(strings.TrimSpace(header), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

func oauthResourceMetadataURL(r *http.Request) string {
	if resourceURL, err := url.Parse(oauthResource()); err == nil && resourceURL.IsAbs() && resourceURL.Host != "" {
		metadataPath := "/.well-known/oauth-protected-resource" + strings.TrimRight(resourceURL.EscapedPath(), "/")
		return resourceURL.Scheme + "://" + resourceURL.Host + metadataPath
	}
	base := strings.TrimRight(os.Getenv("ACX_PUBLIC_URL"), "/")
	if base == "" {
		scheme := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
		if scheme == "" {
			if r.TLS != nil { scheme = "https" } else { scheme = "http" }
		}
		host := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0])
		if host == "" { host = r.Host }
		base = scheme + "://" + host
	}
	return base + "/.well-known/oauth-protected-resource/mcp"
}


type acxJWK struct {
	Kty string "json:\"kty\""
	Kid string "json:\"kid\""
	Use string "json:\"use\""
	Alg string "json:\"alg\""
	Crv string "json:\"crv\""
	X   string "json:\"x\""
	Y   string "json:\"y\""
	N   string "json:\"n\""
	E   string "json:\"e\""
}

type acxJWKS struct {
	Keys []acxJWK "json:\"keys\""
}

var (
	oauthJWKSLock sync.Mutex
	oauthJWKSKeys map[string]acxJWK
	oauthJWKSTime time.Time
)

func validateOAuthBearer(rawToken string) error {
	if len(rawToken) > 16384 {
		return fmt.Errorf("bearer token is too large")
	}
	parts := strings.Split(rawToken, ".")
	if len(parts) != 3 {
		return fmt.Errorf("invalid JWT format")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return fmt.Errorf("decode JWT header: %w", err)
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return fmt.Errorf("decode JWT claims: %w", err)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return fmt.Errorf("decode JWT signature: %w", err)
	}
	var header map[string]any
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return fmt.Errorf("parse JWT header: %w", err)
	}
	algorithm := str(header["alg"])
	keyID := str(header["kid"])
	if keyID == "" {
		return fmt.Errorf("JWT has no key identifier")
	}
	if tokenType := str(header["typ"]); tokenType != "at+jwt" {
		return fmt.Errorf("unexpected JWT type")
	}
	key, err := lookupOAuthJWK(keyID, algorithm)
	if err != nil {
		return err
	}
	publicKey, err := oauthJWKPublicKey(key)
	if err != nil {
		return err
	}
	signingInput := []byte(parts[0] + "." + parts[1])
	if err := verifyOAuthSignature(algorithm, publicKey, signingInput, signature); err != nil {
		return err
	}

	var claims map[string]any
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return fmt.Errorf("parse JWT claims: %w", err)
	}
	if str(claims["iss"]) != oauthIssuer() {
		return fmt.Errorf("JWT issuer mismatch")
	}
	if !oauthAudienceMatches(claims["aud"], oauthResource()) {
		return fmt.Errorf("JWT audience mismatch")
	}
	exp, ok := numericClaim(claims["exp"])
	if !ok || time.Now().Unix() >= int64(exp) {
		return fmt.Errorf("JWT is expired or has no expiration")
	}
	if nbf, ok := numericClaim(claims["nbf"]); ok && time.Now().Unix() < int64(nbf) {
		return fmt.Errorf("JWT is not active yet")
	}
	if str(claims["azp"]) == "" {
		return fmt.Errorf("JWT has no authorized party")
	}
	return nil
}

func lookupOAuthJWK(keyID, algorithm string) (acxJWK, error) {
	oauthJWKSLock.Lock()
	defer oauthJWKSLock.Unlock()
	if time.Since(oauthJWKSTime) < 5*time.Minute && oauthJWKSKeys != nil {
		if key, ok := oauthJWKSKeys[keyID]; ok && (key.Alg == "" || key.Alg == algorithm) {
			return key, nil
		}
	}
	jwksURL := strings.TrimSpace(str(activeAuth["jwks_url"]))
	if jwksURL == "" {
		jwksURL = oauthIssuer() + "/jwks"
	}
	issuerURL, err := url.Parse(oauthIssuer())
	if err != nil {
		return acxJWK{}, fmt.Errorf("invalid OAuth issuer URL")
	}
	jwksParsedURL, err := url.Parse(jwksURL)
	if err != nil || jwksParsedURL.Scheme != issuerURL.Scheme || !strings.EqualFold(jwksParsedURL.Host, issuerURL.Host) {
		return acxJWK{}, fmt.Errorf("JWKS URL must use the configured OAuth issuer origin")
	}
	request, err := http.NewRequest(http.MethodGet, jwksURL, nil)
	if err != nil {
		return acxJWK{}, fmt.Errorf("create JWKS request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := (&http.Client{Timeout: 5 * time.Second, CheckRedirect: func(next *http.Request, via []*http.Request) error { if len(via) > 0 && (next.URL.Scheme != via[0].URL.Scheme || !strings.EqualFold(next.URL.Host, via[0].URL.Host)) { return http.ErrUseLastResponse }; return nil }}).Do(request)
	if err != nil {
		return acxJWK{}, fmt.Errorf("fetch Better Auth JWKS: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return acxJWK{}, fmt.Errorf("fetch Better Auth JWKS: HTTP %d", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return acxJWK{}, fmt.Errorf("read Better Auth JWKS: %w", err)
	}
	var document acxJWKS
	if err := json.Unmarshal(raw, &document); err != nil {
		return acxJWK{}, fmt.Errorf("parse Better Auth JWKS: %w", err)
	}
	keys := make(map[string]acxJWK, len(document.Keys))
	for _, candidate := range document.Keys {
		if candidate.Kid != "" && (candidate.Use == "" || candidate.Use == "sig") {
			keys[candidate.Kid] = candidate
		}
	}
	oauthJWKSKeys = keys
	oauthJWKSTime = time.Now()
	key, ok := keys[keyID]
	if !ok {
		return acxJWK{}, fmt.Errorf("JWT signing key was not found in Better Auth JWKS")
	}
	if key.Alg != "" && key.Alg != algorithm {
		return acxJWK{}, fmt.Errorf("JWT algorithm does not match its signing key")
	}
	return key, nil
}

func oauthJWKPublicKey(key acxJWK) (any, error) {
	decode := func(value string) ([]byte, error) {
		return base64.RawURLEncoding.DecodeString(value)
	}
	switch key.Kty {
	case "OKP":
		if key.Crv != "Ed25519" {
			return nil, fmt.Errorf("unsupported OKP curve %q", key.Crv)
		}
		x, err := decode(key.X)
		if err != nil || len(x) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("invalid Ed25519 public key")
		}
		return ed25519.PublicKey(x), nil
	case "RSA":
		n, err := decode(key.N)
		if err != nil {
			return nil, fmt.Errorf("invalid RSA modulus: %w", err)
		}
		e, err := decode(key.E)
		if err != nil || len(e) == 0 || len(e) > 4 {
			return nil, fmt.Errorf("invalid RSA exponent")
		}
		exponent := 0
		for _, value := range e {
			exponent = exponent<<8 | int(value)
		}
		if exponent < 3 {
			return nil, fmt.Errorf("invalid RSA exponent")
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exponent}, nil
	case "EC":
		if key.Crv != "P-256" {
			return nil, fmt.Errorf("unsupported EC curve %q", key.Crv)
		}
		xBytes, err := decode(key.X)
		if err != nil {
			return nil, fmt.Errorf("invalid EC x coordinate: %w", err)
		}
		yBytes, err := decode(key.Y)
		if err != nil {
			return nil, fmt.Errorf("invalid EC y coordinate: %w", err)
		}
		x, y := new(big.Int).SetBytes(xBytes), new(big.Int).SetBytes(yBytes)
		curve := elliptic.P256()
		if !curve.IsOnCurve(x, y) {
			return nil, fmt.Errorf("EC public key is not on P-256")
		}
		return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
	default:
		return nil, fmt.Errorf("unsupported JWK key type %q", key.Kty)
	}
}

func verifyOAuthSignature(algorithm string, key any, message, signature []byte) error {
	digest := sha256.Sum256(message)
	switch algorithm {
	case "EdDSA":
		publicKey, ok := key.(ed25519.PublicKey)
		if !ok || !ed25519.Verify(publicKey, message, signature) {
			return fmt.Errorf("invalid EdDSA signature")
		}
	case "RS256":
		publicKey, ok := key.(*rsa.PublicKey)
		if !ok {
			return fmt.Errorf("invalid RSA signing key")
		}
		if err := rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, digest[:], signature); err != nil {
			return fmt.Errorf("invalid RS256 signature: %w", err)
		}
	case "PS256":
		publicKey, ok := key.(*rsa.PublicKey)
		if !ok {
			return fmt.Errorf("invalid RSA signing key")
		}
		if err := rsa.VerifyPSS(publicKey, crypto.SHA256, digest[:], signature, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: crypto.SHA256}); err != nil {
			return fmt.Errorf("invalid PS256 signature: %w", err)
		}
	case "ES256":
		publicKey, ok := key.(*ecdsa.PublicKey)
		if !ok || len(signature) != 64 {
			return fmt.Errorf("invalid ES256 signature")
		}
		r := new(big.Int).SetBytes(signature[:32])
		s := new(big.Int).SetBytes(signature[32:])
		if !ecdsa.Verify(publicKey, digest[:], r, s) {
			return fmt.Errorf("invalid ES256 signature")
		}
	default:
		return fmt.Errorf("unsupported JWT signing algorithm %q", algorithm)
	}
	return nil
}

func oauthAudienceMatches(value any, expected string) bool {
	if audience, ok := value.(string); ok {
		return audience == expected
	}
	for _, item := range arr(value) {
		if str(item) == expected {
			return true
		}
	}
	return false
}

func numericClaim(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case int64:
		return float64(number), true
	case int:
		return float64(number), true
	default:
		return 0, false
	}
}
`
