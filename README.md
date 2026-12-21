# ACX - AI Container Execution

ACX packages API-backed applications and MCP tools into portable .acx artifacts. It includes a CLI, an MCP container host, and an OpenAPI importer.

## OpenAPI API container

    acx init my-website
    cd my-website
    acx import .\\openapi.yaml
    $env:ACX_API_BASE_URL = "https://api.example.com"
    $env:ACX_API_TOKEN = "your-runtime-token"
    acx validate .
    acx dev

The OpenAPI importer generates MCP tool definitions from supported HTTP operations. The generated application exposes its MCP endpoint at http://127.0.0.1:7000/mcp, plus /healthz and /readyz.

## Native MCP container

    acx init weather
    cd weather
    acx validate .
    acx build .
    acx serve

The native MCP host discovers the container's tools and exposes them over Streamable HTTP at http://127.0.0.1:7000/mcp. Health endpoints are /healthz and /readyz. Select a package explicitly with acx serve --file weather.acx if multiple packages exist.

## Build and run

    acx build . --os windows --arch amd64
    acx inspect .\\my-website.acx
    acx run .\\my-website.acx

Each build currently targets one OS/architecture. The receiving machine needs a compatible ACX CLI/runtime. Multi-platform single-artifact execution is not implemented yet.

## Runtime configuration

- ACX_API_BASE_URL overrides the first OpenAPI servers[].url.
- ACX_API_TOKEN is sent as Authorization: Bearer ...
- ACX_API_KEY is sent as X-API-Key: ...
- ACX_LISTEN_ADDR changes the OpenAPI app listen address (default 127.0.0.1:7000).

Credentials are supplied at runtime and are not copied into the .acx artifact.

## Current limits

OpenAPI 3.0/3.1 YAML and JSON are supported. Advanced $ref resolution, OAuth flows, multipart uploads, per-operation security policies, and complete JSON Schema validation are not implemented. The .acx archive is a packaging format, not an OS security boundary. The native MCP host binds to loopback and has no remote authentication. Only run trusted packages.

## Development

    go test ./...
    go build ./cmd/acx
