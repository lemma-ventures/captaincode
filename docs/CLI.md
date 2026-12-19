# CLI cheat sheet

Commands registered by the Go binary (`captain` / `captaincode`). This page is
the shell CLI; the TUI's `/…` control words are in [TUI.md](TUI.md).

## Run a task

| Command | What it does |
|---|---|
| `captain "<task>"` | Route one task: triage, pick a leg, run it, assess it |
| `captain with <leg> "<task>"` | Force one leg for this task. A route word names the same leg (`with grok-opencode`, `with claude-cli`; see [TUI.md](TUI.md)) |
| `captain --prefer quality\|speed\|save "<task>"` | A preference the director picks inside |
| `captain --until "<cmd>" [--max-iters 5] "<task>"` | Loop until the shell command exits 0 |
| `captain --no-manager "<task>"` | Skip the director; pure heuristic ladder |
| `captain` | Interactive REPL in a terminal (`/new`, `/why`, `/quota`, `/stats`, `/calibrate`, `/roles`, `/ui`, `/quit`) |

The TUI is the everyday surface; its `/…` words are in [TUI.md](TUI.md).

## Private source review

`captain review capture` reads a bounded source archive without extracting it.
`captain review run` calls an explicitly allowed model without tools. It supports
local loopback model servers and HTTPS providers from local or cloud hosts.
Use `captain review --help` and [the runner contract](REVIEW-RUNNER.md).
This command uses a separate profile and does not start or restart the brain.

## Setup & health

