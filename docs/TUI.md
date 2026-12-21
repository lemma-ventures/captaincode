# TUI cheat sheet

The words you type in a Captain session. The brain parses them before routing
without a model call. The grammar, the order in which readings are tried and the
rules for changing the language are in [LANGUAGE.md](LANGUAGE.md); `captain parse
"<line>"` prints how a line is read without sending it. Tasks, workflow compilation and memory distillation still
use models. `/captain` prints the short version in the TUI
(`cmd/captaincode/brain_help.go`); the shell commands are in [CLI.md](CLI.md).

A bare prompt is routed: triage, the director's pick, a worker, an assessment.
Everything below narrows or steers that.

## Pick who runs it

| Word | What it does |
|---|---|
| `/claude` `/codex` `/codex-cli` `/cursor` `/grok` `/grok-max` `/gemini` `/carbon` `/deepseek` `/ds-flash` `/kimi` `/glm` `/minimax` `/mistral` `/mimo` `/kolibri` `/qwen` `/step` `/gpt-oss` `/ds4-flash` `/luna` `/free` | Force one leg for this turn (`captain legs` lists yours; a leg added with `captain legs add` gets its word after `captain init`) |
| `/<leg>-cli` `/<leg>-openrouter` `/<leg>-opencode` | The same leg, named by its route: `-cli` is the vendor's own CLI on this host, `-openrouter` is opencode through OpenRouter, `-opencode` is opencode on the provider's own credential. `/claude-cli` is `/claude`, `/luna-cli` is `/luna`, `/grok-opencode` is `/grok`, `/deepseek-openrouter` is `/deepseek`. A leg whose id already names its route (`/codex-cli`) has no second word. Words appear in the TUI after `captain init` |
| `/grok-cli` | Named-only route: Grok Build (`grok -p`, its own `grok login`). `/codex`, `/luna` and `/codex-cli` all run through the Codex CLI on its ChatGPT login (10 November 2026). `CAPTAIN_GROK_CLI_MODEL` and `CAPTAIN_GROK_CLI_EFFORT` pin the CLI model and effort |
| `/frontier /fable <task>` · `/claude-cli /fable <task>` | Claude Fable 5.2 on the claude leg for this turn, through the local `claude -p` login. A bare `/fable` reads as `/claude /fable` |
| `/frontier <task>` | The legs inside the price band form the pool: Astra, Gemini 4 Neon and Claude Opus 5.5 on the 21 December 2026 index. High-complexity work uses the highest-performance eligible leg at xhigh. Other work can share the lane at high or xhigh effort. Max effort, Fable 5.2 and Carbon are `/max`'s. `/frontier /codex …` pins that leg instead. See the unreleased update below |
| `/team <task>` | The director plans an ensemble on one task and reviews it into one answer |
| `/team /quality <task>` / `/team /frontier <task>` / `/team /codex-cli …` | Bind the ensemble to the best-rated legs, or make one member binding; the director fills the rest |
| `/team /openshell <task>` | Sandbox-only team: the tool-less director splits the task into 1-4 assignments that run as one parallel OpenShell stage (experimental; see [CONFIGURATION](CONFIGURATION.md#openshell-workers)) |
| `/quality` (`/best`) · `/speed` (`/fast`) · `/save` (`/cheap`) | A preference for this turn, before or after a leg prefix. `/quality` takes turns across the legs within 85% of the best by blended quality, at high effort, leaving the frontier-class legs (`codex-cli`, `grok-max`) to `/frontier`; `/save` across the open-weight legs that clear the quality bar, each on its own model at medium effort rather than its flash sibling (the whole ladder only when no open-weight leg is open); the director picks inside `/speed` |
| `/oss` (`/open`) | Open-weight models only |
| `/deterministic` (`/det`, `/adi`) | Only legs green in the Agentic Determinism Index, pinned to the measured serving tuple ([ADI.md](ADI.md)) |
| `/noslop` | Plain-writing rules for every worker of the turn, OpenShell sandboxes included. On by default; this word brings them back when `CAPTAIN_WORKER_NOSLOP=0` or a set `CAPTAIN_SKILLS_ALWAYS` drops them |

Modifiers compose in any order: `/oss /repeat 5 <task>`, `/team /deterministic <task>`, `/noslop /openshell <task>`.

A turn that starts with a `/word` captain does not know is refused before anything is sent, with the nearest commands: "/fontier is not a command - nothing was sent. Did you mean /frontier?". Remove the slash to send the text as is. The brain and the plugin enforce the same list, so another API client cannot bypass the check. opencode's own commands and your custom command files are never refused.

The shared opencode list is: `/agents`, `/clear`, `/compact` (`/summarize`), `/connect`, `/debug`, `/details`, `/diff`, `/editor`, `/export`, `/help`, `/init`, `/mcp`, `/mcps`, `/models`, `/move`, `/new`, `/review`, `/sessions` (`/resume`, `/continue`), `/share`, `/unshare`, `/skills`, `/status`, `/themes`, `/thinking`, `/undo`, `/redo`, `/update` and `/warp`. A bare `/help` opens opencode's help dialog; use `/captain` for Captain's cheat sheet. `/exit` (`/quit`, `/q`) exits opencode, so `/q` is not a Captain quality command in the TUI.

`/private` reviews the private-names list: what captain added on its own, the names it suggests from the folders you work in, grouped by project. `/private add <names>` keeps names out of public repositories, any word included; `/private dismiss <names>` stops a suggestion; `/private remove <names>` takes a name off the list. Nothing in it reaches a worker or a model.

**Unreleased, 10 November 2026:** `/carbon` runs Gemini 4 Carbon through paid
OpenRouter and joins `/frontier`. High-complexity frontier tasks select by
performance before rotation or speed. Since 14 November, Carbon takes medium
work at most; `/carbon` still forces it. Fable 5.2 is a model of the claude leg,
not a leg: `/max /claude-cli` and `/fable` run it (captain picked it on its
own for high-complexity work until 21 December 2026), and the run line reads
`claude-cli:fable-5.2@effort:max`. A Fable limit or the spend
cap reruns the turn on Opus and keeps Fable closed until it resets.

Other frontier work, `/quality` and `/save` can share turns among eligible
legs within 85% of the lane's best. Forced legs keep the user's choice.
See [CONFIGURATION.md](CONFIGURATION.md#lanes-frontier-quality-save-speed).

## Steer the director

| Word | What it does |
|---|---|
| `/captain director` (or `status`) | Who directs, why, and how much each judge has worked lately |
| `/captain <leg>` | Pin a judge leg as director |
| `/captain frontier` · `quality` · `auto` · `reset` | Best-ranked judge · best of tier 2 · least-used capable · back to the default |
| `/captain more <axis> [N%]` / `/captain less <axis> [N%]` | Raise or lower one axis of the routing mix: 5 points bare, or N% of its current share (20% more of 20% is 24%). Repeats compound; the other axes fund the change |
| `/captain oss=20% frontier=30% …` | Set the mix directly; unnamed axes scale to fill the rest |
| `/captain targets` (`target`, `mix`, `balance`) · `/captain mix reset` | Print the mix · back to the default |

The axes are `frontier`, `quality`, `cheap`, `fast`, `oss` and `deterministic`
(`speed`, `save`, `open`, `det` also work). Unset, the mix is
frontier=quality=cheap=fast=oss=20% and deterministic=0, and it does not steer.
Once saved it biases unprefixed turns toward legs that close the gap; a
modifier on a turn still wins, and `CAPTAIN_STEER=0` turns the bias off. Every
mix command prints the targets.

## Chain work (Captain Workflow Language)

| Form | What it does |
|---|---|
| `/grok analyse X > /codex review it` | `>` (or `then`, `->`) runs stages in sequence |
| `/grok fix A + /cursor fix B` | `+` (or `and`, `&`) runs legs in parallel inside a stage (max 4) |
| one task per line | Also fans out in parallel |
| `/grok review X > /codex` | A bare leg refines the previous stage's output |
| `… gate: <cmd>` | Last line of the first paragraph only; first executable must exist or be a shell builtin. Exit 0 passes (one repair retry). Use `sh -c` for shell expressions. |
| `/wf <english>` (`/workflow`) | Compile plain English into a workflow and preview it |
| `/run wf_x` (`/wfrun`) | Run a compiled workflow |
| `/wf save <name> <expression>` · `/wf run <name>` · `/wf list` | Named workflows |
| `/team research X > /codex implement it` | A **program**: `>` before `/team`, `/repeat`, a lane word or `(` chains whole turns. Each step reads the end of the step before |
| `( … )` | Groups steps: `(/repeat 4 …) > /claude review`. `(/codex draft) > /claude review` is two turns, each with its own answer |
| `/repeat N <steps> until: <cmd>` | Loops until the command exits 0 (checked before each round); a loop that ends with the check failing has failed |
| `A \|\| B` | Runs B only when A failed: an error, a gate still failing after its repair, a loop whose `until:` never passed |
| `/wf parse <program>` | Shows how captain reads a program and how many turns it can run. Runs nothing |

A connector counts only when a command follows it, so prose is never
misread: `then` and `and` join legs only, never whole turns. A program runs
on the `/repeat` machinery (`/repeat watch`, `finish`, `abort`, `captain stop`),
with one budget of 100 turns (`CAPTAIN_REPEAT_MAX`) for all its loops and
steps. Only a typed prompt starts one: `captain send` refuses loops and
programs. Grammar, limits and failure rules:
[WORKFLOW_LANGUAGE.md §11](WORKFLOW_LANGUAGE.md#11-programs-groups-chains-loops-and-fallbacks-level-2).
How LangGraph, CrewAI, AutoGen and others map onto programs:
[ORCHESTRATION_MAPPING.md](ORCHESTRATION_MAPPING.md).

```captain
/team research the API > /codex implement it > /claude review the diff
/repeat 10 /codex fix the failing tests until: go test ./... || /claude explain why the tests still fail
/frontier write the spec > (/repeat 4 /codex implement the next item gate: go test ./...) > /claude review the diff
```

## Run things in the background

| Word | What it does |
|---|---|
| `/repeat N <task>` | Repeat until N rounds (no N = until stopped); rounds stream in that turn. `… until: <cmd>` also ends the loop when the command exits 0. A round does not start while a decision record for the repository is pending or running (up to 30 min); the watch ends if that record is queued behind it. Each round starts from the roadmap brief of the repository it runs in. Before a later round, the loop stops and says why when nothing on the roadmap can start; a new `/repeat` runs one more round. `CAPTAIN_BRIEF_EVERY=0` turns this off |
| `/repeat status` · `show` · `watch` | Loops in this folder · what recent rounds did · follow a loop live |
| `/repeat stop` (`finish`, `wrapup`) · `/repeat abort` | End after the current round · kill it now |
| `/parallel <task>` | Run a second task beside this chat; `/parallel show`, `status`, `stop`. Typed while a turn runs, it starts at once instead of waiting in the queue |
| `/btw <note>` | Tell the running worker more (claude and the opencode legs take it mid-run; codex-cli does too on its default app-server transport; cursor, or codex with `CAPTAIN_CODEX_TRANSPORT=exec`, get it as the next turn) |
| `/interrupt [reason]` | Stop the running worker and keep its work: a handoff (done, left, how to resume) or a marked partial |
| `/accept [note]` | Record the last task this session started as accepted (the reviewer is `tui:<OS user>`) |
| `/reject <reason>` | Record the session's last task as rejected |
| `/correction <minutes> [reason]` | Record correction minutes on the session's last task |
| `/regressed <reason>` | Mark the session's last accepted task as regressed |
| `/roadmap` · `/roadmap board` · `/roadmap <ID>` | Where the work stands, with no worker: the brief of the last runs, the five-column board, or one item. Captain also shows a brief after every 5 finished runs and at the end of a `/repeat` loop (`CAPTAIN_BRIEF_EVERY`) |

`/repeat` control words take an optional `last`, `all` or `rp_…` thread id. Anything
wordier is a task: `/repeat watch the queue` repeats that task.

The outcome words act the moment they are typed (they never queue behind a
running turn) and act on the last task **this session** started, whatever its
state. The sidebar shows that task's outcome: pending, accepted, rejected or
regressed. `captain outcomes <task>` prints the full record.

## Two TUIs on one repository

Run `captaincode.sh new [name]` in the repository to open another TUI on it. The
TUI opens in its own git worktree, `<repo>/.worktrees/tui-<name>`, on the branch
`tui/<name>`, which starts at the current commit. If you leave out the name, the
current time is used. Running the command again with the same name reopens that
worktree. A second TUI in the same folder would share the first one's inbox and
write to the same files, so `new` always uses a separate worktree.
The worktree links `.env` and `.euclid` to the main checkout's copies, so both
TUIs use the same settings and the same project memory. A link is made only when
git ignores it.

Every worker prompt lists the other TUIs open on the same repository on this
machine. For each one it gives the folder, the branch, the task running there
and the files with uncommitted changes. A worker leaves those files to their
TUI. Before it takes something both TUIs could need (one of those files, the
main branch, a lockfile, a shared config), it warns each TUI that has a worker
running. The warning is a one-way `/btw [sibling notice]` sent with `captain send
--cwd <folder>`. A TUI that gets a notice acknowledges it and does not reply.
`CAPTAIN_WORKER_SIBLINGS=0` removes this section from worker prompts.

## Inbox

Click **inbox** in the right panel to review held messages for this folder.
Select a message to read its full text, sender, destination, and screening findings.
Choose **Release…** or **Drop…**, then confirm. Release queues the message for
its session and keeps sent-turn restrictions. Drop deletes it without running it.
The command palette also has **Inbox: release or drop messages…**. Use **Refresh**
to update the list. Press **Esc** to close it without changing messages.

## Settings & memory

| Word | What it does |
|---|---|
| `/init` | Regenerate worker permissions (web, edits, bash; `.env` stays denied) |
| `/context status` · `publish on\|off` · `consume all\|none\|<path>` · `scrub` · `forget` | Cross-project context sharing (off by default) |
| `/euclid status` · `/euclid distill [apply]` | Euclid memory: your brains, and register edits from the run journal ([EUCLID.md](EUCLID.md)) |
| `/captain` (`/captain help`) | The short cheat sheet. A bare `/help` opens opencode's help dialog |

## While a turn is streaming

The TUI queues what you type until the turn ends, so no `/…` word reaches the
brain mid-stream. Press **Esc** to free the input, or use the shell (`!` in the
TUI, or any terminal):

| Command | What it does |
|---|---|
| `captain kill [--loops]` | Stop the run in flight; `--loops` also ends `/repeat` |
| `captain stop` | End a `/repeat` loop after the current round |
| `captain status` / `captain watch` | What is running now |
| `captain runs` / `captain show <id>` | Every run, with full output |
| `captain send "<prompt>"` | Queue a prompt into this folder's session |

## OpenCode 2 frontend controls

The new frontend sends `/btw` and `/interrupt` only to its active session turn.
An idle session cannot send a folder-wide interrupt.

`/rename <title>` changes the current session title without a worker call.
With no title, it uses the workspace name and a recent prompt.

Repeat and program work remains detached. Esc stops watching. It does not stop
that work. Use `/repeat status` to find the thread ID, then use
`/repeat finish rp_<id>` to finish the current round or `/repeat abort rp_<id>`
to cancel it. The new frontend requires an exact ID for these operations.
The legacy CLI retains its existing folder-wide controls.

The scoped HTTP operation is `POST /v1/repeat/ctl?thread=<id>&cwd=<absolute-path>`.
Its JSON body contains `word` and optional `arg`. If supplied, `arg` must equal
`thread`. An invalid ID, unknown thread or workspace mismatch cannot select
another thread. New repeat and program IDs contain 128 random bits.
