# ACX

ACX (AI Container Execution) is a portable application container format and CLI.

## Install

```sh
go install github.com/artintensifies/acx/cmd/acx@latest
```

Ensure the Go bin directory is on PATH (Windows: usually `%USERPROFILE%\go\bin`).

## Quick start

```sh
acx init arinten
cd arinten
acx run .
```

The initializer creates a Go capability entry point. `acx run .` compiles it for the current OS and architecture, packages it, and launches it.

```sh
acx build .
acx inspect arinten.acx
acx run arinten.acx
```

Cross-build with `acx build . --os linux --arch amd64`, `--os windows --arch amd64`, or `--os darwin --arch arm64`.

## Layout

```text
project/
  acx.toml
  client/capabilities/main.go
  client/adapters/
  client/protocols/
  server/identity/
  server/authorization/
  server/credentials/
  server/policies/
  assets/
```

## Current limitations

The development package is currently ZIP-based with an `.acx` extension. It is not a security boundary. The runner extracts to a private temporary directory and launches a compiled child process. OS sandboxing, signatures, encryption, resource quotas, and network policies are not implemented. Only run packages you trust.

The current execution target is a compiled Go capability entry point. MCP/UCP and other language runtimes are not implemented yet.

## Development

```sh
go test ./...
go build -o acx ./cmd/acx
```
