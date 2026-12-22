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

## Better Auth MCP OAuth

When ACX detects an existing Better Auth `mcp()` provider during `acx nextjs`, it reads the provider issuer and scopes, creates an ACX-specific public resource URL, adds that resource to the provider's allowed resources, and generates two Next.js App Router routes:

- `/api/acx/mcp` proxies Claude's MCP requests to the local ACX runtime.
- `/.well-known/oauth-protected-resource/api/acx/mcp` serves the protected-resource metadata required by MCP OAuth discovery.

For an existing ACX project, run:

    acx auth setup better-auth

The command creates a backup beside the auth config (`auth.ts.acx.bak`), patches the existing `mcp()` resource list, writes `ACX_MCP_RESOURCE` to `.env.local`, generates the proxy routes, and configures `.acx/connections.yaml`. Restart the Next.js dev server after setup so it loads the updated environment and auth config. The Better Auth provider and its database schema must already be configured; ACX does not silently run database migrations.

By default, the resource is `https://your-app-domain/api/acx/mcp`. Set `ACX_PUBLIC_URL` to the app's public HTTPS origin if it cannot be inferred from `NEXT_PUBLIC_APP_URL` or `BETTER_AUTH_URL`. Set `ACX_MCP_RESOURCE` only when you need to override the exact resource URI. The resource must be the exact URL Claude connects to. Set `ACX_RUNTIME_URL` only when the local ACX runtime is not at `http://127.0.0.1:7000`.

The generated runtime serves RFC 9728 protected-resource metadata, challenges MCP clients to authenticate, validates Better Auth access-token signatures against the provider JWKS, checks token type, issuer, audience, expiry, and authorized party, then forwards the original bearer token to the upstream API.

The upstream API must accept and validate that same ACX resource-bound OAuth token. ACX does not turn OAuth tokens into Better Auth browser-session cookies. API routes protected only by cookie sessions still need an application-specific authorization adapter; they will not become agent-accessible automatically. Lazuli's admin API needs to accept the additional `ACX_MCP_RESOURCE` audience alongside its existing admin MCP resource.

Example generated configuration:

    auth:
      provider: better-auth
      issuer: https://app.example.com/api/auth
      resource: https://app.example.com/api/acx/mcp
      scopes:
        - openid
        - profile
        - app:read
      forward_bearer_token: true

The `resource` must match the ACX MCP endpoint registered with the Better Auth MCP provider. Do not reuse another MCP server's resource identifier for this endpoint.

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

Next.js discovery is static and intentionally conservative. It does not execute application code, resolve arbitrary re-export chains, or infer complete request/response schemas from TypeScript types. Existing OpenAPI is preferred when available. Advanced OpenAPI `$ref` resolution, automatic Better Auth plugin installation/schema migration, cookie-session impersonation, multipart uploads, and complete JSON Schema validation are not implemented. Better Auth OAuth support currently detects an existing MCP provider and forwards its resource-bound bearer token; it does not rewrite application auth logic. The `.acx` archive is a packaging format, not an OS security boundary. Only run trusted packages.

## Development

    go test ./...
    go build ./cmd/acx