| Command | What it does |
|---|---|
| `captain doctor` | Build identity, toolchain pins, capability probes, leg readiness |
| `captain doctor --rehearse` | Clean-machine install/upgrade/rollback rehearsal (M1.1) |
| `captain init [--check]` | Write opencode worker permissions, the `captain` provider, the slash commands and the `~/.config/captain/env` scaffold; `--check` reports what would change (exit 3) without writing |
| `captain upgrade [--check] [--no-restart]` | Update claude, cursor-agent, opencode and captain with each tool's own updater; restart services only when nothing is running |
| `captain upgrade --models [--apply]` | Model pins the ranking flagged as outdated, against today's feed; `--apply` writes them to the registry overlay. `CAPTAIN_AUTO_UPGRADE=models` writes the same pins when the brain is idle |
| `captain legs` / `legs list` | Active legs: transport, model, price, prior, context |
| `captain legs caps` | Declared capabilities per leg |
| `captain legs add <id> <provider/model> [--prior N --note … --display … --aa slug --vision --ctx N --price-in X --price-out Y --transport t --frontier --subscription]` | Add or update a leg in `~/.captaincode/legs.json` (OpenRouter price and context fetched when omitted); `captain init` then adds its TUI entries |
| `captain legs remove <id>` | Drop an overlay leg, or disable a compiled one |
| `captain legs reopen <id>` | Lift a leg's cooldown now (credits topped up, an outage over) - no restart |
| `captain priors` / `priors sync [--apply]` | Active quality priors and their source; propose refreshed priors from the Artificial Analysis coding index, `--apply` writes `priors.json` |
| `captain priors refit [--apply]` | Move each prior toward the cross-vendor judges' mean measured here (30% of the gap, at most 0.5); the brain does it weekly |
| `captain adi` / `adi refresh` | ADI standing per leg (green, red, not measured) and green tuples no leg serves; `refresh` fetches the feed now |
| `captain state [--last] [<folder>]` | The per-folder TUI state directory (history, model, preferences); `--last` prints the newest session id |
| `captain link add <dir> [--queue] [--references off\|note\|run]` / `references <dir> off\|note\|run` / `auto queue\|active\|off` / `off [<dir>]` / `map <dir> <project-id>` / `unmap <dir>` / `pair [--ca <file>] [--wait <duration>] <hub-url>` / `unpair` / `status [--json]` | What this machine offers to one hub: opt a folder in, drop one (or all), bind a linked folder to an existing hub project id or clear that binding, pair with a hub and approve the printed code on its web page, drop the hub pin, then see the key fingerprint, machine id, hub state and list. `pair` needs `https`, verifies the hub certificate and pins the hub's key for every later reply; `--ca` trusts a hub on a private certificate authority and `--wait` bounds the wait (default `4m`, `0` does not wait). `--queue` holds prompts until a keyboard is free. `auto queue` (or `active`) links every folder that has a presence label (`captain presence link`) in that mode, without `add` for each; removing a label or `auto off` unlinks it again, and folders linked with `add` keep their own mode. `status` marks the folders linked through their label. `references` sets what the brain does with a reference the hub routes to the folder: `note` holds it for you (default), `run` queues it as a turn for the folder's open TUI, `off` refuses it ([PRESENCE.md](PRESENCE.md#hub-references)); `status` shows each folder's mode. Mapping is terminal-only and does not assert ownership: the hub checks that the paired account owns the id before it accepts presence. Terminal only (F6 steps 1-2 and folder mapping) |

## Local small calls

`captain local qualify` runs the three-round qualification suite.
`captain local status` shows its saved result. `captain local title|commit|digest`
reads text from stdin. These helpers have no coding tools. See
[Small calls and efficiency evidence](SMALL_CALLS.md) for setup and limits.

## Routing & decisions

| Command | What it does |
|---|---|
| `captain director` / `director <leg>` / `director reset` | Show or switch the director ladder |
| `captain why [--share] [--days 7,30] [--export <file>\|-]` | Last routing decision; frontier share of automatic decisions over trailing windows; or the routing dataset, prompt text replaced by its SHA-256 (P7 step 1) |
| `captain quota` | Observed/inferred quota per leg |
| `captain budget` | Per-task budgets (attempts, cost, mode, stopping reason) |
| `captain stats` | Aggregate ledger stats |
| `captain jev` / `jev classify <task>` / `jev ask --state … --questions …` | The jev decision leg (TypeSafe System One): probe, the triage questions with their probabilities, any typed question. `--open` asks the open backend instead |
| `captain jev shadow [--point p] [--backend name] [--target 0.9] [--min 20]` | The shadow record as a calibration: how often jev agreed with captain per decision point, by confidence, labelled with the tasks' outcomes, and the bar each point could be gated at |
| `captain jev conform [--open] [--json] [--for caps]` | Does this backend answer captain's questions? A fixed suite whose answers are not in doubt, reported per capability (triage, route, keep, gate, supervise). Exits 1 on any unusable capability |
| `captain leakcheck --staged` / `--message-file F` / `--range A..B` / `--pre-push` / `FILE...` | Refuse text that names a private project, paper, person or tool listed in `~/.config/captain/private-names` (one name per line, kept outside every repository; `CAPTAIN_PRIVATE_NAMES` moves it). Exit 3 lists each hit. The captaincode repository's git hooks run it on every commit, commit message and push; the launcher turns them on (`core.hooksPath .githooks`) |
| `captain private-names` / `add\|dismiss\|remove NAME...` / `suggest [DIR]` | The list leakcheck reads: what is listed and what is waiting, add or take off names, dismiss a suggestion for good, or run the curation pass on a folder now. In a TUI, `/private` does the same |
| `captain gate --status` / `--check "<cmd>"` / `--report [--target 0.9] [--min 20]` | The action gate at the tool boundary: what it would do right now, one command screened by hand, and the screenings read as a calibration |
| `captain gate --hook` / `--tool <name> [--cwd dir]` | The hook bodies: Claude Code `PreToolUse` (hook JSON in, hook JSON out) and the opencode plugin's call (tool arguments as JSON on stdin; exit 3 refuses) |

## Watch & control runs

Run controls reach the brain over HTTP and work while a TUI turn streams.
`runs` and `show` read local history; `ui` attaches to the worker server.

| Command | What it does |
|---|---|
| `captain status` / `captain watch` | The live (or last) workflow checklist once, or redrawn until it ends |
| `captain runs [-n 20] [--leg l] [--kind solo\|team\|workflow\|frontier] [--grep text] [--failed]` | Run history (alias `history`). Each row names the model as `harness:model@effort`, the same line as Last Runs. A frontier turn shows claude or codex-cli, not the lane. |
| `captain show [<id>\|last]` | One run with its full output |
| `captain roadmap [--cwd DIR] [--brief] [--item ID] [--all] [--runs N] [--json] [--save] [--summary [--fresh]]` | Where the work stands: the repository's roadmap as a five-column board, then the brief of the last runs. It reads files and starts no worker. `--summary` writes the roadmap summary now, with one model call ([below](#the-roadmap-board-and-the-brief)) |
| `captain kill [--loops]` | Stop the worker run in flight; `--loops` also ends `/repeat` threads |
| `captain stop [--finish\|--abort] [--all]` | End this folder's `/repeat` loops after the current round (`--abort` drops the round, `--all` every folder) |
| `captain parse "<line>"` | Print how captain reads a line — its parse tree — without sending it |
| `captain inbox` / `release <id>` / `drop <id>` / `open [folder\|--all]` | The sent prompts the injection screen held: what it found, and the choice to deliver or delete each one; the folders whose inbox the tripwire closed, and reopening them ([SECURITY.md](../SECURITY.md#messages-between-captains-and-prompt-injection)) |
| `captain audit [--since 24h]` | Checks what workers did - guard refusals, releases published without a request, commits whose CI failed - and penalizes each new finding once (the run is reviewed `reject` by `audit`). The brain runs it every `CAPTAIN_AUDIT_EVERY` |
| `captain jail --cwd <dir> -- <command>` | Runs one shell command in the OS sandbox a sent turn's commands run in: no network, writes in `<dir>` only, no credentials. The sent-turn policy rewrites commands into this form |
| `captain send [--reply <token> \| --cwd <dir>] [--leg <leg>] [--from <who>] "<prompt>"` | Hand a prompt to a TUI: its sidebar submits it into the session as if typed (a watcher, a cron, a script can drive a TUI). `--reply` (or `CAPTAIN_REPLY`) takes the token a worker's prompt gives it, and delivers to the session that worker's turn came from, even after a brain restart. `--cwd` sends to the TUI open in a folder, including another project's. It refuses a prompt that starts a loop or a program (`/repeat`, `( … )`, `\|\|`, `until:`): only a typed prompt starts one. A folder accepts at most `CAPTAIN_INBOX_QUOTA` (5) of them between two turns the user types |
| `captain ui` | Open opencode's own TUI on the worker sessions (`opencode attach`) |

### The roadmap board and the brief

`captain roadmap` answers "where are we?" from records that already exist. It
starts no worker, calls no model and needs no brain. Measured on the
development Mac (29 November 2026): 1.9 to 2.4 s on this repository's roadmap
(328 KB, 44 items, 68 revisions), with the landing check of three
repositories.

**The board.** It reads `docs/ROADMAP.md` and `ROADMAP.md` (or the documents
that `.captaincode/roadmap.json` lists as `{"docs": [...]}`). A table counts
when it has a `Status` or `State` column, or the lifecycle columns
`Formalized`, `Specified`, `Implemented`, `Tested`, `Released`. Each row goes
to one of five columns:

| Column | A row goes here when its status opens with |
|---|---|
| Backlog | `proposed`, `planned`, `not started`, `deferred`, `next`, `after X`, or `blocked` on something that is not a person |
| On-going | `in progress`, `started`, `partial`, `steps 1-2 done` |
| Done | `implemented`, `built`, or `done` with a release or acceptance still owed |
| Human review | `needs you`, `awaiting approval`, `blocked` on the owner, or an open decision in the register names the row |
| Completed | `done`, `closed`, `merged`, `released`, `landed` |

`--item ID` prints why a row is in its column. A status with no state word is
placed and marked `status unclear`. A table that has IDs and no status column
is not guessed at: the board names it, so you can add the column.

A plan with numbered steps works the same way. A `Step` column holds the IDs
(`1`, `2`, ...), a heading such as `### Step 5 - Pinned bundle` is the
specification of row 5, and a status such as `not started; after steps 5 and
6` says what the row waits for. A document can hold a second table with a
`State` column that is no plan (an inventory, a comparison). The config keeps
the tables under the headings you name:

```json
{"docs": ["docs/ROADMAP.md", {"path": "docs/PLAN.md", "under": ["3. Steps"]}]}
```

**The history.** The board replays the document through its git commits.
Each item carries the dates it changed column, and a change that is not
committed shows as such. A history larger than 96 MiB is replayed from its
newest revisions; the board says how many older ones it did not read.

**The references.** Each item lists what its row and its spec section name:
decisions, commits, documents and files. A commit whose subject names the
item's ID is added, with the files it changed. These are the parts of the
repository the item involves.

**The brief.** It covers the last 10 finished runs of the repository
(`--runs N`): what is on-going, which items changed column, which items the
runs named, where they read or changed files, what each run did, what waits
for you, what can start next, and what is built and not landed.

- **The runs of the repository.** A run in a linked worktree counts: a
  workflow stage and a sibling TUI run in one. The run journal entry names the
  main checkout, so the run stays with its repository after the worktree is
  removed. In a linked worktree the board reads that checkout's documents and
  the repository's runs, decisions and briefs.
- **What the runs did.** One line per run, newest first. `did` is captain's
  digest of the run: the two sentences a `/repeat` loop writes after each
  round, saved since this version. `said` is how the answer opens. A
  streaming worker opens with its plan, so the brief does not call that a
  result.
- **Not landed.** For this checkout, and for up to three repositories beside
  it that the last runs worked in: the changed files and the new files that
  are not committed, and the commits that no remote branch holds. The board
  runs `git status` and `git rev-list` there. It reads no file of those
  repositories and writes nothing. A run older than 14 days names no
  repository.

It adds a line under `Look at this` when the runs and the roadmap part ways:

- no item changed column in 5 or more runs;
- 70% or more of the runs name no roadmap item;
- 70% or more of the runs read or changed files in one folder or in another repository;
- every open item waits for you, is blocked or is only proposed;
- an on-going item has not moved in 14 days and no run names it;
- a listed repository holds 25 or more files that are not committed, or 10 or
  more commits that are not pushed.

In a TUI, `/roadmap` prints the brief, `/roadmap board` the board and
`/roadmap <ID>` one item. The brain also writes a brief after every 5 finished
runs in a repository and at the end of each `/repeat` loop, with up to five
plain sentences from the compaction leg on top of the facts
(`CAPTAIN_BRIEF_EVERY`, `CAPTAIN_BRIEF_NARRATIVE` in
[CONFIGURATION.md](CONFIGURATION.md)). Briefs are saved in
`~/.captaincode/briefs`, one private file per repository.

A `/repeat` round starts from the current brief of the repository that round
runs in. A task that names one other repository reads that repository. A
mention, two names, or a decision record keep the folder the loop started in.
A name in the brief, the round contract, the decision list, or an earlier round does not move the worker. Routing keeps the task only. A word in that record does not grant a publish, a lane, a pool, or a skill. The record does not make the round a title, a route word in it stays as written, and a round is not replaced by an abandoned answer of the same task. A line in the decision list or an earlier round is indented, so it cannot pose as a captain instruction. A captain, system, or assistant marker in that record is rewritten. A lookalike letter, a fullwidth bracket, or an invisible prefix is rewritten the same way.
The round takes the next item that does not wait for you. The loop stops and
says why when nothing can start:
every open item waits for you, is blocked, waits on another item, or is only
proposed, or every item is completed or already built. A new `/repeat` runs one more round.
`CAPTAIN_BRIEF_EVERY=0` turns that start and that stop off.

Captain also writes the repository's roadmap summary,
`.captaincode/roadmap-summary.md`: the big picture, what was done recently,
what comes next, the threads of work, and one note per open item on how it
fits. A board page shows it above the board. After every 10 finished runs in
a repository (`CAPTAIN_SUMMARY_EVERY`), the brain gives a model the facts -
the board, the runs and the commits since the summary last changed, and the
summary as it stands - and lays the sections and the cards it gets back over
the file. A repository with a roadmap and no summary gets its first one the
same way. One call writes at most 40 cards; later refreshes add the items
that still have none. A card for an item the board does not have is dropped,
and so is a link to one. In a public repository, a summary that names a
private project is not written (`captain leakcheck`). The file is written in
the checkout and not committed: a worker commits it with the work it
describes.

`captain roadmap --summary` writes it now; `--fresh` writes it anew instead
of updating it. The command asks the running brain. When the brain is not
running, or is older than the command, the command writes the summary
itself through the opencode serve, and that call is not on the ledger.

`--json` prints the whole board (`"schema": "captain.roadmap.v1"`). A program
that may hold an older `captain` must check the binary for that string before
it runs `captain roadmap`: an older binary reads the word as a task.

## Skills

| Command | What it does |
|---|---|
| `captain skills` / `skills list` | The vetted shelf: what is synced, from which commit, under which license |
| `captain skills sync [--source r] [--commit sha] [--only a,b] [--allow-scripts a,b] [--dry-run]` | Fetch a first-party catalog (`anthropics/skills`, `openai/plugins`, `cloudflare/security-audit-skill`) at a named commit, vet it, hash it into `skills.lock` |
| `captain skills select "<task>"` / `stage [--dir d] "<task>"` / `unstage [--dir d]` | What would be stocked for a task and why; stage or clear that shelf by hand |
| `captain skills verify` | Recompute every locked hash against disk (exits 3 on drift) |
| `captain skills report [--json] [--skill <name>]` | Most stocked, most used, best graded - and the director's notes on one skill |

## Services & plumbing

The launcher runs these; you rarely call them by hand.

| Command | What it does |
|---|---|
| `captain brain [--addr host:port]` | The brain: routing policy, the OpenAI-compatible endpoint the TUI talks to, the task API |
| `captain proxy` | The egress redaction proxy on its own (the brain runs one itself) |
| `captain redact [--restore \| --check <path> \| --hook \| --stats] [--source name]` | The redaction engine for the opencode plugin and Claude Code's `PreToolUse` hook: stdin masked (or restored) to stdout; `--check` exits 3 on a file a worker must not read |
| `captain blackbox check --snapshot <file>` | The offline security evaluator: one normalized action on stdin, one JSON result on stdout, no network, no credentials |
| `captain blackbox keygen --output <new-key-file> [--public <new-public-file>]` | Write one new raw Ed25519 signing key for the snapshot exporter: exactly the 64 bytes `blackbox export --signing-key` reads, one new regular file with mode `0600`, and optionally the base64 public key beside it. Prints the public key and a key id hint. The operator still chooses the pinned key id, trust root, graph and network at export time |
| `captain blackbox export --cache <ruleset.json> --id <id> --revision <rev> --key-id <id> --signing-key <file> --trust-root <root> --network <name> --store <dir> --output <new-file> [--paths <policy.json>]` | Import one upstream cache, sign its schema 2 envelope, verify it with the receiver, and accept it into the local store. The raw Ed25519 key file must be one regular file with mode `0600`. `--paths` adds the operator's local protected-path rules: a JSON array of `id`/`path`/`kind`/`severity` entries, one regular file with mode `0600`, at most 256 rules and 256 KiB, rejected on an unknown field, trailing data, duplicate id, unsafe id, invalid glob or null byte. Without it the `protected_path` category stays disabled (scope, not an omission). The result prints `path_rules`, the number of path rules in the envelope. Generation and sequence default to the next store generation. The output must not exist. No network call or enforcement |
| `captain blackbox hook [--snapshot <file>] [--mode audit|enforce]` | One tool event on stdin, one bounded record in `security.jsonl`. Audit records and never refuses; enforce additionally reports a refusal the host applies before the tool runs |
| `captain blackbox status` | The workspace security status: audit or enforce mode, whether the composed Claude hook is installed, snapshot identity and age, record counts by disposition, host and workspace, and the transports with no pre-execution hook. With no `CAPTAIN_BLACKBOX_SNAPSHOT` and a complete store pin set, the snapshot line names that authenticated store. A closed store says screenings fail closed and does not blame the unused legacy file. An explicit snapshot file still wins. Inside a sent-turn shell it says the enforcement settings are hidden |

### What every worker prompt carries

Solo, team, workflow-stage and `/frontier` workers get the same standing lines
after the task (a session title gets none of them):

- **A callback, not a promise.** A worker is one turn, so anything it leaves
  running (a watcher, a test gate, a long benchmark) cannot report by itself.
  The contract tells it to make that job's last step
  `captain send --cwd <dir> --from <leg> "<what landed>"` rather than promise
  to report later. `CAPTAIN_WORKER_CALLBACK=0` drops the line.
- **Security first.** Every change is written as one a security reviewer will
  read. Before adding or upgrading a library the worker prefers the standard
  library or a dependency the project already has; otherwise it confirms the
  exact package name and publisher on the official registry (typosquatted and
  hallucinated package names are live attacks), picks a maintained release,
  pins it in the lockfile and reads any install script before it runs. It
  names every dependency it added or changed in its final message. With the
  `security-audit` skill synced, the line also points at it - guidance mode;
  a full audit only when you ask. `CAPTAIN_WORKER_SECURITY=0` drops the line.
- **Private names stay private.** In a public repository the worker never
  writes the names of the owner's private projects, repositories, unpublished
  papers, people or internal tools, nor local paths that reveal them; it
  records incidents and examples with neutral names, and runs
  `captain leakcheck --staged` before committing. OpenShell sandboxes get the
  same line. With the `keep-private-names-private` skill synced, the line also
  points at it. `CAPTAIN_WORKER_PRIVATE_NAMES=0` drops the line.
- **Your standing rules.** Every Markdown file in `~/.captaincode/rules/`
  (every folder) and in `<folder>/.captaincode/rules/` (that folder only) is
  added after the lines above, in file-name order. A folder file with the
  same name replaces your file. Only regular files are read: a rule that is
  a symlink, or a rules folder that links out of the folder, is skipped, so a
  cloned repository cannot turn a private file into prompt text. One rule is
  cut at 8 KiB; all rules together stop at 32 KiB. OpenShell sandboxes get
  the same text. `CAPTAIN_WORKER_RULES=0` drops the block. Example: a
  `no-self-promotion.md` rule that keeps agents out of commit credits; the
  worker guard refuses such a commit as well ([SECURITY](../SECURITY.md#the-worker-guard-and-the-audit)).

## Evaluation & release (M1)

| Command | What it does |
|---|---|
| `captain eval validate <suite.json>` | Suite schema; fixtures are reproducible |
| `captain eval verify <suite.json>` | Non-vacuous fixture gate against pinned revisions |
| `captain eval plan <suite.json>` | The executions the suite would run |
| `captain eval run <suite.json> [--out <result.json>] [--only ids] [--json]` | Execute arms serially (paid) |
| `captain eval review <result.json> [--accept\|--reject <key> --by <name> --note … --amend]` | List or record blinded verdicts |
| `captain eval review <result.json> --export <dir>` | Export redacted review evidence and a separate 0600 alias key |
| `captain eval report <result.json>` | Acceptance / cost / latency table |
| `captain release manifest [--json]` | Every version an evidence run was produced against |
| `captain release compat` | The compatibility table |
| `captain release check` | Extraction checks on the release contract |
| `captain release report [--eval <result.json>] [--json]` | Full dated evidence report, optionally with evaluation totals (M1.5) |

## Tasks, MCP & hosts (M4)

| Command | What it does |
|---|---|
| `captain task plan "<prompt>"` / `submit "<prompt>"` | Plan a task or submit it for execution over HTTP |
| `captain task inspect <task-id>` / `events <task-id>` / `artifacts <task-id>` | Read task state, events or patch manifests |
| `captain task cancel <task-id>` / `resume <task-id> <attempt-id>` | Cancel a task or resume an interrupted attempt |
| `captain task fixture` | Run task API contract checks against a live brain (submits a test task) |
| `captain task mcp` | Stdio MCP server for the same seven operations |
| `captain host pi …` / `host jido …` | Host helpers against a live brain |
| `captain host cert [--host pi\|jido\|editor]` | Static certification checklist |
| `captain host cert --dynamic --brain <url>` | Five mutating gates against a named test brain |
| `captain host editor config <cursor\|vscode\|zed>` | Print one stdio MCP server entry with an absolute binary path |
| `captain cancel` / `lifecycle` / `resume` | Cancellation tree and recovery |
| `captain handoff [id] [--format json]` | Structured handoff brief |

## Outcomes & policy (M5)

| Command | What it does |
|---|---|
| `captain outcomes [<task-id>]` | Acceptance evidence, checks, corrections |
| `captain outcomes --settle` | Settle every outcome its evidence decides |
| `captain outcome <task-id> review <accept\|reject> --reviewer <name> [--note …] [--amend]` | Record a human verdict |
| `captain outcome <task-id> correction <minutes> [--reason …]` / `regression <reason> [--source …]` | Record the fix-up time, or a regression found later |
| `captain calibrate [--domain code\|editorial\|research\|general] [--json] [<leg>…]` | Quality/reliability estimates with uncertainty |
| `captain behaviour [--json]` | How each leg behaves here: host, speed per class, failures by cause, judges, rejected outcomes, the model each tier runs, and what needs a change. The brain rewrites `~/.captaincode/behaviour.json` and `reports/behaviour-latest.md` every `CAPTAIN_REPORT_EVERY` runs (50) and when a leg or host appears |
| `captain journal import <state.json>…` | Add the run events of older state files (`~/.captaincode/backups`) that the routing journal lacks |
| `captain roles` | Role economics roll-up: finished, accepted, rejected (including regressed) and unreviewed tasks; lifecycle success alone is not acceptance |
| `captain policy [--json]` / `policy show <id>` | Policy snapshots and one in full |
| `captain policy snapshot [name]` / `activate <id>` / `accept <id>` | Capture the current policy; make a snapshot active; accept it (what `rollback` returns to) |
| `captain policy canary start <candidate-id> [rate] [max-tasks]` / `canary stop` | Route a share of tasks through a candidate |
| `captain policy promote <candidate-id>` / `rollback` | Compare a candidate with the active policy per cohort (prints the `accept` command when nothing regressed); restore the last accepted snapshot |
| `captain policy distill [<out.jsonl>]` | Export the labelled routing history (one row per task) a small router would train on |
| `captain refine [--apply \| --rollback]` | Director-proposed overlay updates (leg notes, prior nudges) from the ledger; nothing written without `--apply` |

## Euclid (opt-in)

| Command | What it does |
|---|---|
| `captain euclid init [--repo]` | Scaffold `~/.euclid` or `<repo>/.euclid` |
| `captain euclid mcp` | Memory MCP (search/ask/recall/registers/note) |
| `captain euclid status` | Which brains are read/written, journal counts |
| `captain euclid check` | The launch check: main brain and local brain, filesystem only |
| `captain euclid ensure` | Launch step: every brain the folder reads exists and is freshly indexed |
| `captain euclid distill [--apply]` / `bootstrap [--apply]` | Propose register edits from the journal (or bootstrap a new brain from the repo's docs); `--apply` writes your write brain, never the shared one. Exits 1 when the brain's reply is cut off: the work may have finished, so check `captain euclid status` and the registers before running it again |
| `captain euclid learn [--max N] [--dry-run] [--root <dir>]` | Persona learning loop: fold the new journal and memory into the registers until a pass has nothing left, then rebuild the dashboard data |
| `captain euclid link <repo\|path\|url> [--related]` / `links [--apply]` | Declare a cross-repo link; list resolved links and proposals |
| `captain euclid corpus [--apply]` / `reindex` / `probes [--force]` | Corpus roots in `euclid.yml`; rebuild the index; regenerate the benchmark gold sets |
| `captain euclid share [--apply]` | Make the repo brain shareable: developer brains local, `notes/`, the fold workflow |
| `captain euclid fold [--dry-run]` | Fold promoted notes into the shared brain (what CI runs on main) |

Euclid is not the default install. Nothing under `.euclid/` is committed with Captain itself; a repository that commits its brain shares it through `captain euclid share` (see [EUCLID.md](EUCLID.md), *Sharing the brain*).

## Related docs

- [TUI.md](TUI.md) — the `/…` control words in a session
- [CONFIGURATION.md](CONFIGURATION.md) — env vars and `state.json` ledger
- [TASK_MCP_CONTRACT.md](TASK_MCP_CONTRACT.md) — task MCP fixtures
- [TASK_API_COMPATIBILITY.md](TASK_API_COMPATIBILITY.md) — HTTP task API
- [INSTALL.md](INSTALL.md) — toolchain pins and doctor sections
- [ROADMAP.md](ROADMAP.md) — M1–M5 status

Euclid search source options:

```sh
captain euclid search --doc "topic"          # project documents, no journals
captain euclid search --all-docs "topic"     # project documents and journals
captain euclid search --config "filename"   # tracked config paths, no contents
```

`--scope project|docs|config` selects the source set. `--include-journals` opts
into journals for project or document searches. Persona registers remain on
`read_register` and `recent_runs`; repository search does not append them.
