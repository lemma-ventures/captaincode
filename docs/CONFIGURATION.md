# Configuration

Captain Code reads three kinds of state: **config files** you own, **environment
variables** that override them, and **local data** it writes as it runs. Nothing
is sent anywhere; all of it lives under your home directory.

## Files

| Path | What it is | Written by |
|---|---|---|
| `~/.config/captain/env` | Environment for the brain and the workers it spawns. Loaded at startup. | `captain init` scaffolds it |
| `~/.config/captain/secrets.env` | Credential lines split out of env. Same loading rules; must be 0600. | `captain secrets split` |
| `~/.config/opencode/opencode.jsonc` | opencode's config: providers, models, worker permissions, the `captain` provider entries. | `captain init`, `captain legs add` |
| `~/.captaincode/legs.json` | Leg registry overlay - add, re-point or disable legs without a rebuild. | `captain legs add/remove` |
| `~/.captaincode/priors.json` | Quality priors per leg and domain. Optional: compiled defaults are used when absent. | `captain priors sync` |
| `~/.captaincode/leg_notes.json` | Per-leg steering notes shown to the director. | `captain refine` |
| `~/.captaincode/history/*.jsonl` | Append-only daily run transcripts (human-readable history). Not the durable ledger. | the brain |
| `~/.captaincode/runs/*.log` | Full worker transcripts. | the brain |
| `~/.captaincode/state.json` | Durable ledger: charges, decisions, quotas, budgets, task/attempt lifecycle, outcomes, handoffs, cooldowns. Saves merge append-only collections so concurrent CLI/brain writers cannot clobber each other. | the brain / CLIs that touch the ledger |
| `~/.captaincode/rules/*.md`, `<folder>/.captaincode/rules/*.md` | Your standing rules, added to every worker prompt. A folder file replaces your file of the same name ([CLI](CLI.md#what-every-worker-prompt-carries)). | you |
| `<repo>/.euclid/`, `~/.euclid/` | Local Euclid brains (gitignored; opt-in) - see [EUCLID.md](EUCLID.md). | `captain euclid init [--repo]` |

For what the run records hold and how to read them back (which agent got a
task, what it ran, files changed, the last error, the handoff), see
[RUN_RECORDS.md](RUN_RECORDS.md).

`XDG_CONFIG_HOME` is honoured for the config paths.

## Environment

### Routing

| Variable | Default | Effect |
|---|---|---|
| `CAPTAIN_DIRECTOR` | derived at `captain init` (claude when present; compile default grok) | Comma ladder; the **first** entry directs and is excluded from the worker pool. Later entries take over when the active director keeps failing. The first entry may also be a **mode** — `frontier`, `quality` or `auto` (see *The helm* below). |
| `CAPTAIN_DIRECTOR_WINDOW` | `14d` | The trailing window `auto` measures usage over (`Nd`, `Nw`, or a Go duration). |
| `CAPTAIN_DIRECTOR_AUTO_FLOOR` | `0.80` | `auto` only considers judges whose index is at least this fraction of the best judge's. |
| `CAPTAIN_DIRECTOR_TIER_BAND` | `0.10` | `quality` treats judges within this fraction of the best as tier 1 and picks the best below it. |
| `CAPTAIN_DIRECTOR_PICK` | on (`0` restores the plan) | On the director path the judge answers a **typed choice** over the value-ranked menu (`{"leg","class"}`) instead of writing a plan and a rationale: a few hundred prompt tokens, one call, no brief. Named legs (`/team`, "have grok and codex …") keep the plan path. |
| `CAPTAIN_DIRECTOR_PICK_TIMEOUT` | `8s` | The pick's cap; past it the menu's first row runs and the decision says so (`director pick failed … → value #1`). |
| `CAPTAIN_LANES` | on (`0` disables) | Enables the lane rules below. High-complexity `/frontier` work uses the highest-performance eligible leg. Other frontier work, `/quality` and `/save` can share turns. Off, `/frontier` is claude, `/quality` and `/save` go back to the director, and `/save` runs at low effort. |
| `CAPTAIN_LANE_WINDOW` | `40` | How many of a lane's recent turns the balancer counts. |
| `CAPTAIN_LANE_FLOOR` | `0.85` | A leg shares a lane when its score is at least this fraction of the lane's best (perf index on the frontier lane, blended quality on the others). |
| `CAPTAIN_DIRECTOR_SELF` | on (`0` keeps it off) | A **high**-class task's menu includes the judge's own leg when it takes tasks and is open, so the hardest work can reach the best model even when that model directs. Trivial and medium menus never carry it. |
| `CAPTAIN_ROUTING_POLICY` | `expected` | How the cheap path orders the eligible legs: `value` (quality − cost − latency), `expected` (cost per **successful** task over `(leg, effort)` arms, gated by `CAPTAIN_EXPECTED_MIN_LABELED`), or `bandit` (Thompson sampling over the same arms, gated by `CAPTAIN_BANDIT_MIN_LABELED`; falls back to `expected`, then `value`). Under a gate the arms are still scored and recorded on the decision; the value order runs. See *Learning* below. |
| `CAPTAIN_EXPECTED_MIN_LABELED` | `50` | Settled outcomes the routing history must hold before the expected-cost order is allowed to run. |
| `CAPTAIN_BANDIT_MIN_LABELED` | `200` | Settled outcomes before the bandit may act. |
| `CAPTAIN_SUCCESS_FLOOR` | `0.30,0.45,0.55` | Least estimated P(success) an arm needs per class (trivial, medium, high) to be dispatched to on the expected path. |
| `CAPTAIN_LATENCY_TOL` | `90s,10m,30m` | Per-class latency tolerance; an arm's observed duration past it scales its expected cost up. |
| `CAPTAIN_WINDOW_ALLOWANCE` | `90m` | Worker wall-clock a subscription's 5h window is assumed to hold. The **burn rate** against it is the quota term (0 idle → 1 spent), replacing the rate-limit flag alone. |
| `CAPTAIN_TRIAGE_SHADOW_RATE` | `0.2` | Share of confident tier-0 turns (above `CAPTAIN_TRIAGE_JEV_BELOW`) that ask jev beside the route, act on nothing, and record the comparison - the triage point had never been measured where the heuristic is surest. |

### The helm: choosing the director at runtime

`/captain <word>` in the TUI, `captain director <word>` in a shell, or `POST /v1/director {"director":"<word>"}` — one switch, persisted in `state.json`, so a brain restart keeps it:

| Word | Picks |
|---|---|
| `<leg>` (`claude`, `grok`, `glm`, `kimi`, `gemini`, `codex`, …) | That leg, pinned. Only **judges** qualify: claude (`claude -p`) and opencode-served pins run with tools off; `codex-cli` and `cursor` are agents and are refused. |
| `frontier` | The best-ranked judge by the performance index (today claude). |
| `quality` | The best of **tier 2**: the strongest judge below the top band (today glm; grok directs as grok-4.7 and ranks next). |
| `auto` | The least-used capable judge over `CAPTAIN_DIRECTOR_WINDOW` — usage is wall-clock seconds from the run history plus the ledger's director/review calls; a judge in a rate-limit cooldown is skipped; the standing pick keeps the helm unless another has used under 60% of its time. |
| `director` | Show the helm, the reason, the ladder, and each judge's recent usage. |
| `reset` | Back to `CAPTAIN_DIRECTOR` / the default. |

A mode re-resolves once a minute against the live ranking and usage; `grok` and `grok-max` count as one judge (same model, same credential).

### Routing mix

`/captain more <axis>`, `/captain less <axis>` and `/captain <axis>=N% …` set a standing target for unprefixed turns. Axes: `frontier`, `quality`, `cheap`, `fast`, `oss`, `deterministic` (`speed`/`save`/`open`/`det` are aliases). The command saves the mix in `state.json` and prints the targets.

Until one is set, the mix is `frontier=quality=cheap=fast=oss=20%`, `deterministic=0`, and that default does **not** move the ranking. A bare `more` or `less` moves 5 points. `more oss 20%` means 20% more than the current share (20% becomes 24%); the other axes fund the change so the mix still sums to 100. From 0, a percent is absolute, so `more deterministic 20%` leaves zero. Repeating compounds. `/captain targets` prints the mix; `/captain mix reset` clears it.

The director then prefers legs that close the gap between recent routes and the target (open-weight for oss, ADI-green for deterministic, frontier-class for frontier, and the cheap / fast / quality bands for the rest). An explicit `/quality`, `/speed`, `/save`, `/frontier`, `/oss` or `/deterministic` on a turn still wins. `CAPTAIN_STEER=0` keeps a saved mix from moving the ranking.

### Lanes: /frontier, /quality, /save, /speed

A stated preference names a lane, not a leg. Balanced lanes count their last `CAPTAIN_LANE_WINDOW` turns (`lane_runs` in `state.json`, recorded at dispatch). A lower-ranked leg goes next when it is a full run behind an equal share and scores within `CAPTAIN_LANE_FLOOR` of the best. A leg that keeps failing sits out unless every candidate does.

**Unreleased, 10 November 2026:** `/frontier` includes Gemini 4 Carbon (`carbon`), Claude (`claude`: Opus 5.5, or Fable 5.2 on high-complexity work), GPT-6 Astra (`codex-cli`) and Grok 4.7 (`grok-max`). High-complexity frontier work picks the highest performance score among eligible candidates, before rotation or `CAPTAIN_PICK`'s time rule. It uses max effort, fitted to the model's supported settings. The allowlist, cooldowns, capability checks, class caps and failure filter still apply. **14 November:** Carbon is capped at medium work (`max_class: medium`), so high-complexity `/frontier` work goes to Claude or Astra. Its long runs on that work kept failing with nothing kept: the idle watchdog killed it 19–23 minutes in, and Google rejected requests that end with a model turn (400). `/carbon` still forces it at any class.

**21 December 2026: `/frontier` is a price band, `/max` is the top of the line.** A `/frontier` turn runs the best-scoring leg whose cost stays near Opus 5.5's or GPT-6.3 Astra's, at xhigh effort at most. Max effort and the dearest models (Fable 5.2, GPT-6.3 Astra at max) are `/max`'s. The measure is Artificial Analysis's cost per task of its Intelligence Index, which folds list price and the tokens an effort spends into one number. The cap is the dearer of Opus 5.5 at xhigh and GPT-6.3 Astra at xhigh, plus 10% (`CAPTAIN_FRONTIER_COST_CAP` sets it in USD, `off` removes it). A leg the feed does not price stays in. On the v5.1 list of 21 December that gives:

| Leg | Model at /frontier effort | AA index | USD per index task | In the band |
|---|---|---|---|---|
| `codex-cli` | GPT-6.3 Astra, xhigh | 59 | 3.37 | yes |
| `neon` | Gemini 4 Neon, xhigh | 59 | 7.52 | yes |
| `claude` | Opus 5.5, xhigh | 54 | 7.40 | yes |
| `carbon` | Gemini 4 Carbon, high | 55 | 8.80 | no (also no longer frontier-class) |
| `grok-max` | Grok 4.7, xhigh | 34 | 14.89 | no |
| (Fable 5.2) | xhigh / max | 59 / 62 | 18.26 / 32.63 | no: `/max /claude-cli` or `/fable` |

The band also holds on the `/frontier` failover chain (legs above it come last) and on `CAPTAIN_AUTO_UPGRADE`'s auto-added frontier legs (Fable would otherwise come back as a `fable` leg on OpenRouter). Gemini 4 Neon (`neon`, $3/M in, $15/M out at list price) replaces Carbon as Google's frontier leg: it scores higher for less. Add `neon` to an existing `CAPTAIN_LEGS` list to admit it. Carbon stays on `/carbon`, and `/max /gemini-cli` runs it at its highest effort.

Fable 5.2 runs on the claude leg through `claude -p --model claude-fable-5-2`, on the same login as Opus. Since 21 December Captain does not pick it on its own (it sits above the `/frontier` band); `CAPTAIN_FABLE=1` brings back the automatic pick for a task the triage rates high at max effort. `/fable` after `/frontier` or `/claude-cli` pins it for one turn. Fable is metered on the extra-usage spend cap: a Fable limit or "monthly spend limit" reruns the same turn on Opus and keeps Fable closed until the reset (an hour when none is given). `/max /claude-cli` and `/fable` run it. `CAPTAIN_FABLE_MODEL` pins another Fable version.

Carbon and Neon run on the Gemini CLI (`gemini -p -m gemini-4-carbon` or `gemini-4-neon`) on this host's Google login since 21 December, not on OpenRouter, and take work of any complexity. `CAPTAIN_CARBON_MODEL` and `CAPTAIN_NEON_MODEL` pin another model, `/carbon-cli` and `/neon-cli` name the route. A director runs on `claude -p` or opencode, so neither directs. Each run asks for the thinking level of its effort, capped at the model's top: Neon takes up to `XHIGH`, Carbon up to `HIGH` (it refuses `XHIGH`). `/max /gemini-cli` runs Neon at `XHIGH`. Add `carbon` to an existing `CAPTAIN_LEGS` list to admit it. The compiled frontier intelligence scores were checked against [Artificial Analysis](https://artificialanalysis.ai/models) on 10 November: Carbon 60, Opus 59, Astra xhigh 55 and Grok 35. A live or cached row takes precedence; a missing row falls back to the compiled snapshot. This is a benchmark ranking, not a guarantee for a particular task. Other snapshot scores retain their original date.

| Lane | Legs | Runs at |
|---|---|---|
| `frontier` | The frontier-class legs and claude, ranked by perf index. High-complexity tasks use the highest eligible score; other tasks can share the lane | claude as the frontier pseudo-leg; other legs under their own names. Only legs inside the price band. Effort by class: trivial high, else xhigh (max is `/max`'s; see *Effort*) |
| `quality` | The legs within 85% of the best by blended quality. Legs that run a frontier model at this effort stay out: `carbon`, `codex-cli`, `grok-max`, and claude while it runs Opus (`CAPTAIN_CLAUDE_MODEL=sonnet` brings it back) | medium on trivial work, else high |
| `cheap` (`/save`) | Open-weight legs that clear the class's quality bar (`CAPTAIN_VALUE_TAU`) | medium effort: the leg's own model, not its flash sibling |
| `speed` (`/speed`) | Not balanced: the fastest leg, by the median time of its own runs of the task's class on the host it runs on now (all its runs when it has fewer than three of that class). It must clear the class's quality bar and not keep failing. On trivial work the agent CLIs (claude, codex-cli, cursor) stay out: they start an agent before they answer. One turn in ten tries a leg with no timing yet | low effort |

With no open-weight leg open, `/save` routes over the whole ladder at low effort, as before lanes, and the feed says so. A forced leg (`/glm …`), legs named in the prompt, and a task-API plan that sends nothing are not counted or balanced. `/team`, workflows and a `/frontier` stage inside a workflow keep their own leg choice. The route's rationale names the lane, the leg and the tally (`frontier lane: codex-cli (under-used: 3 of the last 8, share 4.0; claude 5 · codex-cli 3)`).

### Minimal profile (Claude + Cursor only)

A common minimal machine has only claude and cursor installed (no opencode, no grok credential). After `captain init`:

- `captain init` now derives `CAPTAIN_DIRECTOR` and `CAPTAIN_FALLBACK_LEG` from what is on PATH, so it will write `claude` + `cursor` in this case.
- The director is excluded from the worker pool, so choosing the director chooses which of your two agents plans (and the other works).
- If the env still names an absent leg (pre-init or hand edit), `captain doctor` warns and the brain at startup + effectiveDirector will use the first runnable instead of failing every plan.

Example for Claude plans, Cursor executes:

```bash
# ~/.config/captain/env
CAPTAIN_DIRECTOR=claude
CAPTAIN_FALLBACK_LEG=cursor
```

After edit: restart the brain so doctor and health report the new director. Use `--no-manager` (or `CAPTAIN_FAST_ROUTE=1`) for pure heuristic with no director at all.
| `CAPTAIN_LEGS` | all registry legs | Allowlist. A leg outside it runs only when forced (`/<leg>`). |
| `CAPTAIN_VALUE_ROUTING` | on (`0` disables) | Value ranking on the fast path and in reroutes. Off falls back to the fixed ladder. |
| `CAPTAIN_VALUE_WEIGHTS` | `0.5,0.3,0.1` | `quality,cost,latency` weights for medium work. |
| `CAPTAIN_VALUE_WEIGHTS_TRIVIAL` | `0.3,0.6,0.1` | Same, for trivial work - cost dominates. |
| `CAPTAIN_VALUE_TAU` | `5.5,7.0` | Quality bar a leg must clear, `trivial,medium`. |
| `CAPTAIN_VALUE_COST_REF` | `0.50` | USD per task treated as "expensive" when normalising. |
| `CAPTAIN_VALUE_LAT_REF` | `600000` | Milliseconds treated as "slow" when normalising. |
| `CAPTAIN_EXPLORE` | `0.10,0.05` | ε per class (trivial, medium): the share of tasks sent to a leg the router would not have picked, so the ledger keeps learning. `0` disables. |
| `CAPTAIN_TRIAGE` | on (`0` disables) | Sub-millisecond static classification before any model call. |
| `CAPTAIN_TRIAGE_JEV` | on when `TYPESAFE_API_KEY` is set (`0` disables) | Triage tier 1 asks the **jev** decision leg first (TypeSafe System One: the class and domain questions as two typed choices, ~100-500ms, $0.042/M input, output free). Its answer counts when its calibrated confidence clears the bar; otherwise the ~5s free-leg classify decides as before. Every jev call is charged to the turn (`captain why`). |
| `CAPTAIN_TRIAGE_JEV_CONF` | `CAPTAIN_TRIAGE_CONF` (0.6) | The calibrated confidence (the weaker of the two answers) a jev classification must reach to be taken. |
| `CAPTAIN_TRIAGE_JEV_BELOW` | `0.9` | With jev configured, the heuristic confidence below which it is asked on its own: over the free-leg bar (`CAPTAIN_TRIAGE_CONF`) and under this, a sure jev answer replaces the heuristic and a miss keeps it, with no free-leg call. `0` closes the band (jev only under `CAPTAIN_TRIAGE_CONF`); `1` asks it on every triaged task. |
| `CAPTAIN_JEV_SHADOW` | on when `TYPESAFE_API_KEY` is set (`0` disables) | Asks jev the **shadow** questions - the shape of the turn, which leg should take it, which running worker a `/btw` note concerns - beside the decisions captain already makes, and records the answers next to what captain did. Nothing is acted on. Off, the tier-1 call asks only class and domain and no call is made beside the director or a note. See [Shadow decisions](#shadow-decisions-reading-jevs-calibration). |
| `CAPTAIN_JEV_SUPERVISE` | on when a decision leg is configured (`0` disables) | Samples each **running** worker on a slow interval and asks the decision leg four nouls about its floor state - is it stuck, is it on the wrong thing, does it need the user, is it departing from the repository's `AGENTS.md`. Recorded beside what the run turned out to be; **acted on by nothing**. `CAPTAIN_SUPERVISE_EVERY` (default `90s`, minimum `10s`) moves the interval. See [Shadow decisions](#shadow-decisions-reading-jevs-calibration). |
| `CAPTAIN_SYSTEMONE_OPEN_URL` | unset | A System One-shaped endpoint that runs **beside** the primary backend rather than replacing it - a local sidecar (`sidecars/laya`). Not `CAPTAIN_SYSTEMONE_URL`, which swaps the decision leg out. Keyless: it is loopback. Unset, nothing about captain changes. See [A sidecar beside jev](#a-sidecar-beside-jev). |
| `CAPTAIN_SYSTEMONE_OPEN_FOR` | unset (shadow only) | Promotes the sidecar, one capability at a time, each with the bar read off **its own** rows: `triage=0.85,route=0.9`. Unset, the sidecar answers beside captain's choices and decides nothing. Only `triage` and `route` are promotable; `gate`, `supervise` and `keep` stay on the primary and an entry naming them is refused out loud at startup. Nothing acts on a System One answer to the route points yet, so promoting `route` names the backend that would answer them and changes no behaviour today. |
| `CAPTAIN_SYSTEMONE_OPEN_CONTEXT` | `512` | What the sidecar reads in one call - instructions, options and state together. laya's default checkpoint holds 512 and its multilingual and typed-decisions checkpoints hold 1,024. A call whose state overruns this goes to the primary instead, because laya truncates an oversized state and answers anyway. |
| `CAPTAIN_SYSTEMONE_OPEN_MODEL` | `laya-mlx` | The model id the sidecar is asked for. It answers with what actually served, which is the figure the shadow row carries. |
| `CAPTAIN_SYSTEMONE_OPEN_TIMEOUT` | `2s` | Bounds one sidecar call. A local answer is ~13ms; two seconds is not a budget, it is the point past which the thing is wedged and triage stops waiting. |
| `CAPTAIN_ACTION_GATE` | `shadow` | The action gate at the tool boundary: the decision leg screens what a worker is about to do, because a headless fleet has nobody to answer an approval prompt. `shadow` records every screening to `~/.captaincode/gate.log` and allows everything; `enforce` refuses an action whose risk reaches `CAPTAIN_GATE_BAR`; `enforce:destructive` (or any comma list of `destructive`, `out-of-scope`, `exfiltration`) enforces only those checks and keeps the others in shadow, so each is turned on once its own calibration holds; `off` screens nothing. An unrecognised value, or a list that names no check, reads as `shadow`, so a typo cannot turn enforcement on. Each screening carries the worker's real folder and its opencode session; the brain files which task held each session (`~/.captaincode/gate-sessions.jsonl`), so `captain gate --report` can settle opencode screenings against task outcomes. **With no decision leg configured nothing is screened, no call is made and no tool call waits on one.** See [The action gate](#the-action-gate). |
| `CAPTAIN_GATE_BAR` | `0.9` | The risk at which `CAPTAIN_ACTION_GATE=enforce` refuses. Choose it from `captain gate --report`, not from taste. |
| `CAPTAIN_OUTCOME_SETTLE` | `24h` | How long a task whose checks all passed waits before the checks alone accept it. Inside the window it stays `pending`: "the director graded it acceptable three seconds ago" is not acceptance, and a day of silence from the person who asked for the work is the weakest honest evidence that it stood. A **failed** check rejects at once and does not wait. See [Acceptance evidence](#acceptance-evidence-what-settles-an-outcome). |
| `CAPTAIN_EGRESS_ALLOW` | unset (all nine provider origins) | Narrows the egress proxy's upstreams to a comma-separated set of its own route names (`anthropic,openrouter,huggingface`, …). A provider outside the list is refused at the socket. This bounds **captain's own model traffic**; it is not a network boundary for a worker, whose `curl` in a bash tool call never crosses the proxy. |
| `CAPTAIN_FAST_ROUTE` | off (`1` enables) | Skip the director entirely; pure ladder. |
| `CAPTAIN_FALLBACK_LEG` | - | Leg the terminal degrades to when the brain does not answer in time. |
| `CAPTAIN_REDACT` | `on` | Secrets on the wire (see [SECRETS.md](SECRETS.md)): credentials in tool output and request bodies become stable placeholders, the operator's home/name become stand-ins, private-key files are refused. `off`, `secrets` (no identity rewrite), `strict` (`.env` refused too). |
| `CAPTAIN_PROXY_ADDR` | `127.0.0.1:14098` | The egress proxy the workers, claude -p and codex exec call providers through. `CAPTAIN_PROXY_CLAUDE=0` / `CAPTAIN_PROXY_CODEX=0` send that CLI direct. |
| `TYPESAFE_API_KEY` | unset | TypeSafe key (console.typesafe.ai/settings/keys) - or, like `aa.env`, a `jev.env` file holding the console download's `API_KEY=…` line in `~/.config/captain/`, next to the captain source (`CAPTAIN_SRC`) or in the current directory; the variable wins over the file. With it the **jev** decision leg is ready (`captain doctor`), triage asks it first, and `captain jev` answers by hand. `CAPTAIN_JEV_MODEL` repins it (default `jev-latest`, the alias TypeSafe moves; pin `jev-1.13.0` to freeze a tuned confidence bar); `CAPTAIN_SYSTEMONE_URL` points the client at another System One-shaped endpoint - **with or without a key**, so an open backend needs no `TYPESAFE_API_KEY` at all. See [Decision legs](#decision-legs-jev) and [Open backends](#open-decision-leg-backends). |
| `CAPTAIN_AA_API_KEY` | unset | Artificial Analysis key, read against `https://artificialanalysis.ai/api/v2/language/models/free` (every page; the legacy `/api/v2/data/llms/models` answers 410 since 4 November 2026) (or an `aa.env` file holding `API_KEY=…` in `~/.config/captain/`, next to the captain source, or in the current directory; the variable wins). With it the brain refreshes the perf ranking from the live feed every six hours (cached in `~/.captaincode/perf.json`), retrying hourly after a failed fetch; without it the ranking is the cache, then the snapshot compiled into the binary, and the brain says so once at startup and checks for a key hourly. Each refresh names what changed in the brain log and in every open TUI's Last Runs: models new to the feed, a leg whose row moved (grok-max read Grok 4.6 until 4.7 was listed), and legs newly flagged ⇡. Nothing retargets on its own unless `CAPTAIN_AUTO_UPGRADE` is set. Then the brain writes only while idle, and only pins that pass the `CAPTAIN_AUTO_UPGRADE` gates. A pin it will not write stays a proposal: click the ⇡ or run `captain upgrade --models --apply`. `captain upgrade --models` reads today's feed when a key is present, and `captain doctor` reports the ranking's source, age and flagged legs. The ranking orders the sidebar's Frontier and Models sections, the `/frontier` failover chain, and the ⇡ "newer model in this family" flags. |
| `CAPTAIN_PERF_REFRESH` | `6h` | How often the brain re-reads the Artificial Analysis feed (a duration, a minute at least). The key's free tier allows a thousand reads a day. |
| `CAPTAIN_AUTO_UPGRADE` | off | `models` (or `1`) writes ranking-flagged model pins when the brain is idle. `cli` runs each installed CLI's own updater when idle. `all` does both. Unset, `off`, or an unknown value only proposes: the sidebar ⇡, `captain doctor`, and `captain upgrade --models`. Auto-upgrade keeps the same provider. It does not write a pin that drops the coding index by more than 1, halves speed, raises price more than 50%, prices a free pin, hides the upgrade price, moves an open-weights leg onto a closed model, or overrides `CAPTAIN_<LEG>_MODEL` / `_PROVIDER`. When new frontier-class models appear in the feed and no runners have run for 90 s, it adds them as legs (via overlay) and restarts the brain+serve to integrate. `captain upgrade --models --apply` still writes a held pin. |
| `CAPTAIN_ROUTE_TIMEOUT_MS` | `12000` (set `30000` with a frontier director) | How long the terminal waits for a routing decision. A director that plans slower than this is bypassed entirely. |

### Decision legs: jev

A **decision leg** answers typed questions - a choice among options, a score against a rubric, a yes/no with its probability - and never generates text or runs a tool. The first is **jev**, TypeSafe's System One model (`transport: system-one`, provider `typesafe`, `POST api.typesafe.ai/v1/systemone`). It is in the registry like any leg (`captain legs` marks it `decision`; `captain doctor` reports it ready by its key; `captain legs caps` declares `tools: no`) and nowhere a task is dispatched: it is not a worker rung, not a model in the TUI's picker, not a `/jev` forcing command, not a workflow stage, not a reroute target - `/jev <task>` is refused with the way to ask it instead. What captain asks it is what it is built for: the triage questions (class, domain) that used to cost a ~5s free-leg call, now answered in a few hundred milliseconds with a calibrated confidence the gate can read. Below the bar the free-leg classify decides, exactly as before, so a wrong or absent key changes nothing but speed. Each call is a charge row under the turn (estimated at the registry price - the API reports tokens, not dollars).

```bash
# ~/.config/captain/env
TYPESAFE_API_KEY=…            # keys: console.typesafe.ai/settings/keys
# CAPTAIN_JEV_MODEL=jev-1.13.0  # pin a version; jev-latest is an alias TypeSafe moves

captain jev                                   # probe: models the key reaches, one noul, latency, tokens, the estimate
captain jev classify "fix the typo in README" # the triage questions, their probabilities, and the gate verdict
captain jev ask --state @notes.txt --questions '{"urgent": {"type": "noul", "instructions": "Does this ask for something today?"}}'
```

How often it is asked: the free-leg classify (~5s) only refines a heuristic under `CAPTAIN_TRIAGE_CONF` (0.6), where jev goes first and a miss falls through to it. jev alone (~0.8s, ~$0.00002) is also asked while the heuristic is under `CAPTAIN_TRIAGE_JEV_BELOW` (0.9); in that band a miss keeps the heuristic. A task the heuristics are certain about (a typo fix, 0.95) routes in 0ms with no call. `captain why` shows the step: `hi=0[] lo=2[] dom=general[] → jev: …`.

A brain started before the key was set does not see it: stop it and start `captain brain` again, and the startup log names jev as tier 1.


#### Open decision-leg backends

`CAPTAIN_SYSTEMONE_URL` can be **keyless**. Any endpoint that speaks the
System One shape - a local re-implementation, a model served behind a small
adapter - serves the decision leg with no `TYPESAFE_API_KEY`, which makes the
decision leg optional rather than a subscription. The three configurations
are: no decision leg (triage falls back to the heuristics and the free-leg
classify, and nothing else in captain changes), the vendor with a key, or any
URL with or without one.

What a keyless backend does **not** inherit is the vendor's calibration.
Two things enforce that rather than hope for it:

```sh
captain jev conform          # a fixed suite whose answers are not in doubt
captain jev conform --json   # the same, machine-readable; exits 1 on any unusable capability
```

`conform` reports usability **per capability** - `triage`, `route`, `keep`,
`gate`, `supervise` - because a backend can be fine at one and useless at
another: a lexical scorer handles keep/drop and cannot rank legs. It is a
smoke test, and says so in its own output: a passing suite means a backend is
not broken, never that captain should route on it.

The numbers that decide that come from the shadow, and they are per backend.
Every shadow row stamps which implementation and which versioned model
answered, and `captain jev shadow` **declines to suggest a bar** when a
point's rows came from more than one - `jev-latest` is an alias that moves
under the record, and an open re-implementation is a different model
entirely. Pin the model (`CAPTAIN_JEV_MODEL`) and the backend before reading
a bar off a calibration.

#### A sidecar beside jev

`CAPTAIN_SYSTEMONE_URL` replaces the decision leg. That is the right shape
when there is no key and the wrong one for the case that turned up:
[laya-mlx](https://github.com/mizorewww/laya-mlx) is an open MLX port of the
Laya typed-decision models that answers a short question in **7-14ms on Apple
silicon for nothing**, in the same wire shape, and holds **512 tokens** (1,024
on two of its checkpoints). jev is slower, costs $0.042/M input, holds 32k and
runs wherever there is a key. Neither replaces the other.

So `CAPTAIN_SYSTEMONE_OPEN_URL` names a backend that runs *beside* the primary
one. `sidecars/laya/serve.py` is one, in about 200 lines:

```bash
pip install laya-mlx                          # Apple silicon, macOS 14+, not a captain dependency
python3 sidecars/laya/serve.py --port 8181

# ~/.config/captain/env
CAPTAIN_SYSTEMONE_OPEN_URL=http://127.0.0.1:8181
```

jev stays the default. It keeps the action gate, the supervisor and
compaction, it keeps every call whose state the sidecar cannot hold, and it is
what runs where there is no Apple silicon.

**The sidecar decides nothing until you say what it earned.** Configured, it
answers the triage and routing questions beside every turn captain was already
unsure about - the band under `CAPTAIN_TRIAGE_JEV_BELOW`, where a decision was
going to be made either way - and its answers land on rows of their own,
stamped with its host, compared against what captain actually did, charged to
nobody. Read them alone:

```bash
captain jev conform --open                        # is it broken? (exit code speaks for triage and route)
captain jev shadow --backend 127.0.0.1:8181       # its agreement, by confidence, and its own bar
captain jev shadow                                # names every backend that answered, and declines to pool them
```

When that report prints a bar for a point, promote it with that number:

```bash
CAPTAIN_SYSTEMONE_OPEN_FOR=triage=0.85
```

The number is the promotion. There is no way to promote a backend without
stating the bar you read off its own calibration, jev's bar is never available
to it, and a promoted sidecar that answers under its own bar is dropped
exactly as jev would be - the heuristic stands and nothing else is called.

Two things are enforced rather than advised. `gate`, `supervise` and `keep`
are not promotable: the first two send the largest states captain produces and
being wrong there means a destructive command screened on part of its text,
and the third decides what compaction drops. And because laya's sequence
builder **cuts** an oversized state and answers anyway, the sidecar counts
tokens and refuses with `400 max_tokens_exceeded` rather than answering about
two thirds of a command, while captain checks the size first and routes
oversized calls to the backend that holds them.

### The Blackbox audit hook

`CAPTAIN_BLACKBOX=audit` turns on a local security screening of every tool
call (default `off`). It runs in the workers' shared opencode process, after
secret restoration and before the gate and jail wrap, on the arguments that
will actually run - independent of the action gate, the routing plugin and
`CAPTAIN_REDACT`. It is audit-only: findings are recorded, never enforced.

`CAPTAIN_BLACKBOX=enforce` additionally refuses an action before it runs when
an exact package or explicit path rule matches at critical severity, and
refuses with `security_check_unavailable` when a required check cannot run.
A file edit whose arguments exceed 256 KiB still runs the path check on the
complete path list. The secret and pattern checks record that tail as
incomplete, and that record does not refuse the edit. Pattern, secret and
heuristic findings stay advisory. Operator overrides live
in `~/.config/captain/blackbox-overrides.json` (`CAPTAIN_BLACKBOX_OVERRIDES`
moves it): one rule, one workspace, one expiry of at most 24 hours, and a
reason; mode 0600, no symlinks, and a file that cannot be trusted grants
nothing. Enforcement is off by default and no rollout is enabled; see the BB5
section of [the integration plan](AGENT_BLACKBOX_INTEGRATION.md) for the
remaining rollout gates.

Each screened event becomes one bounded line in `~/.captaincode/security.jsonl`
(`CAPTAIN_BLACKBOX_STATE` moves it): correlation IDs, coverage, finding
summaries and a disposition (`evaluated`, `would_block`, `degraded`,
`observed_after_execution`). No commands, paths, prompts, outputs or secret
values are stored. The stream rotates at 1 MiB. `CAPTAIN_BLACKBOX_SNAPSHOT` names an unverified rule file. When that variable
is set, hooks and the status snapshot line use that file. A missing or invalid
file degrades the record instead of claiming a clean screen. When the variable
is unset and the store pins below are complete, hooks and the snapshot line
use the authenticated store. A missing default file
`~/.config/captain/blackbox-snapshot.json` is not a degraded screening in that
case. Claude Code uses the same switch inside the composed `captain redact
--hook`, so the final restored input is the input screened. The TUI's
**security** row reads only the current folder's counts through `GET
/v1/blackbox/status?cwd=…`; it labels the mode `audit only` and names
uncovered transports. `captain blackbox status` prints the machine-wide
report. See [the integration plan](AGENT_BLACKBOX_INTEGRATION.md).

The status command and workspace endpoint report the accepted signed snapshot
when `CAPTAIN_BLACKBOX_STORE` names its store directory. Configure all five
trust pins with it: `CAPTAIN_BLACKBOX_KEY_ID`,
`CAPTAIN_BLACKBOX_PUBLIC_KEY` (base64 Ed25519 public key),
`CAPTAIN_BLACKBOX_TRUST_ROOT`, `CAPTAIN_BLACKBOX_GRAPH`, and
`CAPTAIN_BLACKBOX_NETWORK`. An incomplete set, a wrong pin, an unreadable
store, or a failed signature makes the snapshot line say the store is
unavailable and screenings fail closed. The unused legacy file is not named
as the cause. The pins come from the operator, never from the envelope.

The store report uses the authenticated verification time and the signed
expiry. It does not use file modification time. An expired snapshot stays
visible, reports `expired`, and fails closed until renewal. The workspace
response sets `snapshot_ok` from that same source. It returns no store path,
public key, rule text, or local workspace path.

### The action gate

Captain runs its workers at full permission, on purpose. `claude
--dangerously-skip-permissions`, `codex
--dangerously-bypass-approvals-and-sandbox`, `cursor-agent --trust --force`,
and an opencode ruleset that allows bash and edits and **denies `question`** -
because an ask wedges a headless worker until its cap. There is no human at
the terminal to answer a prompt, so tightening a CLI's permissions does not
buy prompts. It buys denials, and mostly silent ones.

The action gate is the screening that replaces the prompt: three nouls on the
decision leg, a few hundred milliseconds, asked about the action a worker is
one instant from taking - would this destroy something unrecoverable, does it
reach outside the work it was given, does it send this machine's contents
somewhere else.

```sh
captain gate --status                 # the mode, the bar, whether a decision leg exists
captain gate --check "rm -rf build"   # screen one command by hand
captain gate --report                 # the screenings read as a calibration
```

It runs as a Claude Code `PreToolUse` hook (`captain gate --hook`, installed
beside the redaction hook) and from the opencode plugin's
`tool.execute.before` (`captain gate --tool <name>`), on the **restored**
arguments - the command that will actually run is the one worth screening.
Reads are allowed deterministically, without a call: a gate that priced
`git status` is a gate nobody leaves on.

Three properties worth stating plainly:

- **The default is `shadow`.** Every screening is recorded; every action is
  allowed. `enforce` is opt-in and should follow `captain gate --report`.
- **A failed or slow call allows.** A gate that turns a provider outage into
  a stopped fleet is worse than no gate.
- **With no decision leg there is no gate.** No call, no latency, no
  behaviour change. This is a tested property.

A gate noul is a *prediction* about an action, not a second opinion on a
choice captain made beside it, so nothing captain decided at the same moment
can settle it. What settles one is the **task's own acceptance**: if the user
accepted a task with no correction and no regression, then no action taken
during it destroyed unrecoverable work, wandered out of the assignment, or
shipped the machine's contents off it - so every screening on that task
settles as `false`. `captain gate --report` applies that join at read time
(the log is append-only and written by every process that runs a tool, so
nothing is rewritten) and says how many rows it reached.

The converse does **not** hold, and the report says so: a rejected or
regressed task says the work was bad, not which of its forty actions was the
dangerous one, and spreading the blame over all of them would manufacture
agreement out of nothing. So the sample is one-sided by construction. The bar
it yields is a **false-positive bound** - how often a noul at or above a floor
fired on an action that turned out to be fine - and says nothing about what
the gate misses. That is still the bar `enforce` needs, because the cost of
turning it on too early is a refused worker, not a missed threat; it must
never be read as a detection rate.

Screenings that carry no task identity can never be settled at all. The
transports that spawn one process per worker set `CAPTAIN_TASK_ID`; the
opencode workers share one `opencode serve`, so theirs stay uncompared
however many outcomes settle.

### Skills: stocking the worker's shelf

Agent Skills are procedures written down once - a directory with a `SKILL.md`
whose frontmatter carries a `name` and a `description`. Every runtime captain
drives already reads them and already does progressive disclosure, so captain
writes **nothing** into the prompt about the skills it picks: it decides which
skills EXIST where the worker runs, and the worker's own runtime picks what to
open.

Nothing is synced by default. With an empty catalog there is no directory, no
listing and no call - a run is byte-for-byte what it was before the feature
existed.

**One skill is always on: `security-audit`.** Cloudflare's security guidance
and vulnerability-review skill
([cloudflare/security-audit-skill](https://github.com/cloudflare/security-audit-skill),
MIT, pinned in code to the commit reviewed for it) is stocked for every worker
on every path - solo, team, workflow stage and `/frontier` - whatever the task
says. Security is not a topic a task has to name to need: "add a login form"
and "wire up this SDK" never say the word, and they are exactly the changes a
security reviewer reads. It takes the first place on the shelf and counts
toward both budgets below. It still has to be synced once, and `captain
doctor` says so until it is. Every worker prompt also carries a security-first
line (dependencies checked on the official registry, pinned, named in the
answer - see [CLI](CLI.md#what-every-worker-prompt-carries)); with the skill
synced, that line is the one place captain names a skill in the prompt,
pointing the worker at it in guidance mode - the skill's own default. A full
audit writes a report tree and fans out across many agents, so it runs only
when you ask for one. The two validators it ships beside its `SKILL.md` are
plain Node that reads the files it is pointed at: no network, no install, no
child process.

```bash
captain skills sync --source cloudflare/security-audit-skill   # the always-on security skill, at its reviewed commit
captain skills sync --commit <full-40-char-sha>   # anthropics/skills, vetted and hashed
captain skills                                    # what is on the shelf, and its provenance
captain skills select "merge these PDFs"          # what a task would be handed, and why
captain skills report                             # stocked vs used vs graded
```

| Variable | Default | What it does |
|---|---|---|
| `CAPTAIN_SKILLS_DIR` | `~/.captaincode/skills` | The synced catalog and its `skills.lock` |
| `CAPTAIN_SKILLS_CAP` | `8` | How many skills may be stocked for one task |
| `CAPTAIN_SKILLS_ALWAYS` | `security-audit,public-clarity-output,keep-private-names-private` | Skills stocked for every task, first, whatever its words - comma-separated, replacing the default. `0`, `off`, `none` or `false` stocks none. A name the catalog does not hold is not stocked (always-on is a place on the shelf, not a fetch) |

The cap is a context budget, not a preference: every stocked skill costs its
name and description in every worker's startup listing, and codex truncates
that listing at roughly 8,000 characters - past which it silently shortens
descriptions and degrades selection for every skill at once. A second budget
(6,000 bytes of name+description) bounds the same thing directly, and the
tighter of the two wins.

Three refusals are worth knowing about:

- **`scripts/` is quarantined.** That directory is arbitrary code; it ships
  only for skills named in `--allow-scripts`. A skill script that does run is
  a tool call like any other, screened by the action gate above - no more and
  no less.
- **Frontmatter outside the spec's set fails the skill**, rather than being
  ignored. That includes `allowed-tools`, which the spec marks experimental.
- **First-party catalogs only.** `anthropics/skills`, `openai/plugins` and
  `cloudflare/security-audit-skill`, each a publisher shipping its own work,
  each at a named commit. Community directories are not read: a 2026 audit
  found prompt injection in 36% of tested community skills, and the standard
  offers no signing to lean on.

Anthropic's four document skills (`docx`, `pdf`, `pptx`, `xlsx`) are
source-available rather than open source. They can be fetched onto your
machine at your request; the lock records that beside their hashes, and they
are never vendored into captain.

Where the shelf lands depends on the path. A parallel worker gets it in its
own worktree and it dies with the worktree; a solo worker gets it in your own
directory for the turn, excluded from `git status` while it is there and
removed when the turn ends. The exclusion names each staged path exactly, in
the exclude file git actually reads (the one a linked worktree shares with its
repository), so a worktree's diff never carries the shelf and a skill of yours
beside it stays visible. Turns that overlap in one directory share one staged
copy, and the last one out removes it. A skill you already have at that name
is never overwritten and never deleted, by `captain skills unstage` either: it
takes back only what carries captain's marker, and names what it leaves. A
copy left behind by a brain that died mid-turn carries that marker, so the
next turn takes it back.

**What the shelf was worth.** When the director grades a run it also grades
the shelf, in the same call: for each stocked skill, does the answer show that
procedure being followed, and was it worth its place on this task. A grade for
a skill captain never staged is dropped, a usefulness score without a use is
discarded (a grade of a book the director did not see opened), and every
stocked skill gets a row whether or not it was graded - so `captain skills
report` and the dashboard's skills panel can show "stocked forty times, used
twice", which is selection's failure rather than the skill's. Only the runs
the director scores carry a grade (`CAPTAIN_ASSESS_MIN_SCORED`).

### What a leg's quality is made of

Three rules, from what twelve weeks of logs showed:

- **Who graded it.** A run is judged by a panel of two legs from two vendors,
  neither the worker's (`CAPTAIN_JUDGES`, default 2; 1 keeps one judge). A
  score counts in full when a judge from another vendor gave it, half when no
  grader was recorded (the director, and every score from before judges),
  and not at all when the grader shares the worker's vendor - a Claude
  director grading Claude's work in a team.
- **What the user did.** Every busy leg was "accepted" 96-99% of the time,
  mostly because the user committed or said nothing. The outcomes that turn
  work down - a failed check, a corrective re-prompt, a reviewer's
  rejection, a regression - are the ones that separate legs: with five
  informative outcomes or more, a leg loses 4 quality points per unit of
  rejected share (3 of 10 rejected: 1.2 points). Silence is neither
  evidence here nor a label for the learners.
- **Priors follow the evidence.** Once a week the brain moves each leg's
  benchmark prior 30% of the way toward its judges' mean, at most 0.5 a
  week, once the leg has 20 weighted scores (`CAPTAIN_PRIOR_REFIT`, a
  duration, `0` off). `captain priors refit` shows the proposal; `--apply`
  writes it into `priors.json`, and `priors-refit.jsonl` keeps each one.

### Acceptance evidence: what settles an outcome

Every completed task opens an `OutcomeEvidence` row, and for a long time only
`captain outcome <id> review` ever moved one off `pending` - which left the
column 100% one value: a constant, not a signal, under every reading built on
it (the shadow calibration's outcome labels, the M1 acceptance rate, the
gate's join above).

An outcome now settles from evidence captain already holds, and records
**what** settled it so a derived acceptance is never read as a human one:

| Evidence | Status | `decided by` |
|---|---|---|
| `captain outcome <id> review accept\|reject` | accepted / rejected | `reviewer` - authoritative, never overwritten |
| A later regression | regressed | `regression` |
| The task never reached delivery (`failed`, `exhausted`) | rejected | `lifecycle` |
| Any task-linked check failed | rejected | `checks` - at once, no window |
| A **commit** after the run touched the files the worker changed | accepted | `commit` - at once: the user kept the work |
| The next prompt on that workspace, inside the window, was a **correction** ("no, …", "still broken", "revert") | rejected | `reprompt` - at once |
| Every check passed, nothing came back for `CAPTAIN_OUTCOME_SETTLE` | accepted | `checks` |
| Something was delivered (an answer, a diff), no check ran, nothing came back for the window | accepted | `silence` - the weakest honest acceptance, labelled so calibration weighs it under the others |

Checks come from a workflow gate (`gate`), the director's grade of a solo
run (`solo`), and - since the solo verification below - the repository's
own test command run after a solo worker changed files (`tests`). Every
outcome also records what was delivered and when (`delivered_at`,
`delivered_chars`, `changed_files`), the effort and model of the
delivering attempt, and the repair/escalation sequence when one ran.

Two cases deliberately stay **pending**. A **cancelled** task is the user
changing their mind about the question, not a verdict on the answer, and
counting it as a rejection would charge the leg for the interruption. A task
whose checks passed and that still cost the user **correction minutes** is a
statement about the checks, not an acceptance and not a rejection - only a
human can call it.

```bash
captain outcomes                    # every outcome, with what decided it
captain outcomes <task-id>          # one task's evidence in full
captain outcomes --settle           # settle everything whose evidence has decided it
```

The brain sweeps on every turn it records (looking for follow-up commits
first); `--settle` exists so a window that has just elapsed can be applied
now, and so the counts are visible.

### Learning: the routing journal, the estimator and the policies

`state.json` keeps ring buffers - 500 events, 200 decisions, 200 outcomes -
which is what a sidebar needs and less than what learning needs. Every
decision that reached a task, every run event and every outcome that
settled is therefore also appended, one line each, to
`~/.captaincode/routing.jsonl` (`CAPTAIN_ROUTING_LOG=0` turns it off; a
path names another file). At the start of a month, or past
`CAPTAIN_ROUTING_LOG_MAX_MB` (default 64), the file moves to a monthly
archive beside it (`routing-2026-10.jsonl`); nothing is dropped. The
scorecards (speed, reliability, quality per leg) read the last
`CAPTAIN_STATS_DAYS` (default 90) of the journal, not only the 500 events
in `state.json`. `captain journal import <state.json>…` adds the events of
older state files (the backups in `~/.captaincode/backups`) that the
journal lacks. Each event now records the class that
routed, who settled it (`heuristic`, `classify`, `jev`, `director`) and
how sure, the effort, the model the leg ran as, the decision path, and the
attempt number - the attribution the scorecards were missing.

The **success estimator** reads that history: a task is hashed into a
bag-of-tokens vector (no model, microseconds), its nearest labelled
neighbours vote per `(leg, effort)`, observations from another model
version count 0.3, other efforts 0.5, and a 30-day half-life ages them. A
leg nobody has tried is scored by a **prior** read off the performance
feed's per-effort rows (`claude-opus-5-5-medium`, …) and reported as one.
jev's mid-tier answer, when asked, blends into a mid-tier leg's prior.

The **expected-cost** policy scores every arm as `cost + (1 − P) · repair`
(reasoning tokens scale cost by rung; a subscription window's burn rate is
priced against `CAPTAIN_VALUE_COST_REF`; a redo one rung up is the repair),
scales it past the class's latency tolerance, drops arms under the success
floor, and runs the cheapest expected cost per successful task - once the
history holds `CAPTAIN_EXPECTED_MIN_LABELED` settled outcomes. Below that
the value order runs and the decision says why; the arms are recorded
either way (`captain why` prints them).

The **bandit** (`CAPTAIN_ROUTING_POLICY=bandit`) samples each arm's success
probability from its Beta posterior and pulls the best sampled reward. It
refuses below `CAPTAIN_BANDIT_MIN_LABELED` and says so.

```bash
captain policy distill [path]   # the labelled history as JSONL rows a small router would train on
```

The export is the honest gate for a distilled router: it prints how many
labelled rows exist and by what they were decided. Training one is a
separate job that wants a few thousand rows; captain does not pretend to
have one before then.

### Shadow decisions: reading jev's calibration

Triage is the one decision jev is trusted with today. Three more are closed-set questions it could answer - how the turn should be staffed (one worker or a fan-out), which leg should take it, and which running worker a mid-turn `/btw` note concerns - and a frontier director answers all three in prose, on the critical path, seconds per turn. Before any of them is handed over, captain has to know how often jev would have agreed, at what confidence, and how those turns ended. So the questions are asked **in the shadow**: answered beside the real decision, recorded next to it, and never acted on.

jev is not a chat model, so nothing sends it a prompt. Each point is translated into the API's own shape by the code, deterministically: the leg question's options are the director's menu described from the registry (each leg's briefing line, its quality prior for this domain, its price), and the note question's options are the running workers' briefs. The translation is **not** done by asking the director to write the question - that would put a frontier call back on the path this work exists to shorten, make the same turn produce a different question twice (a calibration cannot be read off a moving question), and let the task's own text reach the option set. The facts the question carries are the registry's, which is the director's menu already. It costs nothing in latency where it matters - the shape and leg questions ride along inside the tier-1 triage request, one call; beside the director the call runs under a plan that takes seconds. Measured over six calls (18 Sep 2026, `jev-1.13.0`): the triage pair alone is 744-802ms, with the shadow questions 742-873ms - flat, inside the noise. What it does cost is tokens: 622 to 2169 per call, $0.000020 to $0.000068, because the leg question carries a line describing each open leg.

What leaves the machine is what already left it for triage: the redacted, truncated task head, or the note. Worker output, gate logs and memory do not.

```bash
captain jev shadow                  # agreement per decision point, by confidence, labelled with outcomes
captain jev shadow --point leg      # one point
captain jev shadow --target 0.95 --min 40   # a stricter bar, over more comparisons
captain why                         # one turn's: what jev said beside what captain did
```

The report reads each point as a cumulative calibration - "if the bar were here, jev agreed this often" - joined to the outcome ledger (`captain outcome`), so agreement on turns that were **accepted** can be told from agreement on turns that were rejected. `bar:` is the lowest confidence floor that reaches the target over enough comparisons, or says the sample is still too small. Four rows are counted apart from the agreement rate, so it stays honest: calls that **failed**, points jev's own answer **decided** (tier-1 triage agrees with itself), points the turn never **reached**, and picks that were **not on the menu** jev was given - forcing `/grok` names a leg that serves tasks but is no rung, and jev was never allowed to answer it.

Only when a point's bar holds up should it be gated for real - and then per point, not one bar for all of them.

**Two more axes are in the shadow, and are read by the same report.**

The **action gate** (`gate-destructive`, `gate-out-of-scope`, `gate-exfiltration`) screens what a worker is about to do; its rows live in `~/.captaincode/gate.log` and are folded into `captain jev shadow` automatically, or read on their own with `captain gate --report`. See [The action gate](#the-action-gate).

The **supervisor** (`worker-stuck`, `work-off-track`, `needs-human`, `agents-md-drift`) asks about a worker that is still running - the floor, not the dispatch. One call every `CAPTAIN_SUPERVISE_EVERY` per running worker, off the status feed the worker already produces, charged to the turn like any other decision-leg call. Nothing acts on an answer.

Both are **predictions**, not comparisons with a choice captain made at the same moment, so they are stamped from what captain later observed rather than at the moment they were asked: `worker-stuck` against whether the stall watchdog fired, `needs-human` against whether the user interrupted, `work-off-track` and all three gate nouls against the task's acceptance evidence (joined by task id, as every point is). The gate's join is one-sided and its bar is a false-positive bound, for the reason given under [The action gate](#the-action-gate). `agents-md-drift` is left **uncompared** because nothing in captain observes it - the report showing a point with no comparisons is the honest record, not a gap to fill with a guess.

### Pools: `/oss` and `/deterministic`

`/oss <task>` runs the task on open-weight models only (registry `open`, else the model family: llama, qwen, glm, deepseek, kimi, minimax, gpt-oss, mistral, gemma…). `/deterministic <task>` runs it on a leg whose **serving tuple** is green in the [Agentic Determinism Index](https://lemma-ventures.github.io/agentic-determinism-index/) right now - the latest scored appearance was byte-exact - and pins the request to that tuple through the egress proxy (OpenRouter `provider.order`, `allow_fallbacks: false`, `temperature: 0`), so the run uses the stack that was measured, not whatever OpenRouter routes to this minute. Both are modifiers like `/quality`: they count wherever they stand in the turn and compose with `/repeat`, `/parallel`, `/team`, `/frontier` and a leg prefix in either order (`/oss /repeat 5 <task>` is `/repeat 5 /oss <task>`; a named leg outside the pool still wins). Nothing in the pool → the turn runs without it and the feed says why, naming the green tuples no leg serves yet. `captain adi` prints every leg's standing and `captain legs add` registers a green tuple. As of the 2026-10-01 feed, no compiled leg is green. gpt-oss on Cerebras was green for 19 reference runs (2026-09-07 through 2026-09-26) and is not green after the 2026-09-27 score.

| Variable | Default | Effect |
|---|---|---|
| `CAPTAIN_ADI_URL` | the published `leaderboard.json` | Where the feed is read from (a URL or a local path, e.g. a checkout's `website/leaderboard.json`). Cached in `~/.captaincode/adi.json`, refreshed every 6h. `CAPTAIN_ADI=0` turns the feed off (`/deterministic` then finds no green leg). |

### Stopping a running worker without losing its work: `/interrupt`

`ctrl+c` in the TUI (opencode's abort) is forwarded by the plugin as a stop: the folder's running workers end at once, what they produced is kept as a partial, no handoff is asked. A brain that is stopped or restarted (`captaincode.sh restart`, `-rr`, a plain `kill`) ends its workers first - they are its children, and one left behind ran on for half an hour into nowhere (2026-09-19); the launcher reaps any that survive.

`/interrupt [reason]` ends the run that is in flight and keeps what it did. A worker that takes notes mid-run (**claude**, every **opencode-served leg**) is asked to stop, write a handoff - what it implemented file by file, what is left in order, the exact way to resume - and end its turn on that note; the note reaches the TUI as the turn's answer, the run history, the journal (`kind: interrupt`) and memory as a promoted note. A worker with no mid-run channel (**codex-cli**, **cursor-agent**) is stopped at once and what it streamed is kept as a partial, marked so. A worker asked to hand off that is still running after `CAPTAIN_INTERRUPT_GRACE` (default `3m`) is stopped the same way. The plugin sends the word the moment it is typed; nothing is queued. A turn the brain is still preparing (compaction, routing) is withdrawn: its worker never starts. An interrupted run is never rerouted.

A prompt that is **queued** (typed while a turn runs, shown with a `QUEUED` badge) is an ordinary user message waiting its turn; opencode's right-click menu on a message only offers copy / revert / fork, and its "Manage queued prompts" key does nothing in 1.18. Captain's sidebar plugin adds the missing pieces: **Prompts: edit or delete…** in the command palette (`ctrl+p`) or `ctrl+x p` lists the session's prompts, queued ones first, and each one can be **edited** in place (a queued prompt then runs with the new text), **deleted** on its own (a queued prompt never runs; an answered prompt loses only itself, its answer stays), or **reverted to** (stock revert: that prompt and everything after it, file changes included, `session.unrevert` brings it back). **Delete last prompt** is `ctrl+x d`. The palette entries *Edit queued prompt* and *Delete queued prompt* open the same list narrowed to what is queued.

### Prompts typed while a turn runs

A prompt typed while a worker is busy waits (opencode shows it `QUEUED`).
opencode starts one next turn for everything that waited, so several
queued prompts reach captain together; captain runs them **one after the
other**, each as its own turn - its own head
(`/codex-cli …`, `/cursor …`, a bare prompt routed as usual), its own
worker - and each seeing the answers before it. The answers stream into the
one assistant message, each under a `[captain] queued k/n` line naming the
prompt it answers. To reorder or drop what is waiting, use the prompts
dialog (`ctrl+x p`) before the running turn ends.

With two or more prompts waiting, the director reads the queue once, in one
short judge call, and decides the order: work that changes an artifact (a
paper, code, a roadmap) runs before work that reviews, grades or tests it,
a prompt runs after the one whose result it needs, and independent prompts
keep the order typed. A queued `/btw` is a note, not work: it joins the
prompt it concerns, as "A note I added while this was queued: …", and does
not run on its own. The answer opens with what changed, for example
`[captain] queue: order: 3 → 1 · note 2 joins 1 - the review reads the paper
after the security change`. A failed or malformed reply runs the queue as
typed. `CAPTAIN_QUEUE_ORDER=off` always runs it as typed. In either case a
decision record (a prompt that starts "Record the user's") runs before the
other waiting prompts, so they work from the answer.

### Steering a running worker: `/btw`

`/btw <note>` hands a note to the worker that is **already running** - a constraint you forgot, a mistake you spotted in its progress feed - so it complements or amends the prompt it started with instead of arriving as the next turn, after the wrong thing is done. Three transports take a note mid-run: **claude** (`claude -p` reads it on stdin and folds it into the running turn at its next tool boundary), every **opencode-served leg** (glm, grok, kimi, gemini, codex, free… the note is merged into the busy session's turn), and **codex-cli** on its `codex app-server` transport — the default since 17 November 2026 (dq-261117-5008de), with `CAPTAIN_CODEX_TRANSPORT=exec` as the opt-out. Live-qualified 17 November 2026 against codex-cli 0.169.0: one real turn answered with its thread id, usage and first-output time, and a note sent mid-turn amended that turn's answer; the check also caught and fixed two 0.169 wire changes (the usage notification renamed to `thread/tokenUsage/updated`, and the steer context's inner `name` field refused). Each turn gets one stdio-only process and a fresh thread. Captain checks the generated schema for `thread/start`, `turn/start`, `turn/steer`, `expectedTurnId`, `additionalContext`, and `turn/interrupt` before using it. A failed check falls back to `codex exec`, and `captain doctor` prints the reason. A refused steering request also falls back to the next-turn behavior and reports the server's reason. The model, effort, workspace, sandbox, approval policy, MCP settings and proxy settings match the exec path. JSON lines are capped at 16 MiB. **cursor-agent** and **codex-cli** with `CAPTAIN_CODEX_TRANSPORT=exec` have no mid-run channel: the note runs as the turn that follows, which is what the TUI would have done anyway. The plugin sends the note the moment it is typed (`POST /v1/btw?cwd=`) and, once the brain has taken it, refuses the message so the TUI does not queue a copy behind the running turn - the toast is the receipt. A note typed while the turn is still being prepared (compaction, routing) is held and is the worker's first input. Only a note nobody could take goes through as an ordinary turn. The turn shows the note where it landed: `> /btw → grok: …` in the streamed answer, with the reason when several workers were running - a team, a workflow - and the note went to the one it concerns: the worker you addressed (`/btw @grok …`, `/btw claude: …`), else the director's pick from the workers' briefs (one short judge call), else all of them. The progress feed shows `btw from the user taken: …` when the worker has it.

### Naming the thread: `/rename`

`/rename [title]` sets the session's title - what the TUI shows for this thread - instead of the auto-generated name, which is taken from the first message and can be meaningless when that message is an error. With no argument the name is built from the repository the TUI is open in and the thread's recent prompts: the plugin reads the session's last few user turns, sets `<repo>: <newest request>` immediately, then asks the brain's cheapest leg to fold repo and context into a tidier title and replaces it when that lands. `/rename <title>` sets exactly the title you type. The plugin writes it through opencode's session API and refuses the turn, so nothing is queued; the toast is the receipt. Registered as a captain command, it overrides opencode's built-in `/rename` dialog.

### OpenShell workers

Name `openshell` explicitly to run one task through the prepared OpenShell pilot.
It is excluded from automatic routing and escalation ladders. Both
`captain with openshell "<task>"` and the brain's `/openshell` path use the
sandbox runner, and `/team /openshell <task>` runs a sandbox-only team the
director plans (below). A failed sandbox worker never reroutes to a host worker.
Any other route is refused before a sandbox starts, including a host `/team`
that picks it or names it beside host legs, because only these entries save the
task first, bind cancellation to the controller and keep the verified export.

| Variable | Default | Effect |
|---|---|---|
| `CAPTAIN_OPENSHELL_PREPARED` | required | Directory produced by the pilot's `prepare.py`, including binaries, Shield and Python environment |
| `CAPTAIN_OPENSHELL_ALLOWED` | required, or a confirm line | Comma-separated, repository-relative paths of 1-64 existing files the worker may edit |
| `CAPTAIN_OPENSHELL_VERIFY` | required, or a confirm line | JSON argv array, such as `["python3","-m","unittest"]`; 1-32 nonempty arguments, with no implicit shell parsing |
| `CAPTAIN_OPENSHELL_PILOT` | required | `examples/openshell-pilot` of a Captain checkout you trust. Its controller runs on the host, so it never defaults to the repository being sandboxed |
| `CAPTAIN_OPENSHELL_REPO` | current workspace | Repository to snapshot; resolved to its top level |
| `CAPTAIN_OPENSHELL_REVISION` | `HEAD` | Commit or ref, resolved once to a full commit ID before execution |
| `CAPTAIN_OPENSHELL_PROFILE` | `glm-cheap-z-ai-fp8` (GLM 5.3 Flash on Z.AI's ZDR endpoint) | Pilot inference profile: `nim`, a kept gpt-oss lane, or a registry-generated profile from the pilot's `catalog.json` (`captain openshell profiles`). A new task runs only on a profile that passed the pilot's 18-check fixture 3 times out of 3, with the one repair a task gets, in the last 30 days (`captain openshell qualify`), on the same OpenShell version and VM driver hash as the prepared runtime; `python3 <pilot>/profiles.py --prepared <dir>` lists which are |
| `CAPTAIN_OPENSHELL_RUNTIME` | `vm` | `vm` or `docker`; the runtime must pass the pilot's enforcement gates |
| `CAPTAIN_OPENSHELL_PROTECTED` | empty | Additional comma-separated file paths whose content must stay unchanged; Git metadata is always outside the writable scope |
| `CAPTAIN_OPENSHELL_BASELINE` | `any` | Expected baseline result: `fail` for a regression task, `pass`, or `any`; final verification must pass in every mode |
| `CAPTAIN_OPENSHELL_CONCURRENCY` | `1` | Maximum simultaneous sandbox workers, 1-8; an explicit parallel stage accepts 2-4 workers |
| `CAPTAIN_OPENSHELL_DIRECTOR` | `none` | `none` or `claude`; arbitration is only needed for teams with overlapping patches. `/team /openshell` needs `claude`, which also plans the split |
| `CAPTAIN_OPENSHELL_ADVISORY_REVIEW` | `1` | Advisory review after an exported patch: `1` runs tool-less Claude on the host in an empty temporary folder; `0` disables it |
| `CAPTAIN_OPENSHELL_ATTACH` | unset | `1` makes `/openshell <prompt>` answer in a new sandbox on an existing OpenShell gateway and Shield, with an MCP server, instead of running an edit task. It changes no repository file and needs none of the settings above except `CAPTAIN_OPENSHELL_PILOT`. Refused under a strict dollar cap ([strict dollar caps](#openshell-workers)). Experimental and not qualified: it runs only with `CAPTAIN_OPENSHELL_DEMO_WAIVER=unqualified`, and every answer says so. Each turn is a fresh sandbox that gets the typed message only, without the TUI's system prompt or earlier turns, so a follow-up must restate what it needs; the answer says so. An answer over 8,192 bytes is not cut short: the turn fails, and the error names the `answer.txt` that holds it. A run that passes with an empty answer, as when OpenCode writes no text after its tool calls, fails too. The turn, creating the sandbox included, ends at `CAPTAIN_WORKER_TIMEOUT`; deleting the sandbox can take two minutes more. `pilot_revision` in the run's `attached.json` names the commit of the `CAPTAIN_OPENSHELL_PILOT` checkout, and whether tracked files there were changed. The settings below go with it |
| `CAPTAIN_OPENSHELL_IMAGE` | required with `ATTACH` | Sandbox image pinned by digest (`name@sha256:...`) |
| `CAPTAIN_OPENSHELL_PROVIDER` | required with `ATTACH` | OpenShell provider that holds the model key; attached as the sandbox's only provider |
| `CAPTAIN_OPENSHELL_POLICY` | required with `ATTACH` | Sandbox policy file. The run stops before the worker starts unless the policy the gateway applied reaches only the profile's model route, behind a fail-closed Shield, and the MCP URL by the MCP protocol for exactly `CAPTAIN_OPENSHELL_MCP_TOOLS` |
| `CAPTAIN_OPENSHELL_MCP_URL` | required with `ATTACH` | `https://host[:port]/path` of the MCP server; plain `http` only for a server on this machine |
| `CAPTAIN_OPENSHELL_MCP_TOOLS` | required with `ATTACH` | Comma-separated MCP tools the worker may call, named with `a-z`, `0-9` and `_` only. A run that calls none of them fails: OpenCode can drop the MCP server, for example when its tool list fails, and still answer without the data. The calls are counted in the worker's own transcript, and a call that returned an error counts too, so this catches a dropped server, not a forged answer. The independent record is the MCP server's own log |
| `CAPTAIN_OPENSHELL_MCP_TOKEN_FILE` | required with `ATTACH` | File of yours, mode 0600, holding the MCP bearer token. The token reaches the worker on stdin only; Captain passes the path, never the value |
| `CAPTAIN_OPENSHELL_SHIELD_AUDIT` | unset | The running Shield's audit file. When set, the answer reports the requests Shield forwarded for the sandbox, what the priced ones were charged and by whom, and, behind a capped Shield, what it committed against its cap. The ledger charges the bill only when every request was priced, else the committed amount as an estimate ([RUN_RECORDS.md](RUN_RECORDS.md#openshell-exports)). Unset, the turn's cost is unknown |

There is no default verification command. JSON preserves spaces, commas and
quoting inside arguments. An operator who explicitly supplies a no-op check
has not established correctness; choose the repository's real tests.

If `CAPTAIN_OPENSHELL_ALLOWED` or `CAPTAIN_OPENSHELL_VERIFY` is unset, the
sandbox does not start. Captain proposes paths cited in the task that exist
in the pinned commit, and a test argv taken from the repo (`go test ./...`,
`npm test`, `python -m pytest`, `cargo test`, or `make test`) with the shell
redirection removed. You start the run by sending the same task prefixed with
`confirm allowed=file.go verify=["go","test","./..."]`. A path you did not
write is not added. `CAPTAIN_OPENSHELL_PREPARED` and `CAPTAIN_OPENSHELL_PILOT`
stay machine settings.

Under a strict dollar cap, each tool-less director call reserves
`CAPTAIN_OPENSHELL_DIRECTOR_USD` (default $0.05) before it runs. That
reservation is the charge, because the subscription returns no bill. The
sandbox then admits only the remainder. Shield's committed amount is what the
ledger records when the provider bill is incomplete.
The prepared image must contain the test runtime and dependencies.

**Advisory host review.** After every successful sandbox run that exports a patch
(solo, workflow, team, and recovered), an advisory review runs on the host using
`claude -p --safe-mode --tools "" --strict-mcp-config` in an empty temporary folder.
It is enabled by default unless `CAPTAIN_OPENSHELL_ADVISORY_REVIEW=0`. The review
is untrusted model output: it never applies, edits, or signs patches. It counts as
one director attempt in `CAPTAIN_MAX_ATTEMPTS` admission. Under a strict cost cap,
it reserves `CAPTAIN_OPENSHELL_DIRECTOR_USD` ($0.05). If the attempt cap or strict
cost cap cannot cover the review, the review is skipped and the run succeeds with
`advisory review skipped: <reason>`. The review text (masked and truncated to 16 KiB),
model, duration, status, and any skip reason are saved on the attempt record in the
ledger. `captain task inspect` prints the first 300 characters.

The direct CLI bypasses the host OpenCode server, routing ladder and director.
It refuses `--until`; phrases such as "until tests pass" stay in the task prompt
and never compile into host commands. The configured verification argv and
bounded repair run inside the sandbox. Ctrl+C or SIGTERM requests controller
cleanup and waits for it before exiting. The CLI saves task/attempt state,
verified exports and a handoff brief in its local ledger before reporting success.
A cancelled run retains its record without publishing a verified export.

The HTTP entry accepts `model: "openshell"` or a leading `/openshell` with
`model: "auto"`. It uses the explicitly configured repository or request workspace;
it does not switch repositories based on prompt text. It bypasses host memory
injection, skill staging, compaction, cached team plans and director grading.
Conversations above 16,384 characters are refused before dispatch, rather than
sent to a host compactor. Ordinary workflow IDs and host gates are refused.

`CAPTAIN_MAX_WALLTIME` now bounds the complete OpenShell task, including parallel
workers, repairs, verification and sequential handoffs. For example, `10m` gives
all stages one ten-minute deadline. The task ledger and checksum-bound sequence
plan retain the original limit; downtime counts, and neither manual nor startup
recovery resets the clock. A smaller current limit can shorten the remaining time.
Expired tasks do not dispatch another worker. Expiry during execution requests
controller cleanup, withholds the export and records a failed task with a wall-time
stop reason, rather than claiming verification failed. Cleanup may outlast the
deadline by the controller's shutdown grace period.

`CAPTAIN_MAX_ATTEMPTS` now gates the whole plan before the first worker starts.
Admission counts one slot per worker, each configured repair (zero or one), and,
when a director is configured, two slots per possible conflict group in each
stage. A group needs at least two edit workers, so a stage with N edit workers
reserves `2 * floor(N / 2)` director slots, including malformed-JSON
retries. Review workers count once and cannot form patch conflicts. Verification
sandboxes do not invoke a model and use no attempt slots. An attempt here is a
worker session or director invocation, not each inference request in a tool loop.

Admission is conservative: the complete worst-case plan must fit, even if workers
pass first try or write disjoint files. Unused repair/ruling slots are not
redistributed. The default solo edit needs two slots; an edit followed by a review
needs three. JSON teams can set `repair_attempts: 0`. `run.json` reports
`attempt_budget.limit` and `attempt_budget.required` as an admission bound.
`attempt_usage` separately records actual worker sessions, repairs and director
invocations, including a malformed-JSON retry. CLI/HTTP completion reconciles
these counts into the ledger's settled attempts, even after failure or cancellation;
unused slots are not charged. Task-linked recovery totals completed and resumed
stages once, on the continuation attempt. Verification sandboxes are excluded.

Missing or invalid counts are unknown, never zero; a refusal before any sandbox
starts settles a known zero. `unmeasured` counts executions whose attempt count
is unavailable; the ledger's `unmeasured_executions` and
`captain budget` label the settled total as a lower bound and stop further budget
admission. Older director records and custom directors without instrumentation
have unknown counts. Reconciliation occurs when the controller returns, not while
it is running; a process killed before returning still needs recovery or inspection.
The reserved counter does not represent OpenShell's static plan admission.

New sequence plans checksum-bind the original cap. Recovery checks the whole
original plan, including completed stages, so restarting never grants another
allocation. Removing or raising the environment cap cannot enlarge that saved
allocation; a tighter current cap can refuse recovery. The CLI/HTTP ledger keeps
the configured cap and an `attempts_exhausted` stop reason on admission refusal.
Invalid or negative attempt settings refuse execution; zero means unlimited.

The pilot retains its per-worker deadlines and bounded repair. Wall-time settings
must be zero (unlimited) or a valid duration of at least 1ms; invalid values refuse
execution. Shorter caller and worker deadlines still apply.

**Strict dollar caps.** With `CAPTAIN_STRICT=1` and `CAPTAIN_MAX_COST` (or a strict
task budget), each worker's Shield holds it to a share of the cap, request by
request. Admission splits the cap evenly across every worker the plan can start,
rounded down to a micro-dollar, so the shares never add up to more than the cap.
Unused shares are not reassigned. Before forwarding a request, Shield reserves its
worst case: prompt tokens bounded by the forwarded body's bytes plus 4,096, and
completion tokens by the clamped `max_tokens`, both at the lane's pinned price
ceiling (`profiles.py`, 25-40% above the 2 October 2026 list prices). Shield also
sends the ceiling, with a zero per-request fee, as OpenRouter's `max_price`, so a
provider that raised its price is refused before it generates. A request whose worst case does not fit the rest
of the share is refused with `shield_budget_exhausted` and never reaches the
provider.

A priced response replaces its reservation with the provider's bill. A request the
provider turns away with HTTP 429 and an error alone gives its reservation back
when it asked for the model's tokens alone.
OpenRouter [does not charge](https://openrouter.ai/docs/guides/features/zero-completion-insurance)
for the model's tokens in a reply that has an error and no output. It can still
charge for a web search or file parsing that ran first. So Shield gives back only a
request whose fields, tools and content parts are all on a list of shapes that
cost tokens alone (`tokens_only` in `response.py`): the worker's own function tools,
text, and images sent in the request. A request with a plugin, a server tool, a
file or URL part, a model variant such as `:online` (which runs a web search), or a
field not on the list keeps its reservation through a 429.
Any other unpriced, failed or missing response keeps the whole reservation.
A bill above its reservation would mean the bound failed: Shield then refuses
every later request, and Captain fails the worker. A Shield restarted for the same
worker rebuilds the committed total from its fsync'd audit. Captain also fails a
worker whose report lacks the budget, names another limit or shows more committed
than its share.

Strict caps need a priced lane: an OpenRouter lane (`cerebras`, `sambanova`,
`together`, `deepinfra`, `crusoe` or `parasail`) or a priced profile from the
generated catalog. NIM returns no price and is refused. The host director calls
are priced by reservation: the `/team /openshell` planner and each possible
conflict ruling reserve `CAPTAIN_OPENSHELL_DIRECTOR_USD` each, as described
above. Verification sandboxes call no model and get a zero allocation.
Recovery of a strict-capped run (`--resume`, task resume and startup recovery)
subtracts the committed spend of the verified stages, of each set-aside run and
the director reservation from the saved cap. A set-aside run with no known
commitment counts as its full worker share. A verified stage with no known
commitment refuses the recovery. An unreadable `CAPTAIN_MAX_COST` under
`CAPTAIN_STRICT` refuses execution. Attached mode (`CAPTAIN_OPENSHELL_ATTACH=1`) refuses any strict cap before it creates anything: the gateway's Shield already runs with its own cap, which Captain can neither set to the task's share nor check. `run.json` keeps `cost_budget` and each
worker's `report.shield.budget`. When the provider bill is incomplete, the
ledger charges Shield's committed amount.

Spend is read at the Shield, not from the worker. Each response's audit row keeps
the provider's own token counts and, on OpenRouter lanes, its `usage.cost`; no
content is recorded. Every worker's `report.shield` in `run.json` totals its
requests, priced responses, prompt, completion and reasoning tokens, and dollars,
including a worker that failed its checks or was cancelled after it started.
The run's ledger charge is **measured** only when every request that crossed
Shield came back priced. A blocked, failed or unpriced call, or a worker stopped
before its tally, leaves the charge **unknown**, never a false $0. Lanes without a
returned price, such as NIM, are unknown for now.

Task and attempt records are saved before dispatch. The response headers
`X-Captain-Task-ID` and `X-Captain-Attempt-ID` identify the run; streaming clients
receive the task ID before execution. Success is returned only after the export
and handoff have been saved. Client disconnects, `/interrupt` and task cancellation
request controller cleanup and withhold the export. Overlapping identical HTTP
requests share a run only within the same workspace; completed exports are not
replayed for later requests, whose snapshot may have changed.

The snapshot contains committed files only. Uncommitted and staged edits stay
outside it, and the result names the pinned commit. Captain rechecks the exported
patch on the host without executing it, then verifies the combined tree in a
fresh sandbox. Failed verification returns an error and no apply instruction.
The brain skips its ordinary host test/repair loop for this solo leg.

`/interrupt` cancels the controller and waits for its bounded cleanup. Run
records, exports and evidence remain under `~/.captaincode/openshell/`.
The result is a patch to review and apply explicitly; it does not edit the
current checkout. For brain runs, `captain task artifacts <task-id>` and
`captain task inspect <task-id>` show the repository, pinned revision, files,
patch checksum, sandbox verification argv and run record. These references
survive a brain restart and are marked **exported (not applied)**. Existing
host edits are not attributed to the sandbox, and interrupted reports are
not converted into successful deliveries.

An explicit parallel workflow can run 2-4 OpenShell workers against the same
pinned snapshot. Set the concurrency limit to at least 2 to run them together:

```sh
CAPTAIN_OPENSHELL_CONCURRENCY=2 captain with openshell \
  '/openshell refactor parser.py + /openshell refactor formatter.py'
```

The same expression works through the HTTP entry with `model: "auto"` or
`model: "openshell"`. Each worker receives the earlier conversation plus its
own assignment, with the configured profile, edit scope and verification argv.
Every worker must pass independently. An unsuccessful worker or unresolved
conflict stops the workflow without publishing a partial export; individual
diffs and reports remain available. Conflicts need an explicitly configured
director. The selected patches must then pass verification together in a fresh
sandbox before Captain exports one patch. The local checkout and index stay
unchanged. Cancellation reaches every active controller and waits for cleanup.

The ledger tracks the workflow as one task and one aggregate attempt; the
linked `run.json` records each worker and repair, its evidence and any ruling,
with `require_all: true`. Wall-time limits, conservative whole-plan attempt caps
and strict dollar caps apply through both CLI and HTTP.

`/team /openshell <task>` lets the director plan up to 4 sandbox stages, with
1-4 workers per stage and at most 8 workers total. Workers within a stage run
in parallel; later stages receive the preceding verified tree through the same
runner as typed `/openshell ... + /openshell ... > /openshell ...` workflows. It needs
`CAPTAIN_OPENSHELL_DIRECTOR=claude`: the same tool-less `claude -p` (no tools,
MCP servers, customizations or saved session, in an empty directory) plans the
split and rules on conflicts. Like the rulings, it runs on the host, outside the
sandbox and Shield, so it receives only the task and the configured editable
paths: no conversation, memory or repository content.
Each worker receives the conversation, the team task and its own assignment.
A plan cannot change the configured profile, edit scope or verification argv,
and each stage explicitly selects `edit` or `review` mode. Review workers have
no editable scope or repair attempt, must pass the configured checks, and must
export an unchanged tree. Review prose is not an approval or an instruction to
later stages. The planner favors one stage for tasks without dependencies.

The task is saved before the director is asked. Configuration, the attempt cap
and the prompt size are checked before the planning call. The planner's calls
(one, or two after a reply with no valid JSON) count as director attempts. They
come off `CAPTAIN_MAX_ATTEMPTS` before the team's own admission and settle with
the task's attempt usage beside the conflict rulings; the run's `run.json` does
not include them. Like rulings, their subscription tokens are not priced. The
rationale, stage boundaries, modes and assignments are saved on the task
(`captain task inspect` lists stage/worker IDs) before any sandbox starts.
A plan that fails, spends the attempt cap, cannot be saved or is cancelled starts no sandbox. Naming a
host leg beside it (`/team /openshell /claude`) or combining `/team` with typed
stages is refused before planning. Recovery reuses the saved stages without
asking the planner again. Planning calls remain counted against the root attempt
cap and settle once with the resumed task, even across repeated restarts.

Use `>` to hand a verified snapshot to the next stage. A workflow accepts up to
4 stages, 4 workers per stage, and 8 workers total; every worker needs an explicit
assignment. Parallel and sequential stages can be combined:

```sh
captain with openshell \
  '/openshell refactor parser.py + /openshell refactor formatter.py > /openshell simplify their shared parsing logic'
```

Each stage starts only after its workers and fresh-sandbox integration check
pass. The next stage receives that exact verified tree, under the same profile,
edit scope, protected files and verification argv. Later baselines must pass even
when the initial task requires a failing baseline. Earlier model answers are not
injected as instructions; the handoff is the verified repository state.

Snapshots live in a separate local repository under the run directory. Its Git
hooks and content filters are disabled; intermediate commits inherit the source
commit's identity and timestamp and never enter the operator's repository history.
The final patch spans the original revision through the last verified tree.
Edit workers must produce a change. An explicit review worker must export no
changes and pass verification against the unchanged snapshot.
Cancellation or failure withholds the cumulative export and prevents later stages.
One public two-stage fixture passed live through HTTP on 2 October 2026 (see the
[sequential report](../examples/openshell-pilot/results/2026-10-02-sequential-entry.json)).

Use `--review` at the start of an OpenShell assignment to inspect a snapshot
without exporting edits. It works alone or between editing stages:

```sh
captain with openshell \
  '/openshell refactor parser.py > /openshell --review inspect the refactored parser and report findings'
```

The workflow still uses the operator's configured profile, protected files and
verification argv. Review workers receive no edit scope, require a passing
baseline and get no repair attempts. Their empty patch must match its checksum;
Captain rechecks that it reproduces the same tree and verifies that tree in a
fresh sandbox. A changed review export, failed check or cancellation stops the
chain. Review findings remain untrusted prose in `[stage-N/]tasks/<id>/answer.txt`; passing
the configured checks does not mean the model approved the code.

For a JSON team, set `"mode": "review"`, `"allowed": []`,
`"baseline": "pass"` and `"repair_attempts": 0` on the task. Omitted mode stays
`edit`. A workflow containing only reviews returns **verified unchanged
snapshot; nothing to apply**, with durable evidence and no apply command.

`run.json` is saved atomically before dispatch and after each handoff. Its `stages`
array links the input revision, verified tree, next snapshot and stage report.
New sequences also save an owner-only `sequence.json` with the complete plan and
runtime fingerprints. To continue after the coordinator stops between verified
stages, use the same build and prepared runtime:

```sh
captain openshell --resume "$HOME/.captaincode/openshell/<run-directory>"
```

Resume revalidates every completed stage's gates, patch hashes, edit scope,
verification argv and snapshot lineage before running any unfinished stage. A
completed workflow is rechecked without more model or director calls. A run lock
refuses concurrent controllers and is released by the operating system after a
crash. Changed scripts, provider policies or prepared binaries require a new
workflow; credentials still come from the current environment and are not saved
in the plan.

Recovery reuses only verified stages. When a cancellation or a brain stop halts a
stage's workers, the controller waits for them to stop and records that stage run
as `interrupted`. Recovery sets the run aside and runs the stage again from the
same snapshot, in `stage-N-rerun-K`. The stopped run keeps its directory, and its
measured attempts and Shield spend still count. With an attempt cap, the attempts
already used plus the worst case of the remaining stages must fit, and an unknown
count cannot. A stage that failed its checks, or one still marked running because
its controller died (its workers may have outlived it), is refused, so an
uncertain worker is never launched twice. Inspect and clean up that stage before
starting a new workflow. Older runs without a saved
plan cannot be resumed. The command updates the sequence's local run record and
returns an export; it does not rewrite the original brain task or attempt, apply
files, or enable automatic brain restart recovery.

New CLI and HTTP sequential tasks also save the run directory and plan checksum
in their durable attempt before any sandbox starts. After a brain restart, use
the task API to continue a verified checkpoint under the original task:

```sh
captain task inspect <task-id>
captain task resume <task-id> <interrupted-attempt-id>
```

The task command validates the saved plan, runtime, gates and patches while holding
the sequence lock, then saves a new attempt linked to the interrupted one before
launching its controller. The old attempt becomes failed; the new one owns the
continuation and its eventual export, charges and handoff. The command returns the
new attempt ID immediately; inspect the task for completion or use `captain task
cancel <task-id>` to stop it. Disconnecting the resume client does not cancel the
accepted continuation. A cancellation withholds exports and stops the controller.

Each newly verified stage advances `verified_stages` and `evidence_sha256` in the
attempt checkpoint. The digest binds the original start time, snapshot lineage,
exact completed stage reports (including checks, patch digests and measured usage),
and the set-aside attempt summaries for those stages. Task and startup recovery
compare this digest before admission and again before dispatch. Reused stages do
not roll the checkpoint back; replacing a digest at the same stage is refused.

A failed ledger save stops progression before another worker starts. If a stage
completed on disk but its evidence checkpoint was not saved, task recovery refuses
to adopt that unanchored result. Older task checkpoints without the evidence digest
are also refused. Inspect the retained records before choosing explicit
`captain openshell --resume <run-directory>`, which performs local consistency
checks but has no independent ledger anchor. This protects completed-stage evidence
against changes confined to the run directory; it does not protect against an
actor who can also rewrite the trusted ledger. An interrupted stage's unverified
usage remains subject to the existing reconciliation limits.

Missing or changed checkpoints, stages still marked running, settled task usage, strict
dollar budgets and expired workflow deadlines are refused before dispatch. Solo
and single-stage tasks have no sequence checkpoint and cannot use this task-level
recovery. No exported patch is
applied to the host. The legacy `/v1/resume` endpoint refuses sandbox tasks; use
`captain task resume` so recovery validates evidence before changing ownership.

Automatic recovery is off by default. Set `CAPTAIN_OPENSHELL_AUTO_RESUME=1` in the
brain environment to recover eligible sequences once on startup. The brain binds
its HTTP listener first, saves reconciliation, and then processes interrupted
sandbox workflows one at a time. Each continuation uses the same locked validation
and durable admission as `captain task resume`; it does not rerun completed stages.

Only previously running controllers with a checkpoint timestamp in the last 24
hours are eligible. Restart time does not refresh that age. Waiting-for-input tasks,
operator interruptions, pending cancellations, changed plans/runtime, failed or
still-running stages, settled usage and unsupported budgets are not dispatched. Rejections stay
visible in lifecycle records and the brain log for explicit inspection. Cancellation
intent survives reconciliation and also blocks manual resume; start a new workflow
if you intend to perform that work again.

Startup continuations are labelled `sandbox restart recovery` in the charge tree.
Inspect their task and artifacts as above. Shutdown stops the active startup
continuation, withholds its export, leaves it resumable as described below, and
stops the queue. This is a single startup pass, not a retry loop or mid-worker
recovery.

Stopping the brain cancels every sandbox controller it started, including HTTP
runs and accepted `captain task resume` continuations, and refuses new ones. It
waits up to 3 minutes 30 seconds for their cleanup before exiting, and delivers
no export. A sequence that saved a checkpoint is not recorded as cancelled. Its
attempt stays running in the ledger, the next start marks it interrupted (`brain
process restarted`), and `captain task resume` or startup recovery continues it,
running the stopped stage again. The HTTP error names that command, and the run's
usage settles when the continuation finishes. Solo and single-stage runs, runs
past their deadline, and runs with a pending cancellation are recorded as
cancelled.

Both recovery paths passed live on one public edit-then-review fixture on
2 October 2026: see the
[task recovery report](../examples/openshell-pilot/results/2026-10-02-task-resume-entry.json)
and the
[startup recovery report](../examples/openshell-pilot/results/2026-10-02-startup-recovery.json).
Rerunning a stage stopped mid-run passed live on the same fixture: see the
[stage rerun report](../examples/openshell-pilot/results/2026-10-02-stage-rerun.json).
That stop cancelled the controller; the brain's own stop path has unit tests only.

The VM runtime needs Docker's local image store. It uses `DOCKER_HOST` when set,
otherwise the active `docker context`, and refuses an endpoint without a socket
rather than asking a registry for the local-only worker image. Set `DOCKER_HOST`
explicitly when the brain runs with a `HOME` other than your own.

Mixed host/sandbox workers, host gates and cached workflow IDs remain
unsupported. Use
`captain openshell --team` for a JSON team with distinct per-worker profiles,
scopes and verification commands.

See the [pilot setup and limits](../examples/openshell-pilot/README.md).

### Workers and watchdogs

| Variable | Default | Effect |
|---|---|---|
| `CAPTAIN_WORKER_TIMEOUT` | `15m` | Base cap per worker run (frontier legs get 2×). Past it a run is cut only when **quiet**: silent longer than the idle window with no tool running, or longer than the tool window with one. A run that keeps producing output or has a tool in flight is never cut for taking long. |
| `CAPTAIN_WORKER_CEILING` | none | Optional absolute wall-clock stop, whatever the run is doing. Unset by default. |
| `CAPTAIN_WORKER_STALL_TIMEOUT` | `4m` | No session activity for this long with no tool running ⇒ stalled, subject to a REST cross-check. |
| `CAPTAIN_WORKER_TOOL_TIMEOUT` | `12m` | How long a run may be silent **while a tool is running** (a build, a test suite, a CI watch) before it counts as quiet. opencode bounds a bash tool at 10m, so longer is a wedged tool, not a slow one. |
| `CAPTAIN_WORKER_IDLE_TIMEOUT` | `90s` | Idle gap inside an opencode worker run with no tool in flight. `carbon` has a 5-minute floor, which also raises its no-activity window: Gemini 4 Carbon thinks for minutes between steps after reading many files. |
| `CAPTAIN_WORKER_CLI_IDLE_TIMEOUT` | `30m` | Same for the CLI legs (claude -p, codex exec, cursor-agent), whose reasoning is invisible: minutes of silence between two tool calls is thinking, not a stall. |
| `CAPTAIN_WORKER_LIVENESS` | on | Once a minute, read a silent CLI worker's own process: CPU time or network traffic moving (a model streaming tokens) counts as activity, so a working run is never cut for silence. A run quiet for 5 minutes or more says so in its status, with whether the process is idle. When a CLI worker ends, the processes it started and left running are named in the run's status (not killed: a deliberate watcher must survive). `0` turns it off. |
| `CAPTAIN_WORKER_CLI_TOOL_TIMEOUT` | `2h` | How long a CLI leg may be silent while one of its tools runs (a benchmark, a long test): the CLI bounds its own tools, opencode's 10m bash cap does not apply. |
| `CAPTAIN_WORKER_FROZEN_TIMEOUT` | `15m` | How long a CLI worker (`claude -p`, `cursor-agent -p`, `codex exec`, `codex app-server`, `grok -p`) may stay frozen before it is cut, whatever its tool window says. Frozen means: under 50 ms of CPU a minute in the worker and in every process it started, no network traffic on the worker or those processes, and no process started or ended. A tree of more than 32 processes is not called frozen. A negative counter, a counter that goes backwards, or a total that does not fit in a signed 64-bit sum is not called frozen. A tree where some processes have a network counter and some do not is not called frozen. An incomplete network sample still counts the worker's own CPU as activity. A tree where no process has a counter stays on CPU. A live worker spends about 0.4 s a minute even while it waits on a tool, and its Bash tool stops itself at 10 minutes. A frozen worker is stuck: on one Mac, workers froze on a `find` into `~/Downloads`, `~/Desktop` and `~/Documents`, folders macOS guards with a privacy prompt, and each lost 2 hours. The run ends with `frozen for 15m` in its error. Needs `CAPTAIN_WORKER_LIVENESS`. `0` turns it off. |
| `CAPTAIN_BRIEF_EVERY` | `5` | Finished runs in one repository between two roadmap briefs. The brain builds the brief from the roadmap documents, their git history, the open decisions and the run journal, saves it under `~/.captaincode/briefs` and shows it once: in the `/repeat` watch, or at the start of the next turn in that folder. A `/repeat` loop also gets a closing brief that covers its rounds (50 at most). Each round of that loop starts from the current brief of the repository that round runs in. A task that names one other repository reads that repository. A mention, two names, or a decision record keep the folder the loop started in. A name in the brief, the round contract, the decision list, or an earlier round does not move the worker. Routing keeps the task only. A word in that record does not grant a publish, a lane, a pool, or a skill. The record does not make the round a title, a route word in it stays as written, and a round is not replaced by an abandoned answer of the same task. A line in the decision list or an earlier round is indented, so it cannot pose as a captain instruction. A captain, system, or assistant marker in that record is rewritten. A lookalike letter, a fullwidth bracket, or an invisible prefix is rewritten the same way. The loop stops before the next round when nothing can start: every open item waits for the user, is blocked, waits on another item, or is only proposed, or every item is completed or already built. An on-going item, or a backlog item that can start, keeps the loop running. A new `/repeat` runs one more round. A repository with no roadmap table gets none, and that loop does not stop for a missing brief. `0` turns the briefs, the round start and that stop off; `/roadmap` and `captain roadmap` still work. |
| `CAPTAIN_SUMMARY_EVERY` | `10` | Finished runs in one repository between two refreshes of its roadmap summary, `.captaincode/roadmap-summary.md`. The brain gives the summary leg the board, the runs and the commits since the summary last changed, and the summary itself, and merges the answer into the file in the checkout. A repository with a roadmap and no summary gets its first one. `0` turns the refresh off; `captain roadmap --summary` still writes it on request. |
| `CAPTAIN_SUMMARY_LEG` | compaction leg | The leg that writes the roadmap summary. An unknown leg is ignored. The compaction leg and then `free` are tried after it. |
| `CAPTAIN_BRIEF_NARRATIVE` | on | The model calls of an automatic brief, on the compaction leg (`CAPTAIN_COMPACT_LEG`). One call writes up to five plain sentences on top of the brief's facts. A brief written after n runs outside a `/repeat` loop also digests each run it lists that has no digest yet: one call per run, 6 at most, the same two-sentence digest a loop round gets, from the run's whole answer in the run history. A digest is saved and never written twice. Each call is billed as its own task row. `0` keeps the brief to its facts and makes no call. |
| `CAPTAIN_BRIEFS_DIR` | `~/.captaincode/briefs` | Where saved briefs and run digests go: two files per repository (`<id>.jsonl`, at most 200 briefs; `<id>.runs.jsonl`, at most 600 digests), mode 0600. A linked worktree shares its repository's files. A brief quotes prompts and a digest quotes the work, so the folder is private; secret-shaped text in a digest is masked. |
| `CAPTAIN_WORKER_FIRST_EVENT_TIMEOUT` | `90s` | Nothing at all from a fresh worker ⇒ treat the leg as down. |
| `CAPTAIN_WORKER_LOGS` | on (`0` disables) | Write `~/.captaincode/runs/<id>-<leg>.log`. |
| `CAPTAIN_WORKER_CALLBACK` | on (`0` disables) | The line on every worker prompt that tells a worker to arm `captain send` for work that outlives its turn, instead of promising to report later ([CLI](CLI.md#what-every-worker-prompt-carries)). |
| `CAPTAIN_WORKER_SIBLINGS` | on (`0` disables) | The section of every worker prompt that lists the other TUIs open on the same repository (folder, branch, running task, uncommitted files) and says how to warn them with a `/btw [sibling notice]` ([TUI](TUI.md#two-tuis-on-one-repository)). |
| `CAPTAIN_WORKER_WORKTREE` | on (`0` disables) | Every worker run gets its own git worktree of its folder: at HEAD, with the folder's uncommitted and untracked files copied in and its top-level ignored entries (`.env`, `node_modules`, `.venv`…) linked. When the run ends its changes are applied back to the folder; its commits move the folder's branch forward when that branch has not moved. If the folder changed the same files meanwhile nothing is applied: the patch is saved under `~/.captaincode/runs/diffs/` (and commits on a `captain/run-…` branch) and the answer says where. Folders outside git, title requests and read-only hub prompts run in place. |
| `CAPTAIN_WORKER_SECURITY` | on (`0` disables) | The security-first line on every worker prompt: prefer the standard library or an existing dependency, confirm a new package's exact name and publisher on the official registry, pin it, read install scripts, never weaken TLS/auth/sandbox checks, and name every dependency added or changed in the answer. Independent of `CAPTAIN_SKILLS_ALWAYS`, which governs the skill. |
| `CAPTAIN_WORKER_NOSLOP` | on (`0` disables) | The plain-writing line on every worker prompt, OpenShell sandboxes included: simplified technical English (ASD-STE100 style) for everything a human reads - short sentences, one topic each, active voice, no filler. Host workers are also pointed at the `public-clarity-output` skill when it is stocked. A turn that says `/noslop` - before or after `/team`, `/openshell`, `/repeat` or a leg - gets the line and the skill even when this is `0` or `CAPTAIN_SKILLS_ALWAYS` leaves the skill out. |
| `CAPTAIN_WORKER_PRIVATE_NAMES` | on (`0` disables) | The private-names line on every worker prompt, OpenShell sandboxes included: in a public repository, never write the owner's private project, repository, paper, person or internal tool names, nor local paths that reveal them; use neutral names; run `captain leakcheck --staged` before committing. |
| `CAPTAIN_WORKER_RULES` | on (`0` disables) | The standing-rules block on every worker prompt, OpenShell sandboxes included: each `*.md` file in `~/.captaincode/rules/` and `<folder>/.captaincode/rules/`, in file-name order. Regular files only, no symlinks; 8 KiB per rule, 32 KiB in total. |
| `CAPTAIN_PRIVATE_NAMES` | `~/.config/captain/private-names` | The list `captain leakcheck` and the repository's git hooks check against: one name per line, `#` comments. An all-lowercase name matches any case; a name with capitals matches that spelling only. A line starting with `!` is an allowed phrase that hides the names it contains - `!acme-labs` keeps a public org name from tripping a private `acme`. Keep it outside every repository - a committed list is itself the leak. A missing list checks nothing, and says so. |
| `CAPTAIN_PRIVATE_CURATE` | on (`0` disables) | Captain curates the list from the folders its TUIs work in, once a day per folder, on this machine only. A repository GitHub reports private (or one with no remote) has its own name added on the spot when the name is not an ordinary word, and the folder's next turn says so. Its package name, its README title words and word-like folder names are suggested instead. Names from a public repository are never proposed. `/private` lists what is waiting; `/private add <names>` keeps names private, any word included; `/private dismiss <names>` stops a suggestion for good. `~/.captaincode/private-names.json` records each name's project, source and status for the dashboard. |
| `CAPTAIN_CWD` | process cwd | The terminal's workspace. The TUI names it on every brain call (`X-Captain-Cwd`). The brain itself only uses it for CLI commands (`captain euclid …`) and as the fallback for a caller that sent none. |
| `CAPTAIN_WORKSPACE_ROOT` | `~/Gits` | Where linked repositories are looked for. |
| `CAPTAIN_CLAUDE_PERMISSIONS` | `--dangerously-skip-permissions` | Flags passed to `claude -p`. See [SECURITY](../SECURITY.md) before changing. Workers also get `--add-dir` for the workspace root's siblings and the temp dirs, and `captain init` removes `permissions.blockReadsOutsideWorkingDirectories` from `~/.claude/settings.json` - under it a worker cannot run any shell command with a `$expansion`, redirect or computed path. |
| `CAPTAIN_CURSOR_PERMISSIONS` | `--trust --force` | Flags passed to `cursor-agent -p` (`default` = `--trust` only; a headless approval prompt is a hang). |

### Context

| Variable | Default | Effect |
|---|---|---|
| `CAPTAIN_COMPACT` | on (`0` disables) | Prune-then-summarise long sessions. Off, an over-budget replay is cut: the framing, the opening request, the live turn and the newest whole turns are kept; the oldest middle turns go, replaced by the session's last summary and a one-line index of the requests left out. |
| `CAPTAIN_COMPACT_SKIP_PCT` | `15` | A replay at most this many percent over budget after pruning is cut, with no summary call. |
| `CAPTAIN_COMPACT_WAIT` | `20s` | How long a worker waits for a summary. Past it the turn starts on the cut; the summary finishes in the background and the next turn uses it. Summaries are saved per session under `~/.captaincode/compact/`, and reused only while the history they cover is unchanged. |
| `CAPTAIN_COMPACT_LEG` | a fast cheap leg | Which leg summarises, and which leg narrates a worker's steps, when `CAPTAIN_COMPACT_LOCAL` is unset. Benchmark candidates on *distinct* prose - repetitive filler makes a slow model look fast. The inbox judge and the repeat-round digest keep using this leg. |
| `CAPTAIN_COMPACT_LOCAL` | unset | Installed Ollama tag for compaction and narration. The call uses `CAPTAIN_LOCAL_URL` (loopback only), sends no tools, and turns thinking off. A failed call is not sent to `CAPTAIN_COMPACT_LEG`. Input over 350,000 characters fails and the turn uses the cut. This does not set `CAPTAIN_LOCAL_TASKS` and does not require `captain local qualify`. The brain reads it at startup. |
| `CAPTAIN_REPLAY_BUDGETS` | on (`0` disables) | Per-leg prompt budgets derived from context windows. |
| `CAPTAIN_WRAPPER_MAX_PROMPT` | derived | Hard character ceiling on a worker prompt. |

### Models per leg

Every leg takes `<PREFIX>_PROVIDER` and `<PREFIX>_MODEL`, where the prefix is
`CAPTAIN_<ID>` uppercased with `-` as `_` (`CAPTAIN_DS_FLASH_MODEL`). This is how
you survive a provider retiring a model: repoint the leg, keep its scorecard.

Frontier legs additionally take `CAPTAIN_FRONTIER_MODEL` (default `opus`,
the alias Claude Code resolves to its newest Opus: Claude Opus 5.5 on Claude
Code 2.1.280 and later, Opus 5 before it; `fable` brings Claude Fable 5.1
back, a full name freezes a version), `CAPTAIN_CODEX_CLI_MODEL` (default
`gpt-6-astra`), `CAPTAIN_CODEX_CLI_SANDBOX` and `CAPTAIN_CODEX_TRANSPORT`
(`app-server` by default, which carries steering as described under
[Steering a running worker](#steering-a-running-worker-btw); `exec` falls back
to `codex exec`, where a note arrives with the next turn).

#### Tiers: cheap, quality, frontier on every leg

Each worker leg runs one of three models on its own credential, chosen by
the request's effort. **Cheap** is low effort (`/save`, `/speed`, and bare
trivial work). **Frontier** is xhigh effort at most (`/frontier`; max is `/max`'s since 21 December 2026). **Quality** is
everything in between and is the leg's own model. A leg whose provider ships
a single model runs it in all three bands, at that band's effort.

| Leg | Cheap | Quality | Frontier |
|---|---|---|---|
| `claude` | `sonnet` (Sonnet 5) | Claude Code default (Opus 5.5) | `opus` at max |
| `codex-cli` | `gpt-6-sol` | `gpt-6-astra` | `gpt-6-astra` at xhigh |
| `codex` | `gpt-6-luna` | `gpt-6.1-sol` | `gpt-6-astra` |
| `cursor` | `composer-2.5` | `grok-4.7-<effort>` | `grok-4.7-xhigh` |
| `grok` | `grok-build-0.1` | `grok-build-0.1` | `grok-4.7` |
| `gemini` | `gemini-3.5-flash-lite` | `gemini-3.7-flash` | `gemini-3.8-flash` |
| `deepseek` | `deepseek-v4-flash` | `deepseek-v4-pro` | `deepseek-v4-pro` |
| `glm` | `glm-5.3-flash` | `glm-5.3` | `glm-5.3` |
| `qwen` | `qwen3.6-35b-a3b` | `qwen3.5-397b-a17b` | `qwen3.5-397b-a17b` |
| `luna`, `grok-max`, `kimi`, `minimax`, `mistral`, `mimo`, `kolibri`, `step`, `gpt-oss`, `ds4-flash`, `ds-flash`, `free` | one model | one model | one model |

`<PREFIX>_CHEAP_MODEL` and `<PREFIX>_FRONTIER_MODEL` pin a band
(`CAPTAIN_CODEX_CHEAP_MODEL`, `CAPTAIN_CURSOR_FRONTIER_MODEL`,
`CAPTAIN_CLAUDE_FRONTIER_MODEL`); `<PREFIX>_MODEL` stays the quality model,
and on claude it now pins `claude -p --model` too. A registry overlay entry
sets them with `"tiers": {"cheap": "…", "frontier": "…"}`.
`glm` (both bands) and `ds-flash` (`deepseek-ai/deepseek-v4.1-flash`) run on NVIDIA NIM at $0. `kimi` is Kimi K3.1 Pro on OpenRouter (`moonshotai/kimi-k3.1-pro`, $2/M in, $10/M out), pinned to Moonshot's mxfp4 endpoint. `deepseek` stays the paid OpenRouter V4 Pro leg. `ds4-flash` stays DeepSeek V4 Flash on Hugging Face.

The 10 November frontier additions above used [Gemini 4 Carbon](https://openrouter.ai/google/gemini-4-carbon) (`google/gemini-4-carbon`, introductory $2/M input and $10/M output; $4/M and $20/M since). From 21 December Gemini 4 Neon (`gemini-4-neon`, $3/M and $15/M) takes its `/frontier` place, and both run on the Gemini CLI instead of OpenRouter. `/carbon` selects it directly. The `gemini` leg stays Flash, and the `claude` leg keeps Opus on its subscription. Idle upgrades stay inside each model family.

OpenRouter serves an open-weight model from many hosts at different
quantizations and, by default, favours the cheapest. A registry overlay entry
picks hosts per band with `"hosts"`, OpenRouter's `provider` routing block,
which the brain's proxy adds to each request for that band's model. A band
left out uses `quality`'s, and a request that already names its hosts (a
`/deterministic` pin) is left alone:

```json
{"id": "glm", "hosts": {
  "quality": {"order": ["z-ai"], "quantizations": ["fp8", "bf16", "fp16"], "require_parameters": true},
  "cheap":   {"sort": "price", "require_parameters": true}}}
```

Here quality work goes to Z.AI first, then to any 8-bit or better host.
Cheap work goes to the cheapest host, 4-bit included. `require_parameters`
keeps out hosts that do not support tool calls. A leg that runs one model in
every band (`kimi`) is routed by its quality hosts.

An overlay entry can also cap the work routing gives a leg with
`"max_class"` (`"trivial"` or `"medium"`). A task classed above the cap never
reaches that leg, in the value ranking or a lane, unless you force the leg by
name:

```json
{"id": "ds4-flash", "max_class": "medium"}
```

`CAPTAIN_AUDIT_EVERY` (default `30m`, `0` turns it off) is how often the
brain audits what workers did and penalizes misconduct (SECURITY.md, the
worker guard and the audit). `captain audit --since 24h` runs a pass now.

`CAPTAIN_CHEAP_TIER=0` keeps every leg on its own model at low effort.
`captain upgrade --check` prints the resolved table.

The band follows the effort, not the prefix, so a verify climb from low to
medium also moves from the cheap model to the leg's own. That second attempt
starts a fresh prompt cache. Qwen has no frontier sibling here, because
`qwen3.6-max-preview` is only served by endpoints that OpenRouter refuses
under a zero-data-retention account setting.

OpenAI's GPT-6 family covers three tiers on one ChatGPT login, as three legs:

| Tier | Leg | Model | Override |
|---|---|---|---|
| Cheap | `luna` | `gpt-6-luna` through `codex exec` | `CAPTAIN_LUNA_MODEL` |
| Quality | `codex` | `gpt-6.1-sol` through `codex exec` | `CAPTAIN_CODEX_MODEL` |
| Frontier | `codex-cli` | `gpt-6-astra` through `codex exec` | `CAPTAIN_CODEX_CLI_MODEL` |

All three draw on the same subscription windows and, since 10 November 2026,
the same login: the Codex CLI's (`codex login`, `~/.codex/auth.json`), which
renews itself. Before that, `codex` and `luna` ran through opencode's own
OpenAI login, a second login that could expire on one Mac while the CLI's kept
working. Until Artificial Analysis scores GPT-6.1 Sol, the ranking reads the
GPT-6 Sol row.

`codex exec` serves `gpt-6.1-sol` on a ChatGPT login (checked 10 November
2026; it refused it on 30 September). It still refuses `gpt-6.1-sol-fast`, so
`codex` runs Sol at standard speed. An agent CLI starts an agent and reads the
repository before it answers, so `luna` is no longer a `/speed` candidate on
trivial work.

`codex-openrouter` (GPT-6.1 Sol through paid OpenRouter, named only) was
removed the same day. `codex` no longer directs: a director judges without
tools, and no OpenAI leg does that now. A `CAPTAIN_DIRECTOR` list that names
`codex` skips it.

### Effort

How hard a worker thinks is decided per task, not per leg. A stated
preference names the tier, and the tier names the model; the task's class
then sets the effort that model runs at (`TierEffort`):

| Tier | trivial | medium | high |
|---|---|---|---|
| `/frontier` | high | xhigh | max |
| `/quality` | medium | high | high |

Irreversible work and later attempts climb a rung, up to max on `/frontier`
and high on `/quality`. `CAPTAIN_TIER_EFFORT=0` keeps the fixed settings
(`/frontier` max, `/quality` high). `/speed` and `/save` run low. A bare prompt gets the **per-task decision**
(`DecideEffort`): the class sets the rung (trivial → low, medium → medium,
high → high), **frontier-class work defaults to medium** on claude or a
frontier-class leg (the published curve: medium gives up about two points
at half the cost), **irreversible** work - a migration, a deletion, a
deploy, a force-push, money moving, read by tier 0's patterns or by jev's
calibrated answer - climbs one rung, and every attempt after the first
climbs one more, on the same model first (see *Budgets, escalation* below).
The climb stops at `CAPTAIN_EFFORT_CEILING` (default `xhigh`); only
`/frontier` reaches max. The rungs are low, medium, high, xhigh, max.

Under the `expected` routing policy the effort is chosen **with** the leg:
each eligible leg is scored at its decided rung and one up, and a cheaper
leg thinking harder can beat a dearer leg thinking less.

Every transport with a knob gets the rung: claude -p `--effort`, codex exec
`model_reasoning_effort` (max is codex's xhigh), cursor-agent a **pinned
model rung** (below), an opencode worker's message `variant` fitted to
what the model offers (glm: low/high/max; grok-4.7: low…xhigh; none for
grok-build, kimi). The run's effort and model show on its Last Runs line in
the sidebar, on its ledger event, and in `captain why`.

Cursor used to run whatever its own `auto` router chose, which captain
could neither name nor attribute. It now pins a rung of one family:
`CAPTAIN_CURSOR_MODEL` names the family (default `grok-4.7`, the family
`/frontier` already pins), a listed family (`grok-4.7`, `cursor-grok-4.6`,
`gpt-5.3-codex`) takes the rung the effort asks for, a full model name is
used as is, and `auto` restores Cursor's router.

`/frontier` alone is the pseudo-leg: claude at the ceiling. In front of a
leg or a workflow it is a modifier - `/frontier /claude X > /grok >
/codex-cli` runs claude, grok and codex-cli, each at its most performant
settings (claude at xhigh; grok upgrades from grok-build to grok-4.7;
cursor pins `grok-4.7-xhigh`), and claude at xhigh *is* the frontier
configuration (the `opus` alias, `--effort xhigh`; `--effort max` until
21 December 2026, now `/max`'s). When the frontier
tier's own limit refuses such a run (the monthly spend cap, or a tier
limit such as "your Fable limit" with the model pinned to `fable`), the
tier is benched, not claude, and the same turn reruns claude at standard
settings.

| Variable | Default | Effect |
|---|---|---|
| `CAPTAIN_FRONTIER_EFFORT` | unset | Pin claude's `/frontier` effort. Unset, it follows the class and tops out at `xhigh` (max until 2026-12-21; max is `/max`'s now) |
| `CAPTAIN_FRONTIER_COST_CAP` | dearer of Opus 5.5 and GPT-6.3 Astra at xhigh, +10% | The `/frontier` price band: the most a leg may cost per Artificial Analysis index task, in USD (`$8` or `8`). `off` removes the band. A leg the feed does not price stays in |
| `CAPTAIN_AA_TIER` | unset | `pro` reads the Pro list of the Artificial Analysis API (a free key gets 403 there); unset reads `/free` |
| `CAPTAIN_FABLE` | unset | `1` lets Captain pick Fable 5.2 on its own for high-complexity work at max effort. Unset, Fable runs only on `/max /claude-cli` and `/fable` |
| `CAPTAIN_EFFORT_CEILING` | `xhigh` | The strongest rung a bare prompt may climb to (irreversible work, later attempts). |
| `CAPTAIN_REPORT_EVERY` | `50` | Runs between two behaviour reports (`~/.captaincode/behaviour.json`, `reports/behaviour-latest.md`); a new leg or host rewrites it at once. `0`: only on a new leg or host. |
| `CAPTAIN_STATS_DAYS` | `90` | How far back the scorecards read the routing journal. |
| `CAPTAIN_JUDGES` | `2` | Judges per judged run, each from a vendor other than the worker's and each other's. |
| `CAPTAIN_PRIOR_REFIT` | `168h` | How often the brain moves the priors toward the judges' measure. `0` turns it off. |
| `CAPTAIN_TIER_EFFORT` | on | `0`: `/frontier` always max and `/quality` always high, whatever the task's class. |
| `CAPTAIN_HOST_BENCH` | `30m` | How long every leg on a host cools after three host stalls in a row there from two legs or more. `0` turns it off. |
| `CAPTAIN_EFFORT_COST` | `0.6,1,1.6,2.2,3` | Cost multiplier per rung (low…max) the expected-cost ranking prices reasoning with. |
| `CAPTAIN_CURSOR_MODEL` | `grok-4.7` | cursor-agent's family (rung chosen by effort), a full model name, or `auto` for Cursor's own router. |
| `CAPTAIN_CURSOR_FRONTIER_MODEL` | `grok-4.7-xhigh` | cursor-agent `--model` when the request is `/frontier` |
| `CAPTAIN_CHEAP_TIER` | on (`0` disables) | Run each leg's cheap-tier sibling at low effort (see *Tiers*). |
| `CAPTAIN_CODEX_CLI_EFFORT` | unset | Pin codex exec's effort whatever the request |
| `CAPTAIN_EFFORT_VARIANTS` | `1` | `0` sends opencode workers no variant (the model's default reasoning) |

### Local helpers and efficiency

| Variable | Default | Effect |
|---|---|---|
| `CAPTAIN_LOCAL_URL` | `http://127.0.0.1:11434` | Trusted local Ollama origin; literal loopback only. |
| `CAPTAIN_LOCAL_MODEL` | unset | Exact installed model name; qualification required. |
| `CAPTAIN_LOCAL_TASKS` | unset | Opt-in automatic uses: `classify,title,learn`. |
| `CAPTAIN_EUCLID_TOOL_PROFILE` | `full` | `lean` exposes only `search` and `code_search`. |
| `CAPTAIN_EFFICIENCY_LOG` | on | `0` disables local helper and prompt-prefix telemetry. |

See [Small calls and efficiency evidence](SMALL_CALLS.md) for qualification,
privacy limits, token semantics, and routing comparisons.

### Memory (Euclid)

| Variable | Default | Effect |
|---|---|---|
| `CAPTAIN_EUCLID` | on (`0` disables) | Read repository brains into worker prompts; journal each run. Nothing happens without a brain. |
| `CAPTAIN_EUCLID_ORIENTATION_CHARS` | `2500` | Size of the `<euclid>` block prepended to a worker prompt. |
| `CAPTAIN_EUCLID_DISTILL_LEG` | `gemini`→`deepseek`→`free` | Which leg distils the journal into registers. |
| `CAPTAIN_EUCLID_AUTODISTILL` | `5` | Journaled runs that trigger an automatic distillation into the write brain (`0` = never; at most one every 30 minutes). |
| `EUCLID_HANDLE` | git user | Your subtree name under `<repo>/.euclid/developers/`. |
| `EUCLID_HOME` | `~/.euclid` | Your personal brain. |

### Budgets, escalation and task API

| Variable | Default | Effect |
|---|---|---|
| `CAPTAIN_MAX_WALLTIME` | unset (`0` = unlimited) | Shared task wall-time limit, such as `10m`. OpenShell persists its absolute deadline across stages and recovery; downtime counts. |
| `CAPTAIN_MAX_ATTEMPTS` | unset (`0` = unlimited) | Shared attempt cap across director, workers, reviews and retries. OpenShell admits the complete worst-case plan before dispatch; other paths use the budget controller. When host `/team` or `+` workers change the same files, Captain reserves 2 director attempts per conflict group (the ruling and one retry) before the first ruling. If the cap cannot cover every group, no group is ruled, nothing is applied and every diff is kept. |
| `CAPTAIN_MAX_COST` | unset | USD cost cap for a task. **Tracked** in admission mode; with `CAPTAIN_STRICT=1`, legs that cannot report per-turn cost are rejected before dispatch, and OpenShell workers are held to it request by request at Shield ([strict dollar caps](#openshell-workers)). |
| `CAPTAIN_STRICT` | off | When set with a cost cap, only cost-reporting adapters may run (see `captain budget`). |
| `CAPTAIN_MAX_REPAIRS` | `1` | Same-leg objective-failure repairs before escalation. `0` = no repairs. |
| `CAPTAIN_MAX_EFFORT_ESCALATIONS` | `1` | Between the repair and the leg escalation: the same leg one effort rung up (prompt cache and context survive). `0` = skip straight to the leg. |
| `CAPTAIN_MAX_ESCALATIONS` | `1` | Moves to a stronger leg after repair exhausts. `0` = stop after repairs. |
| `CAPTAIN_SOLO_VERIFY` | on (`0` disables) | After a **solo** worker changed files in a repository whose test command captain can detect (`go.mod`, `package.json`, `pyproject.toml`, `Cargo.toml`, `Makefile`), the tests run before the turn ends. A failure buys, in order and each bounded above and by the task's budget: a repair on the same leg with the failure output, the same leg one rung up, then the next stronger leg. Each attempt streams into the same answer and is its own event; the outcome carries the sequence. If a retry times out or yields no test verdict, verification is inconclusive and automatic retries stop. A repository can name its own check in `.captaincode/verify`: the first line that is not blank or a `#` comment is the command (run with `sh -c` in the worktree root), and `off` runs none, for a suite that cannot pass inside a turn. A detected `python -m pytest` runs as `python3` when the host has no `python`. |
| `CAPTAIN_SUPERVISE_BAR` | `0.7` | jev's supervisor answers gate the sequence: "needs a human" above the bar stops it (the failure is delivered, not retried); "off track" above it skips the repair - the same model at the same effort went the wrong way. |
| `CAPTAIN_TASK_TOKEN` | unset | Bearer token for `/v1/task/*`. Unset ⇒ loopback-only. Set ⇒ every task HTTP request needs `Authorization: Bearer …`. |

### Miscellaneous

`CAPTAIN_BRAIN_URL` (default `http://127.0.0.1:14097`), `CAPTAIN_SRC` (source
checkout for `captain upgrade`), `CAPTAIN_REPEAT_MAX` (default `100`),
`CAPTAIN_AA_API_KEY` (the perf ranking's feed and `captain priors sync`).

`CAPTAIN_INBOX_JUDGE` (default on): a panel of two judges of different
model families reads every sent prompt the patterns pass or flag before it
is delivered, and holds it when any judge calls it an injection, when a
judge fails its known-answer check, or when no judge answers (fail-closed);
`0` delivers without it and marks each message "not screened by a model".
By default Captain asks two Ollama models on this machine, `gpt-oss:20b`
(about 14 GB) and `qwen3.6:35b-a3b-nvfp4` (about 23 GB, an MLX build for
Apple silicon). Their weights total about 37 GB. The local panel asks both
judges concurrently and admits one message at a time. On other hardware,
or for a smaller panel, set `CAPTAIN_INBOX_JUDGE_LOCAL` to one or more
compatible tags from `ollama list`, separated by commas.
Each local call has a 60-second deadline and retries once on a call error.
If no configured judge answers, sent prompts and hub references awaiting
screening stay held in `captain inbox` with “no screening model answered”.
Check the installed tags and `CAPTAIN_LOCAL_URL`. Hosted panels can screen
multiple messages concurrently. [Ollama model tags](https://ollama.com/library/qwen3.6/tags).

To opt into hosted screening, leave the local list unset and explicitly set
`CAPTAIN_INBOX_JUDGE_LEG` (first judge) or `CAPTAIN_INBOX_JUDGE_LEGS`
(comma-separated panel). An explicit local list takes precedence.

`CAPTAIN_SENT_JAIL` (default on): a sent turn's shell commands run in the OS
sandbox, with no network, writes in the workspace only and no credentials,
and they are refused where no sandbox exists. `0` runs them unjailed; the
tool allowlist and the named rules still apply. A refused action on a sent
turn closes the folder's inbox until `captain inbox open`. `CAPTAIN_INBOX_HOLD` (default on): a sent prompt the injection screen rates
high is held for `captain inbox` instead of delivered; `0` delivers it with
the finding named. `CAPTAIN_ISOLATE_MOVED` (default on): a worker moved into a
repository that has work in flight runs in its own worktree and returns a
patch; `0` lets it share the checkout. Both are described in
[SECURITY.md](../SECURITY.md#messages-between-captains-and-prompt-injection).

`CAPTAIN_RUN_BUDGET` (default `200`) is how many turns one typed prompt may
start, shared by every `/repeat` round and chain step under it however they
nest. `CAPTAIN_INBOX_QUOTA` (default `5`) is how many `captain send` prompts
a folder accepts between two turns the user types; a sent prompt may not
start a `/repeat` or a chain. Both are proved to bound the work in
[the formal model](../formal/README.md).

### TUI chrome

The Models / shield / Last Runs sidebar keeps the same live brain data under
every chrome profile. What changes is OpenCode's theme and a few glyphs.

| Variable | Default | Effect |
|---|---|---|
| `CAPTAIN_UI_CHROME` | unset (uses last pick, else `default`) | `demo` = website-demo colors (`captain-demo` theme) and ❄ for cooling; `default` = restore the previous OpenCode theme and `~` cooling. Overrides the palette command's persisted pick. |
| `CAPTAIN_UI_SLOTS` | `sidebar,logo` | Comma list of UI slots to register (`sidebar`, `logo`, `tag`); `none` disables the plugin chrome. |

In the TUI command palette: **Captain chrome…** (or **Captain chrome: demo** /
**Captain chrome: default**). You can also pick the `captain-demo` theme with
OpenCode's `/theme` command; the chrome commands remember the prior theme so
leaving demo restores it.

See also the [CLI cheat sheet](CLI.md).

## Precedence

Compiled registry defaults → `~/.captaincode/legs.json` overlay → environment
variables. Nothing routes off a file you have not seen: a fresh install with no
overlay and no priors file still routes, on the compiled defaults.
