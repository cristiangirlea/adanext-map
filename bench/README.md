# adamap's benchmark

The framework for issue #6: does adamap improve correctness, repeated exploration, model usage and
latency against no tool, the host's built-in LSP, Serena and CodeGraph? It holds the experiment
manifest, a runner that drives coding CLIs on their subscription plans, the result records, and the
reducer that writes `bench/RESULTS.md`.

**Status: the framework is implemented; the comparative pilot has not run.** Local records
from 2026-11-21 hold one Claude run per condition for a one-task wiring smoke. Those records do
not independently establish the executable version or confirm every init-event check. No smoke
on the refreshed toolchain has run. The old records are not pilot results or evidence that
adamap improves correctness, usage or latency. There is no `bench/RESULTS.md` and no comparative
claim.

`pilot-2.json` is the pilot to run: the approved 16 tasks (240 runs) with the toolchain installed on
2026-12-24. `pilot-1.json` keeps the pins of 2026-10-13 (issue #67) and was never run. Before running
the pilot, verify the installed identities against its pins. If the toolchain has changed again,
record the new pins in a separate manifest, re-run the bounded wiring smoke and confirm the run
budget for the new configuration. Never reuse old smoke records as pilot records.

adamap itself never calls a model. The runner starts the CLIs the manifest names, refuses to start
when a provider API key is set, and never moves to API access. It runs without hrn.

## Offline selection baseline

How often does the ranked map itself show the evidence a task needs? Reproduce the
[seven development cases](fixtures/pack/tasks.json) and their [frozen results](fixtures/pack/baseline.md)
from the repository root with the module dependencies cached.

```bash
go test -count=1 -v ./bench/internal/selection
```

This test runs the same `rank.Words`, `Rank`, `Fit` and `Text` as `adamap map --for`.
It prints each map and checks the table byte for byte. It builds a synthetic index in memory
from the declarations and cross-file references of [an invented module](fixtures/pack/jobs).
The module has its own `go.mod` because its cancellation test intentionally fails. No indexer,
agent, network or approval is needed for replay. The five-condition experiment in #6 is separate.

The inputs are the ordinary prompt, estimated token budget and indexed snapshot. SHA-256
pins the prompt file and the permitted source files. The [evaluator](internal/selection/oracle_test.go)
holds the answers separately. The table counts a path, then the symbol ID at that path, then
the requested evidence, once per target. A signature needs the path and complete rendered
signature. These results assume the synthetic index's Go signature format. A source excerpt
must contain the requested one-based lines with their original bytes. An answer must identify
the indexed revision. If the live source has changed, only an explicit stale response with
no code can pass. A dash means the right response contains no code.

1. Cancellation needs the failing assertion, the cancellation implementation and at least the
   quota release signature. The release-note helper is unrelated and must stay out.
2. The argument question needs only the quota method signature.
3. Both `Release` signatures must be presented as alternatives with explicit ambiguity.
4. The absent billing worker needs an explicit no match with no code.
5. At 13 estimated tokens the signature fits. The response should give its location and
   explain that the body exceeded the budget. This can pass with zero full body coverage.
6. Moving the cancellation method after indexing needs an explicit stale result with no code.
7. Explaining the active job path needs the whole cancellation method. The scorer also tests
   an excerpt that stops before the relevant branch.

The current map lists all eight target symbols across the five cases with targets. It shows
four of eight evidence spans and meets one task's full expectations (the argument question).
`listed` means the map printed entries without an explicit decision. For example, listing both
definitions gives full signature coverage but leaves ambiguity unresolved. Budgets and usage
are UTF-8 bytes divided by four, rounded up. This tiny set measures neither agent correctness,
file reads nor model token savings. Keep real evaluation projects or issue families separate
from development examples before tuning.

The [in-memory Go selector](../docs/pack.md) replays the same inputs in `TestPack`.
The command above checks both tables. Its [separate results](fixtures/pack/pack.md)
meet all seven expectations with seven of eight evidence spans. The missing body in
case 5 would put the result over budget. The labelled signature fits, and the selector
reports why the body is missing. In case 1 the two complete declarations, dependency
signature and labels take 319 bytes of the 320 allowed. These are development results
on the one synthetic module.

## The workflow

```bash
# 1. Check a manifest, a tasks file, or records against their manifest.
go run ./bench/cmd/adamap-bench validate --manifest bench/pilot-2.json
go run ./bench/cmd/adamap-bench validate --tasks bench/pilot-1.tasks.json

# 2. Print every planned cell and the command its first attempt would run. Runs nothing.
go run ./bench/cmd/adamap-bench run --manifest bench/pilot-2.json --dry-run

# 3. Run the plan, once the owner has approved its exact run count and maximum sessions.
go run ./bench/cmd/adamap-bench run --manifest bench/pilot-2.json \
  --records bench/records/pilot-2 --source cristiangirlea/harness=/path/to/harness \
  --i-have-approval-for-N-runs 240

# 4. Reduce the checked records into the report.
go run ./bench/cmd/adamap-bench reduce --manifest bench/pilot-2.json \
  --records bench/records/pilot-2 --out bench/RESULTS.md
```

`validate` exits 1 on any issue. Each issue is marked *structural* (the manifest is wrong) or
*blocks a run* (an unpinned identity, a candidate task, a budget short of the plan). A plan and a
dry run can still be printed while blockers remain; a real run cannot.

A real `run` refuses unless every one of these holds:

- the manifest has no issue at all;
- Claude reports the manifest's exact backend version at startup and at each cell boundary;
  this does not attest to the executable throughout a cell or pin the provider's model implementation;
- `--i-have-approval-for-N-runs` equals the plan's run count (tasks x conditions x backends x
  repeats), and the budget's `max_runs` covers it. The approval error, dry run and execution
  log state the maximum CLI sessions: runs x `execution.max_attempts` (240 runs with two
  attempts means up to 480 sessions per execution). Manual marker removal and limit restarts
  can spend more sessions across executions; the flag is not a lifetime session budget;
