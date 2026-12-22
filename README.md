# ACX - AI Container Execution

ACX turns application API contracts into portable MCP containers. The first framework integration is Next.js.

## Next.js to MCP

Run ACX from the root of a Next.js project:

    acx nextjs
    acx dev

ACX creates an isolated `.acx/` directory inside the Next.js project. It first looks for an existing OpenAPI document at common locations such as `openapi.json`, `openapi.yaml`, `docs/openapi.json`, and `public/openapi.json`.

If no document exists, ACX scans Next.js App Router API route handlers (`app/api/**/route.ts`) and Pages Router API handlers (`pages/api/**`) and generates an OpenAPI 3.1 document. Static discovery identifies exported App Router methods and explicit Pages Router method checks. Inferred request schemas are marked as unknown rather than presented as verified schemas.

The generated ACX project contains:

    .acx/
      acx.toml
      agent.yaml
      connections.yaml
      capabilities.yaml
      policies.yaml
      acx.openapi.json
      openapi.generated.json   # only when ACX generated the contract
      go.mod
      client/capabilities/main.go

Every supported OpenAPI operation is registered as an MCP tool and written to capabilities.yaml as enabled by default. connections.yaml records the API base URL and environment-variable credential references. agent.yaml describes the generated MCP application. The default policy enables capabilities and denies DELETE operations until a developer changes the policy. The runtime reads capabilities.yaml and policies.yaml: disabled capabilities are omitted from tools/list, and denied calls are rejected before HTTP execution.

The Next.js API must be running and reachable. `connections.yaml` is consumed by the runtime: its `api.base_url` is the default target, and its authentication section names the environment variables used for credentials. `ACX_API_BASE_URL` overrides the configured base URL. The generated connection defaults to `http://127.0.0.1:3000`. Override it at runtime:

    $env:ACX_API_BASE_URL = "http://127.0.0.1:3000"
    $env:ACX_API_TOKEN = "your-runtime-token"
    acx dev

The MCP server listens at:

    http://127.0.0.1:7000/mcp

Health endpoints are `/healthz` and `/readyz`. Add the MCP URL to Claude or another compatible MCP client.

## YAML policies

The generated `policies.yaml` is evaluated by the MCP runtime before a capability can execute.

    version: "1.0"

    default:
      enabled: true
      effect: allow

    rules:
      - id: protect-delete
        effect: deny
        capabilities:
          methods: [DELETE]

Rules can match capability names, HTTP methods, and exact API paths. They can also disable a matching capability or require API credentials. Rules are evaluated in file order; the first matching rule decides. If no rule matches, the default effect applies. A capability being registered does not mean every call is authorized. Set `enabled: false` in `capabilities.yaml`, or add a matching rule with `enabled: false`, to remove a capability from `tools/list`.

## OpenAPI import

For an existing ACX project:

    acx import .\openapi.yaml
    acx validate .
    acx dev

OpenAPI 3.0 and 3.1 JSON/YAML are supported. Credentials are supplied at runtime and are never copied into the `.acx` artifact.

## Native MCP container

    acx init weather
    cd weather
    acx validate .
    acx build .
    acx serve

Native MCP containers can expose their own tools over Streamable HTTP at `http://127.0.0.1:7000/mcp`.

## Build and run

    acx build . --os windows --arch amd64
    acx inspect .\my-website.acx
    acx run .\my-website.acx

Each build currently targets one OS/architecture. The receiving machine needs a compatible ACX CLI/runtime. Multi-platform single-artifact execution is not implemented yet.

## Current limits

Next.js discovery is static and intentionally conservative. It does not execute application code, resolve arbitrary re-export chains, or infer complete request/response schemas from TypeScript types. Existing OpenAPI is preferred when available. Advanced OpenAPI `$ref` resolution, OAuth flows, multipart uploads, and complete JSON Schema validation are not implemented. The `.acx` archive is a packaging format, not an OS security boundary. Only run trusted packages.

## Development

    go test ./...
    go build ./cmd/acx


## Better Auth MCP OAuth

ACX is the MCP protected resource server. The developer's existing Better Auth
instance is the OAuth authorization server. Claude discovers OAuth from the ACX
endpoint, opens the developer's sign-in and consent pages, obtains a
resource-bound access token, and presents it to ACX.

After `acx nextjs`, configure the integration:

```powershell
acx auth setup better-auth --issuer https://your-app.com/api/auth --resource https://mcp.your-app.com/mcp
```

The issuer may also be supplied through `BETTER_AUTH_URL`; the public MCP
resource may be supplied through `ACX_MCP_RESOURCE`. For local development,
the resource defaults to `http://127.0.0.1:7000/mcp`. Use the final public HTTPS
MCP URL in production. The command writes the issuer, audience and JWKS URL to
`connections.yaml`, regenerates the runtime, and creates
`ACX_BETTER_AUTH_SETUP.md` with the application-side setup instructions.

The Better Auth instance must use `@better-auth/mcp` with the exact same
`resource` URL, the `jwt()` plugin, and developer-owned `/sign-in` and
`/consent` pages. Better Auth owns OAuth discovery, PKCE, authorization codes,
token issuance and refresh. Do not implement a custom token endpoint. For
current MCP clients, use Better Auth's recommended `@better-auth/cimd`
integration; enable Dynamic Client Registration only as a compatibility
fallback for clients that still require it.

### ACX authentication boundary

- `initialize`, `ping`, and `tools/list` are public bootstrap operations.
- `tools/call` requires a valid OAuth access token containing `acx:execute`.
- ACX verifies the JWT signature against Better Auth's JWKS, token type
  (`at+jwt`), issuer, audience, expiry, subject and authorized-party claim.
- Every protected tool call requires `acx:execute`. Add `constraints.required_scopes` to a policy rule to require additional scopes for a specific tool. ACX returns an OAuth `insufficient_scope` challenge when
  the token lacks them.
- The MCP bearer token is never forwarded to the upstream API. ACX creates a
  short-lived HMAC-signed identity assertion from verified token claims and
  sends it as X-ACX-Identity and X-ACX-Signature. acx auth setup better-auth
  generates src/lib/acx-auth.ts (or lib/acx-auth.ts) and stores a shared secret
  in .env.local. The app's central API authentication helper must call
  verifyAcxIdentity(headers) and use the returned user ID and scopes as the
  authenticated principal, while continuing to enforce application-specific
  membership and ownership rules. acx dev loads .env.local; production must
  set the same ACX_IDENTITY_SHARED_SECRET on both ACX and the Next.js server.
  The assertion expires after 30 seconds. Upstream service credentials can
  still be configured separately when the API requires them.

Example policy:

```yaml
version: "1.0"
default:
  enabled: true
  effect: allow
rules:
  - id: account-read
    effect: allow
    capabilities:
      names: [get_account]
    constraints:
      required_scopes: [account:read]
```

**Current limitation:** ACX verifies signed access tokens locally through JWKS.
A revoked access token remains usable until its expiry; revoking its refresh
token prevents renewal but does not instantly invalidate an already-issued
access token. Configure a short access-token lifetime for sensitive resources.
Online grant introspection remains follow-up work: a revoked JWT remains valid until its expiry. The signed identity bridge also requires the app to integrate the generated verifier into its central API auth helper; ACX cannot infer app-specific authorization rules from OpenAPI.

