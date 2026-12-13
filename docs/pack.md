# Selecting Go source with adamap pack

`adamap pack` reads one host-supplied snapshot on standard input and writes a single
JSON line. It calls [the selector](../internal/pack/pack.go) in memory. It never opens
source paths, scans a worktree, reads or updates a store, or starts an indexer.

## Round trip

Build `go build -o adamap ./cmd/adamap` and run this Python 3 example from the
same directory. The synthetic index has one document and one definition.

```python
import base64, hashlib, json, subprocess

def digest(data):
    return hashlib.sha256(data).hexdigest()

source = "package p\nfunc Read() int { return 7 }\n"
index = json.dumps({
    "tool": {"name": "fixture"},
    "documents": [{"path": "p.go"}],
    "symbols": [{"id": "p/Read().", "kind": "Function", "display_name": "Read",
                 "definition": {"path": "p.go", "range": {}}}],
}).encode()
request = {
    "version": 1, "task": "Read", "bytes": 512, "tokens": 128,
    "revision": digest(b"p.go\x00" + source.encode() + b"\x00"),
    "sources": {"p.go": source},
    "index_sha256": digest(index),
    "index": base64.b64encode(index).decode("ascii"),
}
reply = json.loads(subprocess.check_output(
    ["./adamap", "pack"], input=json.dumps(request).encode(), timeout=10))
assert reply["status"] == "complete"
assert reply["rendered"] == "p.go:2\nfunc Read() int { return 7 }"
assert reply["digest"] == digest(reply["rendered"].encode())
assert reply["items"][0]["source_digest"] == digest(source.encode())
```

## Wire format, version 1

The trusted host chooses the executable, project, index, allowed paths and budgets.
It supplies expected digests from the **same authorized snapshot** and rechecks access
and freshness before using a result. Only the task text comes from the requester.
The example computes both digests from a fixed fixture. Computing them from unchecked
live inputs cannot establish their origin or detect a stale index.

Pass no arguments after `pack`. Send one UTF-8 JSON object and close stdin. All fields
are required. The request fits in 8 MiB including whitespace. The request and decoded
index each allow 65,536 JSON values including arrays and objects, nested at most ten
levels below the root. Use exact field names. Nulls, duplicate keys, unknown fields
and malformed Unicode are rejected.

| Request field | Value |
|---|---|
| `version` | Integer 1. |
| `task` | Nonblank text up to 4096 UTF-8 bytes, without NUL. |
| `bytes`, `tokens` | Positive integers up to 65,536 rendered bytes and 16,384 estimated tokens. Both limits apply. |
| `sources` | Object with 1 to 512 permitted paths as keys and exact UTF-8 file contents as strings, up to 2 MiB of file contents total. |
| `revision` | Expected SHA-256 of the supplied sources, as described below. |
| `index` | Standard padded base64 without line breaks, encoding up to 2 MiB of **uncompressed** format 1 store JSON, the [index model](../internal/model/model.go). |
| `index_sha256` | SHA-256 of those exact decoded index bytes including any final newline. |

All SHA-256 values are lowercase hexadecimal. Use a valid index with 1 to 512 distinct
documents and unique symbol IDs per scope. Definitions must name indexed documents.
A document may have no supplied source. The selector can report missing evidence for
it. A digest mismatch produces `stale` with no excerpts. Check the index identity before
interpreting the index. The command cannot prove that a well-formed index is correct.

A successful process (exit 0) echoes the requested `version`, `revision`, and
`index_sha256`, even for a stale snapshot. Inspect `status` and `reason` before using
`rendered`. The `digest` covers the UTF-8 bytes of that string. The `items` array
contains one object per excerpt with `id`, `path`, `reason`, `body`, `source_digest`,
`first`, `last`, `from`, `to`, `start` and `end`. See the ranges and outcomes below.

Allow at most 1 MiB for stdout, including escaping, metadata and the final LF.
A reply exceeding the limit is refused in full. Exit 2 indicates a usage, input or
index error. Exit 1 indicates an oversized reply or output failure. Discard stdout
on any failure. Diagnostics omit the supplied data. The host enforces timeout and
cancellation and treats all returned content as untrusted reference material.

## Source identity

The revision uses the [offline fixture](../bench/internal/selection/fixture_test.go)
convention. In sorted path order, hash each path, a NUL byte, the exact file bytes and a
NUL byte together in one SHA-256 stream. Use lowercase hexadecimal. All files count,
including those the result omits. A changed snapshot, unsafe or noncanonical path,
or embedded NUL yields `stale` with no source. Malformed wire Unicode is rejected
before selection with exit 2.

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
