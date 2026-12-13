# Selecting Go source in memory

[`pack.Select`](../internal/pack/pack.go) returns exact Go source excerpts for a task.
It is an internal function. No command, server or file reader exposes it.

## What the caller provides

Supply a trusted index, its expected source revision, a map of permitted relative paths
to file contents, and a request with the task and both byte and estimated token limits.
The caller binds the index to the expected revision and keeps the inputs immutable
during selection. This code cannot authenticate an index or establish worktree freshness.

The revision uses the [offline fixture](../bench/internal/selection/fixture_test.go)
convention. In sorted path order, hash each path, a NUL byte, the exact file bytes and a
NUL byte together in one SHA-256 stream. Use lowercase hexadecimal. All files count,
including those the result omits. A changed snapshot, unsafe or noncanonical path,
invalid UTF-8 or embedded NUL yields `stale` with no source.

## What qualifies

The selector recognizes Go function and method descriptors such as `pkg/Read().` and
`pkg/Buffer#Read().`. A task can name a function, a receiver-qualified method or a
package-qualified name. Matching ignores case, accepts simple `-ed` and `-ing`
inflections and favors explicit qualifiers. Map ranking orders equally plausible
alternatives and related signatures. A high rank alone never qualifies a symbol.
This lexical heuristic can miss synonyms or confuse ordinary words with identifiers.

The Go parser supplies physical byte ranges, including on CRLF input or with a
`//line` directive. A declaration must match the name and receiver unambiguously.
Nonzero definition and reference ranges must describe the identifier in zero-based
UTF-8 byte columns. A zero range means missing. For a reference without a range the
identifier must be unique in the file and inside the referencing function body.
The selector neither trusts a stored signature as source nor infers a body from a
neighboring declaration.

Argument, parameter and signature questions request just the signature, from the
receiver or function name through the result type. Other questions request the
declaration from `func` through the closing brace. A task mentioning `test` for a
non-test target also requests the one test that references it. When that test fits,
directly referenced functions can contribute signatures. This follows one reference
step and makes no claim that a reference is a call.

## Reading the result

Each excerpt starts with a `path:first-line` label on its own line. The budget counts
all rendered UTF-8 bytes including labels and separating newlines. The token estimate
is bytes divided by four, rounded up. Metadata is outside the rendered block.
`Digest` hashes the entire block with SHA-256. Each item records its symbol ID, path,
selection reason, body flag, SHA-256 of the entire file, and inclusive one-based lines.
Its half-open byte ranges `From:To` in the file and `Start:End` in the block identify
the same bytes. Source remains untrusted text.

| Status | Meaning |
|---|---|
| `complete` | Requested detail fits. Neighboring signatures are optional. |
| `partial` | Required evidence is missing or too large. Check the reason. A whole signature may fit in place of a body. |
| `ambiguous` | Equal matches. Only whole signatures can appear. A reason flags omitted alternatives. |
| `no match` | No qualifying function or method. |
| `budget exhausted` | Even the target signature and label exceed a limit. |
| `stale` | The supplied source did not verify. |

See the [seven offline cases](../bench/README.md#offline-selection-baseline) for the
replay command, measured coverage and limitations.
