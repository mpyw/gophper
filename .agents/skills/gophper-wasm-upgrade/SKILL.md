---
name: gophper-wasm-upgrade
description: Move gophper to a new gophper-wasm release, test gophper against a local gophper-wasm checkout, or implement the host side of an ABI change. Use when go.mod's gophper-wasm version changes, when engineABIVersion or a "gophper" host function changes, or before a gophper-wasm release.
---

# Upgrade gophper-wasm

gophper-wasm's branches do not hold the generated code. Only its release tags carry it.

## Before a release: test against a local checkout

1. Build the checkout: `scripts/fetch.sh && scripts/deps.sh && scripts/build.sh && scripts/translate.sh` in `../gophper-wasm`.
2. Point Go at it with a `go.work` outside the repository, so that it is never committed:

   ```sh
   printf 'go 1.27.1\n\nuse (\n\t%s\n\t%s\n)\n' "$PWD" "$PWD/../gophper-wasm" > /tmp/gophper.work
   GOWORK=/tmp/gophper.work go test ./...
   ```

   The `go` line must not be older than either `go.mod`.

## After a release

```sh
go get github.com/mpyw/gophper-wasm@vX.Y.Z
go mod tidy
go generate ./cmd/gophper   # the license list names the version
```

Then run everything in AGENTS.md's "Before you finish".

| If the release changed | Also |
| --- | --- |
| `ABIVersion` | Set `engineABIVersion` in `engine.go` to it, and implement the host side (below) |
| The extensions | The extension table in `docs/php.md`, and `extension_test.go` |

## The host side of an ABI change

gophper-wasm's ABI.md is the contract. Every host function is a method of `guestImports` in `guest_imports.go`, which calls:

| Area | Package |
| --- | --- |
| Timer | `internal/hostvm` |
| Signals | `internal/hostsig` |
| Sockets, pipes, DNS | `internal/hostnet` |
| Processes | `internal/hostproc` |
| Users, locks, paths | `internal/hostsys` |
| Extensions | `internal/hostfn` for the calls, `extension_*.go` for the messages |

A blocking call returns `EINTR` on an interrupt and `EIO` once the run is over, as ABI.md says. Read the wasm-host skill first.

## Rejected designs

| Idea | Why not |
| --- | --- |
| Generating PHP at `go build` | It would need wasi-sdk, bison, re2c and wasm2go. gophper-wasm's release tags hold the result instead. |
