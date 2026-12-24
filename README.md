# adamap — a code map for AI agents

**Problem.** Syntax search can find a name without telling you which symbol it refers to or what might break if you change it.

**Who it’s for.** Developers and coding agents navigating repositories with a SCIP index.

**When to use it.** Use the compiler-derived index for definitions, references, callers, and impact, without keeping a language server running or asking a model to infer code relationships.

**v0.1.0 is the first source release.** It includes SCIP indexing, code queries, ranked maps,
budgeted Go excerpts, and an MCP server. The comparative benchmark is still open; see
[PLAN.md](PLAN.md) and the [changelog](CHANGELOG.md).

What adamap is for: coding agents need exact code navigation, and today that means keeping a
language server running per language, or parsing the code approximately. adamap instead reads the
index a compiler-grade tool already produces (SCIP, from rust-analyzer or scip-go, or any SCIP
index given with `--scip`; scip-typescript will come later), keeps it per commit under `.adamap/`,
and answers the questions agents ask most, as a CLI and as an MCP server:

- `adamap map --tokens 2000` — the files and symbols that matter most, small enough to open a task with
- `adamap outline <file>` — what a file defines
- `adamap find <name>`, `adamap refs <symbol>`, `adamap callers <symbol>`, `adamap impact <symbol|file>`

For a host with an authorized snapshot, `adamap pack` selects exact Go excerpts from JSON on stdin.

One Go binary. No C compiler, no language server process, no model calls, no telemetry.

## Why another one

Tools in this space either keep a language server running per language, parse the code
approximately, or publish only their own numbers. adamap takes the compiler's own index, built
once per commit, and will ship its benchmark: `bench/RESULTS.md` is to hold tokens, time and
correctness against no tool, the host's built-in LSP, Serena and CodeGraph, reproducible from this
repository. Until those numbers exist, this README makes no claim.

The [benchmark framework](bench/README.md) and an [offline selection baseline](bench/fixtures/pack/baseline.md)
are available. The comparison against other navigation tools is not complete.

## How it works

1. `adamap index` runs the indexer that fits the repository (or reads a given `index.scip`) and
   writes the store for the current commit.
2. The queries and the map read the store; nothing is parsed at question time.
3. `adamap mcp` serves the same queries as MCP tools; `adamap install` prints the host's
   entry, or writes it for Claude Code with `--claude` (Claude Code, Codex, any MCP host).

## Install

```bash
go install github.com/cristiangirlea/adanext-map/cmd/adamap@v0.1.0
adamap version
```

This needs Go 1.26.4 or later, as specified in [go.mod](go.mod). The version command should print
`adamap 0.1.0`. Install the binary before you run `adamap install`: the MCP host entry uses its
absolute path ([docs/mcp.md](docs/mcp.md)). To build newer code from a checkout, see
[CONTRIBUTING.md](CONTRIBUTING.md#build-from-source).

`adamap index` runs the indexer that fits the repository root, found on `PATH`
([docs/index.md](docs/index.md)):

| Root file | Indexer on `PATH` | Install it with |
|---|---|---|
| `Cargo.toml` | `rust-analyzer` | `rustup component add rust-analyzer` |
| `go.mod` | `scip-go` | `go install github.com/scip-code/scip-go/cmd/scip-go@latest` |

From a trusted repository, run `adamap index` and then `adamap map --tokens 2000`. For another
language, pass an existing SCIP index with `adamap index --scip path/to/index.scip`. An automatic
indexer can execute project build scripts; only run it for projects you trust.

## Use it from an agent

`adamap mcp` serves the map and the queries as MCP tools over stdio: `map`, `outline`,
`find_symbol`, `refs`, `callers`, `impact` and `status`. `adamap install --claude` writes the entry
into the project's `.mcp.json` for Claude Code (and hrn's `--mcp`), and `adamap install --codex`
prints the block for Codex's `config.toml`. [docs/mcp.md](docs/mcp.md) describes the tools and the
setup.

## The family

adamap supplies code evidence. [Harness (hrn)](https://github.com/cristiangirlea/harness) runs and
records agent work; it can load adamap with `--mcp`. [Ada](https://github.com/cristiangirlea/adanext-ada)
handles conversations and cited project briefs.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md), [AGENTS.md](AGENTS.md) and [SECURITY.md](SECURITY.md).
MIT licence.
