# shareserver

A small, terminal-style file share web app in Go with server-rendered pages and local assets.  
Clients ZIP files before upload and encrypt the archive if a password is set.
Shares support public or unlisted discovery, optional password protection, expiry, and administrative management.

## API

API support is **disabled by default**. The API tab remains visible and opens an
extinct-resident page; machine endpoints return `404`. Browser uploads,
downloads, and private lookup remain available.
Opt in at compile time with `go build -tags api -o shareserver ./cmd/shareserver`.
The following routes exist only in that build:

| Method | Route | Interface |
| --- | --- | --- |
| `GET` | `/api/` | HTML public archive list and concise API contract |
| `POST` | `/api/v0/upload` | Ordered multipart upload of a plain or client-encrypted ZIP |
| `POST` | `/api/v0/list` | Body-only private archive discovery |
| `POST` | `/api/v0/download/{uuid}` | Password-hash-authorized ciphertext response |
| `GET` | `/api/v0/download/{uuid}` | Plain ZIP download; never serves encrypted shares |

See the [API reference](./docs/LLM_WIKI.md#public-route-inventory) for transport, authorization, payload formats, limits, and retry behavior.  

## Development

Development requires the Go toolchain declared in [go.mod](./go.mod), a C toolchain for SQLite/cgo, and Bun for client tests.  
Run these commands from the repository root.  

```sh
go build -o shareserver ./cmd/shareserver
go test ./...
go test -tags api ./...
bun test
```

## Documentation

- [Development and deployment](./docs/DEVELOPMENT.md): security invariants, container and native setup, configuration, HTTPS, proxy trust, and integration tests.
- [Architecture and API reference](./docs/LLM_WIKI.md): module ownership, protocol contracts, persistence, and agent instructions.
- [Release history](./docs/CHANGELOG.md).
