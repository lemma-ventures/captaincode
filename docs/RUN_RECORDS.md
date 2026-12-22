# Run records: what Captain keeps at the router boundary

Every time Captain hands work to an agent, it writes down what it decided and
what came back. All of it stays on your machine under `~/.captaincode/`.
Nothing here is uploaded; delete the directory and it is gone.

This page answers five questions about any run: which agent got the task, what
it ran, which files changed, the last error, and what the next agent was handed.

## The five questions

| Question | Where it is | How to read it |
|---|---|---|
| **Which agent got the task, and why** | `routing.jsonl` (one `decision` row per task: chosen leg, routing path, rationale, every candidate and why the others were excluded), `state.json` `events` (leg, model, effort, outcome, tokens, cost) | `captain why` (the last decision), `captain runs --leg <leg>`, `captain task inspect <task-id>` |
| **What it ran** | `runs/<run-id>-<leg>.log`: the worker's full answer text as it streamed, plus one line per tool call (`[42s] ⚙ Bash go test ./...`) with elapsed time, and an `input:` line under each with the full tool input | `captain show <run-id>`, or open the log (the history record names it under `logs`) |
| **Which files changed** | Solo turns: `diffs/solo-<leg>.<digest>.diff` plus `changed_files` and `diff_digest` on the attempt in `state.json`. `/team` and workflows: one manifest per worker (files, diff, gate result) and `runs/diffs/<leg>.<digest>.diff` | `captain task artifacts <task-id>` (also shows the director's ruling when two workers edited the same file) |
| **The last error** | The history record's `error` and each worker's `error`; the log's closing lines (`failed in 3m12s`, `error: …`); `events[].error`; the handoff brief's failed checks (command, exit code, output) | `captain runs --failed`, `captain show <run-id>`, `captain task inspect <task-id>` |
| **What the next handoff received** | `state.json` `handoffs`: one brief per task with the requirements, each attempt's leg and outcome, the verified artifacts, failed checks, remaining actions and anything uncertain. Workflows also write `runs/wf_<id>-<name>.md` with every stage's full output, in order | `captain task inspect <task-id>` prints the brief; open the `.md` for a workflow |

A task id (`t-…`) joins these together: it is on the decision, the events, the
attempts and the handoff brief. To find one from a prompt:

```sh
grep '"kind":"decision"' ~/.captaincode/routing.jsonl | grep 'words from the prompt' | tail -1
```

## The files

| Path | One line per | Kept |
|---|---|---|
| `history/<date>.jsonl` | Turn: kind (solo, team, workflow, frontier), legs, model, the task, full output, error, duration, each worker's text and error, log paths | Forever, one file per day |
| `runs/<run-id>-<leg>.log` | Worker run: leg, start time, working directory, the task, a `typed:` line with the prompt as the user typed it when its commands make it differ from the task (`/repeat 5 /frontier ...`; a /repeat round names the line that started its loop; masked), then everything it said and every tool it called with its full input on an `input:` line, then the outcome and error | Forever (`CAPTAIN_WORKER_LOGS=0` stops writing them). Mode 0600 |
| `runs/<run-id>-<leg>.prompt.md` | The exact prompt this worker received: first dispatch, reroute, gate repair, escalation or stage assignment | Forever, next to its log (`CAPTAIN_WORKER_LOGS=0` stops writing them). Mode 0600 |
| `runs/wf_<id>-<name>.md` | Workflow: each stage's leg, duration, full output or error, and the review | Forever |
| `routing.jsonl` | Decision, run event or settled outcome, append-only | Up to 64 MB, then the newest half (`CAPTAIN_ROUTING_LOG=0` turns it off) |
| `state.json` | The ledger: decisions, events, charges, task and attempt lifecycle, budgets, handoff briefs, cooldowns | Ring buffers: the last 500 events, 200 decisions, 500 lifecycle states, 200 handoff briefs |
| `diffs/`, `runs/diffs/` | The exact diff a worker produced | Forever |
| `gate.log` | Action-gate screening of a tool call (see [CONFIGURATION.md](CONFIGURATION.md)) | Append-only |
| `redact.log` | Masking call: how many values were masked, never the values | Append-only |

## OpenShell exports

An explicit OpenShell brain run or `captain with openshell` stores a verified
export on its attempt in `state.json`, separately from files applied to the workspace. The `exports`
array returned by `captain task artifacts <task-id>` includes its repository,
base revision, file list, SHA-256, patch path, sandbox runtime, exact verification
argv and `run.json` path. The CLI and handoff brief label it **exported (not
applied)**. These records survive a brain restart within the ledger's retention
limits; the underlying patch and evidence remain under `~/.captaincode/openshell/`.

Each worker's spend is in `run.json` under `tasks[].report.shield`: requests,
priced responses, token counts and `cost_usd`, as the provider reported them to
Shield. The attempt's single `call` charge in `state.json` sums them, and reads
`measured` only when every request was priced; otherwise it reads `unknown`.

The direct CLI prints its task ID and saves the task state and handoff brief
before returning. Its records can be read from `state.json` immediately; a
brain already running picks them up at its next save, when the newer copy of
each task and attempt row wins over its own. Cancellation is stored as `cancelled`, with no verified export.

The HTTP path saves dispatch before execution and saves exports and handoffs
before returning success. `X-Captain-Task-ID` and `X-Captain-Attempt-ID` identify
the records; streaming responses also announce the task ID. A disconnected
client cancels its controller; a cancelled or failed attempt remains queryable
without a verified export. These records do not depend on asynchronous grading.

The patch bytes, file list and reproduced tree are rechecked before returning the export.
Failed or interrupted runs expose no verified export. Host edits present before
or during the sandbox run are not counted as its changes. Explicit parallel
`/openshell ... + /openshell ...` workflows use the same durable export path:
one task and aggregate attempt point to `run.json`, whose `tasks` array retains
each worker's manifest, report, repairs and evidence. `require_all: true` means
all requested workers must pass and every conflict must have a valid ruling
before the combined patch can be verified and exported. Failed workflows keep
individual evidence without presenting it as a successful combined export.
A `/team /openshell` turn records the same aggregate attempt for its planned
stages. Its `openshell_attempts.directors` count also includes the planner's
calls, which happen before the controller starts and so are not in `run.json`.
`openshell_plan` on that attempt keeps the director's rationale, each worker's
assignment, ordered `stages` with their `edit`/`review` modes, and the call count.
It is saved before any sandbox starts, because
`run.json` holds only a digest of the worker prompts; `captain task inspect`
prints it. Older single-stage records retain their flat `assignments` list.
On task-linked recovery the plan carries into the new attempt; planner calls
settle once with the cumulative worker/ruling counts, without replanning.
Sequential `/openshell ... > /openshell ...` workflows retain the same aggregate
attempt plus a `stages` array in `run.json`. Each entry records its input
`revision`, verified `tree`, `next_revision` when another stage follows, and a
`run_record` pointing to `stage-N/run.json`. The separate `snapshot/` repository
retains intermediate commits; the final `integrated.patch` applies against the
original revision, not the last stage's base. Root records are replaced atomically
before stage dispatch and after verified handoffs. A failed later stage leaves
prior evidence available without exporting partial work. New sequences retain an
owner-only `sequence.json` containing their task assignments and execution settings;
`run.json.sequence_sha256` binds that plan. `captain openshell --resume <run-directory>`
reuses only fully verified stages and records explicit continuation times in
`resumptions`. It checks saved runtime fingerprints, worker and integration gates,
patch scope and hashes, and the complete snapshot chain before dispatch. A stage
run that a cancellation stopped has verdict `interrupted`. Recovery moves it to
`set_aside`, which records its stage, run record, revision, measured `attempts`
and Shield `requests`, `tokens`, `cost_usd` and `priced`. It then runs the stage
again in `stage-N-rerun-K`. A stage cancelled before any worker started leaves no
stage record, so recovery simply starts it. Failed stages, and stages still marked running
because their controller died, are not replayed. A completed sequence can be rechecked without
rewriting it or calling a model. The original brain task/attempt stays unchanged;
task-linked recovery is described below. Mixed host/sandbox workflows remain refused; JSON
sandbox teams are available through `captain openshell --team`.

New OpenShell run records include `deadline_at` when a task or caller deadline
applies. A sequence stores the same value in its checksum-bound `sequence.json`.
Recovery cannot extend that saved deadline, including when the environment limit
is removed or increased. CLI/HTTP tasks with `CAPTAIN_MAX_WALLTIME` also persist
their root start time and limit in the ledger budget; expiry during execution
records `time_exhausted`, fails the task and withholds its verified export.
Expired recovery is refused before dispatch and retains earlier evidence.

`run.json.attempt_usage` separates worker sessions, repair sessions and director
invocations from the worst-case `attempt_budget` admission bound. CLI/HTTP results
persist this breakdown in `AttemptState.openshell_attempts` and settle the root
budget once. Failed and cancelled runs still count completed invocations. A
recovery continuation owns the cumulative count, including reused stages;
replaying the same settlement does not add it again. `unmeasured` identifies
executions with unavailable counts, so `captain budget` displays known attempts
as a lower bound. Verification sandboxes use no model attempt. Set-aside runs
count in `attempt_usage` and in the run's spend; one whose record is missing
counts as unknown, not zero. In-flight usage is not yet reconciled; counts are
saved when the controller returns.

Under a strict dollar cap, `run.json.cost_budget` records the cap (`limit_usd`),
each worker's share (`worker_usd`) and the workers it was split across; a
sequence's `sequence.json` binds `max_cost_usd` into its checksum. Each worker's
`report.shield.budget` gives the share its Shield enforced (`limit_usd`), what it
`committed_usd`, how many requests it `refused`, and whether a bill `breached` its
reservation. Committed counts a request at its bill once a priced response settled
it, at zero when the provider turned it away with HTTP 429 (`rate_limited`) and
the request asked for the model's tokens alone, else at its whole reservation. It
is an upper bound on what the provider charged. The worker's `shield-audit.jsonl`
holds the rows behind it: each forwarded request has a random `reservation` token,
`reserved_usd`, `body_bytes` and `tokens_only`, which is false when the request
could carry work billed apart from tokens, such as a plugin; the response or
blocked-delivery row repeats the token with `settled_usd`; a refused request has a
`budget_refused` row with its `reserve_usd`, the `committed_usd` before it and the
`limit_usd`. No content is recorded.

An attached turn (`CAPTAIN_OPENSHELL_ATTACH=1`) writes `attached.json` beside
its `answer.txt` under `~/.captaincode/openshell/`. With
`CAPTAIN_OPENSHELL_SHIELD_AUDIT` set, its `shield` block counts the gateway
Shield's audit rows for that sandbox and keeps two amounts apart:

- `charged_usd` is what the priced responses cost, and `charged_by_source` says
  where each part came from: `provider` for the provider's own `usage.cost`,
  `list_price` for Shield's price of an Anthropic reply's token counts, and
  `rate_limited` at $0 for requests a capped Shield refunded because the
  provider turned them away with HTTP 429 (their rows say `rate_limited` and
  `settled_usd` 0). An uncapped Shield marks no refunds, so there a 429 reply
  counts as unpriced. `priced_responses` says how many of the `requests` that
  covers.
- `committed_usd` is what a capped Shield holds against its cap: each request at
  its bill once a priced response settled it, at zero once Shield refunded it
  after a 429, else at its whole reservation. It
  is an upper bound, not a bill, and `null` when Shield has no cap. A blocked
  delivery keeps its settled amount here, and counts as unpriced.

The attempt's `call` charge in `state.json` reads `measured` with `charged_usd`
only when every request was priced and the charge is above $0; its
`price_source` is `shield:` and the sources joined by `+`, such as
`shield:provider` or `shield:provider+rate_limited`. A turn priced at $0 in all
reads `unknown`, with no source, as a sandbox worker's $0 bill does, and so does
one whose every request was refunded after a 429; `attached.json` still has its
sources.
Otherwise it charges
`committed_usd` as `estimated`, with `price_source` `shield-committed`, as a
sandbox worker does. With neither, the cost is `unknown`. Captain takes only the
sources `provider`, `list_price` and `rate_limited`, the last at $0 only, amounts
of $0 or more and under $1,000, as Shield writes them,
and a `charged_usd` that is the sum of `charged_by_source`; any other value in
`attached.json` leaves the cost `unknown`. Attached mode refuses
a strict dollar cap, so the gateway Shield's own cap, if any, is not the task's.

For new sequential CLI and HTTP tasks, `AttemptState.openshell` stores `run_dir`,
`sequence_sha256`, `verified_stages` and `evidence_sha256` before sandbox dispatch.
`captain task inspect <id>` shows that checkpoint after a restart. `captain task resume <task-id> <attempt-id>`
revalidates it under the run lock and creates a new attempt with `parent_attempt`
pointing to the interrupted attempt. The original attempt becomes failed, while
the continuation owns its final export, cumulative sequence usage and handoff.
Tasks with already-settled call usage are refused to avoid double counting.
The response means the continuation was accepted, not that verification passed;
inspect the task for completion and read `captain task artifacts <id>` for the
export. Invalid or incomplete checkpoints do not become running tasks. A brain
stop leaves a checkpointed sequence's attempt running, so the next start marks it
interrupted and nothing settles until a continuation finishes. A worker is never
resumed mid-run: a stopped stage runs again from its verified input.

With `CAPTAIN_OPENSHELL_AUTO_RESUME=1`, startup uses the same validation path for
previously running sandbox sequences with checkpoints from the last 24 hours.
Continuations run one at a time and have the attempt charge label `sandbox restart
recovery`. Default startup performs no recovery dispatch. The checkpoint timestamp,
not reconciliation time, controls freshness; pending cancellations and waiting tasks
are not resumed automatically. A cancellation requested before restart is retained
in `interrupt_reason` and blocks manual recovery too. The brain log records rejected
startup candidates, while their lifecycle remains interrupted for inspection.

After each newly verified stage, the controller advances the stage count and
evidence digest and refreshes `checkpoint_at`. The digest binds the original start
time, snapshot lineage, completed stage report bytes and set-aside usage for those
stages. Task recovery checks it before admission and again before dispatch; it
rejects coordinated rewrites of reports and their summaries. Reusing a stage does
not roll back the checkpoint. The ledger is the trusted anchor, so rewriting both
it and the run directory is outside this check.

The stage record reaches disk first. If its ledger save fails, no next stage or
final export is delivered. Task recovery refuses completed stages beyond its saved
count and legacy checkpoints without an evidence digest. Inspect the retained
records before choosing `captain openshell --resume <run-directory>`; that explicit
path validates local consistency without the independent task-ledger anchor.

Explicit review tasks record `tasks[].mode: "review"` and `outcome: "unchanged"`.
Their report binds an empty patch checksum to the pinned snapshot and successful
sandbox checks; findings are retained in the worker's `answer.txt`. A review-only
run keeps its verified export evidence across ledger reloads, but the CLI and
handoff label it **verified unchanged snapshot** and offer nothing to apply.
An edit followed by a review still exports the earlier edits against the original
revision. Review text is evidence to read, not an automated approval gate.

Captain reads a passing task's `answer.txt` whole, up to 8,192 bytes. The task
pilot writes the worker's last text there in UTF-8. A longer answer keeps its
last bytes within that limit, cut on a character boundary, after a first line
such as `[cut 1234 bytes]`. A blank answer is written empty, without that line.
A task whose answer is missing, unreadable or longer fails instead of landing
without it. For an answer that is too long the error gives its size, the limit
and the file's path; otherwise it gives the read error and the task's record
folder, which is kept. A review whose answer is empty or only whitespace, after
a `[cut N bytes]` line if it has one, fails too, with its record folder: its
findings are what it delivers. An edit whose worker wrote no report still lands,
because its verified patch is what it delivers; if it meets a conflict, the
director's brief says "(the worker wrote no report)". An attached turn's answer
is not cut, and fails the turn the same way.

## Tool inputs and prompts, exactly

Two things used to be cut short. Both are recorded in full now.

- **The exact tool input.** The tool line in the log stays one short line for
  the TUI. Under it an `input:` line holds the whole input: the full command,
  the full argument object. It is masked like everything else
  ([SECRETS.md](SECRETS.md)) and cut at 16 KiB with a `[cut N bytes]` marker.
  The agent CLI's own transcript (Claude Code under `~/.claude/projects/`,
  Codex under `~/.codex/sessions/`) is still separate; Captain does not link
  to it yet.
- **The exact prompt each worker received.** Every worker run writes
  `runs/<run-id>-<leg>.prompt.md` beside its log. It holds the whole prompt as
  the worker got it: the first dispatch, a reroute after a leg failed, a gate
  repair, an escalation and a stage assignment. It is masked, written with
  mode 0600 and cut at 256 KiB with the same marker. The log's header names
  the file. The log's `task:` line stays a short peek, so the Last Runs feed
  does not fill up with prompt text.

One more thing to know when reading "files changed" for a solo turn: it is the
working tree against `HEAD` after the turn. Edits you had not committed before
the turn show up too, and anything the worker committed itself does not.

## Privacy

These files hold your prompts, the agents' answers and your diffs, in plain
text. Secrets are masked before they reach a provider ([SECRETS.md](SECRETS.md)),
but the local records are written from what the worker said and did on your
machine, so treat `~/.captaincode/` like your shell history.
