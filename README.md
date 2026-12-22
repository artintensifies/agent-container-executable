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


## Better Auth OAuth forwarding

When `acx nextjs` detects a Next.js project that already registers Better Auth's
`mcp()` plugin from `@better-auth/mcp`, it reports the integration but does not
enable token forwarding automatically.

For an existing ACX project, run:

```powershell
acx auth setup better-auth
```

This command requires the Better Auth MCP plugin to already be configured in the
Next.js application. It updates only the ACX connection setting and regenerates
the embedded runtime; it does not alter the application's authentication
configuration or database.

**Security requirement:** use this forwarding mode only when the upstream API
intentionally accepts the same resource-bound OAuth token issued for the MCP
resource. Better Auth binds MCP access tokens to their configured resource
(audience). A separate downstream API must receive a token for its own audience;
use OAuth token exchange for that architecture instead. Current Better Auth
1.7 MCP integrations issue resource-bound tokens; the documented token-exchange
companion is in the 1.8 beta line.

This does not convert OAuth access tokens into Better Auth browser sessions. API
routes protected only by session cookies must be updated to accept and validate
OAuth bearer tokens. Routes that already validate the same MCP resource token
work without further changes.

ACX never stores or logs the incoming access token. It is forwarded per request
only when `forward_incoming_bearer: true` is set. Explicit upstream
`ACX_API_TOKEN` credentials remain available as a fallback. Tool calls may
supply additional non-sensitive request headers through a `headers` object;
authorization, cookies, host, and transport headers cannot be overridden.

For example, an API that requires an organization context can receive it as:

```json
{
  "headers": {
    "x-lazuli-organization-id": "YOUR_ORGANIZATION_ID"
  }
}
```

The ACX development runtime logs tool names, upstream methods, paths, status
codes, durations, and whether a bearer credential was present. It never logs
credential values.
