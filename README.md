# ACX — AI Container Execution

ACX turns an OpenAPI-described website API into a portable local MCP application.

## Install

```powershell
go install github.com/artintensifies/acx/cmd/acx@latest
```

Ensure the Go bin directory is on PATH.

## Quick start

```powershell
acx init my-website
cd my-website
acx import .\openapi.yaml
$env:ACX_API_BASE_URL = "https://api.example.com"
$env:ACX_API_TOKEN = "your-runtime-token"
acx validate .
acx dev
```

The local API container exposes:

- `http://127.0.0.1:7000/mcp` — MCP Streamable HTTP endpoint (JSON responses).
- `http://127.0.0.1:7000/healthz` — liveness.
- `http://127.0.0.1:7000/readyz` — readiness and tool count.

Use an MCP client or an HTTP JSON-RPC client to call `initialize`, `tools/list`, and `tools/call`.

## Build and run anywhere

```powershell
acx build . --os windows --arch amd64
acx inspect .\my-website.acx
acx serve .\my-website.acx
```

Build for another supported target with `--os linux --arch amd64`, `--os darwin --arch arm64`, etc. The receiving machine needs a compatible ACX runtime/CLI. The package contains the compiled workload and normalized OpenAPI document; it does not contain API credentials.

## Runtime configuration

- `ACX_API_BASE_URL` overrides the first OpenAPI `servers[].url`.
- `ACX_API_TOKEN` is sent as `Authorization: Bearer ...`.
- `ACX_API_KEY` is sent as `X-API-Key: ...`.
- `ACX_LISTEN_ADDR` changes the local listen address (default `127.0.0.1:7000`).

Set credentials in the runtime environment, never in the OpenAPI file or the `.acx` artifact.

## Current beta scope

- OpenAPI 3.0 and 3.1 documents in YAML or JSON.
- HTTP operations: GET, POST, PUT, PATCH, DELETE, HEAD and OPTIONS.
- Generated MCP tools with path/query/header parameters and JSON request bodies.
- Local testing and compiled, OS-specific `.acx` packages.

Known limitations: OAuth flows, advanced OpenAPI reference resolution, multipart uploads, per-operation security policies, and full JSON Schema validation are not implemented yet. The current runtime is a local process runner, not a security sandbox. Only run trusted packages. Bind to loopback unless you deliberately provide network access controls.

## Development

```sh
go test ./...
go build ./cmd/acx
```
