# icx-gnmi

icx-gnmi is a gNMI gateway for Brocade/Ruckus ICX 6xxx switches running FastIron 08.0.30. These switches are configured only through their CLI; the gateway presents their configuration as a YANG-modelled tree and turns changes to that tree into CLI commands over SSH.

The configuration language is described once, as a grammar (`fastiron/`). From that grammar the engine (`conf/`) parses configuration text into a tree, renders a tree back into configuration text, and generates the YANG module (`yang/`). The engine works without a switch, so other tools can use it as a library.

`state/` holds the switch's operational state, read with show commands over a CLI session of its own. Each area (interfaces, LLDP, the MAC table, PoE, hardware, BGP, OSPF, VLANs, spanning tree, neighbours, routes, system, multicast, loop detection) is a module of read-only data of its own: a schema written in Go with the nodes of `conf/`, from which its YANG module under `yang/` is generated, and a `Read` that turns what the switch prints into a tree of it. A poller per area keeps it current and is what the gNMI server serves. A new area is a file in `state/` with its schema and its `Read`, named in `state.Areas`, then `bazel run //:generate`; the server, the gateway and the other areas stay as they are. Its fixtures under `state/testdata` are captures with every name, address and serial replaced.

`KNOWN_ISSUES.md` lists open bugs, accepted limits and cleanup work.

## What not to write

- **No documentation.** What relates to the code, an agent can reconstruct
  from the code. What is meant for people is written by people. Do not add
  doc pages, and do not extend `README.md` unless asked.
- **No specs, plans or task files in the repository.** Keep them outside it,
  or uncommitted.
- **Never commit `.superpowers/`.**
- `KNOWN_ISSUES.md` is the one exception: when you find or defer a problem,
  add a short entry; when you fix one, remove its entry.

## Comments

Keep comments terse. Saying what a file is for, or explaining an algorithm or
a non-obvious constraint, is fine. Restating a function in prose is not:
people can read the code.

- Say what the code is, in the present tense.
- Nothing about how the code came to be: no plans, designs, tasks, review
  rounds, dates, names, or history ("no longer", "used to", "moved from").
- Measured facts about third-party software, with its version, are welcome.

## Before writing code

- **Look in the shared layer first**: `conf/` is the engine and knows no
  command; `fastiron/` is the grammar and holds no engine logic. If two
  commands need the same thing, it goes into `conf/`. Never copy code from a
  sibling.
- **No compatibility code.** Nothing is deployed. Change the grammar, the
  YANG module and wire contracts directly; no shims, upgrade paths or
  fallbacks for older builds.

## Go

- Format with `gofmt`; keep `bazel run //tools/lint` clean.
- Errors: wrap with `%w` and context, return them, handle each once. Log
  with `log/slog` through the logger you were handed, not the global one.
- Pass `context.Context` first; every goroutine has an owner that stops it.
- The YANG module under `yang/` is generated from the grammar. After a
  grammar change run `bazel run //:generate` and commit the generated file.
- Tests are table-driven where cases share a shape. Put shared helpers in a
  test package, not in a copy. No test hooks as mutable package variables.
- Export only what another package uses.
- One name for one fact: constants defined once, never string literals at
  the use site.
- A `main` only parses flags and calls into a package.
- The same situation behaves the same for every command. A deliberate
  difference gets a comment that says why.
- Split a file that passes roughly 2000 lines or mixes concerns.

## Build

Bazel builds and tests the repository (`.bazelversion`, through bazelisk);
it is also a Go module, so `go build ./...` and `go test ./...` work.

- `bazel build //:icx-gnmi` is the gateway, one program for many switches;
  `//:icx-gnmi_linux_amd64` and `//:icx-gnmi_linux_arm64` are it for Linux,
  static and stamped with the commit. The other programs are `//cmd/<name>`
  and `//:<name>_linux_<arch>`.
- The library is the packages outside `internal/`, public `go_library`
  targets: `//apply` with `//reach`, `//session`, `//plan`, `//conf` and
  `//fastiron` is what a tool that configures a switch links, as
  `//examples/recovery` does. Another Bazel module names them
  `@icx_gnmi//apply`.

## Checks before you call it done

- `bazel run //tools/lint` runs golangci-lint. Fix what it reports; a
  `//nolint` needs a reason on the same line.
- `gofmt -l .`, `bazel test //...`. The test of the generated YANG module
  also validates it with `yanglint` when that is installed.
- After a change of Go imports or packages: `bazel run //:gazelle`, and the
  BUILD files it writes are committed with it.
- After a grammar change: `bazel run //:generate`, and the diff of the
  generated file is committed with it.
