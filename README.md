# ACX

ACX (AI Container Execution) is a portable application-container format and local MCP container host.

## Install

Install Go 1.26.4 or later, then build the CLI:

    go build -o acx.exe ./cmd/acx

Place acx.exe on PATH.

## Create an MCP container

    acx init
    Container name: weather
    Container protocol:
      1) MCP
      2) UCP (not available yet)
    Select protocol [1]: 1

Or provide the name directly:

    acx init weather

The initializer creates an MCP stdio server with an example echo tool, a manifest, and a Go module.

## Build and host

    cd weather
    acx validate .
    acx build .
    acx serve

The build command validates the project, resolves dependencies, compiles the MCP application for the current OS/architecture, and creates weather.acx in the project directory.

The host discovers the single .acx package in the current directory, starts its embedded MCP process, discovers its tools, and exposes them through an MCP Streamable HTTP endpoint:

- http://127.0.0.1:7000/mcp
- http://127.0.0.1:7000/healthz
- http://127.0.0.1:7000/readyz

If more than one .acx file is present, select one explicitly:

    acx serve --file weather.acx

The HTTP listener binds to loopback only. A local Lazuli Gateway can connect to the standard MCP endpoint and use its existing dynamic MCP tool/object execution path; ACX does not duplicate that gateway engine.

## Run a package directly

    acx run weather.acx

This launches the embedded MCP stdio application directly. For HTTP serving and gateway connectivity, use acx serve.

## Package layout

An .acx file is a ZIP-based package containing the project manifest and sources plus a compiled platform executable under runtime/.

## Security and current boundaries

The .acx archive is a packaging format, not an OS security boundary. The current host runs the application as a child process under the current user's OS permissions. It does not yet provide OS sandboxing, signatures, encrypted secrets, resource quotas, filesystem restrictions, or network policy enforcement. Only run containers you trust.

The host binds to 127.0.0.1 and has no remote authentication. Do not expose port 7000 publicly. Use a local Lazuli gateway or a separately secured tunnel until authenticated remote hosting is implemented.

MCP is supported. UCP is intentionally rejected by the initializer until a UCP runtime exists.
