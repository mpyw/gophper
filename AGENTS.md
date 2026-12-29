# gophper

The Go host that runs PHP from gophper-wasm, which is PHP translated to Go. See `docs/engine.md` for the packages.

## Rules

- PHP lives in github.com/mpyw/gophper-wasm, as the Go packages `php` and `php/base`. Its ABI.md is the contract with `engine.go` and `internal/host*`.
- `engineABIVersion` in `engine.go` must equal `phpwasm.ABIVersion`.
- gophper-wasm's branches do not hold the generated code. Test against a local checkout only after building it (`gophper-wasm-upgrade` skill).
- After `go.mod` changes, run `go generate ./cmd/gophper`. It collects the licenses of the linked modules for `gophper licenses`, and a test fails without it.
- Check every error, or drop it with `_ =` and a comment saying why. errcheck runs with none of its default exclusions, in tests too. A diagnostic log goes through one helper per package (`writePoolLog`, `logf`) that drops write errors in one place.
- Library users get a sandbox: host paths, processes, the network and the rest stay off in `Options` unless set. The CLI and `server` turn them on.

## Skills

Read the matching one in `.agents/skills/` before you start. Each lists the designs already rejected in its area, and why.

| Skill | When |
| --- | --- |
| `gophper-wasm-upgrade` | A new gophper-wasm release, a local checkout, or the host side of an ABI change |
| `dependency-upgrade` | Go modules, the Go toolchain, or tools in `mise.toml` |
| `wasm-host` | The Engine, instances, interrupts, signals, host access, `internal/hostfs` |
| `server` | `serve` and `fcgi`: routing, workers, opcache, php.ini, options |
| `performance` | Measuring, or changing README's numbers |
| `declscope-authoring` | Adding, naming or moving any declaration |
| `declscope-adoption` | Changing declscope's configuration |

## Documentation

README.md is the front page. `docs/*.md` has one page for each topic, and the README's "Documentation" links every page. The menu of the site comes from that section.

- `docs/extensions_test.go` runs all code of the pages about extensions. A block that is not in it fails `TestGuideExtensions`. Change the test first, then copy the code and its output to the page.
- `mise docs-build` builds and checks the site. `mise docs-serve` shows it.
- The site has a folder for each minor version. `pages.yml` builds a branch such as `v0.2.x` into `0.2`, and `main` into the version after the newest such branch. `latest` is the newest version that has a tag.
- Cut the branch of a released minor version, such as `v0.3.x`, from `main` right before the first change for the next one. Without it, `main` overwrites the pages of the released version.

## Before you finish

```sh
go vet ./... && go test ./...
mise exec -- golangci-lint run ./...
mise exec -- declscope shrink ./...
mise exec -- declscope ./...
```

declscope runs with `.declscope.yaml` (`qualify: ondemand`, `exported: true`).

## Rejected designs

| Idea | Why not |
| --- | --- |
| Write the interpreter from scratch in Go | The standard library is far larger than the language core. |
| PHP as a wasm binary on wazero | It took 0.18 s to start even from a warm cache, and 12 s from an empty one. `testdata/bench.php` took twice as long, and 4 workers over ten times the memory. |
| Extensions loaded at run time | The translation is of the whole program. Each extension is built in instead. |
