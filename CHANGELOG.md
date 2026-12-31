# Changelog

All notable changes to this project are documented in this file. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Changed

- Task-focused maps with multiple matching words divide each word's weight among matching files and reward exact paths or symbol names; Windows-style separators are recognised in path matching (#118).
- Files whose names Windows cannot hold or silently changes (`<>"|?*`, or a trailing dot or space) are
  skipped on every system, with the usual note. A store written by 0.1.0 with such a name no longer
  loads; the error says to rebuild it with `adamap index` (#121).

### Fixed

- On Windows, one document path such as `1:/a.go` no longer stops the whole import; the document is
  skipped, as on Linux and macOS (#122).

## [0.1.0] - 2026-12-25

### Added

- Build a per-commit code index from SCIP, using a local Rust or Go indexer or a supplied file.
- Inspect definitions, references, callers and impact, or request a ranked repository map.
- Use the queries from the CLI or over stdio MCP. Print host configuration for Claude Code or Codex.
- [`adamap pack`](docs/pack.md) selects Go excerpts from a supplied snapshot within
  byte and token budgets and returns their source ranges and digests (#107).

### Fixed

- An interrupted Git call is reported as interrupted instead of as an ordinary command failure (#111).
- On Windows, a Git call that times out or is interrupted also ends the processes Git started. Where
  Windows does not allow that, the error says that they may still run (#115).

[Unreleased]: https://github.com/cristiangirlea/adanext-map/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/cristiangirlea/adanext-map/releases/tag/v0.1.0
