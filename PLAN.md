# adamap plan

The work queue and the decisions log. An agent session reads this file, takes the first unchecked
slice whose prerequisites are done, delivers it as one pull request under AGENTS.md's rules, and
updates this file in that pull request. Tracking issue: #7.

## Slices

- [x] 1. scaffold: AI setup, CI, README, PLAN and licence (#1)
  Done: PR #9, 2026-10-13.
- [x] 2. scip: read an index and store it per commit (#2)
  Done: PR #23, 2026-10-13.
- [x] 3. query: outline, find, refs, callers and impact (#3)
  Done: PR #31, 2026-10-13.
- [x] 4. map: a ranked repo map within a token budget (#4)
  Done: PR #32, 2026-10-13.
- [x] 5. mcp: serve the queries to agents (#5)
  Done: PR #33, 2026-10-13.
- [ ] 6. bench: measure against no tool, LSP, Serena and CodeGraph (#6)
- [x] Separate offline baseline for ranked map selection (#102)
  Done: PR #103, 2026-12-12.
- [x] Select bounded Go declarations from supplied source in memory (#104)
  Done: PR #105, 2026-12-13.
- [x] Expose the offline selector as a bounded host command (#106)
  Done: PR #107, 2026-12-13.

- [x] Weight distinctive task references above common map query terms (#118)
  Done: PR #119, 2026-12-27.

Later, each as its own issue when its turn comes: scip-typescript; re-indexing on commit (a git
hook or `adamap watch`); hrn passing the server to every backend (an issue in the harness
repository); a fail-closed push guard (#8).

## Decisions

- 2026-10-13: public from the first commit. Go, for one static binary that reads SCIP natively and
  builds in seconds. The name scheme `adanext-<what it is>` for this family of tools; the binary is
  `adamap`.
- 2026-10-13: CI on GitHub's standard hosted runners (Linux and Windows), free for a public
  repository, never the owner's lab: outside contributions stay off their machines, as in harness.
- 2026-10-13: dependencies are the SCIP Go bindings and the official MCP Go SDK, otherwise the
  standard library. Indexers are external programs.
- 2026-10-13: the store is keyed by commit, so a question can be asked of a specific commit and
  two commits compared.
- 2026-10-13: no claim before the benchmark: the README quotes `bench/RESULTS.md`, nothing else.
- 2026-10-13 (slice 2): the SCIP bindings are `github.com/scip-code/scip/bindings/go/scip` v0.10.0,
  where the project moved from sourcegraph/scip; they bring `google.golang.org/protobuf` and
  `github.com/sourcegraph/beaut`. The model is its own package, `internal/model`, so the store does
  not depend on SCIP's types. The store is gzip-compressed JSON from the standard library, format 1.
- 2026-10-13 (slice 2): `--commit` takes only a full hash, since it names a directory; with it, git
  is not asked and the store is not marked dirty. `adamap index` refuses to run an indexer over an
  `index.scip` already in the repository rather than overwrite and delete it (replaced in issue #12:
  the indexer now writes into a temporary directory outside the repository, so there is nothing to
  refuse and a run stopped by a signal leaves nothing behind in the repository). The converter reads
  the typed ranges SCIP added as well as the packed ones, merges a document listed twice, takes a
  symbol's first definition occurrence as its definition, and counts a forward definition as a
  reference.
- 2026-10-13 (slice 2): a backslash in a document path is always a separator: SCIP specifies `/`
  and indexers on Windows (scip-go 0.2.7) write `\`. The converter turns it into `/` and cleans the
  path (`a/./b.go` and `a//b.go` become `a/b.go`) before checking it, and stores the slash form.
- 2026-10-13 (slice 2): a document whose path leaves the project (absolute, drive-letter, UNC, or
  `..` escaping, after normalising) is skipped with its occurrences and symbols instead of failing
  the index: scip-go on Windows also indexes the test main Go generates in its build cache, outside
  the repository. `adamap index` says how many on stderr and still writes the store. An empty path,
  and in a kept document a malformed range or a symbol without a symbol, stay fatal; a path that
  cleans to the project root (`pkg/..`) is skipped too. `store.Load` still refuses such a
  path, since a store adamap wrote never holds one.
- 2026-10-13 (slice 3): a symbol is addressed by its SCIP symbol string, or by a display name that fits
  exactly one symbol (equal, else equal ignoring case; a prefix or fragment is `find`'s job), and an
  ambiguous name is refused with the candidates listed. Local symbols (`local N`) cannot be addressed,
  since the same ID is another symbol in each document, so no query lists them. A symbol only named by
  occurrences gets its name from its symbol string. `callers` places a reference in the innermost definition
  whose enclosing range (on the definition occurrence, not on the reference) contains it; without one, the
  span to the next global definition, clipped to the scope around it (docs/queries.md). `impact` lists each
  symbol once at its shallowest depth, never the target, default depth 3, and does not cap the list.
  Answers are one JSON object per line with `commit` first; lines are one-based; the standard library only.
- 2026-10-13 (slice 4): the map's edge from file A to file B adds, per symbol of B that A uses, the
  square root of that symbol's reference count, so the damping works per symbol as its reason
  asks. Dangling files spread their rank uniformly even when `--for` personalises the jump, as the
  slice asked; the jump is then 15% of the rank, so a matched file rises without always leading.
  The budget is filled by symbol score across files (Aider's way), not file by file, and the chosen
  symbols are printed under their files in rank order: walking files strictly in order lets one
  large file take the whole budget. Filling stops at the first symbol that does not fit. Local
  symbols, namespaces and parameters are not shown and add no edges. `internal/rank` is the map's
  own package and does not use `internal/query`.
- 2026-10-13 (slice 5): the MCP Go SDK is `github.com/modelcontextprotocol/go-sdk` v1.8.0; it brings
  `google/jsonschema-go`, `segmentio/encoding` and `segmentio/asm`, `yosida95/uritemplate`,
  `golang.org/x/oauth2`, `x/time`, `x/sync` and `x/sys`. `internal/mcpserver` takes the CLI's path rule and git as two functions in
  its `Config`, so it neither copies nor moves the helpers in `cmd/adamap`. The tool for `find` is
  named `find_symbol`, as the slice asked. A tool answers with the CLI's text, its stderr remarks as
  a last line in parentheses, and the CLI's JSON as structured content; the map's JSON type is
  declared again in `mcpserver`, since `cmd/adamap`'s cannot be imported. The lists of refs, callers
  and impact are not capped, as on the command line. The store is loaded at start and loaded again
  when `.adamap/latest`'s modification time or size changes (checked at each call); `--commit` pins
  it. `status` answers without a store, since saying there is none is its job; the other tools give
  a tool error. `status` does not call a store indexed from a dirty tree at HEAD stale while the
  tree is still dirty, since indexing again could not clear that; it says it cannot tell. Every line of a text result or error passes through `query.Safe` after the
  per-field escaping. All tools are marked read-only, which hrn approves by itself. `adamap
  install --claude` writes `"type": "stdio"`, `command` and `args` into the `adamap` entry of
  `.mcp.json` and keeps the entry's other fields and every other key in order; of a key written
  twice it reads the last, as JSON readers do. It refuses a link and a file it cannot parse. `--codex` only prints: `~/.codex/config.toml` is outside the
  repository.
- 2026-10-13: item-count limits for an index (issue #17), checked while the store is decoded and
  after a SCIP index is read and converted: 2,000,000 documents, 20,000,000 symbols (global and
  local), 50,000,000 occurrences and 20,000,000 relationships. Bytes do not bound memory, since a
  few bytes (`{},`) become a whole struct. The defaults sit far above the measured Rust workspace
  (2,000 files, about 2.4 million occurrences) so no real repository meets them, and stay low
  enough that a planted store or index is refused before it exhausts memory.
  Skipped JSON values have a nesting depth limit of 10,000.
- 2026-10-13 (#8): the push guard is a PreToolUse hook on Bash and PowerShell,
  `.claude/hooks/push-guard.sh`, in POSIX sh with git, sed and tr only. settings.json's deny rules
  stay as a first layer. It asks git where a push without a destination goes (`@{push}`,
  `push.default`, `remote.*.push`), refuses what it cannot see (a variable, a command substitution,
  xargs, an encoded PowerShell command), and fails closed only for input that mentions a push, a
  tag, a release, a merge or the API, so a fault in the hook never blocks other commands. Scripts
  run by name (`sh x.sh`, `-File x.ps1`) are not read.
- 2026-10-13 (slice 6, the framework only): the benchmark lives under `bench/`: the command
  `bench/cmd/adamap-bench` and its packages in `bench/internal/` (manifest, record, reduce, runner),
  standard library only. The manifest is strict JSON; run IDs are derived from the cell
  (`<task>.<condition>.<backend>.r<n>`) and IDs are unique across conditions, tasks and backends, so
  a swapped record names no planned run. The conditions are counterbalanced by a seeded Latin
  square over blocks of one task, repeat and backend. Records carry no success flag: the reducer
  recomputes it from check outputs whose hashes it verifies. Usage keeps each provider's semantics
  (Anthropic input without the cache; Codex and Gemini input with it), and missing usage stays
  missing. A real run needs `--i-have-approval-for-N-runs` equal to the plan's run count and no
  provider key variable set; the fake backend runs only in a synthetic manifest, whose outputs say
  SYNTHETIC and never go to `RESULTS.md`. The adoption rule's latency bound is `max_latency_ratio`
  in the manifest (1.25 in the example, to confirm before any run). The example manifest leaves
  every identity `UNPINNED` and its 16 tasks `candidate`, so it cannot run until the owner pins and
  approves them. Slice 6 stays open for the authorized pilot. Issue #6's text was read from its
  public page, since `gh` had no valid credentials in this session; the candidate tasks were taken
  from merge commits in git history, for the same reason.
- #6 follow-up: the Windows wiring smoke is not the comparative pilot. Before enabling
  real cells, require Claude's exact manifest CLI version at startup and at each cell boundary.
  The check does not attest to the executable throughout a cell or the provider's model internals.
- 2026-10-13 (#24, query follow-ups): `impact` reports `unattributed` as `callers` does: the references,
  to the target or to a symbol whose callers the walk looked up, that lie in no definition (a walk
  that reaches one now prints a note on stderr). `--json` writes DEL and the C1 controls as unicode
  escapes; the MCP structured content stays the SDK's encoding. A fallback scope starts where an
  enclosing range ends on its name's line, not inside that range. `scopeAt` searches a chain of
  scopes with strictly growing ends (skip pointers) instead of walking every nesting level.
  `impact` given an absolute path outside the repository that is no symbol either answers with the
  path error. `Safe` relies on `strconv.IsPrint` alone, which already refuses format characters.
- 2026-10-13 (#10): `store.json.gz` is written as it is encoded, one document and one symbol at a
  time (`internal/store/encode.go`), with encoding/json's field order and omitempty rules, so the
  bytes are what `json.Encoder` gives for the whole index with `SetEscapeHTML(false)`. The format
  is unchanged: `<`, `>` and `&` are no longer escaped, which any JSON reader decodes the same.
  Issue #10's text was taken from the task brief, as `gh` had no valid credentials in this session.
- 2026-10-13 (#67, the pilot's preparation): a run that meets the plan's usage limit, or a
  rate-limit or overload error the CLI stopped retrying, stops the execution with no record and
  no retry. It leaves `<run id>.limited` instead of the `.started` marker, so resume runs it again.
  Claude Code documents only the `api_retry` event's error categories, not a usage-limit shape in
  stream-json. So the limit is read conservatively: from error results, from those categories
  until a later turn gets through, from a failed attempt's stderr, and from a successful answer
  only when the whole answer is the CLI's usage-limit message. A 429 or 529 counts only as an
  error's status, and an interruption stays an interruption. `pilot-1.json` and
  `pilot-1.tasks.json` are the pilot: the 16 candidates approved by the owner, identities pinned as
  installed here, 240 runs. The example's `codegraph index .` fails on a fresh tree, so CodeGraph
  is prepared with `init -y` and served with `serve --mcp`. It is started as `cmd /c codegraph`,
  relying on npm's global folder being on PATH in a normal Windows terminal, so no machine path is
  committed to this public repository. A timed-out attempt is never a limit, and a retried limit
  explains an error result only when the result text is empty, so a genuine failure is not
  re-rolled; each record counts its restarts after a limit (`limit_restarts`), and the report
  totals them per condition. The LSP condition gets gopls
  from Anthropic's `gopls-lsp` plugin, enabled through each condition's `enabledPlugins` setting.
  The owner installs that plugin and adamap at the pinned commit before the wiring smoke.
  `max_latency_ratio` stays 1.25.
- 2026-10-13 (#70, the plan's meter): Claude Code 2.1.284 writes its hooks' `system` events and a
  `rate_limit_event` before its init event, so the init watch lets `system` events of any subtype
  and `rate_limit_event` through before the init; anything else before it is still refused, and
  only apiKeySource `"none"` goes on. The `rate_limit_event` is read as the plan's meter: overage
  in use (`isUsingOverage`, or any other true or in-use field named for overage) kills the CLI and
  stops the execution with the `.started` marker kept, since that run may have spent; a
  `"rejected"` status is the plan's limit and takes the `.limited` path. `execution.plan_reserve`
  (0.8 when absent, set explicitly in `pilot-1.json`) stops the execution before a run when any
  window is at or above it and resets later; the meter starts from the records already written,
  so a resume before the reset starts nothing, and each record keeps its last reading per window
  as `plan_meter`. A reading without `resetsAt` stops nothing, since it cannot be waited out.
  Issue #70's text was taken from the task brief, as `gh` had no valid credentials in this session.
- 2026-11-05 (#73): the push guard and its tests are adanext-exec's merged files, unchanged; the
  comparison found no map-only behaviour to keep. `macos-latest` joins the public, hosted CI matrix
  so macOS's `sh` (bash 3.2) runs the hook tests. Escapes the hook cannot decode faithfully are
  refused in the command and the cwd. adanext-exec #23, #24 and #25 stay open and apply here too.
- 2026-11-05 (#43): the indexer's temporary output directory is made absolute before the indexer
  runs in the repository, with tests for a relative temporary directory and for cleanup when the
  indexer panics. A hard kill can still leave `adamap-index-*` directories (docs/index.md); removing
  stale ones at start would be new behaviour and is not done.
- 2026-11-05 (#38): colons stay refused on every OS, to avoid Windows alternate data streams and
  keep stores portable; this drops some names legal on Linux and macOS (Go modules already forbid
  them), and the skipped-document count and sampled paths show it. No runtime or store change. A
  validation change and the fixtures it invalidates go in one commit; the merged device-names
  history is not rewritten.
- 2026-11-05 (#44, follow-ups from #30): members are hidden from the map's output and symbol
  budget but retain their reference edges. Test files carry a 0.25 factor after PageRank, chosen
  from the harness run. Recognise `__tests__/`, `test_*.py`, `*_test.py` and `.test.mjs` alongside
  the existing layouts; these extra test layouts were added ahead of a repository needing them.
  `testdata/` alone is not a test layout. Keep kind-only filtering: `Property` hides a
  function-valued class property too; do not infer callability from signatures.
  Hide `Getter`: reading a property is a member operation covered by its enclosing type.
  Hide `Setter`: writing a property is a member operation covered by its enclosing type.
  Hide `Accessor`: property access is a member operation covered by its enclosing type.
  Keep `Attribute` visible: SCIP uses it for a C++ attribute, not a class member.
- 2026-11-05 (#56): create the new `.gitignore` at 0644 (the decision of 2026-10-13) directly,
  temporary file and exclusive-create fallback alike, instead of chmod after CreateTemp, so the
  umask applies and filesystems without permission bits can write stores; store files stay
  0600. Quote only unexpected JSON
  string tokens and display delimiters as characters. Cache Windows file identity immediately
  after Lstat, and open Unix store files nonblocking so a swapped-in FIFO cannot block the
  descriptor's regular-file check. Use plain os.Open on other non-Windows systems, which cannot
  rely on Unix flags. Always check the opened descriptor is regular before trusting its identity.
  Test delimiter and string diagnostics, same-path replacement, and bounded Unix FIFO refusal.
  Share `query.SafeLines` and correct the install test comment as part of this item.
- 2026-11-05 (#62): git commands have a two-minute timeout, allowing status in large repositories;
  the test override remains. Caller repository-selection and config-injection environment variables
  are removed alongside pathspec settings so git reads the requested repository. Unix git calls
  use a separate process group killed on timeout or an interrupt/SIGTERM signal; other systems
  use plain process cancellation, and Windows terminates only the directly started process. Dirty status
  stops at its first NUL-terminated record. MCP structured JSON uses the CLI's DEL/C1 escaping.
  Encoder buffers above 64 KiB are released after each value; allocation measurement runs in an
  isolated test subprocess so parallel package tests cannot change its process-wide counters.
- #62 follow-up: interrupted Git commands return a cancellation, never an ordinary exit code.
  On Windows the directly started process may be a launcher, so returned cancellation does not
  guarantee its descendants have exited (closed by the 2026-12-24 entry).
- 2026-11-05 (#29): documents outside the project or at its root are skipped before their
  discarded contents are validated. A kept document whose name `CheckPath` refuses as a known
  unsafe name (`ErrUnsafeName`: a Windows device name, a colon or a control character) is still
  skipped with a note, as before; any other `CheckPath` refusal is fatal. A drive path needs an
  ASCII letter, a colon and a separator, so a relative `x:y.go` is an unsafe name, not outside.
  Two spellings of one normalized path are refused instead of merged; exact duplicates still
  merge. References from kept documents to symbols defined in skipped ones are kept. Each quoted
  path in the skip note is cut to 200 bytes, and one skip says `document`. The store format is
  unchanged.
- 2026-11-05: SCIP decoding converts each document before reading the next and decodes external
  symbols after all documents to preserve merge precedence. Peak memory includes the serialized
  file, the largest decoded document and the model; no fixed reduction is claimed. Visitor limit
  and conversion refusals keep their messages; only protobuf parse failures say "not a SCIP index".
  Wire-order, overlong tag and length encodings, unknown wire types on known fields, and a failed
  CLI decode leaving the commit store absent and latest unchanged are covered by fixture tests.
- 2026-11-05 (#50): detect replacement of latest by file identity without changing the store format;
  retry both Windows sharing violations and access denied within the existing bounded retry. Add
  U+200E, U+200F, U+061C and U+2060 to the hidden-character check. Refresh commands keep targeting
  PowerShell on Windows (Git Bash preserves ordinary single-quoted paths); cmd.exe remains outside
  the documented shell support.
  Assert 200 successful readLatest calls while a
  goroutine replaces latest, counting underlying read errors without failing on rename contention.
  The verbose run on this Windows machine recorded 200 successful reads, 7
  ERROR_SHARING_VIOLATION errors and 0 ERROR_ACCESS_DENIED errors, with 32 successful renames
  and 15 failed rename attempts. Replacements pause one millisecond so retries can observe a
  completed rename rather than an uninterrupted stream of replacements. These counts describe one run, not a guarantee about every
  Windows environment. Add a per-store latest-reader seam beside the existing pause seam to
  verify recovery after two ERROR_ACCESS_DENIED errors and the five-attempt limit for persistent
  denial. No pending-deletion cause is established by the run; docs and code comments avoid
  claiming one. When either latest file identity is unreadable, compare modification time, size
  and header time alone to avoid reloading an unchanged store on every call; test both missing
  identities and each missing side, including changes to each metadata field.
- 2026-11-05 (#48): correct the earlier item-count decision: larger real repositories can exceed
  the defaults, and the defaults are not a safe RAM budget. Retain the count defaults and document
  their cost rather than reduce supported repository sizes: 6.08 GB of struct elements on 64-bit Go
  at all limits, roughly 10 GB with slice growth before other allocations, not a memory ceiling.
  `docs/index.md` describes whole-value decoder buffering and how to handle a real repository
  hitting a count limit without CLI overrides. A model test pins the four documented struct sizes
  on 64-bit builds so layout changes require revisiting the estimate. The store format and runtime
  behavior are unchanged.
- 2026-11-05 (#68): resolve CodeGraph on PATH outside the workspace at run time and refuse a
  resolved executable inside it; resolve the Windows shell with the same checks and pass both
  absolute paths for probe, index and MCP. Keep the limit note until the restart records its
  result, and read its last exact count line after CLI text. Assert the report's whole restart row.
  The wiring smoke checks
  every init event for only its condition's MCP server and LSP only in the lsp condition, including
  servers from user plugins. Both task files record harness as public, verified by the owner
  with gh (public since 2026-10-12). No pilot or model call was run.
- 2026-11-06 (#85): reading `latest` retries when the file is replaced between its check and its
  open (`store.ErrReplaced`), as it retries sharing violations and access denied, on every OS:
  a rename landing in that window is transient, and the bounded retry still ends in the error.
- 2026-11-05 (#71): the plan-meter watch is a backstop that may stop after a request has started.
  Skip whitespace-only lines; refuse other undecodable lines before init and non-object meter
  info; check a final line without a newline too. Strict truthy/unknown-value checks apply only
  to overage use flags (keys containing using or inuse, case-insensitive); overageStatus is
  allowed only as allowed, allowed_warning or rejected; any other value or type is refused. Ignore ResetsAt
  metadata, including null. Resets more than eight days ahead are unknown and stop nothing. Keep each
  window's newest timestamped reading across attempts and runs, including resumed records;
  timestamp arrivals when the event has none and fall back to the run start for older records.
- 2026-11-05 (#54): close the push guard's remaining parsing gaps without new dependencies:
  distinguish legacy arithmetic shifts from heredocs, retain unquoted let heredoc syntax, and
  refuse nested legacy arithmetic brackets; scan executable shell/ssh heredocs using the full line,
  support ANSI-C apostrophes/backslashes and allow literal PowerShell here-strings only for known
  data consumers or assignments without code execution; read cmd hashes/caret escapes,
  restore subshell directories, normalize GraphQL endpoint spellings and refuse mutations and
  hidden queries, and allow read-only tag listings and release list/view. Unsupported escapes and dynamic or remote state fail closed;
  regression cases cover refused and allowed forms. Refuse continued heredoc consumer lines,
  scan source/dot heredocs, strip GraphQL query/fragment suffixes and trailing slashes, require
  visible git/gh subcommands under xargs, and refuse variable executors with -c or stdin from a
  pipe/heredoc. Pin PowerShell message/body here-string refusals and document file arguments.
  Require known literal xargs subcommands without replacement words; refuse variable command
  option clusters and parameter operators, continued `|&` heredocs, and executable shell
  here-strings. Apply the same PowerShell message/body rule to both quote forms.
- 2026-11-05 (#60): benchmark review follow-ups: approval text states runs x attempts as the
  maximum CLI sessions per execution, excluding limit restarts and manual marker removal, and
  that resume sees only its records directory; a fresh directory can repeat the plan. No global
  approval ledger is introduced. Default transcripts/cache use the OS user cache, away from
  temporary workspaces. Fix-tests restore all task-revision Go tests, overlay the selected fix
  files and temporarily set aside worker-added Go tests, naming them in check output and restoring
  them afterward, preserving added symlinks without reading their targets and recording unsupported
  added test file types as failed checks. Non-regular expected tests and linked parent directories
  also fail the check without aborting execution, restoring any earlier overlay changes.
  Checks verify the worker tree before and after, record
  drift as a failed check instead of aborting execution, and record the actual checked tree. Runner Git calls scrub Git
  environment variables, disable hooks/fsmonitor/filters, skip dirty submodule contents in status
  and bound commands with a timeout.
  Tests cover worker hooks (configured and default), fsmonitor and filters from include.path or
  includeIf. Injection matches executable basenames, allowing agent names in directory segments
  and ordinary arguments while refusing direct agent CLIs and shell command words. Manifests and
  task revisions remain trusted code, including wrappers, probe/index/check commands. Warm caches
  include task revision and source
  commit/content and verify metadata/digests. Document only: CLAUDE.md loads per task revision,
  workers have no sandbox, and --keep stays refused with fix-tests. No measured run is claimed.
- 2026-11-09 (#90): a document with an empty path is skipped with its occurrences and symbols and
  counted in the skip note (shown as `""`), instead of failing the index. This replaces the "an
  empty path stays fatal" part of the 2026-10-13 decision. scip-go on Windows writes the test main
  in Go's build cache with an empty path when the cache is on another drive than the repository,
  where no relative path exists, so every Go repository with tests on a second drive could not be
  indexed. `model.CheckPath` still refuses an empty path, so `store.Load` refuses a store holding
  one. The note now reads `outside the project, naming its root, without a path or with unsafe
  names`. The store format is unchanged.
- 2026-11-20 (#95): the answer check reads backslashes in the answer as slashes when matching
  expected strings, so a correct Windows path passes. A record graded before this change, whose
  answer names an expected path with backslashes, recorded the check as failed; recomputed now it
  passes, so `validate --records`, `reduce` and a resume refuse that record set: rerun those runs
  into a new records directory. No measured records existed when this changed.
- 2026-11-20 (#94): the wiring smoke showed each claude worker loading the runner account's own
  setup: every installed and synced plugin, about 350 skills and commands, and the account's output
  style. The runner now lists the installed plugins once per execution with `claude plugin list
  --json` and refuses to start when it cannot. Each cell's settings set every listed plugin to
  false, except one the condition enables, and set `outputStyle` to `default`. The CLI starts
  with `--disable-slash-commands`, and the worker's environment loses `CLAUDE_CODE_PLUGIN_DIRS`. The
  login stays the subscription's. The user's `CLAUDE.md`, rules files and auto-memory still load
  (stated in the README). `--bare` was ruled out because it accepts only an API key, and
  `--safe-mode` because it also turns off the condition's MCP server and plugin.
- 2026-12-12 (#102): `bench/internal/selection` replays the ranked map in tests with a
  synthetic in-memory index. The invented module has a nested `go.mod` to isolate its failing
  cancellation test. This offline baseline neither runs nor changes the #6 experiment.
- 2026-12-13 (#104): [internal/pack](docs/pack.md) selects Go functions and methods
  from explicit inputs. The caller supplies the index and its expected source digest.
  The offline replay scores the rendered bytes with the same evaluator as #102. No
  command, index format or worktree access changed.
- 2026-12-13 (#106): [adamap pack](docs/pack.md) accepts one versioned JSON request
  on stdin. The trusted caller supplies the authorized snapshot, index and both expected
  digests. Source and index identities are checked in memory. No MCP or store change.
- 2026-12-17 (#113): the push guard and its tests are adanext-exec's merged files again, replacing
  the copy changed here in #54. What #54 closed is covered there, except that read-only `git tag -l`
  and `gh release list` are refused again (settings.json denies them anyway), a GraphQL mutation
  outside the guard's list passes (`addComment`, `createLinkedBranch`), a query hidden beside a
  spelt one or with only its start spelt is not seen, a bare push over `ssh` is judged by this
  checkout's branch, and a push inside a PowerShell script block made from a here-string is not
  seen. The hook now blocks when it fails or runs out of time. Its tests take longer, so CI's limit
  goes from 15 to 25 minutes for the Windows runner.
- 2026-12-24 (#62): on Windows each git call runs in its own job object, closed at the end of the call
  with kill-on-close, so a stop, the first dirty record or a killed adamap also ends the git a
  launcher started. Git starts suspended and is resumed once it is in the job, so nothing starts
  outside it. `golang.org/x/sys/windows`, already in the module graph through the MCP SDK, becomes a
  direct dependency for the job calls. The resume is ntdll's `NtResumeProcess`, which Microsoft does
  not document: the documented way lists every thread of the machine and took about 200 ms a call
  with 19,700 threads, where the job itself adds no measurable time. Where the job is refused git
  runs as before and a stop's message says what may still run. An adamap killed between git's start
  and the assignment leaves one suspended git behind. Other systems than Unix and Windows keep
  plain process cancellation, with the same message.
- 2026-12-24 (#6): `pilot-2.json` is the pilot to run: `pilot-1.json` with the installed Claude Code
  2.1.358 and adamap 0.1.0 at its release commit; the tasks, the model, the order and the limits
  are the same. The owner approved a five-run wiring smoke and then the 240 runs on 2026-12-24.
- 2026-12-27 (#118): query personalization shares each matched word across all matching
  files and discounts exact-path/name bonuses by total matching files; Windows path
  separators normalize for path matching only. Exactly one matching term keeps equal
  weights. Existing graph propagation and rendering budgets stay unchanged; noisy query
  text can still omit relevant code under a small budget, so this is not a general
  retrieval guarantee.
- 2026-12-30 (#121): `CheckPath` also refuses `<>"|?*` and a segment ending in a dot or a space, as
  unsafe names on every OS, so the import skips such documents with the usual note. A store 0.1.0
  wrote with one of them no longer loads, and the error says to rebuild it with `adamap index`;
  the format is unchanged. `adamap pack` shares the check and refuses such a path in a request.
- 2026-12-31 (#122): `CheckPath` no longer asks `filepath.IsAbs`, whose answer depends on the system
  and made `1:/a.go` fatal on Windows only. The explicit checks beside it already name every absolute
  spelling; a drive needs an ASCII letter, and any other colon is an unsafe name everywhere.
- 2027-01-01 (#126): the benchmark runner stops at a refused login, as it does at the plan's limit,
  instead of recording each remaining run as failed. It reads Claude Code's `authentication_failed`
  field, never text, and does not count it as a limit restart.
- 2027-01-02 (#128): the workers, probes, index commands and checks no longer inherit `GIT_*` variables,
  as the runner's own git calls already did not: injected git settings had changed a check's outcome in
  the pilot. The report counts the runs that called a condition's own tools, beside an unchanged verdict.