- no provider key variable is set (`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_BASE_URL`,
  `OPENAI_API_KEY`, `GEMINI_API_KEY`, `GOOGLE_API_KEY`, the Bedrock, Vertex and Foundry switches,
  endpoints and credentials (`AWS_ACCESS_KEY_ID`, `AWS_PROFILE`, `GOOGLE_APPLICATION_CREDENTIALS`
  and the like), any `*_API_KEY`). Only the names are printed, never the values;
- for a claude backend, Claude Code's user settings (`settings.json` and `.claude.json` in
  `CLAUDE_CONFIG_DIR`, or `~/.claude/settings.json` and `~/.claude.json`) set no `apiKeyHelper`,
  `awsAuthRefresh` or `awsCredentialExport`, no billing variable in their `env`, no
  `forceLoginMethod` other than `claudeai`, and hold no Console login (`primaryApiKey`). A file
  that cannot be read as JSON refuses too. Again only names are printed.
  The manifest's own `env` (backend, condition, MCP server) may not set `CLAUDE_CONFIG_DIR`, `HOME`,
  `USERPROFILE`, `XDG_CONFIG_HOME`, `APPDATA` or `LOCALAPPDATA`: they would move the settings the CLI
  reads away from the ones scanned.

Records go to `--records`, one `<run id>.json` per run. A run whose record exists is skipped, so an
interrupted run resumes; the approval still names the whole plan. Resume checks only this records
directory: it cannot discover approvals or records elsewhere. A new `--records` directory can
repeat the entire plan with the same N. The approval text states this boundary; keep using the
same records directory for a plan, and obtain approval again before intentionally repeating it.
Before a run's first attempt the
runner writes `<run id>.started` beside the records, and removes it once the record is written. A
run that stops after that point (a failed check, a login other than the subscription, an interruption) may have spent
a session: its marker stays and says why, resume does not start it again, and the execution ends
with an error naming it. Look at the marker and the run's state under `--work`, then remove the
marker to run it again. An interruption (Ctrl-C) writes no record for the run it stopped and
starts no further run.

A run that meets the plan's usage limit is not a task failure. The execution stops at once, with
no retry and no record for that run, and its workspace is removed as usual. Its `.started` marker
is replaced by `<run id>.limited`, which says when and why. Run the same command again once the
limit resets: resume starts that run afresh, keeping the note until the restart records its result.
An interrupted restart keeps both its `.started` marker and the note; after inspecting the run and
removing the marker, another restart still reads the accumulated count. The final exact
`limit_hits: ` line at the start of a line supplies the count, after any CLI limit text.
The record it finally writes carries that count as
`limit_restarts`, and the report totals it per condition. A timed-out attempt is never read as a
limit, whatever its CLI printed last. A limit
in a second attempt also discards the failed first attempt: the run is started again as a whole.
A limit is read from the CLI's own account only:
- a result event with `is_error` whose text names a usage, session, weekly or rate limit, an
  overload, or a 429 or 529 given as the error's status;
- a result, error or not, whose whole answer is Claude Code's usage-limit message
  (`Claude AI usage limit reached|<reset>`, `You've hit your session limit ...`);
- for an attempt with no result or an error result, an `api_retry` event or an assistant message
  whose `error` is `rate_limit`, `overloaded` or `billing_error`, unless a later turn got through,
  and for an error result only when its text is empty (text naming another error is that error);
- the stderr of a failed attempt naming the same;
- a `rate_limit_event` whose `status` is `"rejected"` (the plan refused the request): the CLI is
  stopped there, and the run takes this same path.

Beyond that whole-answer message, a successful answer is never read for these words.

A refused login (expired, or signed out) is not a task failure either. The execution stops at once,
with no retry, no record and no marker for that run: sign in with the CLI, then run the same command
again. It is not counted in `limit_restarts`, and a `.limited` note the run already had stays as it
is. It is read only from the `error` field of the CLI's last assistant message
(`authentication_failed`; a sub-agent's do not count) when the session ended in error, never from
any text; a timed-out attempt is recorded as a timeout.

The runner also reads the plan's meter: Claude Code's `rate_limit_event`, which gives the plan's
`status`, `isUsingOverage`, and each window's `utilization` (the share used, 0 to 1) and `resetsAt`
in `unifiedWindows` (`five_hour`, `seven_day`, any other) and for the event's own `rateLimitType`.

- **Overage is refused.** Overage is usage billed beyond the plan. A meter that shows it in use
  (`isUsingOverage: true`, `"true"`, a non-zero number, or an `overageStatus` other than `allowed`,
  `allowed_warning` or `rejected`)
  stops the CLI at once. Strict truthy/unknown-value checks apply only to overage use flags
  whose keys contain `using` or `inuse` (case-insensitive), including nested flags.
  Statuses `allowed`, `allowed_warning`, and `rejected` do not mean overage is in use;
  reset metadata (keys ending in `ResetsAt`, including null) and disabled flags are ignored.
  The watch applies before the init
  event or after it. No record is written, the execution stops, and the run keeps its `.started`
  marker: it may have spent, so resume does not start it again. Turn overage off in the plan's
  settings, then remove the marker to run it again.
- **The plan reserve.** `execution.plan_reserve` (a fraction above 0 and at most 1; 0.8 when
  absent) keeps part of the plan for the owner. The runner keeps each window's latest reading from
  the execution's runs, starting from the records already written, and each record keeps its own
  newest reading per window as `plan_meter`, with its `observed_at` timestamp. Readings are
  compared by timestamp across runs and attempts, rather than by run order. The event timestamp
  is used when present and valid; otherwise the watch timestamps the reading as it arrives.
  Older records without a reading timestamp use their run's `started_at` as a fallback. Before
  it starts a run, a window at or above the reserve whose `resetsAt` is still ahead stops the
  execution cleanly: no record for the run it did not start and nothing marked. It prints the window, its use and its reset in local time.
  Run the same command again after that reset: it resumes there. A reading with no `resetsAt`,
  or one more than eight days ahead (including a milliseconds value), has an unknown reset and
  stops nothing; overage and a rejected request still do.

Transcripts and the warm index
cache go to `--work` (default: `<user cache>/adamap-bench/<manifest name>`, from the OS user
cache directory, rather than temporary workspace storage). Keep a custom `--work` outside the
temporary workspace storage too; putting state beneath a workspace's ancestors makes it easy to
find through parent-directory exploration. Each workspace is a directory of its own in the
system temp directory, away from `--work`, and is removed after its record unless `--keep` is
given. The grader's checkout of the fix is always removed, and the fix's files a `fix-tests` check
lays over the workspace are taken back out right after that check (added ones removed, replaced
ones restored as the worker left them), so a later check and a kept workspace see the worker's tree.
Before each executable check, and after its command and overlay restoration, the runner verifies
that the workspace fingerprint is the recorded worker tree. Tree drift before a command skips
that command and records a failed check; drift after a command or overlay restoration also records a failed check with the reason in its output.
Other planned runs continue. A command that was skipped or whose tree drifted has no exit code,
so it fails regardless of `expect.exit`. Commands that ran also record `checked_tree`, the fingerprint
immediately before the command, including any fix-test overlay; `content` remains the worker tree.
A link, junction or directory the worker left in place of an expected test, or a linked parent
directory in a fix file's path, records a failed check with the reason in its output. Earlier
overlay changes are undone, other planned runs continue, and nothing is written outside the workspace.
`--keep` is refused for a plan with a `fix-tests` check: the worker is not sandboxed, so a kept
workspace is within every later worker's reach.

## The manifest

JSON, read strictly: an unknown key is an error. `manifest.example.json` is the pilot design, and
`tasks.example.json` holds its candidate tasks.

| Field | Holds |
|---|---|
| `format`, `name` | `1`, and the experiment's name, which every record repeats. |
| `scale` | `pilot` (the five conditions, at least 10 tasks covering navigation, impact, fix and control, at least 3 repeats) or `smoke` (a wiring check, labelled as one everywhere). |
| `synthetic` | A fixture: it runs only the `fake` backend, and its outputs say SYNTHETIC. |
| `conditions[]` | One per kind: `none`, `host-lsp`, `serena`, `codegraph`, `adamap`. `components` are the pinned identities (tool, indexer, schema, language server, each with an exact `version`). `mcp` is the server added to the worker. `index` is the deterministic preparation (`command`, `output` path in the workspace). `inject` is a command whose output goes into the system prompt. `tools` and `deny` change the fixed tool set. `probe` must succeed or the run is recorded as *unsupported*, which is never a baseline success. `mode` (adamap only) is `queries`, `map` or `map+queries`, so map injection and on-demand queries can be measured apart. |
| `backends[]` | `cli` (`claude`; `codex` and `gemini` validate but have no adapter yet), and an exact `version`, `model` (no alias like `sonnet`), `effort`, `plan: subscription`, `settings` (written to the CLI's settings file), and `env`. |
| `tasks[]` or `tasks_file` | The tasks, inline or in a file relative to the manifest. |
| `repeats`, `order`, `cache` | Repeats per cell; `latin-square` with a `seed`; `cold` (every run builds its index) or `warm` (repeat 1 builds and the later repeats reuse it). |
| `execution` | Held fixed across cells: `timeout_seconds`, `max_attempts` (the retry policy), `permission_mode`, the `tools` every condition has, `context_edit`, `check_timeout_seconds`, `plan_reserve` (the share of any plan window's use at which the runner stops before the next run; above 0, at most 1, 0.8 when absent). |
| `budget.max_runs` | The upper bound, at least the plan's run count. |
| `adoption` | The pre-registered rule: `candidate` (the adamap condition), `baseline` (the none condition), `min_token_reduction` (at least 0.10), `max_latency_ratio` (the acceptable trade-off, set before any run), `min_tasks`. |

A **task** has an `id`, a `status` (`candidate` until the owner approves it), a `kind`
(`navigation`, `impact`, `fix`, `control`), its `repository` (name, URL, visibility), the full
pre-fix `revision`, the `prompt`, what it `requires`, its `checks`, its `provenance` (source
`issue`, `pr` or `authored`; `ref`; `title`; the accepted solution's `fix_revision`; who selected it
and when), and its `leakage` controls. `hide_future` and `hide_labels` must be true, and
`hidden_revisions` must hold the fix revision. `hidden_paths` must not exist in the workspace, and
the prompt must not name the fix revision.

A **check** is declared before execution, with what it `needs`:

| Type | Passes when |
|---|---|
| `command` | The command, run in the workspace after the worker, exits with `expect.exit` (default 0). |
| `fix-tests` | The same, after the fix revision's files matching `paths` (default `*_test.go`) are laid over the tree, from a grader checkout made after the worker finished. All original Go `_test.go` files are restored from the task revision during grading, with matching fix files taking precedence. Worker-added Go `_test.go` files outside the expected set are temporarily set aside across the workspace, excluding `.git`, and named in the check output; this conservative scope covers checks such as `go test ./...`. Modified or deleted original tests, including `TestMain`, cannot replace the grader's tests. Worker files are restored after grading. |
| `answer` | The final answer holds every `expect.contains` string. A path also matches when written with backslashes. |
| `no-changes` | The worker left the tree as it found it. |
| `review` | Never by itself: a human-reviewed answer, recorded with its reviewer, and never an executable gate. Every task needs at least one executable check, and a fix task needs a command or fix-tests check. |

IDs are lower-case letters, digits, `-` and `_`, unique across conditions, tasks and backends
together. A run's ID is derived from its cell, `<task>.<condition>.<backend>.r<repeat>`, so a
record cannot claim a run it is not, and a swapped task and condition names no planned run.

## What a run does

1. A fresh workspace: `git init`, then a shallow fetch of the one revision by its hash, then a
   detached checkout. No remote, branch or tag remains, so no later commit is reachable. A hidden
   revision or path found in the fresh workspace stops the whole execution.
2. The source fingerprint: the commit, plus the hash of every difference from it by content
   (tracked and untracked). A commit alone does not identify a dirty tree.
3. The condition's probe, then its index: built, or (warm) copied back from the cell's first
   build. Cache paths include the task revision and source commit/content fingerprint, and reuse
   verifies the cached source, digest and size. The digest covers every file of the output.
   Then its injection.
4. Up to `max_attempts` attempts, each a fresh CLI session with the prompt on stdin. Each
   attempt keeps its transcript and the transcript's hash, its exit code, wall time, usage, cost
   and the tool calls and file reads its transcript shows. Failed attempts stay in the record.
5. The after fingerprint (index output excluded), an isolation check (a hidden revision that
   became reachable is a violation), and the declared checks with their outputs and hashes.

The claude adapter runs `claude -p --output-format stream-json --verbose --model <model>
--permission-mode <mode> --setting-sources user --strict-mcp-config --mcp-config <state>/mcp.json
--settings <state>/settings.json --disable-slash-commands --allowedTools <fixed tools plus the
condition's> [--disallowedTools ...] [--append-system-prompt <map>]`. Only the condition's MCP server
is configured by the runner; the wiring smoke below checks for servers added by user plugins too.
The runner account's own setup is turned off in every worker: before the runs, the runner lists the
installed plugins (`claude plugin list --json`, which includes plugins synced to the account) and
refuses to start if it cannot. Each cell's settings file sets every listed plugin to `false` in
`enabledPlugins`, unless the condition's own `enabledPlugins` turns one on. That settings file also
sets `outputStyle` to `default`. `--disable-slash-commands` turns off skills and commands, and
`CLAUDE_CODE_PLUGIN_DIRS` is removed from the worker's environment. So is every inherited `GIT_*`
variable, for the workers, probes, index commands and checks alike: a terminal can inject git
settings through them that change a check's outcome. The task
repository's own `.claude/settings.json` is never loaded. Its `CLAUDE.md` instruction files still
load from each task revision and can differ across tasks. This is not normalized by the framework:
inspect those instructions when approving tasks and interpret cross-task results with that limit.
The runner
reads the transcript as it streams: unless the `system`/`init` event gives `apiKeySource` `"none"`
(the subscription login), the CLI is killed there, no record is written and the execution stops.
A missing `apiKeySource`, or a turn (any event but a `system` one or a `rate_limit_event`) before
the init event, counts as API billing. Whitespace-only lines are skipped. Any other undecodable
line before init or a `rate_limit_event`
without an object in `rate_limit_info` is refused too. The final line is checked even without a
trailing newline. Hooks' events and the meter may come first, as they do in Claude Code 2.1.284,
and an init that never comes is bounded by `timeout_seconds`. The watch is a
backstop, not a gate: the CLI starts its first request right after it writes the init event, so
at most one request can get through before the process is stopped. `Authorize`'s checks of the
environment and the user settings are what keep a run off API billing in the first place.

Not yet controlled: the CLI still reads the user's other settings, their `CLAUDE.md` and rules
files, and auto-memory. The worker is not sandboxed from the network or from
paths outside its workspace beyond the CLI's permission mode: keeping the other runs' state away
from the workspace hides nothing from a worker that searches the disk. Isolation records only what is
observable.

The manifest and task revisions are trusted executable inputs. Probe, index, inject, check and
MCP commands run with the runner's account and can execute arbitrary code, including code from
the worker's tree during checks. Review them before approval; subscription guards do not sandbox
these commands. Injection must be deterministic: validation refuses an `inject` naming `claude`,
`codex`, `gemini`, `opencode` or `agy`: the executable basename of `argv[0]` and words inside
common shell command strings, with `.exe`, `.cmd`, `.bat` and `.ps1` removed. An agent name in a
directory segment or an ordinary argument does not match.
This name check cannot detect renamed binaries, wrappers or scripts: those remain the approver's
responsibility, as do probe/index commands. The runner has no worker sandbox. `--keep` remains
refused with fix-tests; moving state is protection against casual discovery, not a disk boundary.

Every runner Git call has a two-minute timeout and a clean Git environment: caller `GIT_*`
settings are removed, system/global config and system attributes are disabled, and repository
hooks, fsmonitor and every configured clean/smudge/process filter are disabled. Repository
attributes cannot activate those filters. Unrepresentable filter names are refused. Status
skips dirty submodule contents while still detecting commit changes; diffs disable external
programs/textconv. Filtered files can therefore
appear dirty by their literal content. On Windows timeout kills Git itself; inherited pipe waits
are bounded, but this is not a sandbox for descendants.

## Records and the reducer

A record carries the run's identity, the manifest's name and its synthetic flag, the source and
after fingerprints, the index (digest, the tree it was built from, reused or built, build time,
size, refreshes), every attempt, the answer and its hash, the check results with output hashes,
the isolation outcome, the newest plan meter reading per window (`plan_meter`, when the CLI gave
one), and any model-based overhead. It has no success field: success is
recomputed from the check outputs.

Usage is kept with its provider's semantics:

- **input-excludes-cache** (Anthropic): the counters are input, cache creation, cache reads and
  output; total = all four.
- **input-includes-cache** (OpenAI/Codex, Google): input already holds the cached reads; total =
  input + output. A cache-creation counter is refused, and a reported total that adds cached input
  again is refused.

Each usage is `reported`, `estimated` (it names its estimator; the map's bytes/4 is one) or
`unavailable` (no counters at all). Missing is not zero: a run without reported usage is counted as
unmeasured, never as a run that cost nothing. The last turn's context is kept apart from the
cumulative cache reads. Cost is `spend`, `api-equivalent` (Claude Code's own figure, which is an
API-price estimate even on a subscription) or `subscription`, and an estimate names its price
date, model and context tier.

`validate --records` and `reduce` refuse a record set with any of these problems: a duplicate,
unplanned or swapped run ID; synthetic and real records mixed; source drift (another commit, or a
dirty tree); index drift (built from another tree, or another digest within a warm cell); a check
missing, undeclared, of another type, on another tree, with a hash that does not match its output,
or whose passed flag disagrees with its output; incomplete counters; wrong cache arithmetic. A
record graded before backslashes in an answer matched an expected path (2026-11-20) can disagree
this way: rerun it into a new records directory.

The report holds: identities and fixed settings; coverage per cell (a cell is complete when every
repeat is recorded, supported and has reported usage); success, isolation failures and restarts after a limit; p50/p95
latency; median total tokens with the reported, estimated and unavailable counts; tokens and known
cost per success, failures included in the numerator (undefined with zero successes, incomplete
when any run lacks the amount); paired differences against `none` over complete comparable cells
only; and preparation overhead. Preparation is reported as first use and as amortized over the runs
observed to use each build, never over a hypothetical reuse count. Then the tool calls and source
reads, how many runs called a tool that only their condition adds, and the adoption rule's verdict
with that count for the candidate. The count is descriptive and does not change the verdict; a map
injected into the prompt is no call.

The adoption rule (issue #6), for adamap against none, per backend:

- **inconclusive** for a smoke, always: the rule is evaluated on the pilot only;
- **fail** on any new deterministic correctness failure (a check that passed in every baseline run
  of a task fails in an adamap run) or new isolation failure, whatever the coverage;
- **inconclusive** when any adamap or none cell is incomplete (missing coverage prevents a
  measured-savings claim), when fewer than `min_tasks` tasks are comparable, or when the
  baseline's median tokens or p50 latency is zero (nothing to compare against);
- otherwise **pass** when adamap's success is equal or better, its median total model tokens are
  at least `min_token_reduction` lower, and its p50 latency (preparation amortized at the observed
  reuse) is at most `max_latency_ratio` times the baseline's; **fail** if not.

The verdict is a pilot threshold, not statistical proof. A quality claim without token savings is
argued separately; the reducer does not evaluate one.

## Synthetic fixtures

Tests build manifests and records in code (`bench/internal/benchtest`). The `fake` backend runs
`adamap-bench fake-agent`, which answers with the prompt and prints a synthetic transcript; it
never calls a model. A synthetic manifest runs only the fake backend, its records say
`"synthetic": true`, and the record checks refuse a mix of synthetic and real records. Its report
says SYNTHETIC in the title, at the top, in every section heading and at the end, and `reduce`
refuses to write it to a file named `RESULTS.md`.

## The pilot

`pilot-2.json` is the pilot. Its tasks are in `pilot-1.tasks.json`: the 16 candidates of
`tasks.example.json`, approved by the owner on 2026-10-13. It differs from `pilot-1.json` only in the
Claude Code and adamap versions. It pins these identities, as installed on the owner's Windows PC:

| Condition | Identities |
|---|---|
| all | Claude Code 2.1.358 (auto-update off for the runs), model `claude-sonnet-5-5` |
| `none` | the host tools only; the LSP tool is denied |
| `lsp` | the `gopls-lsp@claude-plugins-official` 1.0.0 plugin, gopls v0.23.0 |
| `serena` | serena-agent 1.7.0, gopls v0.23.0; `--context claude-code --project-from-cwd` |
| `codegraph` | @colbymchenry/codegraph 1.6.2 through node v22.16.0 |
| `adamap` | adamap 0.1.0 at `d106f734cea03e643c0987247fe67a6812febf86`, scip-go v0.2.7; mode `queries` |

CodeGraph's probe, index and MCP commands resolve `codegraph` with `exec.LookPath` at run time,
before entering the workspace. Resolution must run outside the workspace and refuses a resolved
path inside it (including a link into it). The Windows `cmd /d /c` wrapper receives the absolute
shim path and uses an absolute `cmd` path resolved with the same checks, so a task's
`codegraph.cmd` or `cmd.exe` cannot take precedence over PATH. No machine path is pinned
in the manifest. A resolution refusal stops execution before an attempt.

Each condition has its own index command, MCP server and tools. The timeout, attempts,
permission mode and the fixed tool set are the same for every condition.

The plan is 16 tasks x 5 conditions x 1 backend x 3 repeats = **240 runs**, each up to 2 attempts: **maximum 480 CLI sessions per execution**, excluding limit restarts or manual marker removal.
The conditions are counterbalanced by a Latin square (seed 20261013). The cache is warm: repeat 1
of each cell builds its index, and repeats 2 and 3 reuse it.

Before the wiring smoke, the owner:

- installs the LSP plugin: `claude plugin install gopls-lsp@claude-plugins-official`. It is
  enabled for the `lsp` condition only (`enabledPlugins` in each condition's settings). Its probe
  checks gopls alone; the smoke checks the init events below.
- installs adamap at the pinned commit:
  `go install github.com/cristiangirlea/adanext-map/cmd/adamap@d106f734cea03e643c0987247fe67a6812febf86`.
  Without adamap every `adamap` run is recorded as *unsupported*, and resume does not rerun a
  recorded run. The probe does not compare versions, so check the module version that
  `go version -m` prints for the installed binary: `v0.1.0`, or, installed before that tag exists,
  a version ending in `d106f734cea0`.
- runs a wiring smoke: a copy of `pilot-2.json` with `"scale": "smoke"`, one task, one repeat and
  its own approval. Inspect every condition's `attempt-*.jsonl` `system`/`init` event, not just
  the settings files: `mcp_servers` must list exactly `serena`, `codegraph`, or `adamap` in that
  condition, and no servers in `none` or `lsp`; each listed server must be connected. The
  `tools` list must contain `LSP` only in `lsp`, and every `mcp__<server>__...` tool must belong
  to that condition's server. Fail the smoke for any extra server, foreign MCP tool, missing
  expected server, or LSP mismatch. User settings (`--setting-sources user`) load in every
  condition, so configured plugin servers must also satisfy these checks. Keep these init
  events as the wiring evidence before approving the pilot. Also check the points under
  "What a run does", that Serena opens no dashboard and CodeGraph leaves no daemon running.

The real run must start from a terminal outside Claude Code. A Claude Code session sets
`ANTHROPIC_BASE_URL`, and the runner refuses any provider variable, as designed. From the
repository root, in PowerShell:

```powershell
go run ./bench/cmd/adamap-bench run --manifest bench/pilot-2.json --records bench/records/pilot-2 --source cristiangirlea/harness=<your harness clone> --i-have-approval-for-N-runs 240
```

`--source` fetches the four harness tasks from the local clone, which holds their revisions. If it
stops at the plan's usage limit or at the plan reserve, run the same command again once the limit
or the window it names resets: it resumes.
