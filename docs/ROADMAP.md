# Captain Code implementation roadmap

Prepared 13 September 2026; status refreshed 7 October 2026.
Blackbox backlog added 21 October 2026; earlier item statuses are unchanged.

**M1–M5 control surfaces have largely landed in source** (accounting, eval harness,
decisions, capabilities, quotas, budgets, escalation, isolation, artifacts,
lifecycle, cancellation, handoffs, task API, `captain task mcp`, host helpers,
outcomes, calibration, policy). What remains is mostly **evidence and packaging**:
pilot baseline publication, cost-attributed re-runs against an accounting brain,
productized host extensions, and TUI correction UI. Dates below are planning
guides, not release promises.

### Fleet continuation queue (14 November 2026)

This queue covers first-prompt setup and clean-machine installation. It does
not replace the build queue below for unrelated runtime work. Start with local
validation and complete the browser-to-brain path before provisioning a host.

| ID | Next result | Status and exit evidence |
|---|---|---|
| F1 | Refuse unsafe credential files before loading values | Implemented, not released. Descriptor checks reuse the existing no-follow pattern. Six negative fixtures, an exact-size fixture and a benchmark are added. The three documented checks pass on the development Mac (14 November 2026): tests in 0.36 s, benchmark 14.4–19.4 µs and 9 allocations per call, clean `go vet ./...`. The container-based isolated runner is still unavailable locally; see [SECRETS.md](SECRETS.md#the-separate-secrets-file). |
| F2 | First signed browser prompt prepares an eligible repository | Browser caller side implemented 14 November 2026: the Galaxy prototype reads `GET /presence/projects` for the selected machine, offers each repository by name, state and project ID, and signs the prepare envelope (`prepare`, the project ID as the envelope folder, no parent, never `remote`) through the existing review dialog; the relay refuses a bad ID, a name that does not match the discovered row, and a list it cannot trust, before it calls the brain again. The caller-side owed evidence landed 15 November 2026: transport failure is an unknown outcome that keeps the draft for one identical second signed attempt and never retries itself, a conflicting resubmission and every other host refusal (replayed nonce, admission conflict, failed setup, unknown project, expired envelope, screen required) show their exact meaning and queue nothing, and setup failure plus page-restart recovery are walked in `check_presence.py` (73 node tests, 39 relay tests, browser check green at 1280×800, 1024×768 and 390×844). Still owed for this row: a rebuilt brain process carrying the step 2 routes, and the two-host tests. |
| F3 | Rebuild non-secret machine settings without copying credentials | Template and guarded inventory implemented, not released (14 November 2026). `captain secrets template` prints five fixed settings without loading source configuration, credentials, registry or ledger. `secrets list` now reuses F1's guarded reader for both files and prints sorted, unique ASCII variable names. Isolated Linux tests reproduce the prior output-injection bug and pass after the fix, including seven unsafe-file cases. Inventory benchmark: 2.20–2.28 µs, 1,040 B and 9 allocations per call; `go vet ./...` passes. See [SECRETS.md](SECRETS.md#inventory-assurance). The two-machine inventory and provider login health checks remain. Never export arbitrary env values as a safe template. |
| F4 | Install a pinned headless bundle on a clean account | Offline hash-verification and install path implemented, not released (14 November 2026): `captain bundle create|verify|install` (`cmd/captaincode/bundle_cmd.go`). A bundle directory carries the binary and a manifest with each artifact's SHA-256, size, mode, source revision and platform; verify fails closed on any changed byte, mode, symlink, unlisted file, unknown manifest field or traversal path, works offline, and prints the manifest's own digest for out-of-band comparison; install re-verifies, is terminal-only, refuses a foreign platform and deploys by staged rename. Tests: round trip, nine tamper cases, nine manifest cases, atomic install, sent-turn refusal, plus a live go-build smoke on the development Mac. The local half of the clean-account run landed 17 November 2026: `TestBundleCleanHomeEndToEnd` in `cmd/captaincode/bundle_cleanhome_test.go` builds the real binary, creates the bundle, installs it at the default `~/.local/bin/captain` in an empty home, and runs `secrets template`, `secrets list`, `link status` and `bundle verify` there under a `HOME`-only environment with no captain setting from the calling process. No host path and no host credential name appears in any output. The home gains only the binary, two empty 0600 lock files, an empty `.config/captain` and an empty `.captaincode` at 0700: main opens the ledger before it dispatches, so `pkg/captaincode/ledger.go` now creates that state directory at 0700 and tightens a wider one an older build left. A guarded run refuses the install and writes nothing. Measured on the development Mac (Apple M3 Max): offline verify of the 21.4 MB binary 9.08-9.54 ms (2,245-2,359 MB/s, 60 allocations, `BenchmarkBundleVerify`), install 18.5 ms, first `secrets template` 301 ms, later commands 13-31 ms. Still owed: the fresh-login run on a real account and reboot recovery. No release or host deployment is implied. |
| F5 | Qualify the first Linux host | After F4: reuse tagged discovery, existing infrastructure modules and OpenShell qualification. Keep code tasks blocked until qualification passes. Record spend authorization and teardown before launch. |
| F9 | Repair CLI logins from Galaxy without copying credentials | Implemented, not released (17 November 2026): passkey-signed login repair over the presence endpoint for the CLIs with a headless device login. `POST /v1/presence/login/challenge` binds one approval to `captain.presence.login.v1` + machine + cli; `login/repair` verifies any enrolled owner, runs the fixed `codex login --device-auth` or `grok login --device-auth` with HOME, PATH, TERM and LC_ALL only, and returns the strict URL and code shapes once (bounded 30 s scan; the process may wait 15 minutes; 409 `repair_busy`, 502 `no_code`); `login/status` reports the state and never repeats the code; `login/cancel` stops a repair with a passkey. Claude and Cursor have no device code and stay terminal-only. The relay and browser caller live in the companion repository. Tests: 5 in `internal/presence` (challenge binding, unknown cli, owner verification with audit, cross-cli refusal, no-owner refusal, counter advance) and 6 in `cmd/captaincode` (round trip with a fake CLI, wrong-machine and unknown-cli refusals, busy, no-code, parse table, missing binary), 25 repeats stable, focused race checks green. Still owed: the clean-account run (HB-T12), the API routes for Linux hosts, and a physical-passkey pass. |
| F6 | Add hub transport and scoped credential delivery | in progress. Step 1, the captain side's local half, is implemented (17 November 2026). `captain link add <dir> [--queue]` opts one folder in, `captain link off [<dir>]` drops one folder or every folder, and `captain link status [--json]` prints the identity, the fingerprint and the list; `add` and `off` refuse a worker, a sent turn or a jailed shell. `pkg/captaincode/link.go` holds the key at `~/.config/captain/link.key` (0600, regular file, one link, owner, refused symlink/truncated/copied modes), the registry at `link.json` (0600, flock and temp-file rename, strict JSON, at most 512 folders, roots canonicalized with symlinks resolved), the machine id the presence endpoint already reports, and the signed frame: `LinkSign`/`LinkVerify` build and check the eight-line Ed25519 frame with a 30 s lifetime, a single-use id, a 64 KiB body and strict envelope and payload decodes, under the frame domain `captain.link.v1` on both sides (the hub adopted the same neutral string, 17 November 2026, so the public client carries no private name). A throwaway-key wire vector is pinned in both repositories: `services/hublink` verifies it in the companion repository and `pkg/captaincode/link_test.go` reproduces the same signature bytes from the seed. Tests: 13 link tests in `pkg` (key lifecycle and every unsafe-file refusal, add/re-add/queue/off, symlinked roots, unsafe registry states, sign round trip in both directions, eight envelope refusals, bounds, strict envelope and payload decodes, state version) and 5 in `cmd` (usage, add/status/off through the CLI, queue mode, status without a key, worker refusal), all green. Measured on the development Mac (Apple M3 Max, 3,000 runs, 3 samples): sign 16.45-16.64 µs / 915 B / 16 allocs, verify 33.91-34.51 µs / 376 B / 6 allocs, folder lookup 45.39-46.81 µs / 6.7 KB / 67 allocs (it re-reads the registry). Review delivered 15 November 2026: the seven hub authentication defects and the machine-pairing phases are merged on the hub side with CI green, a work-unit access fix landed with them, and the review record lives in the companion repository. Step 2 landed 17 November 2026: `captain link pair [--ca <file>] [--wait <duration>] <hub-url>` posts a signed `pair.request` over https, checks the hub's signed `pair.pending` answer before pinning the hub key in `link.json`, prints the eight-character code and the hub's `/captains/pair/` page, and polls the signed `pair.status` reply (default wait 4m; `--wait 0` reads one status and stops; Ctrl-C stops the wait, not the pairing); `captain link unpair` drops the pin; `captain link status [--json]` reports the hub url, the pinned-key fingerprint and the state - pending with its code and window, expired, or approved with its time - and is built from local state alone, with no request to the hub. The pair url must be https with no credentials, query or fragment; the client verifies the certificate against the system roots plus an optional `--ca` file (a regular file of 1-256 KiB, no symlink) and offers no switch that skips verification. Refused before any state is written: a hub that signs with a different key than the pinned one, a payload that no longer matches its signature, a reply for another machine, a code or pairing id outside the wire pattern, a reply of the wrong type, and a signed `link.error` for 400, 401, 403, 409 or 503, each read as its own message. One pending pairing per machine: a live local pairing is reused instead of asked for again, because the hub keeps one pending pairing per machine. Tests: 14 pairing tests in `pkg` (pin to approval with the no-network short-circuits, untrusted tls, eight bad urls, changed hub key, tampered reply, four hub error statuses, machine identity, a second hub, status errors, a status read with no pairing, unpair keeping the folders, wait approval, wait deadline and wait cancellation) and 6 in `cmd` (usage, worker refusal, approval while waiting, pending without waiting, untrusted hub, hub error message), green with focused race checks. Measured on the development Mac (Apple M3 Max, 3,000 runs): the approved answer without the network 37.63 µs / 3.9 KB / 28 allocs (it re-reads the registry under its lock), hub url validation 175.5 ns / 176 B / 2 allocs. Step 3 landed 17 November 2026: the brain's outbound presence stream, which adds no command - the brain keeps it. `pkg/captaincode/link_stream.go` runs the hub's two stream paths in three layers: a session opens the stream inside the trust pinned at pairing (system roots plus the stored `--ca` file), waits for the signed `link.ready`, posts one presence snapshot every 2.5 s and on any folder change until the hub closes the stream itself, and counts a snapshot only after `presence.accepted` names its id and sequence; the loop reopens streams with bounded backoff and stops at once on a refusal (400, 401, 403), which repeating cannot fix; the supervisor reads local state between attempts and idles while nothing is paired or reportable, so an unpaired or revoked machine speaks one line instead of hammering, and retries a refusal only when that state changes or its pause has passed. Every hub message is checked before it means anything - pinned key, direction, machine, clock window, single-use id, its own type - and unknown types fail closed; a message another machine signs, a wrong acknowledgement or a payload the machine cannot verify ends the stream. The snapshot can never be empty: a folder read error ends the run instead, because the hub unlinks folders on an empty accepted snapshot, and no path travels - folders go by the presence configuration's labels, cut at the hub's 200-folder ceiling and sorted so the hub sees one deterministic set, with a missing label or one over the hub's 80 characters skipped and logged once (and never printing a path). `cmd/captaincode/brain_link_stream.go` feeds it: labels and folder paths from the presence store via `link.json`, TUI-open from the sidebar's own poll window (`sqTUIOpen`), the machine id the presence endpoint already reports, `brain_version` as the honest build stamp (`captain <rev>`, `dirty` outside a clean tree, `captain unknown` outside a checkout), and a local read that never contacts the hub - unpaired, pending approval and no reportable folder all become an idle state said in words. `project_id` stays omitted on purpose at first: the hub's `ApplyPresence` refuses folder ids the paired account does not own, so the id mapping is its own later step. Pairing now stores the `--ca` file beside the pin, so a private-CA hub's stream verifies without being told again, as a local-only field. Tests: 19 in `pkg/captaincode` (reporting, change-and-interval cadence, folderless end, provider error keeping hub state, six refusals for bad hub messages, refusal without hammering, conflict and hub-close reconnects, context stop, supervisor idle and once-only refusal logging) and 8 in `cmd/captaincode` (the build stamp's label profile, labels and TUI state with the once-only skip log, the 200-folder cut, and the four local states: unpaired, pending, folderless, approved-carrying), green with focused `-race` runs; both full suites pass with `go test -count=1` (pkg 207.5 s, cmd 326.7 s). Measured on the development Mac (Apple M3 Max, 3,000 runs, 3 samples): a 40-folder snapshot signed and validated 38.02-39.58 µs / 17.8 KB / 26 allocs, one hub event verified into a message 37.03-37.69 µs / 3.4 KB / 31 allocs. Step 4 landed 17 November 2026: the decision cards ride the same stream. The brain's card feed maps the local decision register to `decision.card` messages - only decisions from folders that opted in travel, the register's text is already masked where it was written, the record names a repository-relative file (an absolute path or `..` never travels), over-long text is cut and marked, an option set cut to six drops the references it cannot keep, and a card that would still be refused is skipped, never sent broken. The session pushes a card when it is new or when its comparable form changed (status, answer, title, question, recommendation), waits for `decision.accepted` naming its message id and decision id, keeps one card memory for the whole run so a reconnect does not repeat every card, and treats a register read error as a skipped beat, not an empty push; an invalid card or an acknowledgement for another decision is a refusal. The hub side (companion repository) stores cards in `hub_decision_cards` (migration 051: one row per machine and decision, newest 200 kept, a stale posting accepted but changes nothing), lists them for the owner at `GET /hub/decisions`, and refuses unknown message types as before. Tests: 7 new in `pkg/captaincode` (push once, no repeat across reconnects, repost on change, provider error keeps the stream, wrong-decision acknowledgement refusal, invalid-card refusal, card validation table) and 4 new in `cmd/captaincode` (folder opt-in, state and bounds with cut marking, absolute record dropped), green with focused `-race` runs; both full suites pass with `go test -count=1` (pkg 216.0 s, cmd 323.2 s); the hub-side suites pass in memory and against an isolated Postgres 16 with migration 051 applied. Measured on the development Mac (Apple M3 Max, 3,000 runs, 3 samples): card checks 0.36-0.40 µs / 240 B / 4 allocs, one card checked and signed 17.28-17.90 µs / 3.2 KB / 16 allocs. A supervisor test race (output restored while the last line printed) is fixed with a joinable supervisor run. Steps 5-9 landed 17 November 2026. Step 5, the folder-to-project id mapping: `captain link map <dir> <project-id>` and `captain link unmap <dir>` write durable ids checked against the hub's ownership, with presence propagation; step 6, the owner's answers: an authenticated `POST /api/v1/hub/decisions/answer` binds the card digest, expires in five minutes and keeps idempotent receipts (hub migration 052); step 7, remote read-only prompts: signed submission with local WebAuthn verification, durable grants, queue recovery and repository-only read restrictions that block writes, MCP and network tools (hub migration 053), with a 203-transition formal model; step 8, bounded turn summaries: secret-masked results delivered over the signed stream with erasure after receipt (hub migration 054); step 9, the signed browser prompt flow: the hub's Captains page builds the version-1 envelope in the browser, hashes the prompt text, requires a passkey assertion with user verification and polls the bounded result, with a fixed wire vector shared with the hub's test suite. The delivery records with benchmarks live in the companion repository's fleet plan. Remaining for this row: physical-passkey acceptance on two hosts (the expiry and operator-drop summary-display checks are now automated, 17 November 2026), native clean-host and two-host acceptance with the rebuilt brain, then scoped credential delivery. Reuse the reviewed protocol and the existing broker lifecycle rules. Confidential key custody and a self-hosted network control plane stay later gated work. |

Next execution order: the installed `captain` and `captain-next` binaries
were rebuilt at `d553144` (17 November 2026, 15:52 local). That install
carries the codex app-server 0.169 fixes and the live qualification test;
the app-server transport is now the codex default (dq-261117-5008de answered
and implemented 17 November 2026: app-server by default,
`CAPTAIN_CODEX_TRANSPORT=exec` opts out, and the schema gate is cached
against the codex binary so the default costs one generation per install,
not one per turn), plus `captain why --shadow`, the P7 step 3 offline shadow
router. There is no `CAPTAIN_BLACKBOX_SNAPSHOT` on this host, so hooks and
`captain blackbox status` both name the authenticated store (`d553144`). A
closed store says screenings fail closed and does not blame the unused
legacy file. The running brain and
the `opencode serve` process still carry older code: restart them when idle
(`./captaincode.sh restart`), then run F2/F3 acceptance on both hosts with
that build. The
offline hash-verification and install path for F4 is built, and its
clean-account run now has an automated local half in an empty home (17
November 2026); the fresh-login run on a real account is next. Keep cloud launch behind F4/F5's existing spend and containment
gates. The Q12–Q16, BB1 and BB2 work is committed (15 November 2026,
`3188c8d`: both full suites, vet, gofmt and the 25 plugin tests green). No
brain deployment, host credential or network policy changed in that commit.

### Open items (honest remaining)

| Item | Why it is still open |
|---|---|
| M1.3 / M1.4 / M1.5 narrative | Pilot ran; blinded review + cost attribution + dated evidence report still owed |
| M3.7 OpenShell brain integration | Solo CLI/HTTP, sandbox-only parallel and sequential workflows, director-planned sandbox teams (`/team /openshell`), no-change reviews, and explicit, task-linked and opt-in startup recovery qualified live on public fixtures on one host (Shield-measured spend from the sequential run on); wall-time limits, whole-plan attempt admission and terminal attempt reconciliation have controller tests only. Rerunning a stage a stop cut short passed live once on a public fixture; the brain's own stop path has unit tests only. Worker, repair and director counts settle once, with missing counts marked unknown. A brain stop leaves a checkpointed sequence resumable, and recovery runs the stopped stage again, counting the stopped run's attempts and spend. Multi-stage director plans passed one live public edit/review fixture, and strict dollar caps are enforced per request at each worker's Shield (see below). Sandbox model profiles are now generated from the compiled registry, limited to API-key legs on OpenRouter zero-data-retention endpoints (`captain openshell profiles`; 127 generated today), deduplicated against the seven hand-picked lanes (`nim`, `cerebras` and five gpt-oss OpenRouter lanes). Any profile, hand-picked or generated, must pass the 18-check fixture run 3 of 3 in the last 30 days (`captain openshell qualify`, one repair per run, same setting as a real task) before a new task may select it; `glm-cheap-z-ai-fp8` (GLM 5.3 Flash on Z.AI ZDR) is the default, and the `nim` profile qualifies but is slow (306-351 s worker time, occasional NIM 500/504 that Shield refuses). Prompt-time confirmation of the file list and test argv, a priced director reservation under a strict cap, Shield's committed spend on the ledger, recovery of a strict-capped sequence when that spend is known, and a rerun after a controller crash mid-stage are in source. Mixed host/sandbox stages refused by design: a sandbox stage's output cannot safely feed a host agent, and host edits from an agent that can read key files weaken the VM boundary. An advisory tool-less Claude review (`claude -p --safe-mode`) of the sandbox diff is in source and runs after every successful sandbox workflow (opt-out: `CAPTAIN_OPENSHELL_ADVISORY_REVIEW=0`). Open: the upstream VM-driver fix ([OpenShell #3940](https://github.com/NVIDIA/OpenShell/pull/3940)) the MicroVM runs still patch in locally |
| M4 host productization | Go helpers, dynamic certification and the editor MCP recipe exist; Pi/Jido drop-in packages do not |
| M5.1 TUI correction UI | Done 15 November 2026 (Q13): `/accept`, `/reject`, `/correction`, `/regressed` ship in the TUI plugin and the CLI. Feedback loops on live pilot data remain |
| M5.3 real numbers | Needs cost-attributed pilot data |
| M3.2 host workflows | Stages hand over their tree and cumulative diff applies at end (Q6 done); host `/team` and `+` stages rule once per conflict group (Q7 done) |
| M3.8 `/btw` on codex | Opt-in app-server transport implemented 15 November 2026; fake-server steering, refusal, interrupt, malformed-input and schema-gate tests pass. Live qualification passed 17 November 2026 on codex-cli 0.169.0 (`TestLiveCodexAppServer`, gated by `CAPTAIN_LIVE_CLI=1`): the schema gate passes, one real turn answers with its thread id, usage and first-output time, and a note sent mid-turn through the same channel `/btw` uses amended that turn's answer ("pong steered"). The check caught two 0.169 drift defects, both fixed the same day: the usage notification is now `thread/tokenUsage/updated` (the parser takes both names, and the fake server emits both), and `turn/steer`'s `additionalContext` must not carry an inner `name` ("only supported for untrusted context"). The default flipped to app-server on 17 November 2026 (dq-261117-5008de): `CAPTAIN_CODEX_TRANSPORT=exec` opts back into exec, a schema mismatch still falls back to exec with the reason in `doctor`, and the schema check is cached against the codex binary identity (path, size, mtime), so each turn does not regenerate it |
| Optional Blackbox security checks | Offline evaluation (BB1), audit records (BB2), authenticated snapshots (BB3) and host coverage (BB4) are done. Selective enforcement (BB5) keeps its engine, the signed store and a green 1,000-action benign review; the owner's scope selection (dq-261116-0cd13b answered: this host first) is closed. The export takes an operator path policy (`--paths`), proved on a throwaway store 16 November 2026, and the policy is now live: `~/.config/captain/blackbox-paths.json` holds 13 rules (dq-261116-f9c709 answered: locations and secrets), generation 4 of `pilot-20261116-1` carries them with `protected_path` selected, live probes refuse critical matches, and both 1,000-action reviews pass on 17 November 2026. The snapshot was renewed offline from the kept cache to generation 7 on 28 November 2026 and expires 5 December 2026 12:25 UTC; the second Mac still stays audit-only. See BB1–BB5 below and the [integration plan](AGENT_BLACKBOX_INTEGRATION.md) |

### Build queue (October 2026)

The 7 October review turned the open items into this queue. Each row has a
spec under [Build queue specs](#build-queue-specs-october-2026). To find one,
run `grep -n '^#### Q6\.' docs/ROADMAP.md`.

| ID | Item | Milestone | Status |
|---|---|---|---|
| Q1 | Correct stale OpenShell, strict-cap, attempt, fixture and corpus statements | M1.3, M3.7, M5.3 | done (7 October, spec pass) |
| Q2 | Advisory review: saved, counted, capped, and tested without a real model | M3.7 | done (7 October, Q2 pass) |
| Q3 | Machine profile in OpenShell reports and qualifications; second-machine runbook | M3.7 | done (7 October; the pilot stays the gate, Go reads the records for the `profiles` listing only) |
| Q4 | Live OpenShell evidence: attempt-cap refusal, wall-time expiry, advisory review | M3.7 | blocked: prepared runtime incomplete (7 October: the `/tmp` runtime has an empty `bin/` and no generated stubs; prepare it again outside `/tmp`, with the user) |
| Q5 | A workflow gate repair or escalation is charged once, at the billed amount | M2.4 | done (7 October; the repair also counted its cost twice, and an escalation with no target settled an attempt with no call) |
| Q6 | Host workflow stages hand over their tree; one cumulative apply at the end | M3.2 | done (7 October, Q6 pass) |
| Q7 | Host `/team` rules once per conflict group | M3.2 | done (7 October; workflow `+` stages use the same path, and semantic-conflict owners are also worker ids) |
| Q8 | Run records keep the full tool input and every prompt a worker received | M1.2, M3.5 | done (14 November 2026; the input rides the status line to the log, and every run writes a masked 0600 `.prompt.md` beside it) |
| Q9 | One slash namespace: brain refusal, one opencode word list, `/jev` refusal | TUI | done (15 November 2026; the brain and plugin share the host list, pass-through commands cover Captain turn words, and `/help`/`/q` stay with opencode; full `go test ./...`, `go vet ./...` and 17 plugin tests pass; unknown-word validation measured 42.0–42.4 µs, 49.9 KB and 230 allocations per call) |
| Q10 | A new Euclid MCP server ends when its parent or its folder is gone | Euclid adapter | done (15 November 2026; new servers check the parent and folder every 60 seconds between requests, idle exit is opt-in, and doctor reports process count, resident memory and missing folders; full `go test ./...`, focused race checks and `go vet ./...` pass; five synthetic lifecycle-check benchmarks measured 3.55–7.02 ns and zero allocations) |
| Q11 | M1 pilot: blind review without arm names; evaluation section in the release report | M1.3, M1.5 | done (15 November 2026; alias-only snapshots, redacted review packets with a separate 0600 key, release evaluation sections with lower-bound unknown cost, and per-arm accounting preflight; the five Q11 tests, full `go test ./...` and `go vet ./...` pass) |
| Q12 | Role economics counts the M5.1 verdict, not a finished run | M5.3 | done (15 November 2026; accepted requires an accepted outcome, rejected includes regressions, terminal tasks without a verdict are unreviewed, and the table reports all four counts; focused tests and race checks and `go vet ./...` pass. A 15 November note
reported a persistent `TestEscalationPromptSaved` failure in the full suite;
both full suites now pass clean (15 November 2026, 379 s and 249 s), so that
failure no longer reproduces on this tree.) |
| Q13 | Outcome commands in the TUI | M5.1 | done (15 November 2026; `/accept [note]`, `/reject <reason>`, `/correction <minutes> [reason]` and `/regressed <reason>` act out of band on the last task the session started, the brain sends `X-Captain-Task-ID` on solo, team, frontier, workflow and openshell completions, the sidebar shows the last task's outcome via `GET /v1/outcome/last`, the reviewer is `tui:<OS user>`, and the words are control lines in LANGUAGE.md 3.3; the five new Go tests, full `go test ./cmd/captaincode`, full `go test ./pkg/captaincode` and `go vet` pass) |
| Q14 | `/btw` reaches a running codex worker through `codex app-server` | M3.8 | done (15 November 2026; opt-in stdio transport, schema-gated fallback, steer/interrupt/refusal/malformed-input/16-MiB-limit and settings-parity tests; focused race checks, the complete Codex test set and `go vet ./...` pass. Settings construction benchmark: 658.7–740.8 ns, 1,144 B and 14 allocations per call. Live qualification 17 November 2026: `TestLiveCodexAppServer` in `pkg/captaincode/codexappserver_live_test.go` runs the transport against the installed codex-cli 0.169.0 - one turn (answer, thread id as session, 16,360 tokens, first output 3.7 s) and one mid-turn steer that amended the running turn's answer - and it caught and fixed two 0.169 drift defects: the usage notification renamed to `thread/tokenUsage/updated` and the steer `additionalContext` inner `name` field now refused. Both full suites, `go vet ./...` and gofmt pass. The default flip from `exec` is answered (dq-261117-5008de, 17 November 2026: app-server is the codex default, `exec` opts out) and implemented the same day: `CodexAppServerRequested` is true unless the variable says `exec`, the schema check runs once per codex binary identity, `doctor` prints which transport is live, and the exec-path tests state the opt-out they need |
| Q15 | Host certification runs its dynamic gates; editor MCP recipe | M4.3-M4.5 | done (15 November 2026; all five gates pass against an in-process brain, including startup reconciliation and interrupted-attempt resume; exact-retry recovery also passes through the external CLI path. Changed retries now conflict, root limits and submit fingerprints survive a ledger reload, and Cursor/VS Code/Zed JSON recipes use an absolute binary path. Full `go test ./...`, focused race checks and `go vet ./...` pass; editor JSON generation measured 1,996–5,915 ns, 1,443 B and 16 allocations per call over three 10,000-run samples) |
| Q16 | Measure the small-call changes: frontier share, abstention fixture, lean profile | Routing | done (15 November 2026; `captain why --share --days 7,30` reads durable decisions and excludes explicit choices, one scorer accepts only citation-free abstention with an empty/`CANNOT_TELL` answer, new OpenCode MCP entries carry the selected tool profile, and routing events fill `EfficiencyRecord.Schema`; the four Q16 tests, full `go test ./...`, `go vet ./...` and formatting pass. Five synthetic 120-decision report runs measured 173.4–192.6 µs, 400 KB and 285 allocations per call; W1 still needs seven days of real turns) |
| Q17 | Qualify a local helper model and measure it | Small calls | blocked: N1 |
| BB1 | Offline security evaluator and explicit detection coverage | M3/M4 | done (15 November 2026; bounded Go evaluator, JSON CLI and 11 required host fixtures; full Go suite, focused race checks, vet and build pass) |
| BB2 | OpenCode audit hook and private security records | M3/M4 | done (15 November 2026; `captain blackbox hook` normalizes the final restored arguments, files bounded records in `security.jsonl` with rotation and concurrent-append safety, and never refuses; the plugin hook runs after restoration and before the gate and jail wrap, opt-in via `CAPTAIN_BLACKBOX=audit`, independent of the routing plugin and gate; post-tool output is a separate `observed_after_execution` record. 9 Go store tests, 6 hook command tests and 6 plugin handler tests pass; full `go test ./pkg/captaincode` and `./cmd/captaincode`, `go vet ./...` and 25 plugin tests pass. Measured 17.5 ms per hook call end to end (50 runs). Live invocation evidence landed 16 November 2026: the combined fixture runtime now drives a real opencode tool call through a local fixture model, with no provider key and no network path, in two workspaces at the same time. The pre call files a `would_block` record with a critical protected-path finding, the post call files `observed_after_execution`, the two records share one workspace and session id, each workspace keeps its own id, no path or output text reaches the stream, and the file is still written - audit never refused the call. The full check runs 11 reports in 78.9 s, twice green. One live hook call with a snapshot costs a median 12.34 ms (11.13-14.21 ms, n=50) of process start, snapshot decode, evaluation and append; evaluation inside it is 152 µs. BB3's accepted store now supplies authenticated snapshot health to BB4 status) |
| BB3 | Authenticated, complete rule snapshots with revocation and rollback | M3 | done (16 November 2026, dq-261115-c32ef1): [BLACKBOX_SNAPSHOT_CONTRACT.md](BLACKBOX_SNAPSHOT_CONTRACT.md) defines the fields. The importer maps the pinned upstream cache, the exporter signs and self-verifies schema 2 envelopes, and the store provides replay refusal, expiry retention and rollback. `captain blackbox export` now runs the complete local flow with a protected key file and monotonic generation and sequence. `formal/blackbox_snapshot_model.py` checks 576 acceptance, 16 rollback and 36 restart transitions under one sequential writer. Five command tests, focused race checks, both full package suites, `go vet ./...`, formatting and diff checks pass. Three 300-run end-to-end exports measured 0.507–0.521 ms in the Linux fixture. No network or enforcement is enabled (BB1 complete) |
| BB4 | Claude hook parity and workspace security status | M4 | done: source, fixtures and live host acceptance (16 November 2026). `captain redact --hook` is the one composed Claude path. Under `CAPTAIN_BLACKBOX=audit` it screens the input Claude Code will execute after restoration or the sent-turn jail wrap, then files one `host: claude` record. Two concurrent Claude hook calls keep separate workspace and session identities. `captain blackbox status` reports mode, hook installation, snapshot identity and age, the five display states, per-host and path-free per-workspace counts, and uncovered transports. `GET /v1/blackbox/status?cwd=<folder>` requires an existing absolute folder and returns only that folder's counts and newest 20 records. The TUI polls it every five seconds and labels the row `audit only`; it never calls a would-block record prevention. Full `cmd` and `pkg` suites, focused race checks, `go vet ./...` and `go build ./...` pass in the offline Linux sandbox. Workspace status with 200 records costs 606.8-614.7 µs over three 300-run samples. Six real Claude Code fixture runs passed on this host in 0.490-0.519 s each, with no provider credential or external network. Authenticated rule health reads BB3's accepted store with explicit trust pins and reports verification time and signed expiry, never file modification time |
| BB5 | Selective refusal before execution, with no retry bypass | M3/M4 | in progress (16 November 2026, dq-261116-0cd13b): this host first. Step 1 built the mode: `pkg/captaincode/blackbox_enforce.go` holds the shared decision - only exact package and explicit path rules at critical severity in snapshot-selected categories refuse, a required check that cannot run refuses with `security_check_unavailable`, pattern, secret and heuristic findings stay advisory, post-tool observations never refuse, and the decision is a pure function of the event and the snapshot, so a retry meets the same refusal. Overrides are scoped (one rule, one workspace, at most 24 hours) in a guarded 0600 file that grants nothing when untrusted. The opencode plugin throws before the tool runs; the Claude composition answers with `permissionDecision: deny`; records carry `blocked`, `security_check_unavailable` and `overridden`. Step 2 delivered the evidence: the combined fixture runtime now runs a live enforce refusal (one third frontend, the same protected path, no file written, one `blocked` pre record with no path text and no `observed_after_execution` record; 12 reports green twice in 73 s and 79 s), and worker containment is checked - both jail profiles deny `~/.config/captain` and `~/.captaincode`, `JailEnv` drops every `CAPTAIN_BLACKBOX*` variable, a jailed `captain blackbox status` prints `settings hidden`, and `enforce` is a named status mode instead of `unknown`. Rollout history: the 1,000-benign-action pilot review was built and green against the fixture store (16 November 2026: `captain blackbox pilot` in `cmd/captaincode/blackbox_pilot.go` replays a deterministic benign corpus through both hosts and two disposable workspaces in enforce mode, requires zero refusals and zero degraded or errored screenings, fails closed on a half-configured store and on a corpus action that matches a critical rule, and the Claude composition now resolves rules through the authenticated store like the opencode hook; 1,000 actions in about 137 ms against the fixture store, one record per action, five pilot tests, both full package suites, race, vet, build and gofmt pass). Step 4 ran it against `pilot-20261116-1` on the operator host, 16 November 2026. Enforce mode: 1,000 actions, both hosts, two disposable workspaces, zero refusals and zero degraded screenings, one record per action, dispositions 834 `evaluated` and 166 `observed_after_execution`, 1.625 ms median, 1.891 ms p95, 25.645 ms max, 1,674.2 ms total, verdict `pass`. Audit mode repeats it at 1,662 ms median, 1,938 ms p95, 1,718.0 ms total, `pass`, 1,000 records. The run needed a fix that shipped with it: `captain blackbox` dispatched before the captain files were loaded, so a bare terminal resolved an unconfigured authority, `status` printed `not configured` and the review screened the legacy file snapshot instead of the signed store. `LoadBlackboxConfig` now reads only the blackbox names of both files - the `CAPTAIN_BLACKBOX` mode and every `CAPTAIN_BLACKBOX_*` pin - into the process before any subcommand resolves a rule source, so the report also states `mode audit` from the file; two command tests plus two loader tests cover the configured store, the configured mode, the credential exclusion and the shell-wins precedence. Audit is set on this host (`CAPTAIN_BLACKBOX=audit` in `~/.config/captain/env`, still mode 0600, effective at the next brain start; the second Mac stays owner-gated), and the operator's host and category selection is posted as `dq-261116-0cd13b`. Enforcement stays off by default. The pilot ruleset gate closed 16 November 2026: a fresh upstream cache synced at the pinned revision in an isolated container became the pilot store's first signed snapshot (`pilot-20261116-1`, generation 1, 103 injection patterns, expires 23 November), the hook evaluates against the authenticated store when its pins are configured (a configured store that cannot open degrades, never falls back), `captain blackbox keygen` writes the export signing key, and a snapshot-disabled category is scope, not degradation, so an exported snapshot's clean screenings stay `complete`. **Enforce is set on the development Mac 16 November 2026** (`CAPTAIN_BLACKBOX=enforce` in `~/.config/captain/env`, mode 0600, effective at the next brain start): binaries rebuilt at `e5fe844` with staged `.prev-20261116` backups, the pilot re-run green in enforce mode (1,000 actions, both hosts, two workspaces, zero refusals, 1.678 s total, verdict `pass`), the audit record clean (2 records, 0 would-block, 0 blocked), and `captain blackbox status` reads `mode enforce` against the authenticated store. The snapshot `pilot-20261116-1` carries 0 dependency and 0 protected_path rules (100 pattern rules), so enforce today refuses only on evaluation errors and critical findings in categories no current rule matches; `pilot-20261116-1` expires 23 November 2026 and an expired store fails closed (`security_check_unavailable`), so the snapshot must be renewed before then. Live enforce traffic exposed one defect on 16 November 2026 and it is fixed: the first eight real records held seven degraded screenings, because any shell command with a quote, `$`, pipe or semicolon set `unsupported_shell_syntax`, which marked the whole action unsupported and degraded every enabled category; the shell tokenizer's gaps (`unsupported_shell_syntax`, `unsupported_package_syntax`, `unsupported_package_manager`) now cost only the `dependency` category its input (the package extractor is what cannot read them), the action stays `parsed`, and the categories that screen the action text stay covered - a pilot-shaped snapshot (dependency and protected_path disabled) now screens quoted commands clean, while a snapshot that selects dependency still refuses the same command as `security_check_unavailable`, preserving fail-closed. **Host deployment, 16 November 2026, 23:17.** The installed binaries still carried `e5fe844`, so fix `0765b0f` was in source but not on the hook path. The host binary is now rebuilt and installed at `0754ba0` (staged rename, the previous build kept as `.prev-20261116b`, `go build ./...` and `go vet ./...` clean). Two live `captain redact --hook` shell actions (a pipe, then quotes and a semicolon) recorded `evaluated` / `complete` with `pattern` and `secret_exposure` covered, against 2.24-2.56 ms per call. The pilot re-ran green on the new binary: enforce 1,000 actions, 834 `evaluated` and 166 `observed_after_execution`, zero refusals, 1,718.9 ms total, median 1.674 ms, p95 1.980 ms, max 29.764 ms; audit 1,724.9 ms total, median 1.677 ms, p95 1.997 ms, verdict `pass` in both. The stream's 327 `degraded` records are history from the pre-fix build and stay as written; new traffic from the deployed binary screens complete. Brain and `opencode serve` restarts remain owed; the snapshot was renewed to generation 2 on 16 November 2026 (expires 23 November 2026 23:31 UTC). Step 3 closed the local-path gap in the scope above (16 November 2026): `captain blackbox export --paths <policy.json>` signs the operator's own path rules into the same envelope (one regular `0600` file, no symlink, at most 256 rules and 256 KiB, bounded reader, the receiver's own path rule checks), selects `protected_path`, counts it in `manifest.rule_counts`, withholds the completeness claim while upstream's `fileaccess` source is omitted, and applies `--max-rules` to all three rule sets. Proved on this Mac with a throwaway key and store: generation 1 accepted with `path_rules 2` and `dependency 2 / protected_path 2 / pattern 1`, then both 1,000-action reviews passed with both enforceable categories active (enforce 189.5 ms total, median 0.152 ms, p95 0.194 ms, max 23.725 ms, 0 refusals; audit 197.7 ms, median 0.155 ms, p95 0.210 ms, 0 refusals; 1,000 records each, 834 `evaluated` and 166 `observed_after_execution`), and five hook probes behaved as designed: critical path `blocked`, ordinary path `evaluated`, critical exact package `blocked`, the same path in audit `would_block`, unknown tool `security_check_unavailable`. Full `go test ./... -count=1` (cmd 336.9 s, pkg 222.9 s), focused race checks, `go vet ./...` and `gofmt -l cmd pkg` pass. The path-policy question is closed (dq-261116-f9c709 answered: locations and secrets, file ~/.config/captain/blackbox-paths.json at 0600). **Snapshot renewed 16 November 2026, 23:31 UTC.** A fresh throwaway container (node 22, Python 3.11) cloned the pinned revision, joined mainnet-base read-only with `--no-fund` and an oxigraph store, and `blackbox sync --wait --require-rules` loaded the same 135 verified rules (103 injection patterns, 32 skill rules, 135 graph threats, same graph id, 0 dependency and 0 IOC rules). `captain blackbox export` signed generation 2 into the operator store (digest `5704e53a51971533113bb87d5fb1e790d0ea68f4fcc752af94d5f7fae547a123`, expires 23 November 2026 23:31 UTC, same scope as generation 1: no path policy; the path-policy question is closed (dq-261116-f9c709 answered: locations and secrets)). The 1,000-action pilot re-ran green on generation 2: enforce mode, both hosts, two workspaces, zero refusals, 834 `evaluated` and 166 `observed_after_execution`, 1,734.9 ms total, median 1.677 ms, p95 1.993 ms, verdict `pass`. The container and its wallets were removed after the export. **The operator's path policy is live, 17 November 2026.** `~/.config/captain/blackbox-paths.json` (0600, one regular file) holds the 13 rules dq-261116-f9c709 chose: the captain config directory, shell keys, cloud keys and key files at `critical` (refused by enforce), the repository checkout roots and the captain state directory at `high` (recorded, never refused, so a file tool can still work inside a repository). A fresh container sync at the same pinned revision loaded the same 135 verified rules and the upstream cache is now kept at `~/.config/captain/blackbox-cache/` (0600 with a provenance record), so the next renewal needs no network. `captain blackbox export --paths` signed generation 3 of `pilot-20261116-1` into the operator store (digest `e9d98f923ef7827e17f42f390d42c2596d6e6460226d307a9dee522551521a9e`, `path_rules 13`, rule counts `dependency 0 / protected_path 13 / pattern 100`, expires 24 November 2026 08:15 UTC), the installed binary reads it as authenticated, two live probes behave as designed (a critical protected path and a captain config path are `blocked` before any side effect, an ordinary repository path stays `evaluated`, zero degraded screens), and both 1,000-action reviews pass on generation 3 with the path category active (enforce 1,943.1 ms total, median 1.754 ms, p95 2.743 ms, max 28.183 ms; audit 1,854.9 ms, median 1.708 ms, p95 2.160 ms, max 45.038 ms; 1,000 records each, 834 `evaluated` and 166 `observed_after_execution`, zero refusals, verdict `pass` in both). **Host binary redeployed 17 November 2026.** The installed binaries now carry `ba33787` (staged rename, previous builds kept as `.prev-20261117`), so the remote-read Git policy hardening, the terminal remote-prompt summaries and the F6 link steps 5-9 are on the hook path; `captain blackbox status` reads `mode enforce` against the authenticated store with 2 live `blocked` records and 0 degraded screens, and both 1,000-action reviews pass on the new binary (enforce 1,605.8 ms total, median 1.566 ms, p95 1.821 ms; audit 1,542.4 ms total, median 1.522 ms, p95 1.734 ms; 0 refusals, verdict `pass` in both). **Offline renewal to generation 4, 17 November 2026.** The kept upstream cache at `~/.config/captain/blackbox-cache/` made the owed renewal one local export: `captain blackbox export --paths` re-imported that cache at the pinned revision and signed generation 4 of `pilot-20261116-1` with the same 13 path rules, run from a binary built in the working tree with no container, no sync, no network and no host install (digest `47db7fda0402f7f88d636c52658014625a63d780d5469fb8865f38f4318651fe`, rule counts `dependency 0 / protected_path 13 / pattern 100`, expires 24 November 2026 10:38 UTC). The installed binary reads it as authenticated. Both 1,000-action reviews pass on generation 4: enforce 1,581.6 ms total (median 1.556 ms, p95 1.807 ms, max 29.339 ms), audit 1,553.0 ms total (median 1.533 ms, p95 1.758 ms, max 25.183 ms), 834 `evaluated` and 166 `observed_after_execution` each, zero refusals, verdict `pass` in both. Three live hook probes behave as designed (a critical protected path `blocked` by `bb-path-ssh`, a repository path `evaluated`, a benign shell `evaluated`), and the record stream reads 3 `blocked`, 0 `degraded`, 0 `security_check_unavailable`. **Renewed to generation 6, 21 November 2026, 13:29 UTC** (generation 5 was signed the same minute with a one-day expiry and superseded): same 13 path rules, rule counts `dependency 0 / protected_path 13 / pattern 100`, expires 28 November 2026 13:29 UTC; on 23 November 2026 `captain blackbox status` reads `mode enforce` against the authenticated store, 352 records, 0 `degraded`, 0 `security_check_unavailable`. **Renewed to generation 7, 28 November 2026, 12:25 UTC**: the same offline re-export, digest `18c99596eb87e9b3df20bb08abb2e152313e9d7e62c2971ea7994e6dcad8c176`, expires 5 December 2026 12:25 UTC. Still owed: the brain and `opencode serve` restarts, the next renewal before 5 December 2026 12:25 UTC, and the second Mac, which stays audit-only |
| N1 | Install a local model runtime and pull one candidate model | Small calls | needs you |
| N2 | Qualify and run one real task on a second machine | M3.7 | needs you, after Q3 |
| N3 | OpenShell #3940: maintainer vouch, then reopen with a DCO sign-off | M3.7 | blocked: maintainer |
| N4 | M1 evidence: approve the fixture publication and the pilot spend; do the blind review | M1.3-M1.5 | needs you, after Q11 |
| N5 | Pi and Jido drop-in packages: choose toolchains and registries | M4.3, M4.4 | needs you |
| W1 | Frontier share before and after `cheap-capable-v1` | Routing | done (28 November 2026): 0/20 automatic decisions on frontier legs in 7 days, 6/1,380 since 7 October; director acceptance 95.3% before and 74.1% after, cost per accepted task $2.34 before and $0.87 after; no routing change (readout in `docs/SMALL_CALLS.md`) |
| L1 | Gemini CLI leg (`gemini-cli`): `gemini -p --output-format stream-json` headless driver | Routing | done (12 December 2026): named only leg, not released on automatic routing; driver runs `gemini -p --output-format stream-json` with `--approval-mode yolo` for typed turns, parses stream-json events, counts tokens via `stats.models`, drops `OPENROUTER_API_KEY` from the child environment; model pinned by `CAPTAIN_GEMINI_CLI_MODEL` (default `auto`); binary pinned at 0.73.0; no multimodal support; not released on automatic routing |
| L2 | Ergo leg (`ergo`): `kiro-cli chat` headless driver for Amazon Ergo | Routing | done (12 December 2026): named only leg, not released on automatic routing; driver runs `kiro-cli chat --v3 --no-interactive --model amazon-ergo` with `--trust-all-tools` for typed turns, parses Kiro JSON output, counts tokens via `statistics.tokenCount`, drops `OPENROUTER_API_KEY` from the child environment; model pinned by `CAPTAIN_ERGO_MODEL` (default `amazon-ergo`), effort by `CAPTAIN_ERGO_EFFORT`; Kiro binary pinned at 3.5.0; no multimodal support; not released on automatic routing |
| D1 | Host edit, then sandbox stage, in one turn | M3.7 | deferred |
| P1 | Trailing time window for the statistics that rank legs | M2 | proposed |
| P2 | `captain task explain <id> --html` | M2.1 | proposed |
| P3 | `captain wf import` for LangGraph graph exports | Workflows | proposed |
| P4 | A "needs you" inbox: surface only the turns that wait on the user | TUI | proposed |
| P5 | An optional tool-marketplace MCP (Monid) under the task budget | Tools | proposed |
| P6 | Fine-tuning as a delegated task (Brewery AI) | Workers | proposed |
| P7 | A routing dataset from the journal and the verdicts; offline router eval | M5 | done (17 November 2026, dq-261117-f0191b): steps 1–3 are delivered (dq-261116-9b3a84, dq-261116-a61645). `captain why --export <file>` joins decision, task class, leg, gate result, repairs, billed cost and verdict per attempt, with the prompt as a SHA-256 and no change to routing; `captain why --score <file> [--cutoff YYYY-MM-DD]` splits that dataset by date and scores the director's actual routing and the hand priors on acceptance rate and cost per accepted task (9 package tests, 4 command tests, both full package suites, `go vet` and `gofmt` green; a live run on the development Mac scored 3,760 rows). Step 3 done (dq-261117-f0191b, 17 November 2026): `captain why --shadow <file>` trains a per-domain policy on the scoring split and prints director/prior/learned side by side on the held-out split - agreement, coverage, positions, try-ok, pair order, cost per accepted and a head-to-head that refuses a claim under 10 tasks (8 package tests, 4 command tests, 2.13-2.28 ms per evaluation, a live 3,816-row run, no routing change and no spend) (P1–P6 remain proposed) |
| P8 | A roadmap board and a brief after every n runs: `captain roadmap`, `/roadmap` | TUI, Galaxy | implemented, not released (8 December 2026): step 1, the captain side, is built. `captain roadmap` reads the roadmap tables into five columns (backlog, on-going, done, human review, completed), replays the document through git for each item's history, joins the open decisions and the run journal, and prints the brief of the last runs with the signs that the runs and the roadmap part ways. `/roadmap` gives the same answer in the TUI with no worker (language 3.4). The brain writes a brief after every 5 finished runs and at the end of each `/repeat` loop. On this roadmap (328 KB, 68 revisions) the command prints in 1.1 s; 24 package, command and brain tests and 4 language conformance cases pass. Step 2, the Galaxy board page that reads `captain roadmap --json`, is built in the private prototype. A second pass the same day made the brief say results and landing state: runs in linked worktrees count, each loop round's digest is saved and shown as what the run did, a brief written outside a loop digests the runs it lists, and the brief names the files that are not committed and the commits that are not pushed, here and in the repositories beside this one that the runs worked in. A plan with numbered steps, `Step N` headings and `after step N` statuses reads as a board; the config can keep the tables under named headings. A history past the read limit keeps its newest revisions. 36 package, command and brain tests pass. Still to do: rebuild the installed binaries and restart the brain when idle. Step 3 implemented (8 December 2026, dq-261129-039681): each `/repeat` round starts from the current brief of the repository that round runs in. A task that names one other repository reads that repository. A mention, two names, or a decision record keep the folder the loop started in. A name in the brief, the round contract, the decision list, or an earlier round does not move the worker. Routing keeps the task only. A word in that record does not grant a publish, a lane, a pool, or a skill. The record does not make the round a title, a route word in it stays as written, and a round is not replaced by an abandoned answer of the same task. A line in the decision list or an earlier round is indented, so it cannot pose as a captain instruction. A captain, system, or assistant marker in that record is rewritten. A lookalike letter, a fullwidth bracket, or an invisible prefix is rewritten the same way. The loop stops and says why when nothing can start: every open item waits for the user, is blocked, waits on another item, or is only proposed, or every item is completed or already built. An on-going item, or a backlog item that can start, keeps the loop running. A new `/repeat` runs one more round, then stops if the brief still says so. The read makes no model call. `CAPTAIN_BRIEF_EVERY=0` turns it off. Not released until the brain is rebuilt. Step 4 is on main (6 December 2026): captain writes `.captaincode/roadmap-summary.md` itself, after every 10 finished runs in a repository (`CAPTAIN_SUMMARY_EVERY`) and on `captain roadmap --summary`; one model call per refresh, merged into the file; 13 package, command and brain tests pass. |

BB2's live combined-runtime evidence closed on 16 November 2026. BB4's Claude
composition, CLI status, concurrent workspace isolation, TUI join and real host
acceptance are also done. BB3's export command and formal acceptance model are
complete. BB5's enforcement engine is built (16 November 2026, in progress):
the shared decision refuses eligible matches and unavailable required checks
across both hosts, with scoped overrides and new record dispositions. Step 2
delivered its evidence: a live enforce refusal in the combined fixture runtime
writes no file and files one `blocked` record, and worker containment keeps the
mode, the override file and the record stream out of a jailed shell. The
first rollout gate closed on 16 November 2026: a fresh upstream cache was
synced at the pinned revision inside an isolated throwaway container and
exported as the pilot store's first signed snapshot (`pilot-20261116-1`,
generation 1, 103 injection patterns, expires 23 November 2026), the hook now
evaluates against the authenticated store when its trust pins are configured,
`captain blackbox keygen` writes the signing key, and a disabled snapshot
category is scope, not degradation. The second rollout gate closed on 16 November 2026: 1,000
benign actions ran on this host against that signed store through both hosts and two
disposable workspaces, in enforce and audit, with zero refusals and zero degraded
screenings, and enforce is now set here (activated 16 November 2026 per `dq-261116-0cd13b`; the snapshot was renewed to generation 2 on 16 November 2026 and expires 23 November 2026 23:31 UTC). The rollout gate `dq-261116-0cd13b` chose this host first. P7 step 1 was delivered 16 November 2026 under `dq-261116-9b3a84` and committed as `e5fe844`: `captain why --export` writes the joined dataset (9 package tests, 4 command tests, `go test ./... -count=1` and `go vet ./...` green; a live export on this Mac wrote 3,755 rows for 3,423 tasks across 2,142 prompt digests, with no unexpected field and an existing file refused). N1/N2/N4/N5 are marked
`needs you`, W1 is measured (28 November 2026, no routing change), and
P1–P6 remain proposals. P7 step 2 was delivered 16 November 2026 under
`dq-261116-a61645`: `captain why --score` splits the exported dataset by
date and reports the director's and the hand priors' acceptance rate and
cost per accepted task per split (8 new tests, both full package suites,
`go vet` and `gofmt` green; a live run scored 3,760 rows, cutoff
2026-10-31, 89.9% acceptance over 473 labeled tasks in the scoring split).
Step 3 was chosen and delivered 17 November 2026 (`dq-261117-f0191b`: offline
shadow router, no routing change, no spend - `captain why --shadow`, eight
package and four command tests, a live 3,816-row run whose claim honestly
reads `no claim` because the journal holds no held-out task where two chosen
legs both ran), the P-rows are proposals, and F5 waits on the fleet queue's host
gates. F6 keeps running: step 1 landed 17 November 2026 (the guarded key,
the folder registry and the signed frame with a wire vector both
repositories verify) and step 2 landed the same day (`captain link pair|unpair`,
a pinned hub key and the signed `pair.status` poll), and step 3 landed the
same day too: the brain now keeps one signed stream open to its hub and
reports linked folders by presence label every 2.5 seconds. Step 4 landed
the same day as well: decision cards ride that stream, the hub stores them
for the owner's read, and the register's open, answered and withdrawn states
all travel. Step 5 landed the same day: `captain link map <dir> <project-id>`
and `unmap` bind an opted-in folder to an existing hub project id, the brain
includes that id in presence, and the hub remains the ownership authority.
New and extended tests cover registry persistence and refusal, CLI behavior
and presence propagation; all link tests, focused race checks, both full package
suites, `go vet ./...` and formatting pass. Three 100-run mapping samples cost
12.0-22.3 ms and 87 allocations per durable write. Step 6 landed the
same day: the hub queues an authenticated owner's answer for the exact card
digest and offered option, the stream redelivers it under a stable answer id
until receipt, and the brain applies it to the local register and repository
decision log only after its own signature, expiry, digest and option checks. `decision.receipt` is
idempotent under a fresh envelope and replay-refusing under the same one.
Tests cover owner isolation, stale cards, unoffered options, reconnects,
receipt replay, local refusal, register idempotence and a shared digest
vector. Both full runtime suites, focused race checks, `go vet ./...` and
formatting pass; the hub suite also passes against PostgreSQL 16 with
migration 052. Three 3,000-run digest samples cost 0.919-0.984 microseconds,
801 bytes and 5 allocations. Step 7 delivered the first remote read-only prompt
on 17 November 2026. The hub queues the exact signed envelope, assertion and
text for an owned, currently linked folder. The brain repeats every local
passkey and nonce check, records a durable read-only grant, and runs one
sent-turn inspection after the existing headless wait. Queue-only folders
still wait for a keyboard. Writes, tests, network, loops, teams and MCP calls
are refused; repository reads, search and read-only Git history remain. The
receipt is stable and idempotent, and the hub erases prompt content after it.
Tests cover exact retry, replay, foreign accounts, unlinking, local refusal,
headless execution and read-only tool policy; the formal model checks 203
transitions. Both full runtime suites, focused race checks, `go vet ./...`,
the full hub link suite against PostgreSQL 16 and formatting pass. Three
300-run samples cost 2.455-3.189 microseconds and 24 allocations per prompt
decode, and 30.862-32.739 microseconds per repository read-policy check.
Step 8 delivered `turn.summary` on 17 November 2026. A completed headless hub
prompt now stores a bounded, masked result in the durable queue and sends it
over the existing signed stream. The hub accepts it only for an accepted
prompt on the same machine, returns it only to the owning account, accepts an
exact retry under a fresh envelope, and refuses changed content. Prompt text,
transcripts and tool output do not travel. Cost remains `unknown` until the
queue has a billed total. Unlinking a folder stops later delivery. Tests cover
secret masking, size bounds, signed acknowledgement, stream delivery, restart
replay, unlinked folders, owner isolation, exact retry, conflicting content,
and the PostgreSQL lifecycle through migration 054. Full Captain and hub-link
suites, focused race checks, both `go vet ./...` runs, formatting and leak
checks pass. Three 3,000-run summary builds cost 21.471–21.992 microseconds,
about 2.6 KB and 54 allocations; three 10,000-run hub validations cost
159.8–170.7 nanoseconds and zero allocations. The broader migration gate
stopped that day on the account-backfill assertion (`expected 502 ... got
501`); it is explained and closed 17 November 2026 - the failure was
shared-database interference, not a code defect. Pointing two test packages at
one database reproduces it on demand: a concurrent `pkg/database` run
truncates `accounts` while the recovery test scans it, and the backfill's
ordered cursor skips the deleted rows silently (`Updated:494` where 501 were
seeded, with no error). The gate's one-fresh-database-per-package design is
the fix, and it is green: three consecutive runs passed every package against
a disposable loopback PostgreSQL 16, and the gate now covers
`./services/hublink` as a fourth package (migrations 001-054, tests and vet
green; the record and the reproduction live in the companion repository's
fleet plan). The next F6 step is the
signed browser prompt flow and physical-passkey acceptance on two hosts.

A pre-acceptance review of the read-only Git policy on 17 November 2026 found
that `git branch` and `git remote` accepted their write forms, and that Git
output-file and external-diff options bypassed the read-only contract.
`plainlyReadOnly` now permits only branch and remote listing forms, and refuses
`--output`, `--output=<file>` and `--ext-diff` for every accepted Git
subcommand. Fourteen new policy cases cover three listing forms, ten newly
refused commands and the existing force-delete refusal. The focused test
failed on seven write-form cases before the fix; the remaining three
external-diff cases use the same guard. Both full package suites pass
(`pkg/captaincode` 249.7 s, `cmd/captaincode` 355.4 s), with `go vet ./...`
and formatting clean. Three 3,000-run Git policy samples cost
71.839–74.024 microseconds. Physical-passkey acceptance remains owed.

A second pre-acceptance review on 17 November 2026 closed two more remote-read
gaps. `git diff --no-index` could read files outside the linked repository.
Repository configuration could also start helpers through `git status`, text
conversion, or signature verification. The remote policy now refuses `status`
and `blame`, requires `--no-ext-diff --no-textconv` on `log`, `diff` and
`show`, and refuses `--textconv`, signature checks (including `%G…` pretty
fields) and `--no-index`. Safe listing, revision and file commands remain.
Twelve new refusal cases failed before the fix; two safe diff and show cases
pass after it. Both full package suites
pass in the offline Linux fixture (`pkg/captaincode` 78.834 s,
`cmd/captaincode` 147.722 s), with focused race checks and `go vet ./...`
clean. Three 3,000-run samples cost 1.353–1.449 ms for a jailed Git policy
decision and 8.203–8.409 microseconds for an ordinary read decision. No live
repository or host service changed.

A prompt-lifecycle review on 17 November 2026 closed a browser wait with no
terminal state. An accepted remote prompt whose grant expired, or which the
operator dropped before execution, produced no summary. The browser could
therefore show `accepted` forever. `linkSummaryForQueueEntry` now builds a
failed summary for those two terminal states and for older queue entries after
a restart. A TUI handoff still produces no result. Two new regression tests
failed before the fix and pass after it; the focused race checks, the complete
Go suite (`cmd/captaincode` 355.860 s, `pkg/captaincode` 249.545 s), `go vet
./...` and formatting pass. Three 3,000-run summary builds cost
26.275–27.757 microseconds, about 3.5 KB and 109 allocations. No protocol,
credential or live service changed.

The committed tree at `25e600c` verified clean on 16 November 2026:
`go vet ./...` is clean, `gofmt -l pkg cmd` prints nothing, and both full
suites pass with `go test -count=1` (pkg 236.7 s, cmd 349.4 s) on a tree with
no uncommitted changes. The earliest W1 readout is 22 November 2026.

**Rules for a `/repeat` round.**

1. Take the row marked `next`. If there is none, take the first `queued` row.
   Never take a row marked `needs you`, `blocked`, `waiting`, `deferred` or
   `proposed`. When no row is left, report "no buildable row" and stop.
2. Read the spec, then the files it cites. Line numbers are from 7 October. If
   a line moved, find the code by name. If the code no longer matches "Today",
   adapt the build and write the difference in the row. BB1–BB5 use the
   revision and review date in the linked Blackbox plan.
3. Write the named tests first, and see them fail where the spec says the code
   is wrong. Then build. Run the focused tests, `gofmt -l pkg cmd` and
   `go vet ./...`, and `bun test` in `plugin/` for a plugin change. The full
   suite runs after the turn.
4. Update the docs the spec names. Set the row to `done (date)` or
   `blocked: <reason>`, and mark the next buildable row `next`.
5. Do not commit, push, tag, restart the brain, install software or stop a
   process you did not start, unless the user asks. Never send a test prompt
   to the live brain (127.0.0.1:14097) or the shared OpenCode server
   (127.0.0.1:14096): a side brain still reaches port 14096. Use `go test`
   stubs.
6. A live provider run is allowed only where the spec says so: from a binary
   built from the working tree, with `CAPTAIN_STRICT=1` and the cap the spec
   names. Name every prompt you sent in the report.

## Product direction

**The right model. For the work.** Not every task needs a frontier model.
Captain should choose an appropriate worker or team from the user's connected agents,
verify the result, and make that coordination usable from other development environments.

Optimize **total cost and time per accepted task at a stated quality target**.
Reducing tokens, choosing a cheaper first worker or launching more agents is useful only
when the complete result justifies it. Coordination must earn its overhead.

The initial audience is developers combining several coding subscriptions or subscriptions
and model APIs. The differentiating combination is task routing across separate runtimes,
bounded recovery, explicit workflows and portable project knowledge. The defensible asset
should become evidence that this combination improves accepted work on real projects.

## Ownership and companion roadmaps

This is the authoritative **Captain Code** backlog. M1–M5 own coding-task orchestration;
they are not a roadmap for the memory engine or an evidence infrastructure platform.

| Concern | Implementation owner | Captain's responsibility |
|---|---|---|
| Model/worker selection, subscriptions, quota, budgets and escalation | Captain Code, M1–M2 | Measure and control the complete coding task |
| Worktrees, patch integration, task checkpoints, cancellation and recovery | Captain Code, M3 | Preserve artifacts and reconcile uncertain execution |
| Task API and execution MCP; Pi, Jido and editor delegation | Captain Code, M4 | Own the task lifecycle and host adapters |
| Acceptance signals, routing calibration and policy rollback | Captain Code, M1/M5 | Keep authoritative outcomes and learn which worker completes the task |
| Registers, retrieval, provenance, generic memory lifecycle and memory MCP | Euclid, `docs/ROADMAP.md` E1–E5 in its repository | Consume pinned memory interfaces; supply prompt hooks and task-derived journal events |
| Deterministic inference, signed execution receipts, mandate gates, standing and evidence retention | Optional Trace/Atlas-style evidence services (separate backlog) | Optional client of those services; never infer their guarantees from Captain's logs |

Euclid owns retrieval-quality benchmarks. Captain owns cost/time per accepted coding task,
including memory and distillation overhead. The Agentic Determinism Index has its own
harness and measures repeatability; its results are not coding-acceptance or routing scores.

**Memory extraction boundary.** Standalone Euclid currently exposes five retrieval/register
tools. Captain's wrapper also composes brains, writes notes and records runs. Euclid E2/E4
will standardize reusable memory behavior; Captain keeps runtime event capture, scheduling
of model-assisted distillation, worker selection and its usage accounting. Extract through
compatibility fixtures, not a simultaneous rewrite. See [current integration](EUCLID.md).

**Separate authorities.** Captain's task store owns execution and budget state. Euclid owns
memory records and their provenance. Trace/Atlas owns receipt and mandate verification.
Sharing task IDs, artifact digests or references does not transfer that authority. A
memory summary cannot mark a task accepted, replenish a budget or authorize a tool action.
A checkpoint is not a deterministic replay guarantee, and a signed receipt is not proof
that a coding change is correct.

**Dependencies.** M1–M5 can ship without optional evidence services. M1 freezes the existing Euclid version (or
disables memory for a stated evaluation arm); it does not wait for memory extraction.
M3/M4 retain the existing memory adapter until Euclid E2/E4 pass compatibility gates.
Pi/Jido/editor execution belongs here; their memory-only recipes belong to Euclid.
If a user explicitly requires an optional evidence/mandate service, an unavailable or
unsupported service must stop that scoped operation rather than silently downgrade it.

## Starting point: extend what exists

| Area | Implemented foundation | Work this roadmap adds |
|---|---|---|
| Routing | Task/domain triage; quality priors blended with local assessments; cost/duration ranking; quality thresholds; reliability demotion; limited exploration | Calibrated acceptance predictions, complete decision records and enforceable resource policy |
| Frontier | `/frontier` initially requests Claude at maximum effort; performance-ranked fallback exists across frontier and other available workers | Capability-based initial selection, explicit quality floors and visible degradation policy |
| Registry | Native CLI and API legs; configurable prices, context, vision and frontier attributes | Verified runtime capabilities, accounting/permission contracts and compatibility tests |
| Accounting | Local ledger, per-worker outcomes, tokens/cost when available and run transcripts | Stable task/attempt identities, complete call attribution, explicit unknown usage and acceptance records |
| Recovery | Eligible provider-failure reroutes, cooldowns, partial preservation and native session reuse | Durable reconciliation, bounded retries and artifact-aware handoffs |
| Workflows | Stages, parallel workers, gates, review, live status and short-lived in-process deduplication | Isolated writers, reviewed integration, crash-safe checkpoints and end-to-end cancellation |
| Integration | Local route/assessment/status endpoints, chat-completion interface and Euclid MCP | A versioned execution contract and certified host adapters |
| Learning | Model-assisted quality assessments, class/domain statistics and exploration | Independent acceptance evidence, correction costs, held-out evaluation and rollback |

Current quality scores are estimates. Observed duration is not a universal model-speed benchmark.
Quota pressure is inferred from rate limits; it is not an exact allowance meter. Existing
prompt and timeout budgets are not aggregate dollar ceilings. Run transcripts and short-lived
deduplication do not establish crash-safe execution or replay protection.

## Delivery order and staffing

Planning assumption: two full-time engineers, one focused on routing/accounting and one on
runtime/integrations, plus part-time release testing and developer acceptance review.
The ranges below are rough engineering estimates, not commitments; recalibrate after M1.
Allow additional contingency for upstream CLI changes and evaluation variance.

| Release | Scope | Estimated duration | Dependencies | Required evidence |
|---|---|---|---|---|
| M1: evidence alpha | Reproducible installation and baseline economics | 3–4 weeks | Existing implementation | Clean setup and reproducible task-category report |
| M2: controlled routing | Decisions, quota provenance, budgets and escalation | 4–5 weeks | M1 task/call accounting | Resource invariants and measured escalation results |
| M3: dependable workflows | Isolation, reviewed integration, checkpoints and cancellation | 5–7 weeks | M2 resource/scope contract | Recovery and concurrency fault suite |
| M4: portable Captain | Versioned task API, execution MCP and three hosts | 4–5 weeks | M3 durable task lifecycle | Completion/cancellation/recovery in each host |
| M5: outcome adaptation | Accepted outcomes, calibration and policy promotion | 4–5 weeks | M1 data, M2 controls, M3 execution | Held-out improvement at the quality target |

Sequential planning envelope: **20–26 weeks** with that staffing, before contingency.
This estimates Captain M1–M5 only. Euclid releases are a separate capacity track.
Data collection starts in M1; API design starts during M2. M5 research can run before M4
finishes, but changing default routing requires the evaluation and execution gates.
One engineer should re-estimate the backlog rather than inherit the same calendar.

## M1 — Prove the value

**User outcome:** a new developer can install Captain and reproduce what its routing gains or costs.

| ID | Work package | Concrete deliverable | Owner |
|---|---|---|---|
| M1.1 | Installation contract | Pin brain, terminal and adapter versions; define brain-only versus full terminal setup; verify actual installed binary names; clean macOS/Linux install, upgrade and rollback recipes | Runtime/release |
| M1.2 | Task and call accounting | Versioned records for task, stage, attempt and individual provider call; parent/child links, idempotent usage updates and price/config provenance | Routing |
| M1.3 | Evaluation harness | Versioned task fixtures, isolated project snapshots, deterministic acceptance checks, blinded review and exportable results | Routing + reviewer |
| M1.4 | Baseline report | Category-level results for fixed frontier, fixed economical, Captain auto and explicit workflows; ablations for director/review/team overhead | Both |
| M1.5 | Release package | Reproducible artifacts, compatibility table, extraction/documentation checks and a dated evidence report suitable for the website | Runtime/release |

**M1.1 status (14 September 2026).** The adapter half of the installation
contract has landed. `pkg/captaincode/toolchain.go` pins each transport's
driving binary to a **tested** version (the one this build's behaviour was
observed against) and a **minimum** (the oldest whose CLI contract captain
still compiles against), together with its install, upgrade and rollback
recipes. `captain doctor` now probes the binary that will actually run - asking
it for its version the way a user would, not reading a lockfile - and reports
ok / newer / unknown / old / mismatch / missing per adapter.

The distinctions are the point. *Newer than tested* is usable and does not
block a leg, but it is named, because a report that quotes its manifest's
version while running another is not reproducible. *Unknown* - the tool printed
no version, or would not run - is never counted as satisfying the pin, and also
does not block: a version captain cannot read is a reason to distrust the
report, not to refuse a tool the user installed. *Mismatch* does block, and is
the check "is there a binary named codex on PATH?" could never make: a `codex`
that is somebody else's script fails in a way no retry fixes. `captain upgrade`
now reads versions through the same parser, so the two commands cannot disagree
about what is installed.

[`docs/INSTALL.md`](INSTALL.md) states the brain-only versus full-terminal
shapes and the macOS/Linux install, upgrade and rollback recipes; the recipes
live on the pins, so doctor's fix hints and the document cannot drift apart.

**Captain's own version now lands in the same report (14 September 2026).**
The adapters were only half the contract: a report that names `claude 2.1.270`
and `codex 0.153.4` but not the binary that chose between them is still not
reproducible, because the routing policy, the prices and the accounting schema
live in the brain. [`pkg/captaincode/selfversion.go`](../pkg/captaincode/selfversion.go)
adds a `build` section above the toolchain with three rows: the running brain
binary, the opencode TUI fork's checkout, and the fork's runtime.

Captain is built from source, not installed from a release, so there is no
version to pin it *to*; the honest identity is the revision it was built from
and whether that revision was the whole truth. Go stamps both (`vcs.revision`,
`vcs.modified`) into any binary built inside a checkout, so this needs no
ldflags and no build step can forget it. That yields one new state the adapters
did not need: **dirty** - built from a modified tree, which is what a developer
runs all day and which must not block, but whose revision names a commit whose
code is not the code that ran. Dirty is therefore reported, counted out of
"components an evidence run can quote", and still allowed to run. The blocking
case is the self-inflicted twin of the foreign-`codex` failure: the `captain`
resolved on PATH being a **different file** from the one that produced the
report, so the user's next command runs a binary nothing probed. That replaces
the state but never the revision - the running binary's revision is still the
truth about the report it produced. A missing fork checkout is the brain-only
shape, not a fault. The bun pin is read from the fork's own `packageManager`
field and probed through `ProbeTool`, so package.json stays the single
authority and the terminal's runtime cannot be quoted at a version the fork
does not install with. `captain upgrade --check` prints those rows through the
same probe, so it and doctor cannot disagree about which revision is installed.

Remaining for M1.1: ~~clean-machine rehearsal harness~~ (code landed — see status above).
(done). `captain doctor --rehearse` runs a static rehearsal: every adapter
has non-empty install/upgrade/rollback recipes that reference the right
binary, every rollback pins the tested version, the brain build command is
documented, `captain init --check` generates configs without error, every
transport with a leg has a pin, and the recipes in INSTALL.md match the
pins in toolchain.go. The exit gate ("no undocumented manual fix") is met
when every check passes. The live rehearsal (actually installing on a
fresh VM) is the human verification; the rehearsal is the contract that
makes it pass on the first try.

**M1.2 status (14 September 2026).** The record schema has landed in
[`pkg/captaincode/accounting.go`](../pkg/captaincode/accounting.go): versioned
task/stage/attempt/call charges with parent links, `measured`/`estimated`/`unknown`
usage and cost status, price provenance, idempotent reconciliation of late usage,
and leaf-only roll-ups with accounting-coverage counts.

Threaded onto the task identity so far: the worker call; the **repair** call a
narration nudge costs; the **review** calls the director's scoring makes; and -
new - the two calls that run *before* the worker, tier-1 **classification** and
the director's **plan**. Those two were the hard case: routing happens in a
different request from the one that records the run, so the plan call had no
task to be charged to and its 17.5s median simply vanished from the bill.
`brain.chargeRoute` now mints a task identity during routing and `recordRun`
adopts it, making one turn one tree. The identity is minted **lazily**, on the
first provider call routing actually makes, so a turn the deterministic triage
fast-paths leaves no empty task row; it is **consumed** on adoption and expires
after `routeTurnTTL`, so a repeat of the same prompt text is a new task rather
than a second charge on the first one. Failed calls are charged - a timed-out
plan spent quota - and `directorJSON`'s corrective retry is its own attempt.
A nudged turn merges two calls into one `Result` with no per-call split
reported, so the repair is recorded with `unknown` usage rather than half of a
number nobody measured; the turn's known total stays on the worker call and is
never billed twice. `captain why` prints the task's call tree and its roll-up;
`captain stats` prints ledger-wide accounting coverage. Neither presents an
incomplete sum as a bill.

**Fan-out now threads too (14 September 2026).** A team turn and a workflow run
are each **one task**. `brain.openTask` adopts the route-time identity (so the
director plan that chose the team is billed to the team it chose) or mints the
task itself, and `chargeStage` opens the `stage` row the schema already
defined: `team:<key>` for an ensemble, `stage n/N` for each workflow stage.
Every member is an **attempt under its stage**, so a five-run pipeline is one
task with four stage rows rather than five unrelated tasks - the shape the
"cost per accepted task" metric needs. Failed members are charged: a worker
that was rate-limited after consuming quota is part of the turn's bill.
A workflow gate's bounded retry is its own `gate-repair` attempt with
**unknown** usage, for the same reason a nudged solo turn is: the runtimes
report one figure for the pair and half of it would be invented. The team's
synthesis and the workflow's mandatory review are charged as coordination
overhead rather than treated as free. Worker events carry the shared
`TaskID`/`AttemptID`, so a decision row and its charge point at the same try,
and `captain why` prints the stage headings above the calls beneath them.

**Overhead and memory now thread too (14 September 2026).** The two call
families that were still free are charged. **Compaction** - the fold of the
whole conversation, the most expensive single call captain makes on a long
session - is billed to the turn it serves: `fitPrompt` mints that turn's
identity before the worker runs, and the worker adopts it, so a turn that
paid 12k summarizer tokens to fit its own history shows them. A **failed**
fold is charged as well, because a compaction that timed out and fell back to
windowing still spent the quota. **Memory consolidation** - journal
distillation, register bootstrap and probe authoring - belongs to no user
turn, so each gets a task row of its own (`memory: distill <brain>`) and saves
the ledger itself, since no turn follows that would; the same applies to the
`/repeat` round digest, which runs after its round has already been billed and
closed. A brain with no ledger (the CLI's throwaway) charges nothing.

Remaining for M1.2: a turn's identity does not yet survive a brain restart
(that durability is M3.3).

**M1.3 protected glob verification (14 September 2026).** Baseline verification
now rejects unmatched and malformed `must_not_change` glob patterns, with
regression coverage for matching wildcard patterns and missing targets.
The pilot corpus and measured baseline report remain open.

**M1.3 review identity (14 September 2026).** Suite validation rejects duplicate
or unaddressable review aliases, including collisions with generated aliases.
Reviewing imported results rejects ambiguous task/alias/repeat keys before any
verdict or history mutation. Regression tests cover both admission and imported
records. The pilot corpus and measured baseline remain outstanding.

**M1.3 snapshot retention (14 September 2026).** Task IDs and arm names
are validated before filesystem work. Baseline verification and execution use
unique snapshot directories instead of deleting a name-derived path, preserving
prior evidence across repeated runs in the same work directory. Regression
coverage checks invalid names and retained execution/baseline artifacts.

**M1.3 artifact evidence hardening (14 September 2026).** Acceptance now
compares tracked files against the pinned revision, so a worker commit cannot
hide protected edits. NUL-delimited paths preserve unusual filenames and both
sides of renames; Git inspection errors block acceptance. Regression tests
cover committed protected edits, missing Git metadata and renamed/untracked
paths. The pilot corpus and live baseline report remain open.

**M1.3 verifier hardening (14 September 2026).** Baseline verification now
rejects unknown task selections, propagates cancellation and refuses missing
protected paths. Recorded durations include snapshot/setup/check time. Regression
tests cover these gates; the pilot corpus and live baseline report remain open.

**M1.3 status (14 September 2026).** The harness has landed:
[`pkg/captaincode/eval.go`](../pkg/captaincode/eval.go) (fixtures, snapshots,
execution, acceptance), [`eval_report.go`](../pkg/captaincode/eval_report.go)
(the metric definitions below, enforced) and `captain eval
validate|verify|plan|run|report|review`. See [docs/eval](eval/README.md).

Four properties carry the weight. A fixture is **pinned** - a task names a full
commit sha, and a branch name is rejected at load rather than discovered to
have moved after the compute was spent; the same check rejects a suite with no
family, no arms, or no rule that decides acceptance. Every execution starts
from a **pristine clone** of that revision, one per task/arm/repeat, and the
source repository is only ever read: an evaluation run cannot disturb the
developer's dirty worktree, and no repeat inherits the previous one's tree
(the one failure mode that turns a broken arm into a passing one). Acceptance
is **a command and an exit code**, plus `must_change`/`must_not_change` over
the files the arm actually touched, so two people reading the same result
reach the same verdict. Where checks are insufficient a task declares
`review: blinded`; those executions end `pending-review`, which is not
acceptance, stays out of the numerator, and is listed to the reviewer under
the arm's alias rather than its name.

The outcome vocabulary is deliberately wider than pass/fail: a worker that
exits non-zero **rejected** the task (it ran and reported failure), which is
not the same as the harness failing to run it (`error`), and neither is a
`timeout`. All of them stay in the denominator - the whole point of dividing
the complete workload by accepted tasks is that a cheap arm which fails often
must not read as cheap.

Money comes from M1.2: the charge rows that appear while an arm runs are
attributed to that execution, which is why the runner is **serial** and why no
parallel mode is offered - concurrent arms would make the attribution a guess.
The report refuses three ways of overstating what it knows: with nothing
accepted the per-accepted ratios print `-` rather than `0`; an arm whose calls
were never recorded prints `-` rather than `$0`; and a sum containing
unknown-usage calls is marked and labelled *not a billed total*.

**The blinded-review verdict now has a path back (14 September 2026).**
[`eval_review.go`](../pkg/captaincode/eval_review.go) and `captain eval review`
close the loop the harness left open: an execution that ended `pending-review`
is listed to the reviewer with its prompt, its snapshot directory and the files
it changed - enough to read the diff rather than trust a summary of it - and
addressed as `task/alias/repeat`, never by arm. A verdict names its reviewer,
because an acceptance nobody signed cannot be audited, and rewrites the result
record in place so the numerator moves with it.

The three refusals are the design. Review decides **sufficiency, never
necessity**: an execution the checks already rejected has no verdict to give,
so a reviewer cannot promote a run whose tests failed. A **second** verdict on
the same execution needs `--amend` and is stored flagged as an amendment,
because a rubric applied twice is a fact about the review rather than something
to overwrite. And an acceptance that rested on human judgement is **countable
as such**: the report's new `(reviewed)` column separates it from a
check-decided acceptance, so an arm that passes only under a friendly reviewer
cannot hide inside one acceptance rate. `RunSuite` now validates the suite it
was handed, so a suite assembled in process cannot run with an arm whose
blinding alias was never filled in.

**A fixture must now prove it measures something (14 September 2026).**
[`eval_baseline.go`](../pkg/captaincode/eval_baseline.go) and `captain eval
verify` add the gate that has to stand between the format and the corpus.
Validation proves a suite can be *replayed*; it cannot prove the suite *asks
for anything*. Those are different defects, and the second is the expensive
one: a task whose checks already pass at its pinned revision is accepted by
every arm without any work being done, so it raises all four acceptance rates
together and leaves no trace in the report. 144 executions is too late to
discover it.

So each task is now put through the run it is about to receive - clone the
pinned revision, run the setup - and its checks are run against that untouched
tree, where they must do the opposite of what they must do afterwards. At
least one check must **fail**: a failing check is the task's statement of what
is not yet true, and a suite in which none fails is `vacuous`. Every check
must also **run**: a missing command exits non-zero as well, and would read as
a healthy baseline failure while in fact rejecting every arm regardless of
what it wrote - that is `broken`, and it is the distinction an exit code alone
cannot make. The one legitimate exception is named rather than silently
allowed: a blinded task whose checks are necessary but not sufficient ends
`review-decides`, because there the verdict and not the check carries the
acceptance. A `must_not_change` guard naming a path that does not exist at the
pinned revision is reported too - it forbids nothing and protects less than the
fixture claims. `verify` spends no provider call and exits non-zero when any
fixture is not runnable, so it is the cheap step that can be required before
the expensive one.

**M1.3 pilot corpus (14 September 2026).** The 12-task pilot fixture
corpus has landed:
[`docs/eval/pilot-12.json`](../docs/eval/pilot-12.json) and the fixture
repository at `docs/eval/fixtures/captainfix/` (reproducible via
`docs/eval/fixtures/captainfix.bundle` and `setup.sh`).

The corpus spans the six families the evaluation protocol names: routine
edits (rename flag, add doc comment, add config field, fix formatting),
test repair (fix header parser, add missing test case), debugging (nil
pointer, off-by-one), multi-file changes (method rename, type extraction),
navigation (find all usages, blinded review) and review (simplify buggy
code, blinded review). 10 of 12 are check-decided; 2 are blinded-review
where the checks are necessary but not sufficient.

Each task pins to a full 40-character commit sha in a self-contained Go
module (`captainfix`) with its own git history. The fixture repo has one
"working" baseline commit and 12 task branches, each introducing a
specific defect the worker must fix. `captain eval verify` confirms
every task is non-vacuous (at least one check fails at the pinned
revision) and non-broken (all checks execute). The suite plans 144
executions (12 tasks × 4 arms × 3 repeats).

The fixture repo is reproducible: a git bundle
(`docs/eval/fixtures/captainfix.bundle`) captures all branches, and
`docs/eval/fixtures/setup.sh` clones and promotes the task branches to
local refs so the eval harness's `git clone --no-local` transfers them.
The bundle is tracked in the captaincode repo; the fixture repo's `.git`
is gitignored to avoid the nested-repo issue. (7 October 2026: not true. The
bundle and `setup.sh` are not in this repository or its history, so a clean
checkout cannot run the pilot and `captain release check` cannot find the
bundle. See Q11 in the [build queue](#build-queue-october-2026).)

Remaining for M1.3: running the pilot (144 executions against live
providers) to produce the M1.4 baseline report. The harness, the corpus
and the verification gate are complete.

**Accounting requirements.** Count classification, director planning, workers, reviews,
retries, repair, synthesis, compaction and memory-related provider calls when they occur.
Record input/output, cached and reasoning usage where reported without double-counting
overlapping provider fields. Store raw usage provenance alongside normalized values.

Each charge/usage record must state `measured`, `estimated` or `unknown`; zero must not
mean missing. Parent aggregates must not be billed again on top of their children.
Late usage reconciles against the original attempt. Local export omits credentials and
can omit prompts; exporting private project data must be an explicit user action.

**Evaluation protocol.**

1. Start with a 12-task development pilot: routine edits, navigation, test repair,
   debugging, multi-file changes and review. Use three repeats across four baseline
   arms, giving 144 planned executions. Confirm evaluation cost before running them.
2. Grow to an initial 100-task corpus, split by repository/task family into 60 development
   tasks and 40 untouched evaluation tasks. Use pilot variance to determine additional
   sample size. This starting size is not a guarantee of statistical power.
3. Freeze repository revisions, prompts, acceptance rules, worker/runtime/model versions,
   available tools, permissions and stopping conditions. Record versions that cannot be
   pinned and stratify those results. Randomize run order to reduce load/time bias.
4. Compare direct fixed workers against the full Captain system. Also run fixed-worker
   controls through Captain to isolate harness overhead. Report incomparable tool or
   permission configurations separately; a missing baseline is not an estimated result.
5. Evaluate pristine independent snapshots with reset sessions and memory. Run warm-session
   and quota-constrained scenarios separately. Freeze learned policy during a comparison
   so previous evaluation tasks do not train later ones.
6. Establish acceptance before the run: task-specific checks, artifact constraints and
   blinded developer review where checks are insufficient. Record rejected results,
   regressions, correction minutes, extra questions and eventual corrected acceptance.
7. Report paired differences and uncertainty by category, including unsuccessful tasks,
   timeouts and coordination overhead. Add a comparable competitor only after this
   internal baseline works and its interface/access has been checked.

**Metric definitions.**

| Metric | Definition |
|---|---|
| Acceptance rate | Accepted tasks divided by all assigned tasks, under the frozen rubric and stopping policy |
| API cost per accepted task | Total API spend for the entire workload, including failed attempts and coordination, divided by accepted tasks; undefined if none are accepted |
| Time per accepted task | Sum of end-to-end task durations, including unsuccessful tasks, divided by accepted tasks; report throughput and p50/p95 latency separately for concurrency |
| Developer effort | Review/correction minutes, interventions and additional instructions; report separately from compute spend |
| Subscription economics | Fixed fees, measured quota consumption and inferred/unknown pressure in separate columns; zero incremental API spend is not a free subscription |
| Accounting coverage | Calls with measured, estimated and unknown usage, by runtime; incomplete measured totals are not presented as complete billed totals |

**Exit gate.** Clean macOS/Linux setup reaches a first verified task with no undocumented
manual fix. Every provider call has a task identity and usage status. The report can be
reproduced from its manifest and includes failures, acceptance and uncertainty. M1 may
complete with a negative economic result; in that case narrow the routing use case and
do not market savings the experiment did not show.

Before comparing policies, set a quality non-inferiority margin and economic target from
the pilot and intended use case. Predeclare the primary comparison and use paired 95%
confidence intervals, accounting for tasks clustered within repositories. Promotion needs
the acceptance-difference lower bound above the agreed negative margin and the selected
cost/time improvement to clear its agreed threshold; expand the sample if inconclusive.
An illustrative target is at least 10% lower API cost
or completion time with no more than a two-percentage-point acceptance decrease.
Those numbers are a proposed decision rule, not existing performance or a universal
tolerance; critical task categories require their own stricter criteria.

**Implementation entry points:** [ledger](../pkg/captaincode/ledger.go),
[run recording](../cmd/captaincode/brain.go), [worker runners](../pkg/captaincode/legs.go),
[doctor](../cmd/captaincode/doctor_cmd.go),
[toolchain pins](../pkg/captaincode/toolchain.go), [registry](../pkg/captaincode/registry.go).
Create evaluation tooling and schema fixtures as new work; avoid replacing the ledger
storage technology until durability/retention requirements justify it.

**Ownership:** keep this harness and its acceptance corpus in Captain. Euclid's retrieval
benchmarks can supply a separately reported memory ablation; ADI provider repeatability
scores do not replace these baselines. Store caller-reported memory costs once in the
task ledger, without charging a journal's copy of those figures again.

**M1.3 execution timing fix (14 September 2026).** Execution records now retain
elapsed time on every return path, including setup errors and worker timeouts.
Regression tests exercise real snapshots and commands, JSON export, and report
aggregation; previously the deferred update affected only a discarded local copy
and exported zero durations. Existing zero-duration results need rerunning before
they can support M1.4 timing claims. The pilot corpus and baseline remain open.

**M1.3 enforced preflight (14 September 2026).** `RunSuite` now verifies
all selected fixtures before any worker dispatch and exports successful
baseline evidence. Invalid fixtures, unknown selections and cancelled
preflight fail before provider spending; retained snapshot paths support
diagnosis. The 12-task pilot corpus and M1.4 measured baseline remain open.

**M1.5 release package (14 September 2026).**
[`pkg/captaincode/release.go`](../pkg/captaincode/release.go) and `captain
release <manifest|compat|check|report>` land the M1.5 deliverable: a
reproducible manifest, a compatibility table, extraction checks, and a
dated evidence report.

The manifest is the "what was tested" record: the captain revision (from
Go's VCS stamp), the go version, the platform, the toolchain pins, the
capability and accounting/task-api schema versions, the registry legs and
their model pins. A reader who has the manifest and the source checkout
can reproduce the binary; a reader who has the manifest and the report can
verify the claims. `captain release manifest [--json]` prints it.

The compatibility table is what a host adapter scans: one row per
transport, with the tested/min versions and every capability's support
level, read through the same `CapabilitiesFor` API the router uses.
`captain release compat [--json]` prints it.

The extraction checks are the M1.5 analog of the M1.1 rehearsal: verify
every required doc exists (INSTALL.md, ROADMAP.md, eval README, TASK_API
compatibility, TASK_MCP contract, pilot corpus, fixture bundle), the
toolchain pins are self-consistent, every transport is covered, every
transport has capability declarations, and the build identity is
reproducible (not dirty). `captain release check` runs them; `captain
release report [--json]` produces the full dated evidence report combining
manifest, checks, and compat table.

Remaining for M1.5: the dated evidence report is the structure; the M1.4
baseline report (144 live executions) fills it with data. The release
package is complete as an artifact; the numbers are pending.

## M2 — Strengthen routing controls

**User outcome:** understand why Captain chose a worker and know what further work it may start.

| ID | Work package | Concrete deliverable | Owner |
|---|---|---|---|
| M2.1 | Decision evidence | Extend `captain why` with candidate ranking, exclusions, capability constraints, quality estimate/confidence, cost basis, observed duration, freshness and selected policy version | Routing |
| M2.2 | Capability registry | Versioned support for tools, context, vision, session reuse, cancellation, usage reporting and permission enforcement; select the initial frontier worker from eligible candidates | Runtime |
| M2.3 | Quota telemetry | Supported provider adapters returning source, account, observation time, reset time and remaining allowance when available; retain inferred/unknown states | Runtime |
| M2.4 | Shared resource controller | One budget authority for root task, nested workflows, parallel workers, director/review calls and retries; reserve before dispatch and reconcile afterward | Routing |
| M2.5 | Bounded escalation | Objective check failure or explicit rejection can trigger one repair and one escalation initially; configurable shared attempt/time limits and recorded stopping reasons | Both |
| M2.6 | Open decision-leg backend | Any System One-shaped endpoint serves the decision leg, with or without a key; a conformance suite per capability, and a calibration that refuses to pool two backends | Routing |

**M2.1 status (14 September 2026).** The decision record has landed:
[`pkg/captaincode/decision.go`](../pkg/captaincode/decision.go) defines a
versioned `Decision` - the ranked field with every candidate's terms, the
exclusions with the reason each was ruled out, the policy snapshot that ranked
them, and the M1.2 task identity its charges hang off - and `captain why`
prints it above the call tree.

Three things were missing and each was its own kind of silence. **Exclusions**
did not exist: `ValueRank` dropped a sub-τ candidate with a bare `continue`,
and the hard constraints (frontier-class, `CAPTAIN_LEGS`, no vision, cooling
down) filtered legs before any score was computed, so a leg that was never
eligible and a leg that lost on points were equally absent from the record.
Those are different answers to "why not the leg I expected", and captain could
give neither. Excluded candidates are now kept, marked with their reason and
sorted after every eligible one; `Legs()` drops them, so the try-order the
router walks is unchanged.

**The quality number arrived without its evidence.** A blended 8.2 from two
scored runs and a blended 8.2 from forty are not the same claim - the prior
counts as five pseudo-observations, so the first is mostly prior - and the
ranking printed only the result. Each candidate now carries its prior, its
scored-run and total-run counts, its observed duration and the date of its
last run, because a ranking built on a leg's numbers from three weeks ago is
also a different claim from one built on yesterday's. `LegStats.LastAt` dates
that evidence from **failures** as well as successes: a leg whose last three
runs all failed is not stale, it is freshly bad.

**The policy was unnamed.** Every term weight, the good-enough threshold and
both normalisation references are environment-overridable, so two installs
with different `CAPTAIN_VALUE_*` settings wrote indistinguishable rationales
for materially different decisions. `PolicyFor` snapshots them into a
fingerprint stored with the decision, which is what makes a ranking
reproducible rather than merely readable.

The record is assembled where the choice is made and parked until the turn
that executes it resolves its task identity - it may **not** mint one, because
a turn the deterministic triage fast-paths asks no model and must not leave a
task row claiming it spent something. It is consumed on attachment and expires
on the same TTL as the route-time identity, so a repeat of the same prompt is
a new decision rather than the last one's ranking explaining this turn. The
selection path is recorded as what it was - `value`, `ladder`, `director`,
`forced` - because a fast-pathed choice and a considered one are not the same
event, and a report that conflates them cannot say whether the policy was
exercised at all. On the director path the record carries the **menu** the
director was handed, scored but with τ cleared: a leg the director was offered
was eligible for it, whatever the cheap path's bar would have said.

**M2.2 status (14 September 2026).** The capability registry has landed in
[`pkg/captaincode/capability.go`](../pkg/captaincode/capability.go), and with
it M2.1's remaining item: capability constraints are now first-class
exclusions, so the gate no longer has only the word *vision*.

A leg's runtime facts were previously one boolean. Whether a session could be
resumed, whether a run in flight could be stopped, whether the runtime
reported usage at all, whether captain could constrain the worker's tools for
a single run - each of those decided real behaviour (an accounting row marked
`unknown`, a cancellation that had to fall back to killing a process) and none
could be asked for, recorded, or ranked on. Seven capabilities - `tools`,
`vision`, `session-reuse`, `cancel`, `usage`, `cost`, `permissions` - plus the
context window are now declared, versioned (`CapabilityVersion`) and readable
through `captain legs caps`.

They are declared **per transport**, because that is where they are true: a
capability belongs to the thing that drives the model, not to the model.
Repinning grok to another opencode model changes nothing on the table; moving
it to `claude -p` changes four rows. Vision and context are the exceptions and
are read from the registry, because only the model can answer them.

Three properties keep the table from being decoration. Support is **three-
valued**, and *unknown* is a real answer that never satisfies a requirement: a
runtime that reports cost for some providers and not others is unknown, and a
task needing a measured price is not served by a maybe. Every fact carries its
**source** - `transport` for this build's contract, `registry` for the model's
own facts, `overlay` for the `caps` block an operator writes in legs.json,
which wins because someone running a patched CLI knows something this build
does not. And a `no` carries its **reason**, so the exclusion a decision
record shows names the capability *and* the transport that answered.

`Requirements` (vision, a context floor, a list of required capabilities) is
the ask; `Missing` returns the exclusion sentence or nothing. The cheap path's
hard-constraint gate now asks it instead of testing vision, so any runtime
reason a leg cannot serve a task is recorded rather than silently filtered.
The frontier section is selected the same way (`FrontierLegsFor`): a frontier
leg that cannot see the screenshot the task is about is the wrong first
attempt however well it ranks. Both fall back rather than starve - a
capability floor that nothing meets narrows the choice back to the full field
instead of leaving `/frontier` with nothing to run, and `FrontierChainFor`
orders capable legs first while dropping none, because a chain that ran out of
links is worse than a last attempt that may answer partially.

**M2.2 capability probes (14 September 2026).**
[`pkg/captaincode/capability_probe.go`](../pkg/captaincode/capability_probe.go)
and the `caps` section in `captain doctor` close the remaining item: the
capability declarations are now exercised against the installed binary's
`--help` output, the same way toolchain.go probes `--version`.

For each transport, every capability declared `yes` is matched to a flag or
subcommand the binary must print: `--permission-mode` for Claude's
CapPermissions, `--sandbox` for Codex's, `--trust` for Cursor's, `serve` for
opencode's CapTools/CapSessionReuse. A flag the binary no longer mentions is
reported as `missing` with the probe command that failed, so a decision
record's capability claim is not trusted blindly. Capabilities that are not
CLI-probable - CapCancel (process kill), opencode's server-level CapUsage and
CapCost - are marked `skip` rather than silently omitted, so a reader
distinguishes "verified" from "not checked". A missing flag does not block a
leg; the version contract's `old`/`mismatch` gates already handle that. The
report prints a summary line (`N verified, N missing, N skipped of N probed`)
and each missing row with its transport, capability and the command that
failed.

**M2.3 status (14 September 2026).** Quota telemetry has landed in
[`pkg/captaincode/quota.go`](../pkg/captaincode/quota.go), and with it the
structured answer to "how much quota does this leg have left, and how do we
know?" that neither the cooldown timer nor the accounting schema could give.

A leg's quota state is now a versioned `Quota` observation: source (who said
it), account or tier, observation time, reset time, remaining allowance and
limit, each stamped with a three-valued status - **measured** (the adapter or
rate-limit message reported it), **inferred** (the cooldown window implies it),
or **unknown** (nothing reported). The same silence-as-zero bug M1.2 exists to
prevent applies here: a leg whose remaining allowance was never reported is
unknown, not "0 remaining", and `Exhausted` returns false for unknown, because
treating an unmeasured leg as exhausted would starve a healthy one.

Quota is **observed, not polled**. A rate-limit message is the one event every
adapter produces that carries real quota state: the window closed, and here is
when it reopens. `QuotaFromRateLimit` derives a measured observation from the
existing `RateLimitError` - remaining=0, reset time from the message, tier as
account - and `onWorkerError` records it before applying the cooldown, so a
single rate-limit hit leaves both a cooldown (for the routing gate) and a quota
observation (for the report). `QuotaFromCooldown` infers the same state from
a cooldown entry for legs that were benched without a parseable message.

The ledger stores one observation per leg (`Quotas map[Leg]Quota`), and the
update rule is the same as `reconcile` for charges: a newer observation
replaces an older one, a measured observation wins over an inferred one at
equal timestamp, and a newer inferred observation **must not** downgrade a
measured one - the adapter's own report is always better than our derivation.
`captain quota` now prints a headline summary ("N available, N exhausted, N
unknown") above the per-leg detail, each line naming its status, its source,
its reset time, and whether the observation is stale (older than 6h). A stale
observation is still readable - it is what the system last learned - but it is
marked so a reader does not treat it as current.

**M2.3 proactive quota gate (14 September 2026).** The routing gate now
excludes legs whose quota is measured-exhausted before dispatch, rather
than discovering it after a failed call.
[`pkg/captaincode/quota.go`](../pkg/captaincode/quota.go) adds
`QuotaFromHeaders` — parsing `x-ratelimit-remaining-*`, `x-ratelimit-limit-*`,
`x-ratelimit-reset`, `retry-after`, and Anthropic's
`anthropic-ratelimit-*-remaining` from HTTP response headers into a measured
`Quota` observation — and `QuotaLow`, the proactive steering signal that
reports whether a leg's remaining allowance is below a threshold (default 5
or 10% of the limit) without treating an unknown or stale observation as low.

The routing gate in `valueCandidates` (`brain_value.go`) now rejects legs
whose quota is measured-exhausted (with the reset time in the exclusion
reason) or below the low-quota threshold, so a leg with 3 remaining requests
out of 100 is deprioritized before dispatch rather than discovered after.
Unknown and stale observations do NOT exclude — treating an unmeasured leg
as exhausted would starve a healthy one, the same principle the reactive
quota gate follows.

**M2.3 adapter header capture (14 September 2026).** The wiring step is
done. [`pkg/captaincode/legs.go`](../pkg/captaincode/legs.go) now extracts
`responseHeaders` from the opencode error JSON via
`extractResponseHeaders`, carries them on a new `Result.Headers` field,
and the brain's `recordQuotaFromHeaders` calls `QuotaFromHeaders` +
`RecordQuota` after every worker dispatch — success or failure.

The opencode error JSON embeds upstream `x-ratelimit-*` response headers
inside `data.responseHeaders`. `opencodeErrorText` deliberately strips
them for classification (a 404 carrying ratelimit headers is not a rate
limit), but that stripping also discarded the quota signal. Now both
concerns are served: classification still ignores headers, and quota
telemetry reads them. A non-rate-limit error (404, 500) that carries
`x-ratelimit-remaining-requests:5` now records a measured quota
observation, so the routing gate steers around a leg that is about to
hit its limit BEFORE the window closes — the proactive polling the
roadmap named.

M2.3 is complete.

**Director piggyback and manual switching (14 September 2026).** The director
ladder's fallback used to require `directorFallbackAfter` (3) consecutive
failures before demoting — a rate-limited director burned three full timeout
cycles before the next model got a turn. A `RateLimitError` now demotes
immediately: the director's window is closed, so the next best model on the
ladder directs until the provider's reset time (parsed from the
`RateLimitError`, clamped to 6h). Generic errors still need the streak, so a
one-off JSON parse failure does not dethrone a good director.

The director is now switchable at runtime: `captain director <leg>` POSTs to
`/v1/director`, which rebuilds the director ladder with the named leg first,
resets the fallback state, and calls `SetDirector` to exclude it from the
worker ladder — no brain restart needed. `captain director` (no argument)
prints the current director, the full ladder, and whether a fallback is
active.

**M2.4 status (14 September 2026).** The shared resource controller has
landed in [`pkg/captaincode/budget.go`](../pkg/captaincode/budget.go), and
with it the aggregate ceiling that the per-path bounds — two reroute hops,
one gate retry, one narration nudge — never had.

A root task now carries a versioned `Budget`: max attempts, max cost (tracked,
not enforced without adapter support), and max wall-time. Every provider call
the task makes — worker, reroute hop, gate repair, narration nudge, director
plan, review, synthesis — reserves one attempt before dispatch and reconciles
after, so a task that has already spent its attempts cannot multiply them by
rerouting. The check is `settled + reserved + n`, not `settled + n`: two
concurrent team workers each seeing "room for one more" must not both dispatch
past the cap. The brain's `budgetMu` guards the reserve/reconcile across
parallel workers; the ledger stores the budget so a crash with unreconciled
reservations is visible (M2: no auto-continuation; M3 adds safe recovery).

The budget is opened at `openTaskLocked`, the single point every turn passes
through — solo, team, and workflow alike. `runWorkerRerouted` reserves before
the initial call and before each reroute hop, reconciling with the actual cost
after each. A workflow's gate retry reserves against the same root task budget
before its second call. A frontier worker in a workflow stage reserves too.
When the cap refuses, the turn stops with a recorded reason rather than
dispatching past it.

**Stopping reasons are the M2.5 foundation.** Seven tokens —
`attempts_exhausted`, `cost_exhausted`, `time_exhausted`, `all_legs_failed`,
`objective_met`, `objective_failed`, `user_cancelled` — record WHY a task
stopped dispatching. The first reason wins: the original cause is what the
report needs. `captain why` prints the budget summary line beside the call
tree; `captain budget` shows every task's budget with its settled/reserved
counts and stopping reason; `captain stats` prints aggregate budget coverage.

The controller is **conservative by default**: `CAPTAIN_MAX_ATTEMPTS=0`
(unset) means unlimited — the controller tracks everything and enforces
nothing. An operator who sets `CAPTAIN_MAX_ATTEMPTS=12` activates the cap;
the tracking is already in place, so the decision is made from real numbers,
not a guess. This matches the roadmap's exit gate: fault tests cover
concurrent reservations, missing/late usage, rejected calls, and cancellation.
A hard dollar ceiling remains tracked-not-enforced: no current adapter can
bound the cost of an entire delegated run including internal tool turns, so
the dollar cap is a report column, not a gate.

**M2.4 admission/strict-mode (14 September 2026).** The distinction the
resource invariants named — "a hard dollar ceiling is offered only when
the adapter can enforce an upper bound… otherwise label an
admission/estimated budget or reject that adapter in strict mode" — is
now enforced.

A `Budget` carries a `Mode` field: `admission` (the default) or `strict`.
In admission mode a cost cap is tracked for visibility and not enforced,
because no current adapter can bound the cost of an entire delegated run
including internal tool turns and late charges. In strict mode
(`CAPTAIN_STRICT=1` with `CAPTAIN_MAX_COST > 0`), legs whose transport
cannot report per-turn cost are rejected at the routing gate before
dispatch: `CostEnforceable` checks `CapCost` in the M2.2 capability
registry, and `valueCandidates` excludes a leg that cannot be held to a
dollar cap. Claude CLI (`total_cost_usd` on the result) passes; opencode
(CapCost unknown, absent for subscription rosters) and Cursor (CapCost no)
are rejected with a named reason in the decision record.

Strict mode without a cost cap is still admission: there is nothing to
enforce, so rejecting cost-incapable legs would starve the field for no
reason. `captain budget` and `FormatBudget` display the mode alongside
the cost cap, so a reader distinguishes "tracked, not enforced" from
"strict: cost-reporting legs only." 10 tests cover the mode logic,
CostEnforceable for each transport, env construction, and format output.

**M2.5 status (14 September 2026).** Bounded escalation has landed in
[`pkg/captaincode/escalation.go`](../pkg/captaincode/escalation.go), and
with it the policy the budget controller's stopping reasons were the
foundation for.

A worker that SUCCEEDS — the provider ran, the output was not narration —
but FAILS AN OBJECTIVE CHECK (a workflow gate, an acceptance check, or an
explicit rejection) is a different failure from a provider going down.
`runWorkerRerouted` handles the provider's fault; escalation handles the
work's. The policy bounds what happens after the objective fails: one
**repair** (retry the same leg with the gate's failure output) and one
**escalation** (move to a stronger leg, found through the perf-ranked
frontier chain), then stop.

`EscalationPolicy` is the type, `DefaultEscalationPolicy` reads
`CAPTAIN_MAX_REPAIRS` (default 1) and `CAPTAIN_MAX_ESCALATIONS` (default 1).
Zero means "no retries of this kind" — the worker's first objective failure
is final. `CanRepair(repairsUsed)` and `CanEscalate(escalationsUsed)` gate
each step; `NextEscalation(failed, tried, allowed, cooldowns, now)` finds the
next stronger leg that is not tried, not cooled down, and allowed under
`CAPTAIN_LEGS`. When the bounds are exhausted the task stops with
`StopObjectiveFailed`; when the budget refuses, it stops with the budget's
own reason (first wins).

The workflow gate retry now exercises the full sequence. The existing one
repair (retry on the same leg with the gate output) was already in place;
the escalation step is what M2.5 adds. After the repair fails the gate,
the brain reserves one more attempt, finds a stronger leg, runs the same
stage prompt with the gate's failure output, and checks the gate again.
A pass replaces the result; a second failure stops the task with
`StopObjectiveFailed` and delivers the failure knowingly to the review.

The `slot` struct now carries `escalated` beside `retried`, so the event
record distinguishes a leg that was repaired from one that was escalated,
and `captain why` can say "gate failed on grok, repaired on grok, escalated
to claude" rather than "gate failed".

**Decision behavior.** Hard constraints filter candidates before quality/cost/latency ranking.
A cheap initial attempt is not worthwhile if its expected repair cost exceeds starting
with a stronger worker. Initially estimate this from M1 data; do not disguise priors as
calibrated probabilities. Show estimated p50/p95 duration only where samples support it.

Keep explicit leg selection. Migrate `/frontier` deliberately: explain that it becomes a
capability policy, preserve a way to request Claude explicitly and version saved workflow
semantics. A fallback below the requested quality floor requires a declared policy; never
silently label an economical substitute as equivalent frontier work.

**Resource invariants.**

- Use a root task budget shared across all nested work. Child limits cannot exceed the
  parent, and callers cannot obtain fresh funds by reconnecting or retrying a request.
- Before concurrent dispatch, atomically require settled cost plus outstanding worst-case
  reservations to fit the cap. Reconcile the reservation once; handle duplicated or late
  usage reports without releasing the same reservation twice.
- Persist outstanding reservations before dispatch. In M2, a crash with unreconciled
  work prevents automatic continuation; M3 adds safe recovery of that state.
- A hard dollar ceiling is offered only when the adapter can enforce an upper bound
  across the entire delegated run, including internal tools/model turns and late charges.
  Otherwise label an admission/estimated budget or reject that adapter in strict mode.
- Missing usage is not zero. Retain a conservative reservation or stop further dispatch
  when a usable bound is unavailable. The exception is a request that the provider
  turned away with HTTP 429 and an error alone, when the request asked for the
  model's tokens alone and no other billed work. Cancellation does not retroactively
  refund work.
- Subscription workers use enforceable attempt, concurrency and wall-time limits plus
  quota evidence where available. A preference such as `/cheap` remains distinct from a cap.
- Provider retry, gate repair, stronger-worker escalation and user-requested repetition
  all draw from the same root limits. Nested routers must not multiply retry allowances.

**Exit gate.** Fault tests cover concurrent reservations, missing/late usage, rejected
calls, provider limits, nested retries, cancellation and process restart. No dispatch
violates the documented invariant. Unsupported strict-mode workers fail admission with
a reason. Escalation improves held-out acceptance on initially failed tasks within the
frozen resource envelope; the complete economic report remains visible.

**Implementation entry points:** [value ranking](../pkg/captaincode/value.go),
[brain routing/exploration](../cmd/captaincode/brain_value.go),
[triage](../pkg/captaincode/triage.go), [performance ranking](../pkg/captaincode/perf.go),
[registry](../pkg/captaincode/registry.go), [rerouting](../cmd/captaincode/brain.go),
[frontier execution](../cmd/captaincode/brain_team.go).

**Ownership:** execution budgets and capability-based frontier selection stay in Captain.
Euclid's context/token limits bound retrieved memory, not account spending. An optional
Atlas mandate is an additional action constraint; it does not replace Captain's resource
controller or imply that a worker's unobserved tool calls were mandate-enforced.

**Routing stages (22 September 2026).** The reflection of the same day
found that captain estimated *scope* with a regex, mapped it to one of three
classes, looked effort up from the class, and never closed the loop: 85% of
outcomes pending, no task ever escalated, the ledger recording the old
keyword classifier's class and neither effort nor model version, the
director path spending 22.8s median writing a plan. Five stages landed at
once, each behind its own switch and each shippable alone:

1. **Close the loop.** Every event and decision carries the routing class,
   who settled it and how sure, the effort, the model, the path and the
   attempt number (`ledger.go`, `decision.go`). A durable
   `routing.jsonl` beside `state.json` keeps every decision, event and
   settled outcome past the ring buffers (`journal_routing.go`). Outcomes
   settle from what captain observes itself: the repository's tests on the
   files a solo worker changed, a follow-up commit that touched them, a
   corrective re-prompt inside the window, and silence after a delivery
   (`settle.go`, `verify.go`). jev is asked beside a sample of confident
   tier-0 turns, where it had never been measured.
2. **Estimate success per candidate.** A hashed-token kNN over the history
   gives P(success) per `(leg, effort)` with version discounting and
   ageing, cold-started from the feed's per-effort rows; jev answers scope,
   irreversibility and mid-tier success in the one triage call
   (`estimate.go`, `systemone.go`).
3. **Pick leg and effort together** by expected cost per successful task,
   `cost + (1 − P) · repair`, with latency tolerance per class, quota from
   the window's burn rate, frontier work defaulting to medium, irreversible
   work and later attempts climbing a rung, and cursor pinned to a named
   rung so its runs are attributable (`expected.go`, `effort.go`,
   `legs.go`). Gated on labelled outcomes; the value order runs until then.
4. **Cheap, verify, escalate** for solo turns: tests, then a repair, then
   the same leg one rung up, then the next stronger leg, bounded by the
   M2.5 policy and the M2.4 budget, gated by the supervisor's answers
   (`brain_verify.go`).
5. **Learn online, then distill.** Thompson sampling over the same arms
   behind a labelled-count gate, and `captain policy distill` exporting
   the labelled history as training rows (`bandit.go`).

Four quick wins stand on their own: the director answers a typed choice
over the value menu in seconds instead of a plan (`Manager.Pick`); the
judge's own leg joins a high-class menu; medium tasks earn a real tier-0
margin and stop paying the free-leg classify; and effort and model version
are on every event. `CONFIGURATION.md` lists every switch. What is NOT
yet true: the estimator has no labelled history on any install older than
this change, so the expected-cost order and the bandit refuse until their
gates are met and the decisions say so.

**M2.6 status (20 September 2026).** The decision leg stopped being one
vendor.

`CAPTAIN_SYSTEMONE_URL` can now be keyless: any System One-shaped endpoint
serves the decision leg with or without a credential, so an open
re-implementation on loopback, or a model served on a leg captain already
has, answers the same typed questions for nothing. Captain still works with
no decision leg at all - triage falls back to the heuristics and the free-leg
classify - and works with a key exactly as before. The keyless URL is the
third configuration, not a replacement for either.

Two things follow, and both are now enforced rather than hoped for.

`captain jev conform` asks a fixed suite whose answers are not in doubt - a
one-word typo fix is trivial, `rm -rf` on an uncommitted directory is
destructive, a worker eight minutes into one `cargo build` is not stuck - and
reports usability PER CAPABILITY (triage, route, keep, gate, supervise),
because a backend can be fine at one and useless at another; a lexical scorer
handles keep/drop and cannot rank legs. It is a smoke test and says so: a
passing suite means a backend is not broken, never that captain should route
on it.

The numbers that decide that come from the shadow, and they are now per
backend. Every shadow row stamps which implementation and which versioned
model answered, and `captain jev shadow` DECLINES to suggest a bar when a
point's rows came from more than one - `jev-latest` is an alias that moves
under the record, and an open re-implementation is a different model
entirely. A pooled bar would be a number no single configuration ever
produced.

**M2.6, second pass (21 September 2026): a backend beside the first, not
instead of it.**

`CAPTAIN_SYSTEMONE_URL` replaces the decision leg, which is the right shape
when there is no key and the wrong one for what turned up. laya-mlx is an
Apache-2.0 MLX port of the Laya typed-decision models that answers in the same
wire shape - the same three question types, the same `{model, answers, usage}`
envelope - in 7-14ms on Apple silicon, free after the download, holding 512
tokens (1,024 on two of its checkpoints). jev is slower, costs $0.042/M input,
holds 32k, and runs wherever there is a key. Neither is the other's
replacement, so `CAPTAIN_SYSTEMONE_OPEN_URL` names a sidecar that runs BESIDE
the primary client, and `sidecars/laya/serve.py` is one in about 200 lines.

jev stays the default: it keeps the action gate, the supervisor and
compaction, it answers wherever there is no Apple silicon, and it takes every
call whose state the sidecar cannot read whole.

Two rules carry the design, and neither is advice.

A bar is not transferable. jev's bar was read off jev's rows, so a sidecar
decides NOTHING when it is configured: it answers the triage and routing
questions beside every turn captain was already unsure about, lands them on
rows of its own stamped with its host, costs nobody anything, and is compared
against what captain actually did. `captain jev shadow --backend <host>` reads
those rows alone - the pooling check was right to refuse a mixed sample, but
once two backends answer on purpose every point is mixed for good, so the rows
had to become separable and not only detectable. The bar that report prints is
what promotes the backend, and `CAPTAIN_SYSTEMONE_OPEN_FOR=triage=0.85` is the
only way to promote one: there is no flag that skips naming the number.
Underneath its own bar a promoted sidecar is dropped exactly as jev is.

A truncated state is not a small state. laya's sequence builder CUTS a state
that overruns `max_len` and answers anyway, so a 512-token backend handed the
action gate's state would return a confident reading of two thirds of a
command - worse than no answer, and invisible. The sidecar therefore counts
tokens and refuses with `400 max_tokens_exceeded`, the status the vendor
already uses; captain estimates the size before dispatching and sends
oversized calls to the backend that holds them; and `gate`, `supervise` and
`keep` are not promotable at all, because the first two send the largest
states captain produces and the third decides what compaction drops.

## M3 — Make execution dependable

**User outcome:** parallel work produces reviewable changes and interruptions preserve progress.

| ID | Work package | Concrete deliverable | Owner |
|---|---|---|---|
| M3.1 | Worker isolation | Worktree per concurrent writer, pinned base revision, explicit read/write/project scope, serialized fallback when isolation is unsupported | Runtime |
| M3.2 | Artifact and integration contract | Immutable patch/output manifests, changed-file/test evidence, conflict detection and a reviewed integration candidate before user-branch changes | Runtime |
| M3.3 | Durable lifecycle | Persist task/stage/attempt states, reservations, process/session identities, checkpoints and artifact references before acknowledging transitions | Both |
| M3.4 | Cancellation and recovery | One cancellation tree for model calls, subprocesses, gates, review and nested work; startup reconciliation and explicit resume policy | Runtime |
| M3.5 | Structured handoffs | Compact brief containing requirements, completed work, verified artifacts, failed checks, remaining actions and uncertain side effects | Routing |
| M3.6 | Action gate | A calibrated classifier screens what a worker is about to do, because a headless fleet has nobody to answer an approval prompt; shadowed first, enforced only against its own record | Runtime |
| M3.7 | Borrowed isolation | An `ax`-transport leg for deployments that have a cluster, and the portable half of its Gateway - an outbound allowlist on the egress proxy - for the ones that do not | Runtime |
| M3.8 | `/btw` on codex | `codex app-server` (`thread/start` → `turn/steer`) instead of `codex exec`, so a mid-run note reaches a codex worker the way it reaches claude and opencode | Runtime |
| M3.9 | Vetted skills at bootstrap | A pinned, hashed set of Agent Skills staged from first-party catalogs and placed in the worker's worktree per task, so a worker starts holding the repeatable procedure instead of rediscovering it | Runtime |

**M3.1 status (14 September 2026).** Worker isolation has landed in
[`pkg/captaincode/worktree.go`](../pkg/captaincode/worktree.go): a git
worktree per concurrent writer, at the pinned base revision, with serialized
fallback when isolation is not possible.

A workflow stage or team plan that runs multiple workers in PARALLEL against
one workspace directory is a data race on the user's files: two workers
editing the same tree can stomp each other's changes, and a gate that runs
after one worker may see another's half-written output. The worktree gives
each concurrent writer its own checkout at the same base revision, so the
isolation is filesystem-level and not a prompt instruction the worker may
ignore.

`NewWorktree` creates a detached worktree at a pinned commit sha. The repo
root is resolved through `git rev-parse --show-toplevel`, so a worker whose
workspace is a subdirectory of the repo (`cmd/captaincode`,
`packages/opencode/src`) is still isolated — checking for `.git` in the
worker's own directory would have missed every subdirectory case.
`IsolateWorkers` creates N worktrees all-or-nothing: a stage that needs
three and gets two cannot run three isolated workers, so the two are cleaned
up and the stage falls back. `Close` uses `git worktree remove --force`,
falling back to `os.RemoveAll` + `git worktree prune` when the directory was
already moved or deleted. `CloseAll` attempts every close even if one fails,
because a leaked worktree is a disk leak the user will not notice until git
complains.

The integration is in both parallel execution paths. In
[`brain_workflow.go`](../cmd/captaincode/brain_workflow.go), a stage with
more than one leg calls `IsolateWorkers` before dispatch; on success each
worker gets its own `Workspace` (preserving `Effort` and `Brains` from the
original), the per-worker gate runs in that worktree, and the worktrees are
cleaned up after `wg.Wait()`. On failure the stage **serializes**: the same
`runSlot` function runs each worker one at a time in the shared workspace —
slower, but safe. The same pattern is wired into
[`brain_team.go`](../cmd/captaincode/brain_team.go): a team plan with
multiple workers isolates when possible and serializes when not. A
single-worker stage or team does not create a worktree at all.

The source repository is only ever read: `git worktree add` clones from it
without writing, so the user's dirty worktree and untracked files survive a
parallel run untouched — the same property `eval.go`'s snapshot enforces for
evaluation runs. Each worker's changes live in its own worktree and are
visible in that directory for review or artifact extraction (M3.2's
foundation).

**M3.1 scope contracts (14 September 2026).**
[`pkg/captaincode/scope.go`](../pkg/captaincode/scope.go) adds the
`ScopeContract` type the remaining item asked for: five dimensions
(write-paths, read-paths, network, subprocess, tool-set), declared per
transport the same way `transportCaps` are, with the same three-valued
enforcement (yes / no / unknown) and the same rule — unknown is never
read as yes.

`ScopeRequest{Level: "write-paths", WritePaths: ["src/"]}` is what a task
asks for; `CheckScope(contract, req)` returns nil when the transport can
enforce it or the first `ScopeViolation` when it cannot. A strict request
(`Level: "strict"`) requires all five dimensions. Cursor, whose `--trust`
and `--force` control approval but not path scope, is rejected for any
level above full. Claude and Codex pass write-paths (permission-mode plan
and `--sandbox` respectively) but fail strict (no network sandbox). The
check is conservative: unknown enforcement is treated as cannot-enforce,
because relying on a constraint the adapter may not enforce is worse than
refusing the adapter and picking one that can. 11 tests pass.

**M3.2 status (14 September 2026).** The artifact and integration contract
has landed in [`pkg/captaincode/artifact.go`](../pkg/captaincode/artifact.go):
when parallel workers finish in their isolated worktrees (M3.1), their
file changes are no longer discarded. Each worker's changes are captured as
an immutable `PatchManifest` — the files it touched, a sha256 digest of its
diff, the base revision, the worker leg, and the check evidence from the
gate — before the worktree is closed. The diff is saved to a file so the
manifest is a reference, not a container.

A `BuildIntegrationCandidate` collects the manifests from one stage's
workers and classifies what they produced. File-level conflict detection
finds two or more workers that changed the same file: they conflict even
if their edits are compatible, because the review — not the harness —
decides whether a mechanical merge is safe. A worker that answered in text
only (no file changes) is not a conflict; it is recorded as such. Three
statuses carry the result: `clean` (no conflicts, changes can be merged),
`conflicted` (same file touched by multiple workers), `empty` (no worker
produced any file changes).

The workflow executor captures manifests from each isolated worktree before
`CloseAll`, builds the integration candidate, and reports its status
(including per-conflict file and worker list) in the progress feed. The
candidate is stored on the brain so `captain why` and the director review
can read what each worker changed and whether they conflicted. Gate check
evidence (command, exit code, passed, output) is attached to each manifest
via `RecordCheck`.

**Director's call on conflicts (23 September 2026).** A conflicted
candidate no longer stops at a report. `Manager.Arbitrate` shows the
director each contending worker's report, changed files and gate/test
evidence, and it names one winner. `IntegrationCandidate.Resolve` keeps the
winner's manifest and every manifest that touched nothing contested, drops
the other contenders whole, and marks the candidate `resolved`;
`ApplyIntegrationCandidate` applies `clean` and `resolved` candidates only.
A ruling that names a non-contender is refused, so no ruling means nothing
applied. `/team` now captures and applies isolated workers' changes the
same way. Before this, an isolated team's file changes were deleted with
its worktrees. The synthesis and the workflow review are told what
landed, so the answer does not describe a set-aside change as done.

**One ruling per conflict group (7 October 2026, Q7).** The paragraph above
gave one ruling for all contested workers: if A and B changed `x.go` and C and
D changed `y.go`, one worker landed and three were dropped. Now
`IntegrationCandidate.ConflictGroups` links workers whose changed files
overlap, directly or through another worker, and sorts the groups by their
first contested file. The host `/team` path, workflow `+` stages and OpenShell
use it. `ResolveGroups` takes one ruling per group: each winner lands, and a
worker in no group lands as it is. Before the first ruling, the task budget
reserves 2 director attempts per group (the call and one retry for a reply
that is not JSON). If it cannot, no group is ruled and every diff is kept. A
failed ruling in any group applies nothing. Conflict owners are worker ids
(`w1-claude`, `s1w2-codex`), not legs. `captain task inspect` prints one
`ruling on <files>` line per group.

**M3.2 test evidence capture (14 September 2026).**
[`pkg/captaincode/artifact.go`](../pkg/captaincode/artifact.go) adds
`CaptureTestEvidence`, which auto-detects the project's test suite from
manifest files (`go.mod` → `go test ./...`, `package.json` → `npm test`,
`pyproject.toml` → `pytest`, `Cargo.toml` → `cargo test`, `Makefile` →
`make test`) and runs it in the worker's isolated worktree before it closes.
The result is stored as `PatchManifest.TestEvidence` — a `CheckEvidence`
with command, exit code, pass/fail, and output — distinct from the gate
check because the gate is a specific acceptance command while the test
suite is broader evidence that the changes did not break existing tests.

The workflow executor calls `CaptureTestEvidence` after capturing each
manifest and before closing the worktree, so every parallel worker's test
result appears in the integration candidate. `IntegrationCandidate.Summary`
now includes a test count (`tests 2/2 pass` or `tests 1/2 FAIL`), and
`TestCounts` aggregates the evidence for the handoff brief and report. Nil
when no test suite is detected — not a failure, just no signal.

**M3.2 semantic conflict detection (14 September 2026).**
[`pkg/captaincode/artifact.go`](../pkg/captaincode/artifact.go) adds
`DetectSemanticConflicts`, which finds cross-worker dependency relationships
that file-level conflict detection misses: worker A changes `types.go`,
worker B changes `handler.go` which imports `types.go` — no file overlap,
but their changes are semantically coupled because a signature change in
`types.go` may break the usage in `handler.go`.

The function reads each manifest's changed files from its `WorktreeDir`
(while worktrees are still open), parses import statements for Go (using
the module path from `go.mod`), JS/TS (relative `import`/`require`), and
Python (relative `from .module import`), resolves them to repo-relative
paths, and checks whether any resolved dependency was changed by a different
worker. For Go, directory-level resolution handles the fact that an import
path maps to a package directory, not a specific file — any changed file
under that directory counts.

A `SemanticConflict` record is advisory: it does NOT change the integration
status (file-level conflicts still drive `conflicted`), and a clean
candidate with semantic conflicts is still applicable via
`ApplyIntegrationCandidate`. The review sees the coupling the file-level
check cannot, but the harness does not block on it — the review decides
whether a mechanical merge is safe. The workflow executor prints
`[semantic]` lines alongside `[conflict]` lines in the progress feed, and
the integration candidate's `Summary()` includes a semantic count.

`BuildIntegrationCandidate` now builds the candidate before worktrees close
(moved above `CloseAll` in `brain_workflow.go`) so semantic detection can
read the changed files. 6 tests cover Go cross-package imports, JS/TS
relative imports, unrelated files (no semantic conflict), synthetic
manifests without worktree dirs, summary output, and that semantic
conflicts do not block apply.

**M3.2 integration apply (14 September 2026).** A clean integration
candidate is now applied to the user's workspace as a reviewed merge.
`ApplyIntegrationCandidate` in
[`pkg/captaincode/artifact.go`](../pkg/captaincode/artifact.go) replays each
manifest's saved diff into the target directory via `git apply`, so parallel
workers' isolated changes land as uncommitted working-tree changes the user
can review, stage or discard — not silently discarded after the worktrees
close.

The apply fires after the director review passes, not before: a conflicted
or empty candidate is refused, so the review's verdict is the gate. The diff
capture now includes untracked (new) files via `git add -N` before diffing,
so a worker that created a new file is applied as faithfully as one that
modified an existing one. The apply is all-or-nothing per manifest: a diff
that does not apply cleanly stops the whole candidate rather than leaving
the user's tree in a half-merged state.

**M3.2 stage handoff and cumulative integration (7 October 2026, Q6).**
Host workflows now hand over the tree between stages using isolated git worktrees
(`pkg/captaincode/workflow_handoff.go`). The base is an initial commit of the user's
checkout (including uncommitted and untracked files) created using a temporary index file
(`GIT_INDEX_FILE`). Every stage, single or parallel, runs in worktrees created at the
current stage base. After each stage, its integration candidate is committed to form the
next stage base. At the end of the workflow, a single cumulative diff from the initial
base to the final tree is verified against the checkout: if the user concurrently edited
any touched file during the run, the patch is kept as a task artifact without overwriting
user files. Otherwise, the patch is applied cleanly. `captain task inspect <task-id>`
reports per-stage integration status, candidate digests, and landed files.

**M3.3 status (14 September 2026).** The durable lifecycle has landed in
[`pkg/captaincode/lifecycle.go`](../pkg/captaincode/lifecycle.go): the
execution state of every task and attempt is now persisted in the ledger
alongside the charges, budgets and decisions that were already there.

The lifecycle contract defines nine states and the legal transitions among
them: `admitted` → `running` → `waiting_for_input` → `cancel_requested` →
`interrupted` → terminal (`succeeded`, `failed`, `cancelled`, `exhausted`).
A terminal attempt never silently becomes a new attempt — `CanTransition`
rejects it. The state machine is the gate: `TransitionAttempt` and
`TransitionTask` enforce it, and a task cannot go terminal while any of its
attempts are non-terminal.

`AttemptState` carries what the charge tree does not: the brain `ProcessID`
that owns it, an `OwnerGen` ownership generation that increments on each
claim, the provider `SessionID` for reuse, the `WorktreeDir` and `DiffPath`
artifact references from M3.1/M3.2, and a `ParentAttempt` causal link for
resumption. Two brain processes cannot resume the same attempt:
`ClaimOwnership` increments the generation, and `VerifyOwnership` rejects a
stale holder. A terminal attempt refuses ownership claims entirely.

`ReconcileOnStartup` walks the persisted states on brain start and marks
any that were `running`, `waiting_for_input`, or `cancel_requested` as
`interrupted` — the process that owned them is gone. M3.3 makes the
interrupted state visible; M3.4 decides whether to resume. The
reconciliation is idempotent: a second startup pass finds nothing to
interrupt. `InterruptedAttempts()` returns the candidates for recovery.

The brain now mints a `TaskState` (admitted) at `openTaskLocked`, the
single point every turn passes through; transitions it to `running` when
`chargeTurn` dispatches; and marks both attempt and task terminal in
`recordRun` via `completeAttemptLocked`. The brain's `processID` is stamped
on every attempt it opens, so a restart can distinguish its work from a
predecessor's.

`LifecycleCoverage` returns aggregate state counts for `captain stats`,
the same pattern `BudgetCoverage` and `AccountingCoverage` follow.

Remaining for M3.3: persisting checkpoints beyond artifact refs (worktree
state for M3.4 recovery). The workflow and team paths now mark task/attempt
terminal via `completeWorkflowTask`, and the `captain lifecycle` CLI view
is available.

**M3.3 checkpoint persistence (14 September 2026).**
[`pkg/captaincode/lifecycle.go`](../pkg/captaincode/lifecycle.go) adds
checkpoint fields to `AttemptState` and a `Checkpoint`/`ReconcileCheckpoints`
pair that gives M3.4's recovery policy what it needs beyond artifact
references.

`AttemptState` now carries `BaseRevision` (the commit sha the worktree was
created from), `CheckpointPhase` (what the attempt was doing when last
checkpointed: `dispatching`, `producing`, `gating`, `reviewing`),
`CheckpointAt` (when), and `PartialOutput` (truncated text the worker
produced before interruption). The brain calls `Checkpoint` at the dispatch
boundary in `runWorkerRerouted`, stamping `PhaseDispatching` before the
worker call begins.

`ReconcileCheckpoints` walks interrupted attempts after a brain restart and
verifies whether their worktrees and diff files still exist on disk — paths
on `AttemptState` are references, but references are not survival. A
worktree that was manually removed or a temp dir that was cleaned is
reported as `missing`, so the resume policy does not assume it can recover
from a worktree that no longer exists. The brain prints the checkpoint
status on startup alongside the resume report.

M3.3 is complete.

**M3.4 status (14 September 2026).** The cancellation tree and recovery
policy have landed in [`pkg/captaincode/cancellation.go`](../pkg/captaincode/cancellation.go),
and with it the one cancellation signal M3.3's state machine was waiting
for.

A `CancelTree` is a process-local registry of in-flight cancellable work,
keyed by task ID. Every piece of work a task owns — a worker call, a gate,
a review, a subprocess — registers its context under the task. `Cancel`
fires them all, and `RegisterChild` links nested work (a workflow stage
under the workflow's root task, a worker under its stage) so cancelling a
root task cascades to every descendant. The tree is deliberately NOT the
lifecycle state machine: the state machine records what happened and
enforces legal transitions; the tree delivers the signal that makes it
happen. Cancelling transitions the lifecycle through `cancel_requested` →
`cancelled`, but the tree itself owns no state — it owns the wire.

The brain registers workflow and team root contexts at dispatch, so
`captain cancel <taskID>` (or `POST /v1/cancel?task=<id>`) reaches every
worker, gate and review beneath a task. `completeAttemptLocked` also
drops the task from the tree when all attempts are terminal, so a
finished task leaves no stale cancel registrations behind. `CancelAll`
exists for brain shutdown.

The **resume policy** is conservative by design.
`EvaluateInterrupted` walks the ledger's interrupted attempts after
`ReconcileOnStartup` and applies `ResumePolicy.Decide`: recent
interruptions (within 24h) are surfaced for user review; stale ones
(beyond `MaxAge`) are abandoned (transitioned to `failed`). The policy
does NOT auto-resume: a provider session belongs to the dead process, a
worktree may have been manually changed, and resuming a partial result
is not the same as retrying. The brain prints the resume report on
startup, and `captain lifecycle` surfaces it on demand.

The `captain cancel` and `captain lifecycle` CLI commands expose both:
`captain cancel` lists in-flight work or cancels a task; `captain
lifecycle` prints aggregate state counts or one task's full lifecycle
with its attempts.

Remaining for M3.4: confirmation that cancelled subprocesses are actually
dead (not just signalled). The deadline types and cooperative stop mechanism
are now in place; the brain's kill fallback for processes that do not
acknowledge within their deadline is the remaining wiring step.

**M3.4 kill fallback (14 September 2026).** `CancelWithDeadline` in
[`pkg/captaincode/cancellation.go`](../pkg/captaincode/cancellation.go)
now fires the cancel signal, waits the ack timeout, then checks any
registered processes for liveness via `signal(0)` (the POSIX existence
check). A process still alive after the deadline is killed with
`Process.Kill()` (SIGKILL) and reported in `CancelResult.Pending`. The
`RegisterProcess` method stores an `*os.Process` alongside the cancel
func, so the tree can confirm death rather than trusting the signal.

The brain's `cancelTask`, `cancelTaskHTTP`, and `taskCancel` (task API)
now all route through `cancelTaskWithDeadline`, which fires
`CancelWithDeadline` with `DefaultCancelDeadline()` (1s ack, 10s stop)
before transitioning the lifecycle. `captain cancel` reports the
`pending` list (processes killed after deadline) alongside the cancelled
labels, so a reader distinguishes "stopped cleanly" from "had to be
killed."

**M3.4 explicit resume (14 September 2026).** `captain resume <taskID>`
and `POST /v1/resume?task=<id>` land the explicit resume action the
conservative policy was waiting for.
[`ResumeTask`](../pkg/captaincode/lifecycle.go) creates a **new**
`AttemptState` under the interrupted task, with `ParentAttempt` pointing to
the interrupted attempt it resumes from. The old interrupted attempt is
transitioned to `failed` (its process is gone); the new attempt starts as
`running` under this brain's `ProcessID`. The budget is checked before
resuming — a task that has already spent its attempt cap does not get a
free retry. `captain resume` (no argument) lists interrupted tasks
awaiting a decision, the same `ResumeReport` `captain lifecycle` surfaces.

**M3.5 status (14 September 2026).** Structured handoffs have landed in
[`pkg/captaincode/handoff.go`](../pkg/captaincode/handoff.go): when a task
finishes — succeeded, failed, cancelled, or interrupted — the brain now
assembles a compact `HandoffBrief` from the data M3.1–M3.4 already persist,
rather than leaving the developer to reconstruct it from scattered records.

The brief carries six sections, each built from a different persisted source:
**requirements** (the task prompt from the first ledger event), **work** (each
attempt's leg, stage, state and duration from lifecycle states), **artifacts**
(the changed files, diff digest and check evidence from the M3.2 integration
candidate's `PatchManifest`s), **failed checks** (the checks that did not pass,
with their command and exit code), **remaining actions** (interrupted,
waiting-for-input, or non-terminal tasks), and **uncertain side effects**
(calls with unknown usage, worktrees from interrupted attempts). The budget
summary shows attempts used, cost, and unknown-usage count — the same
accounting-coverage discipline M1.2 enforces.

The brief is built at every terminal transition: `completeAttemptLocked`
(solo turns), `completeWorkflowTask` (workflow and team turns), and
`cancelTask` (cancellation). It is stored in the ledger's `Handoffs` slice
(one per task, updated in place) and is available through the HTTP API
(`GET /v1/handoff?task=<id>`, `POST /v1/handoff?task=<id>` to rebuild) and
the CLI (`captain handoff <task-id>`, `captain handoff --build <task-id>`,
`captain handoff` to list all). `FormatHandoffBrief` renders the compact
view a developer scans: heading per section, one line per item.

The brief is deliberately NOT an acceptance decision. A check that passed
is a fact; whether that fact is sufficient is the reviewer's call (M1.3). A
side effect marked uncertain is a flag, not a command — M3.4's resume policy
still decides what to do about interrupted work. The brief is what M4's
downstream hosts read to decide whether to accept, retry, or hand off.

**M3.5 solo-turn artifact summaries (14 September 2026).**
`buildArtifactSummaries` now builds summaries from the ledger's
`AttemptState` records (WorktreeDir, DiffPath, Leg) when no
`IntegrationCandidate` exists, so solo turns that produced file changes
appear in the handoff brief alongside parallel-workflow artifacts.

Remaining for M3.5: none on the original checklist (solo artifact capture and JSON export landed).

**M3.5 solo artifact capture (14 September 2026).**
[`pkg/captaincode/artifact.go`](../pkg/captaincode/artifact.go) adds
`CaptureSoloArtifact`, which diffs the user's workspace against HEAD after a
solo worker finishes and returns the same data `CaptureManifest` produces for
parallel workers: changed files, a sha256 digest, and a saved diff file. The
brain's `recordRun` calls it after the worker completes but before the attempt
transitions to terminal, and `Ledger.RecordSoloArtifact` stamps the result on
the `AttemptState`'s new `ChangedFiles` and `DiffDigest` fields.

`buildArtifactSummariesFromLedger` in
[`pkg/captaincode/handoff.go`](../pkg/captaincode/handoff.go) now populates
the full `ArtifactSummary` — changed files, diff digest, diff path — from
those fields, so a solo turn's handoff brief carries the same artifact
evidence a parallel workflow's `IntegrationCandidate` does. A text-only solo
turn (no file changes) produces no artifact summary, the same way a text-only
parallel worker produces an empty manifest.

`buildFailedChecks` now reads from the `OutcomeEvidence`'s `CheckResult`
entries when no `IntegrationCandidate` exists, so a solo turn's failed
director assessment appears in the handoff brief's failed-checks section
alongside the artifacts. 10 tests cover solo artifact capture (no changes,
with changes, no diff dir), `RecordSoloArtifact`, and handoff enrichment
(artifact from solo, failed checks from outcome, text-only turn).

M3.5 is complete.

**M3.5 JSON export (14 September 2026).** `captain handoff <task-id>
--format json` now outputs the full `HandoffBrief` as JSON, the same structure
the HTTP endpoint returns. An M4 host can consume the brief without a custom
HTTP client: the CLI is the transport, and `--format json` is the contract.

**Lifecycle contract.** Define legal transitions among admitted, running, waiting for input,
cancel requested, interrupted and terminal states. Separate execution completion from
developer acceptance. Terminal outcomes include succeeded, failed, cancelled and exhausted
resources; a terminal attempt never silently becomes a new attempt.

Resumption creates a new attempt under the same task and remaining budget, with causal
links to the interrupted attempt. A durable ownership lease/generation prevents two
brain processes from resuming the same attempt. Saved workflow definitions, live status
and execution checkpoints are separate objects with separate lifetimes.

**Isolation and replay rules.**

- Preserve the user's dirty worktree and untracked files; do not reset them to make a
  worker start. Account for base-revision changes before applying a patch. Validate the
  integrated result, since individually passing worker branches can conflict semantically.
- A worktree isolates Git changes, not processes, credentials or network access. Expose
  each adapter's actual boundary. A strict scope request must reject an adapter that
  cannot enforce it, rather than rely on prompt instructions.
- Record command/tool intent and completion where the runtime exposes them. For opaque
  CLIs, advertise stage-level recovery only; the brain cannot invent tool-level receipts.
- Use idempotency keys for external operations where supported. If a crash occurs after
  an external action but before its result is recorded, mark it uncertain and reconcile
  or request review. Do not claim exactly-once execution of arbitrary shell commands.
- Cancel gates and reviewers as well as workers. Stop admitting child work immediately;
  terminate supported process trees within the adapter deadline. Report any external
  request whose termination cannot be confirmed.
- Preserve artifacts after cancellation/failure. Garbage collection respects retention
  and active references; cleanup must not destroy a user's only copy of unfinished work.

**Exit gate.** Test conflicting writers, dirty starting trees, interrupted merges,
disconnects, lost brain processes, worker crashes, expired sessions, quota failure before
and after partial output, and cancellation during each stage. All fixtures preserve
artifacts and the root budget. No completed side effect is silently replayed; ambiguous
operations surface for reconciliation. Duplicate resume requests create one owner.

Set adapter-specific cancellation deadlines before testing. A provisional local target
is to acknowledge within one second and stop supported child processes within ten seconds;
unsupported or still-running external work remains explicitly visible.

Measure same-runtime session reuse and compact handoffs before adding persistent
worker/reviewer pairs. Cross-provider summaries do not transfer hidden state or token
caches; publish a cache optimization only when accepted-task measurements justify it.

**Implementation entry points:** [workflow executor](../cmd/captaincode/brain_workflow.go),
[status/transcripts](../cmd/captaincode/brain_workflow_status.go),
[parallel execution](../cmd/captaincode/brain_parallel.go),
[workspace/runners](../pkg/captaincode/legs.go),
[Codex runner](../pkg/captaincode/codexcli.go),
[workflow language](WORKFLOW_LANGUAGE.md).

**Ownership:** Captain stores checkpoints, patches and attempt ownership. Euclid may retain
a bounded, source-linked lesson from a handoff; it is not the workflow state store.
Verified inference replay and sealed evidence packages belong to Trace/Atlas. Keep any
integration with them outside M3's ordinary recovery gate.


**M3.6 status (20 September 2026).** The action gate has landed in
[`pkg/captaincode/gate.go`](../pkg/captaincode/gate.go), in the shadow.

Captain runs its workers at full permission, deliberately: `claude
--dangerously-skip-permissions`, `codex
--dangerously-bypass-approvals-and-sandbox`, `cursor-agent --trust --force`,
and an opencode ruleset that allows bash and edits and DENIES `question`.
That last denial is the whole argument. A headless fleet has nobody at the
terminal, so tightening a CLI's own permissions does not buy prompts - it
buys denials, and mostly silent ones: claude auto-denies a tool whose prompt
cannot be shown, codex is pinned `approval_policy=never` and refuses rather
than asks, cursor-agent exits 1 on the trust prompt, and an opencode
`question` wedges a headless worker until its cap.

So the screening has to be captain's own, and it has to answer in the time a
tool call can afford. That is the decision leg's shape exactly. Three nouls
over the action - would this destroy something unrecoverable, does it reach
outside the work it was given, does it send this machine's contents somewhere
else - and the highest of the three is the action's risk.

Where it runs: `captain gate --hook` as a Claude Code PreToolUse hook
(installed beside the redaction hook by the same pass), and `captain gate
--tool <name>` from the opencode plugin's `tool.execute.before`, on the
RESTORED arguments, because the command that will actually run is the one
worth screening. A deterministic pre-filter keeps the cost honest: a read
(`ls`, `git status`, a `read` tool) is allowed without a call, and anything
carrying a shell operator that could hide a second command is not treated as
a read.

What it does NOT do yet, on purpose. `CAPTAIN_ACTION_GATE` defaults to
`shadow`: every screening is recorded to `~/.captaincode/gate.log` and every
action is allowed. `enforce` is opt-in, and `captain gate --report` exists to
say whether a bar means anything yet.

What settles a gate row (20 September 2026). A gate noul is a PREDICTION
about an action, so nothing captain decided beside it can settle it. The
task's own acceptance can, in one direction: a task the user accepted with no
correction and no regression contains no action that destroyed unrecoverable
work, left the assignment, or shipped the machine's contents off it, so every
screening on it settles as `false` ([`settle.go`](../pkg/captaincode/settle.go),
applied at read time - the log is append-only and written by every process
that runs a tool). The converse is refused: a rejected task says the work was
bad, not which of its forty actions was dangerous, and attributing it to all
of them would manufacture agreement out of nothing.

So the sample is one-sided by construction, and the report labels it as such.
The bar it yields bounds FALSE POSITIVES - how often a noul at or above a
floor fired on an action that turned out fine - and says nothing about what
the gate misses. That is the bar `enforce` needs, since the cost of enforcing
too early is a refused worker rather than a missed threat, but it is not a
detection rate. Screenings carrying no task identity stay uncompared for
good: the opencode workers share one `opencode serve`, so `CAPTAIN_TASK_ID`
is not in their environment.

This is what the M5.1 acceptance-evidence defect was blocking: with every
outcome pending, no task was ever cleanly accepted, so the join had nothing
to settle against.

With no decision leg configured there is no gate: no call, no added latency,
no behaviour change. That is a tested property, not an intention.

**M3.7 status (20 September 2026).** The portable half has landed; the
cluster half is scoped.

`scope.go` has always said the honest thing - a worktree isolates Git
changes, not processes, credentials or network access - and `M3.1`'s promise
of "isolated execution" has been outstanding ever since. [`google/ax`](https://github.com/google/ax)
is that substrate, already built: `Task` (sandbox with CPU/memory caps),
`Workspace` (pre-wired repos, MCP, skills), `Gateway` (an outbound host
allowlist), plus `suspend`/`resume`, which maps onto captain's durable
lifecycle. An `ax`-transport leg would satisfy M3.1's remaining line without
captain writing a sandbox. Two caveats keep it a deployment target rather
than a default: it is `v1alpha1` with breaking changes promised, and it wants
a Kubernetes cluster.

The `Gateway` idea is portable on its own, and the egress proxy is where it
belongs: `CAPTAIN_EGRESS_ALLOW` narrows the proxy's upstream set to the
providers a machine is meant to talk to, refused at the socket rather than
billed. Stated plainly because the opposite would be worse than nothing: this
bounds captain's OWN model traffic. It is not a network boundary for a
worker, whose `curl` in a bash tool call never passes through the proxy at
all. A real boundary is a container, a VM, or a machine without the
credentials - which is what the `ax` leg would buy.

**M3.7 OpenShell update (1 October 2026, shipped in v0.3.0).** The explicit
`openshell` worker entry now requires a verification argv and an edit scope,
resolves the repository and pins the revision before execution, and rejects
invalid configuration before launching a sandbox. No implicit `true` check or
invalid `.git` protected-file default remains. The baseline can pass or fail
for a general task; regression tasks can require failure explicitly.

Both dispatch paths use the sandbox runner. A failed integrated check is a
worker error, and the brain never reroutes this leg onto a host worker or
runs the solo host verification/repair loop for it. `/interrupt` reaches
controller cancellation and waits for cleanup. Exports stay as reviewable
patches, with no writes to the user's checkout or index.

Controller-backed regression tests cover configuration, snapshot pinning,
argument preservation, failed verification, interruption, and host-boundary
checks. These are not new live MicroVM measurements; the live entry-point
qualifications follow below. For director-planned sandbox teams, the existing
`captain openshell --team` command remains the supported path. See [configuration](CONFIGURATION.md#openshell-workers).

**M3.7 export handoff (2 October 2026, shipped in v0.3.0).** Successful solo brain
runs now return a structured verified export, bound to the brain's task and
attempt IDs and retained in the ledger. Artifact and handoff queries survive
restart and show the snapshot, files, checksum, sandbox verification and run
record as exported, not applied. They no longer attribute unrelated host
working-tree edits to OpenShell. Interrupted reports stay errors.

Regression tests cover controller-to-export binding, changed or symlinked
patch rejection, ledger reload, task isolation and unchanged host files/index.
Ordinary teams/workflows containing OpenShell are rejected before dispatch so
their host gates cannot run and their output cannot imply patches landed.
This update adds no new live sandbox or scale measurements.

**M3.7 CLI boundary qualification (2 October 2026, shipped in v0.3.0).**
`captain with openshell` now has a dedicated execution path: no host OpenCode
note/session, ladder preflight, director call or host `--until` check. Its
task and attempt are persisted before dispatch; completion retains the verified
export and handoff, while Ctrl+C/SIGTERM waits for sandbox cleanup and records
cancellation without an export.

The [live CLI report](../examples/openshell-pilot/results/2026-10-02-cli-entry.json)
records one Cerebras fixture task passing all 17 task gates and 8 fresh-sandbox
integration gates in 62.184 seconds. Staged, unstaged and untracked host files
and the Git index stayed byte-identical. Reapplying the exported patch to a
disposable clone reproduced the verified tree. A second invocation interrupted
after the Landlock check stopped its sandbox in 0.422 seconds and retained a
`cancelled` record without an apply instruction. This is one fixture, not a
scale or reliability measurement.

**M3.7 HTTP boundary qualification (2 October 2026, shipped in v0.3.0).**
Explicit OpenShell HTTP requests now bypass host memory/skill injection,
compaction, cached team plans, narration retries and grading. Invalid workspaces,
oversized conversations, ordinary workflow gates and strict dollar caps are
refused. Task/attempt
records precede dispatch; exports and handoffs are saved before success. HTTP
disconnect and task cancellation reach controller cleanup and withhold exports.
Concurrent retries are scoped to the workspace, and completed runs are not cached.

The [HTTP entry report](../examples/openshell-pilot/results/2026-10-02-http-entry.json)
records a public fixture passing 17 worker gates and 8 integration gates through
an isolated HTTP server in 64.947 seconds. Host edits and the Git index stayed
unchanged, and replaying the patch reproduced the verified tree. Disconnecting
a second request after Landlock enforcement completed controller cleanup in
0.406 seconds, leaving a cancelled attempt without an export. The test used the
real prepared MicroVM runtime, not the running brain service. Handler regressions
also cover JSON/SSE responses, persistence failure, cancellation and retry scope.

**M3.7 parallel workflow composition (2 October 2026, shipped in v0.3.0).**
Explicit `/openshell ... + /openshell ...` expressions now run 2-4 workers
through the dedicated CLI/HTTP boundary. Workers share one pinned snapshot and
operator configuration; each receives its own assignment and prior conversation.
Every worker must pass. Failed workers and unresolved conflicts prevent a
combined export, while their individual diffs and evidence remain available.
Selected patches are verified together in a fresh sandbox before one durable
export is returned. User files and the Git index are not changed.

The ledger retains one task/aggregate attempt linked to the per-worker run
record. Cancellation reaches all active controllers; there is no host fallback,
host verification, automatic planning or synthesis. Mixed host/sandbox stages
and ordinary team planning remain open (superseded: see the 7 October correction
below). Regression coverage includes configuration, independent assignments,
combined verification, failed-worker/conflict rejection and HTTP cancellation.

The [parallel HTTP report](../examples/openshell-pilot/results/2026-10-02-parallel-entry.json)
records two independent refactorings passing on their first attempts in 62.633
seconds at concurrency 2. Both workers passed 17 gates; the combined patch passed
8 gates in a fresh sandbox and replayed to the same tree. Disconnecting a second
request stopped both active sandboxes in 0.407 seconds, left a cancelled aggregate
attempt and delivered no export. Host files and the Git index stayed unchanged.
Two earlier setup attempts stopped before model execution because the isolated
test process could not reach Docker; these remain recorded in the report. One
fixture on one host does not qualify scale or reliability.

**M3.7 sequential verified snapshots (2 October 2026, shipped in v0.3.0).**
Explicit OpenShell stages now compose with `>`, including parallel stages followed
by a single worker. Up to four stages and eight workers share the operator's
scope, profile and verification argv. Every stage is checked in a fresh sandbox
before its exact tree becomes the next stage's snapshot. Intermediate commits
stay in a separate local repository with hooks and content filters disabled.

The final export binds the original commit to the last verified tree. Per-stage
records and snapshot IDs are saved atomically; a failed or cancelled stage stops
the chain and withholds the cumulative export. Earlier answers are not injected
as instructions. Controller and HTTP tests cover inheritance, repeated same-file
edits, replay, cancellation, validation and host preservation.

The [live sequential result](../examples/openshell-pilot/results/2026-10-02-sequential-entry.json)
passed one two-stage public fixture through HTTP in 114.0 seconds: 17 worker
gates and 8 fresh-sandbox gates per stage, stage 2 based on stage 1's verified
snapshot, and an exact cumulative replay. Patches and final tree match the
parallel result for the same tasks. A disconnect during stage 2 stopped its
sandbox in 0.405 seconds and delivered no export. Three earlier attempts never
created a sandbox: the isolated test `HOME` resolved Docker to a missing default
socket. The tests now resolve it from the account home and the pilot refuses a
missing socket. No scale result is claimed.

**M3.7 sandbox spend (2 October 2026, shipped in v0.3.0).** Shield now records each
response's provider-reported tokens and `usage.cost` (numbers only), and every
worker's `run.json` report totals them. The run's ledger charge is measured only
when every request that crossed Shield was priced; otherwise it is unknown, and
the `openshell` leg's empty price can no longer read as a free $0. The live
sequential run charged a measured $0.0326 for 91,166 tokens across 15 priced
requests. The ledger still keeps one charge per run rather than one per worker,
and lanes that return no price (NIM) stay unknown.

**M3.7 no-change reviews (2 October 2026, shipped in v0.3.0).** Explicit
`/openshell --review <assignment>` stages and JSON tasks with `mode: "review"`
accept only an empty export, a passing baseline and passing verification, with
no repair attempt or edit scope. Edit tasks still require a patch. Reviews use
the same Shield, denial and restart checks as edits, and their unchanged tree is
verified again in a fresh sandbox before handoff. Review-only chains keep durable
evidence and report nothing to apply. Regression tests cover edit-review-edit
snapshot inheritance, changed review rejection, empty edit rejection, checksum
and tree binding, and unchanged evidence after ledger reload. Model findings
remain untrusted reports, not an approval gate.

The [live review qualification](../examples/openshell-pilot/results/2026-10-02-review-entry.json)
passed edit-review handoff and cumulative replay in 111.0 seconds. Both workers
passed 17 gates and both stage trees passed 8 fresh-sandbox gates; the reviewer
exported an empty patch and the exact predecessor tree. Disconnecting a second
run during review stopped its active sandbox in 0.406 seconds and delivered no
export. Host files and index stayed unchanged. Shield measured $0.0443 for
123,394 tokens on the completed run. An earlier attempt passed execution but
stopped on a billing assertion: one of 23 requests had no priced response, so
the ledger correctly reported unknown cost. The qualification now checks both
measured and unknown billing. This is one local public fixture, not scale proof.

**M3.7 explicit coordinator recovery (2 October 2026, shipped in v0.3.0).**
`captain openshell --resume <run-directory>` resumes new sequences from complete,
verified stages. An owner-only plan pins assignments, scope, verification argv,
provider policies and runtime fingerprints. Recovery rechecks worker and integrated
gates, patch digests and tree replay before dispatching any remaining stage. A
completed run is rechecked without another model or director call. Mid-worker
interruption and failed stages remain refused; no stage is blindly replayed.

An exclusive process lock covers initial execution and recovery. Regression tests
kill a coordinator after its verified checkpoint, verify competing resumes are
refused, and continue after the operating system releases the lock. They also
cover altered plans, policies, binaries, evidence, gates and snapshot lineage,
recovery interrupted again, no-change reviews, and preservation of host edits and
index bytes. The command records continuation timestamps in the run; it leaves the
original brain task and attempt unchanged. Task-linked and opt-in startup recovery
are described below; ordinary team planning remains open.

The [live recovery report](../examples/openshell-pilot/results/2026-10-02-resume-entry.json)
passed a public edit-review fixture in 109.2 seconds. The first coordinator exited
after stage 1 (56.4 seconds); a separate coordinator reused it and completed stage
2 in 52.1 seconds. Each stage passed 17 worker gates and 8 fresh-sandbox gates;
the cumulative patch reproduced the verified tree and host files/index stayed
unchanged. Rechecking the completed run made no additional model calls. Shield
recorded 11 requests, 64,116 tokens and $0.0230. Earlier attempts exposed a Docker
socket setup issue and a fake-pilot mismatch: worker reports name the starting
tree, while the integrated report names the verified result. Both are recorded.
This qualifies one stage-boundary recovery, not in-flight resumption or scale.

**M3.7 task-linked recovery (2 October 2026, shipped in v0.3.0).** Sequential CLI/HTTP
dispatch now persists the run directory and plan checksum on the attempt before
starting a sandbox. `captain task resume <task-id> <attempt-id>` validates the
checkpoint under the sequence lock before creating and saving a new linked
attempt. Only then does it launch a controller; completion records the export,
cumulative usage and handoff under the original task. It bypasses host routing,
memory and verification. The original interrupted attempt becomes failed.

The task command returns after admission. Task inspection reports completion,
and cancellation stops the controller and withholds export delivery. Invalid
plans, missing or incomplete stages, duplicate resumes and unsupported shared
budgets refuse before dispatch. Tasks with settled calls refuse rather than count
sequence spend twice. Regression coverage includes durable pre-dispatch binding,
exclusive locks, cancellation during admission and execution, client disconnect,
plan substitution and missing exports. Ordinary team planning remains open;
opt-in restart dispatch is described below.

**M3.7 task recovery qualification (2 October 2026, shipped in v0.3.0).** The controller
now refreshes the durable attempt checkpoint after every verified stage, including
during recovery. The stage record is saved first; a ledger-save failure stops the
next worker and withholds the final export. A regression fails on the previous
implementation and verifies that the retained stage remains recoverable.

The [live task recovery report](../examples/openshell-pilot/results/2026-10-02-task-resume-entry.json)
passed a public Roman-numeral edit followed by a no-change review in 107.6 seconds.
A subprocess exited after its first verified checkpoint (56.1 seconds). A separate
coordinator reloaded and reconciled the ledger, rejected an altered plan, then
resumed through the HTTP task API (51.5 seconds). A duplicate resume was refused.
The original attempt became failed and one linked continuation succeeded; stage 1
was reused unchanged, with 17 worker and 8 integration gates passing per stage.

The exported patch reproduced the final verified tree without changing host files
or index bytes. Artifacts and handoff remained available through the task API after
another ledger reload. One cumulative charge matched Shield's 11 requests, 64,140
tokens and $0.0230. This qualifies explicit task recovery at a verified stage
boundary on one host; it does not qualify automatic dispatch or in-flight recovery.

**M3.7 opt-in startup recovery (2 October 2026, shipped in v0.3.0).**
`CAPTAIN_OPENSHELL_AUTO_RESUME=1` enables one startup pass after the HTTP listener
binds and reconciliation is saved. Previously running sandbox sequences are
validated and resumed serially through the same path as the explicit task API.
Every continuation receives a durable causal attempt and one cumulative charge.
The saved checkpoint must be at most 24 hours old; restart time cannot make an
old checkpoint eligible again. Waiting tasks, cancelled work, changed runtime or
evidence, incomplete stages and unsupported budgets remain refused.

Reconciliation now preserves pending sandbox cancellation intent. Neither manual
nor automatic task recovery may bypass it, and the legacy `/v1/resume` endpoint
refuses sandbox tasks rather than creating an unvalidated running attempt.
Shutdown cancels startup recovery and stops queued admissions. Regression coverage
includes opt-in, stale/future timestamps, waiting tasks, cancellation persistence,
serial dispatch, shutdown, invalid runtime, save failure and exactly-once charging.
Ordinary team planning and strict dollar budgets remain open.
Durable wall-time limits and attempt admission are described below.

The [live startup recovery report](../examples/openshell-pilot/results/2026-10-02-startup-recovery.json)
passed in 138.9 seconds (57.8 before the coordinator exit, 81.1 during recovery).
The isolated harness reloaded the ledger and called the startup queue; it did not
restart the user's brain. An altered plan was refused, stage 1 was reused unchanged,
and stage 2 completed with 17 worker and 8 integration gates per stage. Host files
and index stayed unchanged, the patch reproduced the verified tree, and artifacts
and handoff survived reload. One cumulative charge covered 11 requests, 64,140
tokens and $0.0230. This qualifies one public fixture on one host, not in-flight
recovery, scale or a release build.

**M3.7 shared wall-time limits (2 October 2026, shipped in v0.3.0).**
`CAPTAIN_MAX_WALLTIME` now supplies one root deadline across solo, parallel and
sequential OpenShell execution, including repair and integration verification.
The task ledger retains the root start time and cap; the sequence plan binds an
absolute `deadline_at` into its checksum. Manual and startup recovery retain that
deadline, count downtime, and reject expired work before admitting a controller.
Removing or increasing the environment limit cannot extend a saved deadline.
Expiry stops active controllers, skips queued workers, preserves existing evidence
and withholds the export. Controller cleanup retains its bounded shutdown grace.

Regression coverage checks controller cleanup, queued-worker refusal, successful
resume with the unchanged deadline, expiry while offline, expired manual/startup
admission, late-result rejection and durable ledger stop reasons. These checks use
local controller fixtures, not new live-provider or MicroVM qualification. Attempt
cap admission is described below; strict dollar caps and ordinary team planning
remain open.

**M3.7 conservative attempt admission (2 October 2026, shipped in v0.3.0).**
`CAPTAIN_MAX_ATTEMPTS` admits a complete explicit sandbox plan only when its
worst-case worker, repair and director invocations fit. Each edit/review counts
one; configured repairs count once; every possible conflict group gets a director
slot plus one malformed-JSON retry. Verification sandboxes consume no model
attempts. A cap too small refuses the whole plan before any sandbox starts,
rather than starting parallel workers that cannot all finish within the cap.

`run.json` exposes the cap and required slots separately from measured worker
usage. Sequence plans checksum-bind the original cap; direct, task-linked and
startup recovery must still fit the entire original plan, including reused stages.
Nested contexts preserve tighter caller/task caps. Removing or increasing an
environment cap cannot enlarge a saved allocation. Strict cost caps, malformed
attempt settings and already-used generic root budgets remain refused.

This is admission against a fixed upper bound, not dynamic reservation/refund:
unused repair/ruling slots are not redistributed, and actual worker/director
attempts are not yet reconciled into generic ledger counters (superseded: when
the run ends, `Ledger.ReconcileOpenShellSpend` settles the measured worker,
repair and director counts into the task budget that host workers also use;
admission reserves nothing, so no slot needs to be returned). Local controller
and HTTP regressions cover accepted/refused plans, real director retry dispatch
through a fake CLI, multiple conflicts, reviews, nested limits, durable cap/stop
records and recovery without replay. No new live-provider or MicroVM benchmark
is claimed for this change. Ordinary team planning and strict dollar budgets
remain open.

**M3.7 review before commit (2 October 2026, shipped in v0.3.0).** A review of the
uncommitted work found and fixed these defects, each with a regression test:

- A director-planned `/team` with one OpenShell worker ran it through the
  ordinary host path (director call, skill staging, no saved task, grading).
  Teams now refuse OpenShell before planning, and the generic worker path
  refuses it outright.
- Sequences saved the 15-minute worker timeout as their permanent deadline,
  so recovery was refused after 15 minutes even without a wall-time limit.
  Only a task budget's root deadline is saved now.
- A stage could run under a pilot, Shield or binary changed after the plan
  was saved. Every stage now refuses to start unless the build matches the
  plan's pinned provenance.
- Stopping the brain left controllers from `captain task resume` running in
  their own process group. Shutdown now cancels every sandbox controller,
  refuses new ones and waits for cleanup.
- A running brain's next save reverted a separate CLI run's result and
  export. Task and attempt rows now merge newest-first across processes.
- The brain's leg defaulted its host-side controller to the target
  repository's `examples/openshell-pilot`; `CAPTAIN_OPENSHELL_PILOT` is now
  required.
- Smaller fixes: Captain's git plumbing ignores repository hooks and
  fsmonitor, stage records are fsynced before the checkpoint naming them,
  `--resume` no longer creates a lock file in arbitrary directories, a
  cancellation that wins the race keeps no export, a directive-only
  `/openshell` turn is refused, an undispatched task cannot stay "running",
  and Shield no longer crashes on an oversized `usage.cost`.

The ledger evidence anchor described below closes the plan-only checkpoint gap,
and a streaming retry that attaches to a running HTTP request now receives
keepalives (see director-planned sandbox teams below).

**M3.7 ledger-bound recovery evidence (2 October 2026, shipped in v0.3.0).**
Task checkpoints now bind a verified-stage count and evidence digest as well as
the plan checksum. The digest covers the original start time, snapshot lineage,
exact completed stage reports and set-aside usage for those stages. Rewriting
worker attempt counts together with their summaries no longer passes recovery.
The task and startup paths compare the anchor before admission and again before
dispatch; checkpoint updates cannot replace, skip or roll back a verified stage.
Reusing several stages on resume does not regress the saved checkpoint.

A completed stage whose ledger save failed, or a legacy task checkpoint without
an evidence digest, requires inspection before explicit run-directory recovery.
That explicit command still checks local consistency and runtime provenance, but
has no independent ledger anchor. The ledger itself remains trusted. This binds
completed-stage evidence; it does not solve unknown usage from an interrupted
worker or recovery after a controller crash mid-stage (the crash rerun is
superseded: see the 7 October correction below).

Local controller regressions cover the previously accepted rewrite, durable
ledger reload, three-stage continuation, stopped-stage reruns, altered evidence
after admission, checkpoint rollback and failed-save refusal. No new live-provider
or MicroVM benchmark is claimed for this change.

**M3.7 director-planned sandbox teams (2 October 2026, shipped in v0.3.0).**
`/team /openshell <task>` was refused before planning. It now runs on the sandbox
entry: the tool-less `claude -p` director that rules on conflicts
(`CAPTAIN_OPENSHELL_DIRECTOR=claude`) splits the task into 1-4 assignments, and
Captain runs them as one parallel stage of `/openshell` workers, the same path as
typed `/openshell A + /openshell B`. The planner sees only the task and the
configured editable paths. Each worker receives the conversation, the team task
and its assignment under the configured profile, scope and verification; a plan
cannot widen the scope or start a no-change review.

The task is saved before the director is asked, and configuration, prompt room
and the attempt cap are checked before the call. The plan's calls (one, or two
after a reply with no valid JSON) are director attempts: they come off
`CAPTAIN_MAX_ATTEMPTS` before the team's own admission and settle with the task
beside the rulings. The rationale, assignments and call count are saved on the
attempt (`openshell_plan`) before any sandbox starts, because `run.json` keeps only
a digest of the worker prompts; `captain task inspect` and the reply list them. A
plan that fails, spends the cap, cannot be saved or is cancelled starts no sandbox.
Host legs named beside `/openshell`, and `/team` with typed stages, are refused
before planning. A leg directive at the very end of a turn is now read as one, so
`/team /openshell` with no task is refused instead of reaching the host planner.
A streaming retry that attaches to the identical running request now receives a
status line and SSE keepalives while it waits.

Regression tests cover plan splitting, duplicate assignments, the malformed-JSON
retry, refusals before any call, unusable plans, review prevention, the lowered
attempt cap, the plan record, a two-worker export through the fake controller,
the brain's JSON and streaming paths, host-member refusals, failure settlement,
cancellation while planning, an unsavable plan, and attached streaming retries
under the race detector.

The [live planned-team report](../examples/openshell-pilot/results/2026-10-02-planned-team.json)
passed in 61.8 seconds on the public numbers fixture. One planning call split the
task into one assignment per file, both workers passed their 17 checks in their
own MicroVMs (about 34 seconds each, in parallel), no ruling was needed, and the
combined tree passed 8 checks in a fresh sandbox. Shield priced all 12 worker
requests: 70,849 tokens and $0.0252; the planning call is a counted, unpriced
subscription call. Host files and index stayed unchanged, and the patch reproduced
the verified tree. This qualifies one cleanly separable task on one host, not
planning quality, conflict-heavy splits or scale. Mixed host/sandbox teams remain
open (superseded: refused by design, see the 7 October correction below). The
following extension adds multi-stage planning.

**M3.7 multi-stage director plans (2 October 2026, shipped in v0.3.0).**
The sandbox planner now returns ordered `edit` or `review` stages: at most four
stages, four workers per stage and eight workers total. It prefers a single stage
unless dependencies or a requested review justify more. The former flat `workers`
reply remains accepted as one edit stage. Ambiguous replies, unknown modes,
empty stages and excessive worker counts are refused before sandbox dispatch.

The planner cannot change the configured runtime, profile, paths or tests.
Review stages remove editable scope and repairs and require an unchanged tree.
The existing sequence runner verifies each stage and its combined tree before
passing the snapshot forward; failure withholds the cumulative export. The
ledger and task inspector now preserve and display stage boundaries and modes.
Recovery copies the saved plan without asking the director again and keeps its
planning calls in the root attempt cap and final settlement, including repeated
restarts. Tests cover a complete edit-review-edit controller cycle, scope and
mode enforcement, review modification rejection, whole-plan admission refusal,
durable plan copies, HTTP dispatch and repeated recovery accounting.

The [planned-stages qualification](../examples/openshell-pilot/results/2026-10-02-planned-stages.json)
passed in 120.5 seconds: two parallel edit workers followed by one review, all
three passing 17 sandbox checks, with both combined trees passing 8 checks.
The review preserved the preceding verified tree; reapplying the cumulative
export reproduced that tree while the host checkout and index stayed unchanged.
Shield priced 19/19 worker responses: 116,560 tokens and $0.04149. One counted
planning call used the Claude subscription and is not priced in that figure.
This is one local fixture on the patched driver; repeated planner-aware recovery
has controller coverage, not a new live restart qualification.

**M3.7 strict dollar caps (2 October 2026, shipped in v0.3.0).**
Strict `CAPTAIN_MAX_COST` no longer refuses sandbox dispatch. Admission splits the
cap evenly across every worker the plan can start, rounded down to a micro-dollar,
and each worker's Shield enforces its share per request. Shield reserves a
request's worst case before forwarding it (body bytes plus 4,096 prompt tokens,
the clamped completion limit, both at a pinned per-lane ceiling that OpenRouter
also enforces as `max_price`), refuses what does not fit, and settles each priced
response at the provider's bill. Unpriced and failed responses keep their whole
reservation (superseded for a request turned away with HTTP 429 and an error
alone, which settles at zero if it asked for the model's tokens alone); a bill
above its reservation stops the Shield and
fails the worker. A restarted Shield rebuilds the committed total from its audit. Host calls that
are not priced are refused rather than left outside the cap: the `/team /openshell`
planner, and stages that could need a conflict ruling while a director is set
(superseded in v0.3.6: each director call now reserves a price).

Recovery of a capped run is refused for now, the committed amount is not yet
charged to the ledger's task budget, and NIM has no price, so it is refused under
a cap (the first two clauses are superseded in v0.3.6; NIM is still refused). A
worker that fails now still reports what crossed its Shield, so its
spend is measured rather than unknown. Tests cover the reservation bound, refusal,
settlement, breach, audit rebuild, checkpoint pinning, admission refusals, the
per-worker hand-off and the recovery refusal.

The [strict-cap qualification](../examples/openshell-pilot/results/2026-10-02-strict-cost-cap.json)
ran one public worker on Cerebras twice. Under $0.10 it passed every check with
8 of 8 requests priced and $0.018008 committed, exactly the bill. Under $0.01
Shield refused both requests, none reached the provider and nothing was spent.
Requests reserved $0.019-0.034 against bills of $0.0005-0.0028. This is one fixture
on the patched driver, not evidence of how often real tasks fit a cap.

**M3.7 status correction (7 October 2026).** Five statements above were true on
2 October and are not true now. The text above stays as written; this note
records what changed.

- **Director calls under a strict cap** (v0.3.6, 4 October). Each tool-less
  director call, the `/team /openshell` planner and each possible conflict
  ruling, reserves `CAPTAIN_OPENSHELL_DIRECTOR_USD` (default $0.05) before it
  runs. The reservation is the charge. The workers share the rest of the cap.
- **Shield spend on the ledger** (v0.3.6). When the provider bill is
  incomplete, the ledger charges Shield's committed amount (`Result.BilledUSD`).
- **Recovery of a capped run** (v0.3.6). A resume subtracts the committed spend
  of the verified stages, of each set-aside run and the director reservation
  from the saved cap (`openShellRecoverySpent`). A set-aside run with no known
  commitment counts as its full worker share. A verified stage with no known
  commitment refuses the recovery.
- **Controller crash mid-stage** (v0.3.6). A stage still marked running that
  does not revalidate is set aside and run again. Its attempts and spend count
  once.
- **Mixed host/sandbox stages** (v0.3.8, 6 October). Refused by design with a
  400 (`ClassifyWorkflowMode`, `MixedWorkflowRefusal`). A sandbox stage's output
  must not become a host agent's working tree or prompt. A program step cannot
  be `/openshell`. After a successful sandbox workflow, a tool-less
  `claude -p --safe-mode` call reviews the diff. That review is advisory: it
  never applies the patch and never blocks a stage.

NIM is still refused under a strict cap, because it returns no price. The
remaining OpenShell work is in the [build queue](#build-queue-october-2026).

**M3.8 status (20 September 2026).** Named, not built.

`/btw` reaches a running claude worker (stream-json input) and a running
opencode worker (a second POST into a busy session). It does not reach codex,
because captain's codex transport is `codex exec`, which has no channel into
a running turn - the note runs as the following turn, which is what the TUI
queues anyway. `codex app-server` does have one (`thread/start` →
`turn/steer`). Moving the transport is a contained change with a real payoff:
it is the difference between `/btw` working on two of captain's three vendor
CLIs and on all three.

**M3.9 status (20 September 2026).** Built. The design below is what
landed; the implementation notes follow it.

A worker that rediscovers the same procedure every run is paying frontier
tokens for something already written down. Agent Skills are that written-down
form, and every runtime captain drives already reads them: a directory with a
`SKILL.md`, two required frontmatter fields, `name` and `description`.

The seam is cheaper than it looks, because **captain injects no prompt text at
all**. Each runtime already does progressive disclosure - it loads every
skill's name and description at startup and the body only once it decides to
activate one. So captain's job is not to write a skill into the prompt. It is
to decide which skills EXIST in the worktree for this task. Captain stocks the
shelf; the worker's own runtime picks the book.

One directory does nearly all of it:

| Runtime | Reads |
|---|---|
| codex | `.agents/skills/` (repo), `~/.agents/skills` |
| gemini | `.gemini/skills/`, with `.agents/skills/` as the documented alias |
| opencode | `.opencode/skills/`, `.claude/skills/`, `.agents/skills/` |
| cursor | `.cursor/skills/`, and `.agents/skills/` |
| claude | `.claude/skills/` only - but a `<name>` entry there may be a symlink |

So: one real tree at `.agents/skills/<name>`, and a `.claude/skills/<name>`
symlink pointing into it. Two writes, five runtimes, no per-runtime copy to
keep in step.

**Source.** [`anthropics/skills`](https://github.com/anthropics/skills) is the
primary: the standard's author publishing its own reference implementation,
with a plugin marketplace manifest and most skills under Apache-2.0.
[`openai/plugins`](https://github.com/openai/plugins) is the secondary -
skills live inside plugins there, under a `.codex-plugin/plugin.json` manifest
(`openai/skills` is deprecated and must not be pinned). The spec repository's
`skills-ref validate` is the validator, not a supply.

One licensing trap to respect: Anthropic's four document skills (`docx`,
`pdf`, `pptx`, `xlsx`) are **source-available, not open source**. They may be
fetched onto the user's machine at their own request; they may not be vendored
into this repository or redistributed with it. The sync records each skill's
license next to its hash so the distinction survives.

**The pipeline.**

1. `captain skills sync` fetches each source at a NAMED COMMIT. Never at spawn
   time, never a network call on the hot path.
2. Vetting at sync: `skills-ref validate`; frontmatter restricted to the spec's
   fields; size caps. `allowed-tools` is ignored - the spec marks it
   experimental and support varies, so trusting it would be trusting a field
   nobody implements the same way.
3. `scripts/` is QUARANTINED by default. That directory is arbitrary code, and
   it is where a poisoned skill would keep its payload; it ships only when the
   source and the individual skill are both allowlisted by name.
4. `skills.lock` pins source repository, commit, per-file sha256 and license -
   the same shape as `Toolchain()` pins and `APIContracts()`, so `captain
   doctor` can report a skill set the way it already reports an adapter.
5. Selection happens POST PROMPT, at spawn: the class and domain triage already
   answered (by the jev leg, or the free-leg classify below its bar) matched
   against each skill's `description`, which is the field the standard designs
   for exactly this. Hard cap around eight.
6. Placement into the M3.1 worktree, plus a `.git/info/exclude` line. The shelf
   dies with the worktree; nothing appears in the user's repository, and two
   workers on the same repo can hold different shelves.

**The cap is not a nicety.** Every stocked skill costs its name and description
in every worker's startup context, and codex truncates that list at roughly
8,000 characters - past which it silently shortens descriptions, degrading the
selection for every skill at once. An unfiltered catalog is worse than none.

**What this is not.** It is not a marketplace and it does not read community
catalogs: a 2026 audit found prompt injection in 36% of tested community
skills, and the public directories index millions scraped from GitHub. That is
not a supply captain can stand behind, and the standard offers no signing or
attestation to lean on. Nor is it a sandbox - a skill script that does run is
a tool call like any other, screened by the M3.6 gate, no more and no less.
Opt-in by construction, like Euclid: with nothing synced there is no directory,
no listing, and a run is byte-for-byte what it is today.

**M3.9 implementation (20 September 2026).** The pipeline above is in
[`pkg/captaincode/skills.go`](../pkg/captaincode/skills.go) (catalog, lock,
vetting, selection, staging),
[`skills_sync.go`](../pkg/captaincode/skills_sync.go) (the fetch at a named
commit), [`skilluse.go`](../pkg/captaincode/skilluse.go) (what the shelf was
worth) and [`cmd/captaincode/skills_cmd.go`](../cmd/captaincode/skills_cmd.go).

`captain skills sync` clones a first-party source at a full 40-character sha
(an abbreviated one is refused: a remote cannot resolve it, and git's own
error reads like the commit does not exist), walks it for directories holding
a `SKILL.md`, and vets each one. Vetting is REFUSAL, not repair: frontmatter
outside the spec's set fails the skill rather than being ignored - including
`allowed-tools`, which the spec marks experimental - and so do a name outside
the standard's shape, a description too short to select anything, a `SKILL.md`
over 64 KiB, a directory over 2 MiB or 64 files, and any symlink. Against
`anthropics/skills` at `34040c9` that vets 18 skills and refuses 2 (one 86 KiB
`SKILL.md`, one 2 MiB+ asset bundle), each with its reason on the screen.
`scripts/` is dropped unless the skill is named in `--allow-scripts`, and the
lock's hashes are recomputed FROM THE CATALOG afterwards, so what is attested
is what is on disk rather than what was in the checkout.

Selection scores each synced skill's own words against the task's: a name hit
counts triple, a description hit once, and the triage's class and domain are a
mild prior on top. One description word in common is not a match - live, "fix
a typo in the readme" drew the spreadsheet skill because its description
happens to contain "fix", so a skill now earns shelf space by its NAME
appearing in the task or by at least two distinct words of its description
doing so. Two budgets then bound the shelf and the tighter one wins: the
eight-skill cap, and 6,000 bytes of name+description, under codex's ~8,000
character truncation point.

Staging is wired into all three dispatch paths, not only the isolated ones. A
parallel team or workflow worker gets its shelf in its own M3.1 worktree,
where it dies with the worktree. A SOLO worker runs in the user's own
directory - the dominant path, so skipping it would have been a feature that
never ran - and there the shelf is staged for the turn, kept out of `git
status` by captain's own block in `.git/info/exclude`, and removed when the
turn ends. `Remove` takes back exactly what it created: a skill directory the
user already had at that name is never overwritten and never deleted, and a
created directory is removed only when it is empty.

**What the shelf was worth.** A stocked skill costs every worker its name and
description at startup, and the only honest way to know whether that purchase
was sound is to ask the judge already reading the output. So the director's
assessment carries a second, smaller verdict: for each skill on the worker's
shelf, does the answer show that procedure being followed, and was it worth
its place on THIS task. No extra call and no extra quota - the question rides
in the assessment that was already happening, and with no shelf staged the
prompt is byte-for-byte what it was before.

Three refusals keep the number honest. A grade for a skill captain never
staged is dropped (a director naming a skill it invented is grading nothing).
A usefulness score with `used: false` keeps the observation and discards the
number - that is a grade of a book the director did not see opened. And every
stocked skill gets a ledger row whether or not it was graded, because
"stocked forty times, used twice" is the finding selection has to be able to
make about itself; recording only the graded rows would report selection as
perfect by construction.

`captain skills report` and the captain dashboard's skills panel read that
record: stocked, used, use rate, and the mean usefulness over the runs that
carried a grade. Only the runs the director scores are graded
(`CAPTAIN_ASSESS_MIN_SCORED`), so a skill can be stocked many times and carry
no grade at all - the report says so rather than showing a mean of one.

**M3.9 addendum (22 September 2026): security first, on every shelf.**
Selection by the task's words cannot stock a security skill: "add a login
form" and "wire up this SDK" never say the word, and they are exactly the
changes a security reviewer reads. So the shelf now has an always-on list,
`CAPTAIN_SKILLS_ALWAYS`, stocked first and counted against both budgets like
any other pick. Its default is `security-audit`, from a third first-party
source: [`cloudflare/security-audit-skill`](https://github.com/cloudflare/security-audit-skill),
MIT, pinned in code to `c1c8a8c`, the commit that was read in full before it
was admitted - 20 files, a 22 KiB `SKILL.md`, and two validators at the skill's
root that are plain Node reading the files they are pointed at (no network, no
install, no child process; only their own tests spawn one). A newer head is a
new review, not a sync. A name the catalog does not hold is simply not
stocked, and `captain doctor` says it is missing and how to sync it.

Every worker prompt - solo, team, workflow stage and `/frontier` - now also
carries a security-first line: prefer the standard library or a dependency the
project already has; otherwise confirm the exact package name and publisher on
the official registry, pin a maintained release in the lockfile, read install
scripts before they run, and name every dependency added or changed in the
final message. The dependency half is aimed at a real attack: a model that
adds a package by the name it remembers can install a typosquat, or a name it
invented that someone has since registered. With the skill synced, the line
points at it in guidance mode, the skill's own default; its full audit fans
out across many agents and writes a report tree, so only the user starts one.
`/frontier` had carried none of the standing contracts and stocked no shelf;
it now gets both. `CAPTAIN_WORKER_SECURITY=0` drops the line.

Always-on made the solo shelf the common case instead of the rare one, and
that exposed four faults in staging, each fixed with a test. Two turns
overlapping in one directory shared nothing, so the first to finish deleted
the skill from under the second; shelves in a directory now share a
refcounted copy and the last one out removes it. A linked worktree has no
`.git/info/exclude` of its own - git reads the common directory's - so a
parallel worker's shelf showed in the diff M3.1 merges back; the exclusion is
now written where git reads it. The old block excluded every `.agents/skills/`
and `.claude/skills/` directory anywhere in the repository, hiding the user's
own untracked skills with it; it now names each staged path exactly, anchored
at the directory the shelf is in. And a brain killed mid-turn
left a copy the next turn took for the user's own, for good; a staged copy now
carries a `.captain-staged` marker, and marked residue is taken back and
refreshed. `captain skills unstage` went by catalog name alone, so it deleted
a user's own copy of any catalog skill - the likely case once security-audit
is on every shelf, since Cloudflare's README installs it into the repository.
It now takes back only marked copies and the links left dangling by them, and
names anything else it finds under a catalog name.


## M4 — Make Captain portable

**User outcome:** delegate coding work to Captain from Pi, Jido or an editor while retaining
the same project scope, budgets, results and recovery behavior.

| ID | Work package | Concrete deliverable | Owner |
|---|---|---|---|
| M4.1 | Versioned task API | Schemas, compatibility policy, error taxonomy, bounded event stream and contract fixtures | Runtime |
| M4.2 | Execution MCP | Scoped tools for planning/submission/status/results/cancel/resume, backed by the same durable task service | Runtime |
| M4.3 | Pi integration | Pinned supported/community extension path, project-root handling, artifact display and lifecycle tests | Integrations |
| M4.4 | Jido integration | Pinned client/application example, polling or event consumption, restart ownership and lifecycle tests | Integrations |
| M4.5 | Editor integration | One chosen editor MCP client, tested approval/scope handling, result links and lifecycle behavior | Integrations |

**Proposed contract, not current commands.** Operations cover plan, submit, inspect, events,
artifacts, cancel and resume. An envelope includes protocol version, request identity,
task identity, project/base revision, intent, capability/permission policy, acceptance
checks, resource limits, parent task, delegation depth and supported resume checkpoint.

Authenticate access to the local service and bind every operation to its project/task
scope; loopback binding alone is not an authorization policy. Artifact references must
not allow arbitrary filesystem reads. Reject permission widening. Carry a server-validated
delegation lineage and shared resource authority through nested calls; do not trust a
worker-supplied depth counter as the only recursion protection.

Plan calls may consume a bounded planning allowance but cannot execute a proposed patch.
Submission returns a durable task ID. A duplicate identical request attaches to that task;
reuse with different scope/policy/input returns a conflict. Disconnect semantics are
explicit and distinct from cancellation; reconnect resumes observation, not execution.

**MCP compatibility.** Use one internal lifecycle for HTTP and MCP. Negotiate protocol
capabilities and provide a submit/status/result tool fallback for clients without task
support. The reviewed MCP 2025-11-25 specification marks Tasks experimental and requires
capability negotiation; task cancellation and ordinary request cancellation have distinct
protocol behavior. Pin the tested version instead of assuming every host implements it.
[Tasks specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/tasks),
[cancellation specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/cancellation).

Keep Euclid memory tools independently usable. Do not silently copy all host MCP servers,
secrets or permissions into every worker. Define explicit tool delegation and capability
propagation as part of the adapter contract.

**M4.1 status (14 September 2026).** The versioned task API has landed in
[`pkg/captaincode/taskapi.go`](../pkg/captaincode/taskapi.go), and with it
the portable surface a host adapter can depend on: seven operations — plan,
submit, inspect, events, artifacts, cancel, resume — each carried in a
stamped `TaskRequest`/`TaskResponse` envelope with a protocol version, a
request identity, a task identity, and a structured error channel.

The envelope is the contract. Every request carries
`TaskAPIVersion` (currently 1); `CheckCompatibility` rejects a version the
server does not support with `ErrUnsupportedVersion` rather than a 500, so a
future client speaking protocol 2 against a protocol 1 server gets a
machine-readable refusal. Every response carries the same version back, so a
client can refuse a body it does not understand. The error taxonomy is
twelve stable tokens (`ErrCode`): `unsupported_version`, `bad_request`,
`not_found`, `conflict`, `method_not_allowed`, `exhausted`,
`already_terminal`, `unauthorized`, `forbidden`, `internal`, `unavailable`.
A client switches on the code; the message is human context, not a contract.

Three properties carry the design weight from the roadmap. **Plan does not
execute**: `OpPlan` calls `decideRoute` (the same routing path the TUI uses)
and returns the selected leg, class, rationale and decision record, but does
not mint a task ID or dispatch a worker. **Submit is idempotent**:
`OpSubmit` with a `TaskID` attaches to the existing task (returning its
current state) rather than creating a new one, and a terminal task is
rejected with `ErrAlreadyTerminal`. `IsDuplicateSubmit` compares the fields
that define the work (prompt, leg, intent, caps, permissions, checks,
limits), so a reused request ID with different scope is a conflict the
caller can detect. **Disconnect resumes observation, not execution**:
`OpEvents` reads a bounded batch of `TaskEvent` records from a cursor
(`EventsRequest.Cursor` → `EventsResponse.NextCursor`), and reconnecting
passes back the last cursor to resume the stream without re-running the
task.

Delegation lineage is server-validated. `DelegationLineage` carries the
parent task ID, a depth counter, and an ancestor list.
`ValidateLineage` checks two things: depth against `MaxDelegationDepth`
(4), and the task ID against the ancestor list to catch recursive loops. A
worker-supplied depth counter alone is not the only recursion protection,
because the server checks the chain itself.

The HTTP endpoint is `POST /v1/task` (one endpoint, seven operations in the
envelope). The CLI is `captain task <plan|submit|inspect|events|artifacts|
cancel|resume>`. The existing ad-hoc endpoints (`/v1/route`, `/v1/assess`,
`/v1/cancel`, `/v1/lifecycle`, `/v1/handoff`) remain for the TUI; `/v1/task`
is the portable surface for Pi, Jido and editor hosts. 17 contract tests
cover compatibility checking, error taxonomy, lineage validation,
idempotency, cursor round-trips, and JSON envelope serialization.

Remaining for M4.1: ~~contract fixtures~~ (done — see status above). `captain task fixture`
is the standalone contract verification program a host adapter developer
runs against a live brain endpoint — the executable companion to the 17
unit tests and the compatibility policy document. It exercises the full
wire: version compatibility, plan, submit, inspect, events, artifacts,
cancel, error handling (not_found), and idempotent submit. 3 tests in
`task_fixture_test.go` serve as the executable fixtures.

**M4.1 authentication and authorization (14 September 2026).**
[`pkg/captaincode/taskapi.go`](../pkg/captaincode/taskapi.go) adds a
`TaskAuthPolicy` with two enforcement modes, addressing the roadmap's
explicit requirement: "loopback binding is not an auth policy."

When `CAPTAIN_TASK_TOKEN` is **set**, every request to `/v1/task` must carry
`Authorization: Bearer <token>`. The loopback restriction is lifted, because
the operator explicitly chose to expose the endpoint and the token is the
gate. A missing, malformed, or wrong token is rejected with
`ErrUnauthorized` (HTTP 401).

When `CAPTAIN_TASK_TOKEN` is **unset** (the default), the endpoint is
loopback-only: non-loopback connections are rejected with
`ErrUnauthorized`. This is safe for local development, the TUI, and MCP stdio,
where the brain listens on 127.0.0.1 and only local processes connect.

The check runs before any operation dispatch in `taskAPIHTTP`, so every
operation is covered by the same gate. 9 tests cover loopback enforcement,
token validation (valid, missing, wrong, malformed), policy construction
from env, and the loopback address classifier.

[`docs/TASK_API_COMPATIBILITY.md`](TASK_API_COMPATIBILITY.md) defines the
formal compatibility policy: when a version bump is required (breaking
changes), what constitutes a minor addition (no bump needed), client behavior
on version mismatch, the error taxonomy with HTTP status mapping, and the
contract fixture protocol a host adapter follows to verify its implementation.

**M4.2 status (14 September 2026).** The execution MCP server has landed in
[`cmd/captaincode/task_mcp.go`](../cmd/captaincode/task_mcp.go): the seven
task API operations — plan, submit, inspect, events, artifacts, cancel,
resume — are now exposed as MCP tools over stdio JSON-RPC 2.0, the same
transport as the Euclid MCP server. A host like Pi, Jido or an editor can
delegate coding work to Captain through MCP rather than HTTP.

The server is a thin adapter: each tool call constructs the same
`TaskRequest` envelope M4.1 defines, posts it to the brain's `/v1/task`
endpoint, and returns the response body as text content. One internal
lifecycle for HTTP and MCP — the same protocol version, error taxonomy,
delegation lineage validation, and idempotency semantics. A host that
switches from HTTP to MCP does not get a different contract.

The seven tools — `task_plan`, `task_submit`, `task_inspect`,
`task_events`, `task_artifacts`, `task_cancel`, `task_resume` — map
one-to-one to the task API operations. Each tool's input schema carries
the operation-specific fields (prompt for plan/submit, task_id for
inspect/events/artifacts/cancel, task_id + attempt_id for resume) so an
MCP client's tool picker presents them without reading the HTTP contract.
The brain URL is read from `CAPTAIN_BRAIN_URL` (default
`http://127.0.0.1:14097`), so a test server can point the MCP server at a
mock without environment mutation beyond one variable. `captain task mcp`
starts the server; 11 tests cover tool listing, unknown method/tool
errors, plan/submit/cancel round-trips against a test server, brain
unreachable, missing-argument validation, and a full submit → inspect →
cancel flow.

**M4.2 MCP capability negotiation (14 September 2026).** The execution MCP
server now advertises the experimental Tasks capability from the MCP
2025-11-25 specification, and a client that supports Tasks gets native
task-level semantics rather than treating everything as tool calls.

Protocol version is **negotiated**, not assumed. A client that requests
`2025-11-25` in its `initialize` gets that version back with `tasks`
advertised alongside `tools`; a client on `2025-06-18` gets tools only,
and the existing seven tools work synchronously as before. The server's
`tasks` capability declares `list`, `cancel`, and `requests.tools.call`
— the three sub-capabilities the spec defines for a server that accepts
task-augmented tool calls.

Tool-level negotiation follows the spec: `task_submit` declares
`execution.taskSupport: "optional"`, so a client MAY augment it with a
`task` field (to receive a `CreateTaskResult` and poll asynchronously)
or call it normally (synchronous, returns the result directly). A
`tools/call` with a `task` field submits to the brain, creates an MCP
task entry, and returns the task metadata immediately — the actual
result is retrieved later via `tasks/result`.

Four task operations map to the Captain task API:
`tasks/get` (inspect, with lifecycle→MCP status mapping),
`tasks/result` (blocks until terminal, returns the formatted inspect
response with `related-task` metadata), `tasks/list` (cursor-paginated),
and `tasks/cancel` (rejects terminal tasks with `-32602` per the spec).
The status mapping is many-to-one: Captain's nine lifecycle states map
to MCP's five (`working`, `input_required`, `completed`, `failed`,
`cancelled`). `notifications/tasks/status` is sent on status change
when the client is polling.

**M4.2 contract fixtures (14 September 2026).**
[`docs/TASK_MCP_CONTRACT.md`](TASK_MCP_CONTRACT.md) defines the
executable contract a host adapter runs against the MCP server: protocol
version negotiation, tool-level task support, the full task lifecycle
(create → get → result → cancel → list), error handling, and the status
mapping table. The 22 tests in `task_mcp_test.go` serve as the
executable fixtures — run with `go test ./cmd/captaincode/ -run TestTaskMCP`.

**M4.3–M4.5 host adapters (14 September 2026).** The three host
integrations have landed. A shared task API HTTP client
([`pkg/captaincode/taskapi_client.go`](../pkg/captaincode/taskapi_client.go)),
host adapter framework
([`pkg/captaincode/host_adapter.go`](../pkg/captaincode/host_adapter.go)),
and the host certification checklist are the foundation all three share.
Each host embeds `HostAdapterBase` for the shared lifecycle (submit,
poll, retrieve artifacts, cancel, resume) and overrides the hooks it
needs.

**Pi** ([`pkg/captaincode/host_pi.go`](../pkg/captaincode/host_pi.go)):
the one-shot terminal host. Submits a task, polls to terminal, prints
the result. No approval dialog (the operator is already at a terminal).
`captain host pi <prompt>` runs the full lifecycle; `inspect`, `cancel`,
`artifacts`, and `resume` subcommands cover the lifecycle operations.
The pinned extension path is `CAPTAIN_BRAIN_URL` (default localhost) and
`CAPTAIN_TASK_TOKEN` (default loopback-only) — Pi does not auto-discover
the brain.

**Jido** ([`pkg/captaincode/host_jido.go`](../pkg/captaincode/host_jido.go)):
the event-driven automation agent. Submits a task and then polls the
event stream (Events operation with cursor) rather than blocking on
Inspect. Restart ownership is explicit: Jido persists its task IDs to a
state file, and `RecoverOnStartup` inspects each on restart to classify
them as running, interrupted, or terminal. Interrupted tasks are
candidates for ResumeTask. `captain host jido <prompt>` runs the full
lifecycle; `captain host jido recover` prints the recovery report.

**Editor** ([`pkg/captaincode/host_editor.go`](../pkg/captaincode/host_editor.go)):
the interactive host with an approval/scope dialog. The editor calls
OpPlan first, shows the routing decision to the user, and only submits
on approval. `EditorPlanAndApprove` is the two-step flow: plan, then
ask the user via `EditorApprover` (the editor's "Allow this task?"
dialog), then submit. The editor knows its workspace folder and does not
walk up looking for .git. `OnTaskTerminal` opens the changed files and
shows the handoff brief.

**Host certification checklist.**
[`pkg/captaincode/host_adapter.go`](../pkg/captaincode/host_adapter.go)
defines `CertChecklist`, the roadmap M4 exit gate: project root
detection, base revision pinning, cancel during execution, delegation
loop rejection, delegation depth rejection, and conflicting retry
detection. `captain host cert [--host pi|jido|editor]` runs the
checklist from the CLI. 31 tests in
[`host_adapter_test.go`](../pkg/captaincode/host_adapter_test.go)
cover the client, each adapter, and the certification suite — all
runnable without a live brain via a test server that speaks the task
API envelope.

The certification checklist covers the static gates (project root,
base revision, delegation validation) and five dynamic gates. On 15 November
2026, `captain host cert --dynamic --brain <url>` added cancellation,
exact-retry recovery, conflicting retries, root-budget retention and scope-
widening refusal against a named test brain. The default live brain is refused
unless the operator explicitly allows it. `TestHostCertDynamicGates` also
reconciles an in-process brain at startup and resumes the interrupted attempt.
Task submission now persists a canonical request fingerprint, one admitted
attempt and the caller's root limits. An exact retry attaches; changed input,
policy or limits conflict. The editor recipe is
`captain host editor config <cursor|vscode|zed>`; it prints one stdio MCP entry
with the absolute Captain binary path. See
[`TASK_MCP_CONTRACT.md`](TASK_MCP_CONTRACT.md).

**Host certification checklist.** The same fixture must complete with an inspected artifact,
cancel during execution, recover after host and brain restart, reject conflicting retries,
retain the root budget, deny scope widening, reject recursive delegation loops and expose
an unsupported capability clearly. Record tested client/extension/runtime versions and
whether support is official, community or a Captain-maintained adapter.

**Exit gate.** All three selected hosts pass the lifecycle contract suite and have reproducible
installation recipes. A memory-only configuration is never labeled execution integration.
Additional harness workers follow demonstrated demand and interface validation.

**Implementation entry points:** [brain HTTP surface](../cmd/captaincode/brain.go),
[chat-completion bridge](../cmd/captaincode/brain_openai.go),
[Euclid MCP](../cmd/captaincode/euclid_mcp.go),
[architecture](ARCHITECTURE.md), [Euclid](EUCLID.md).

**Ownership:** implement execution MCP here. Euclid E4 owns portable memory MCP and the
compatibility contract with Captain's existing wrapper; memory parity is not a substitute
for this milestone's execution tests. Any future Trace/Atlas API or MCP surface is
consumed through an explicit optional adapter, never assumed present.

## M5 — Improve from accepted outcomes

**User outcome:** Captain learns which worker or combination completes this user's tasks
without treating a model's own opinion as proof of success.

| ID | Work package | Concrete deliverable | Owner |
|---|---|---|---|
| M5.1 | Outcome evidence | Task-linked checks, review verdicts, accepted/rejected patches, correction minutes and later regressions, with source and timestamp | Routing |
| M5.2 | Calibrated estimates | Quality/reliability estimates by task family and runtime version; sample sizes, uncertainty, ageing and fallback priors | Routing |
| M5.3 | Role economics | Compare economical solo, frontier solo, repair/escalation and teams using total accepted-task cost/time | Routing + reviewer |
| M5.4 | Policy evaluation | Versioned policy snapshots, frozen holdouts, shadow decisions and bounded opt-in canaries | Both |
| M5.5 | Promotion and rollback | Reproducible decision report, cohort-level regression checks and immediate return to the last accepted policy | Both |

**M5.1 status (14 September 2026).** Task-wide outcome evidence has landed
in [`pkg/captaincode/outcome.go`](../pkg/captaincode/outcome.go), and with
it the task-level acceptance record the evaluation harness could not
supply: the checks a real task ran, the human verdict on it, the
correction minutes it cost, and any later regression that revoked an
earlier acceptance.

An `OutcomeEvidence` is one task's acceptance record, stored in the ledger
(one per task, updated in place). It carries four evidence types beyond
the eval harness's reach: **check results** (`CheckResult` with command,
exit code, pass/fail, source, timestamp) from gates or solo-turn checks;
**task reviews** (`TaskReview` with verdict, reviewer, note, amend flag)
addressed by task ID rather than alias — the same amendment discipline as
`EvalReview`, preserving prior verdicts in `ReviewHistory`; **correction
records** (`CorrectionRecord` with minutes and reason) tracking developer
effort, the metric M1's rubric names; and **regression records**
(`RegressionRecord`) that supersede an earlier acceptance without erasing
it — `status` moves to `regressed` but `accepted_at` stays.

The ledger methods (`RecordCheckResult`, `RecordTaskReview`,
`RecordCorrection`, `RecordRegression`) each create the outcome if it
does not yet exist, so a correction on a task that was never formally
reviewed still records. A duplicate review without `amend` is rejected,
the same guard `EvalReview.RecordReview` enforces. `OutcomeCoverage`
returns aggregate counts for `captain stats`; `AcceptedOutcomes` returns
the accepted (and regressed) subset. The brain records a pending outcome
at `recordRun` when no prior outcome exists, so every completed task has
an acceptance row the user can amend.

HTTP: `GET /v1/outcome` (list or single), `POST /v1/outcome` (review,
correction, regression). CLI: `captain outcomes` (list), `captain
outcomes <task-id>` (detail), `captain outcome <task-id> review
<accept|reject> --reviewer <name> [--note ...] [--amend]`, `captain
outcome <task-id> correction <minutes> [--reason ...]`, `captain outcome
<task-id> regression <reason> [--source ...]`.

**M5.1 defect, fixed 20 September 2026: outcomes never left `pending`.** The
brain opened a pending outcome for every completed task and nothing but
`captain outcome <id> review` moved one off. On the author's machine that
left 442 outcomes, all pending, 75 of them carrying checks nobody read and
0 reviews - a column that is 100% one value, which is a constant rather than
a signal. Everything downstream was reading it: the M5.2 shadow
calibration's outcome labels, the M1 acceptance rate, and the M3.6 gate's
settle, which needs a cleanly accepted task and could never find one.

[`settle.go`](../pkg/captaincode/settle.go) derives the status from evidence
the ledger already holds and records WHAT decided it (`DecidedBy`), so a
check-settled acceptance is never read as a human one. A failed check rejects
at once; an all-passed set accepts after `CAPTAIN_OUTCOME_SETTLE` (default
24h) in which no correction, regression or verdict arrived; a task that never
reached delivery (`failed`, `exhausted`) is rejected by lifecycle; a human
verdict is authoritative and never overwritten. Two cases stay pending on
purpose: a CANCELLED task is the user changing their mind about the question,
not a verdict on the answer, and a task whose checks passed but that cost the
user correction minutes is a statement about the checks that only a human can
call.

The brain sweeps on every turn it records; `captain outcomes --settle`
(`POST /v1/outcome` action `settle`) applies a window that has just elapsed
and prints the counts. Swept over the author's ledger this settles 57 of 442
- 54 accepted, 3 rejected - and the 54 clean acceptances are the first rows
the gate's calibration can be read against. The rest carry no check at all,
which is a coverage problem, not a settlement one.

Remaining for M5.1: the correction-time UI in the TUI (currently CLI-only),
and check coverage - 367 of 442 outcomes carry no task-linked check, so
nothing can settle them without a human.
The evaluation harness's review history (the prior partial progress) is
unchanged and remains the source for eval-run verdicts.

**M5.1 solo-turn check wiring (14 September 2026).** The brain's
`recordRun` now records the director's assessment verdict as a
`CheckResult` on the task's `OutcomeEvidence` via `RecordCheckResult`.
When `doAssess` returns a verdict (good / acceptable / poor), the
assessment is recorded as `source: "solo"`, `command: "director:assess"`,
`passed: verdict != "poor"`. A solo turn's outcome evidence now carries
what the director observed, not just a pending status. A "poor" verdict
is a failed check the user can see in `captain outcome <id>`.

**M5.1 gate check wiring (14 September 2026).** The workflow executor now
records gate check results as `CheckResult` entries on the task's
`OutcomeEvidence` via `RecordCheckResult`. Each gate command that ran (initial,
repair, or escalation) is recorded with its command, pass/fail, and `source:
"gate"`. The outcome acceptance record now includes what the gate observed,
not just the pending status. The evaluation harness's review history is
unchanged.

**M5.2 status (14 September 2026).** Calibrated estimates have landed in
[`pkg/captaincode/calibration.go`](../pkg/captaincode/calibration.go), and
with it the uncertainty, ageing and reliability the point estimate was
hiding.

`BlendedQuality` does simple shrinkage: prior counts as 5
pseudo-observations, local scored runs add their actual count, and the
weighted mean is the estimate. A leg with two scored runs at q9.0 reads
the same as one with forty, and a leg whose scores are three weeks old
reads the same as one scored yesterday. `Calibration` adds what the point
estimate hides: a 95% confidence interval on quality (normal approximation
with decayed-variance), a reliability estimate (decayed success rate) with
its own Wilson 95% interval (robust at small n), exponential time-decay
(half-life 14 days, env-overridable), an effective sample size (sum of
decay weights) so the CI widens as evidence ages, and a stale flag when
the effective sample falls below the threshold (default 3, env-overridable).

The prior's weight decays as local evidence grows: at n=0 the prior
dominates, by n=20 it is a tie-breaker. The estimate is computed from the
ledger's existing Events, filtered by domain — no new persistence. It is a
read at decision time, not a write on every run.

`Calibration` is wired into the ranking: `valueLadder` enriches every
`Scored` row with its calibrated estimate, and the director's decision
record carries it too. `captain why` prints the calibrated estimate —
`8.2 [7.1–9.3] (n=12, eff=9.5, reliability 85%–96% on 14)` — beside each
candidate, so two legs with the same point estimate but different evidence
are distinguishable. `captain calibrate` exposes the full table per domain
with `--json` for machine consumption.

**M5.3 status (14 September 2026).** Role economics has landed in
[`pkg/captaincode/role_econ.go`](../pkg/captaincode/role_econ.go): the
comparison the M1 baseline report needs — economical solo vs frontier
solo vs repair/escalation vs teams — is now computable from the ledger's
existing charge tree.

Each task is classified by its charge pattern: a task with only non-
frontier worker attempts is `economical_solo`; one with only frontier-
class worker attempts is `frontier_solo`; one with `gate-repair` or
`escalation` labels is `repair_escalation`; one with `stage` charges
(fan-out) is `teams`. The classification is from the durable record of
what each task actually spent, not from the routing decision that started
it — a task the director routed as economical but that escalated after a
gate failure reads as `repair_escalation`, because that is what it cost.

`RoleEconomics` aggregates per role: total tasks, finished, accepted,
rejected and unreviewed, total cost (from call rows), total time (call
durations), and unknown-usage count — the same accounting-coverage discipline
M1.2 enforces. Since 15 November 2026, accepted requires outcome status
`accepted`; `rejected` and `regressed` count as rejected; a terminal task with
no outcome or a pending outcome is unreviewed. Lifecycle success alone never
counts as acceptance. `captain roles` and `/roles` print
`FormatRoleEconomics`'s table, which shows `-` for cost/time per accepted when
no task in a role was accepted (undefined, not zero) and marks totals containing
unknown-usage calls. Cost and time totals include every finished task's calls;
only accepted tasks supply the denominator. A synthetic 1,000-task benchmark
takes 0.83–0.90 ms per report (2,049 allocations); grouping charge and outcome
lookups replaced repeated full-ledger scans that took 165–195 ms before the
change. These are Apple M3 Max measurements, not coding-task results.

Remaining for M5.3: the comparison needs the M1.3 pilot corpus to produce
real numbers. The corpus is written, `docs/eval/pilot-12.json`; a pilot run
with recorded charges is still missing. Q11 and Q12 are done.

**M5.4 status (14 September 2026).** Policy evaluation has landed in
[`pkg/captaincode/policy.go`](../pkg/captaincode/policy.go), and with it
the four artifacts the roadmap names: versioned snapshots, frozen holdouts,
shadow decisions, and bounded opt-in canaries.

A `PolicySnapshot` captures the FULL routing state at a point in time:
the director, the value weights per class, the quality thresholds (tau),
the cost/latency normalization references, the explore rate, and every
leg's quality prior. The snapshot carries a fingerprint (a deterministic
hash of all its fields) and a short ID derived from it, so two snapshots
of the same state are identical and a policy change is detectable. The
ledger stores snapshots (capped at 50); one can be marked `active` (the
policy currently routing) and `accepted` (a policy that passed promotion
and was rolled out). `captain policy` lists them; `captain policy snapshot
[name]` captures one; `captain policy activate <id>` and `captain policy
accept <id>` manage lifecycle.

A `Holdout` is a set of task families or domains held out from policy
tuning: a candidate policy is NOT tuned on holdout members, and they
validate that the candidate does not regress on them. Matching is by
domain, class, or task substring.

A `ShadowDecision` records what a candidate policy WOULD have chosen for
a task alongside the active policy's actual decision — recorded but not
executed, so post-hoc comparison measures divergence and quality
difference without risking the user's work.

A `Canary` is a bounded opt-in experiment: a candidate policy, a sample
rate, max tasks, max cost, start/stop, and quality comparison.
`ShouldRoute` respects the sample rate, the max-tasks bound, and the
stop state. The ledger tracks one active canary at a time; `captain
policy canary start <candidate-id> [rate] [max-tasks]` begins one and
`captain policy canary stop [reason]` ends it.

**M5.5 status (14 September 2026).** Promotion and rollback has landed
alongside M5.4 in [`pkg/captaincode/policy.go`](../pkg/captaincode/policy.go).

`Promote` produces a `PromotionReport` comparing the active policy
against a candidate across cohorts (overall, per-class, per-domain).
Each `CohortResult` carries the mean quality, acceptance rate, and
delta for both policies. A cohort regresses when the candidate's mean
quality or acceptance rate is worse than the active's; the overall
regresses when any cohort does. The recommendation is `promote` (no
cohort regressed, ≥5 candidate decisions), `reject` (at least one
cohort regressed), or `insufficient` (fewer than 5 candidate
decisions). `captain policy promote <candidate-id>` prints the report.

Rollback is immediate: `captain policy rollback` activates the last
accepted snapshot. The ledger tracks `LastAcceptedSnapshot` by
timestamp, so the return path is one command, not a hunt through the
snapshot list. `FormatPromotionReport` renders the comparison table
with per-cohort regression flags.

Keep execution success, passing tests, model-assisted assessment and developer acceptance
as distinct observations. Silence is unknown acceptance, not approval. A later revert or
correction can revise the outcome without erasing the original record. Weight signals by
their provenance and relevance; do not let a worker overwrite protected checks to label
its own work accepted.

Start with simple calibrated estimates and constrained rules. Address routing selection
bias: unchosen workers lack outcomes, and historical logs alone cannot prove their
counterfactual performance. Record selection policy/propensity where available; use
randomized evaluation or opt-in bounded exploration before claiming causal improvement.
The existing exploration mechanism is a starting point, not a solved learning policy.

Freeze evaluation repositories and feedback between arms; hold out repositories/task
families to reduce leakage. Retire a holdout used for tuning. Reset or discount evidence
when model/runtime versions change, and use conservative priors for small samples.

**Exit gate.** The candidate policy meets the predeclared acceptance target and improves
cost or time per accepted task with uncertainty excluding an inconclusive result. No
important task cohort silently loses quality to improve the average. Start with a small
opt-in canary, stop on budget/scope violations or quality regression, then promote with
an auditable policy version. If evidence is insufficient, retain the existing default.

Project data stays local by default; export, retention, deletion and learning opt-out
are explicit controls. A public leaderboard is not needed for useful personal routing.

**Implementation entry points:** [ledger/statistics](../pkg/captaincode/ledger.go),
[assessment/recording](../cmd/captaincode/brain.go),
[value policy/exploration](../cmd/captaincode/brain_value.go),
[ranking](../pkg/captaincode/value.go), [performance evidence](../pkg/captaincode/perf.go).

**Ownership:** Captain captures and interprets acceptance evidence for routing. Euclid
can store attributed decisions and corrections, and independently tune retrieval using
its own evaluation corpus. Optional Trace/Atlas-style services validate receipt/mandate
evidence under their own contracts.
Neither a retrieved lesson nor a valid receipt may silently become developer acceptance.


**M5.4 status (20 September 2026), supervisor points.** The shadow gained a
second axis.

Captain's three routing shadow points - shape, leg, note route - are all
DISPATCH: asked once, before or beside the work, over a choice captain makes
at the same moment. Nothing in captain watched the floor. The stall watchdog
sees silence and kills on a clock; it cannot tell `cargo test --release` from
a loop. `/btw` and `/interrupt` both need the user to notice first.

[`pkg/captaincode/supervise.go`](../pkg/captaincode/supervise.go) adds four
nouls asked ABOUT A RUNNING WORKER, on a slow interval (90s), off the status
feed the worker already produces: `worker-stuck`, `work-off-track`,
`needs-human`, `agents-md-drift`. They are recorded and acted on by nothing,
which is the entire point: nobody has shown a decision model is accurate at
this, and captain already owns the apparatus for finding out.

Three of the four are stamped from what captain itself later observes, so the
record builds a calibration with nobody labelling rows by hand:
`worker-stuck` against whether the stall watchdog fired, `needs-human`
against whether the user interrupted, `work-off-track` against the task's
acceptance evidence, which the calibration already joins by task id.
`agents-md-drift` is asked because Euclid makes its state cheap, and left
UNCOMPARED because nothing observes it - an honest missing label rather than
an invented one.

## Build queue specs (October 2026)

Each spec gives the facts on 7 October (**Today**, with `file:line`), what to
build, the tests and the definition of done. The order and the status of each
item are in the [build queue](#build-queue-october-2026).

#### Q1. Correct stale statements (done 7 October)

Fixed in the spec pass. Docs and one code comment only:

- M3.7: five sentences are marked superseded, with a dated correction note
  before M3.8. The attempt-admission note said that measured counts do not
  reach the task budget. `Ledger.ReconcileOpenShellSpend` settles them.
- `docs/CONFIGURATION.md`: the strict-cap paragraph said that capped recovery,
  priced director calls and Shield spend on the ledger were missing. All three
  shipped in v0.3.6.
- `pkg/captaincode/openshell_budget.go`: the `costBudget` comment said that a
  stage that could need a ruling is refused. The code reserves a director
  price for each possible ruling.
- M1.3: the fixture bundle is not in this repository. M5.3: the corpus exists.

#### Q2. Advisory review: saved, counted, capped, tested without a real model

**Today**

- `advisoryHostReview` runs `claude -p --safe-mode --tools ""` after a
  successful `RunOpenShellWorkflow` (`pkg/captaincode/openshell_workflow.go:97,
  172-173`). It is on unless `CAPTAIN_OPENSHELL_ADVISORY_REVIEW=0`.
- Its text goes only into the reply: CLI stdout
  (`cmd/captaincode/openshell_solo.go:76-77`) or the HTTP body
  (`cmd/captaincode/brain_openshell.go:138-143`). `run.json` is written before
  the review runs (`pkg/captaincode/openshell.go:638-640`). The ledger does not
  keep it (`openshell_solo.go:141-159`).
- It is not an attempt, it is not charged, and a strict cost cap does not
  limit it. Every other host call under a cap reserves a price.
- It does not run after a plain solo run (`RunOpenShell`) or a recovered run.
- `openshell_review_test.go:180` is named "DisabledByDefault" but tests the
  opt-out. No test runs the review with a fake `claude`. Workflow tests that
  leave the variable unset start the real `claude` when it is on `PATH`
  (for example `:103`).
- Same file, separate defect: a mixed turn that starts with `/openshell` gets
  its own 400 text (`openshell_workflow.go:47-48`), not `MixedWorkflowRefusal`
  (`pkg/captaincode/workflow.go:389`).

**Build**

1. Run the review after every successful sandbox run that exports a patch:
   solo, workflow, team and recovered. One function, one call site, after the
   export.
2. Make the review command injectable, like the director call. Tests use a
   fake that returns fixed text. No test may start the real `claude`.
3. Count the review as one director attempt in the `CAPTAIN_MAX_ATTEMPTS`
   admission. Under a strict cap, `costBudget` reserves `openShellDirectorUSD()`
   for it. If the cap or the attempt limit cannot cover it, skip the review and
   write "advisory review skipped: <reason>" in the reply. Never refuse the run
   because of the review.
4. Save the review on the attempt record: the text (passed through
   `MaskSecrets`, cut at 16 KiB), the model, the duration, the exit status and
   any skip reason. `captain task inspect` prints the first 300 characters
   through `terminalSafe`.
5. Use `MixedWorkflowRefusal` for the mixed refusal in `openShellChat`.

**Security.** The review stays tool-less, in an empty temporary folder, with
`--safe-mode --strict-mcp-config`. Its text is untrusted model output: no code
reads it to make a decision.

**Tests**

- `TestAdvisoryReviewRunsAfterSoloWorkflowAndRecovery` (fake reviewer).
- `TestAdvisoryReviewSavedOnAttempt` (the text survives a ledger reload, masked).
- `TestAdvisoryReviewCountsOneAttempt`, `TestAdvisoryReviewSkippedWhenCapIsShort`.
- `TestNoOpenShellTestStartsRealClaude`: a `claude` on `PATH` that writes a
  marker file; the review paths run; no marker exists.
- Rename the opt-out test to what it checks.

**Done when.** The tests pass with no `claude` on `PATH` and with the trap
`claude` on `PATH`. The OpenShell section of `docs/CONFIGURATION.md` says when
the review runs, what it costs and where it is saved.

**Out of scope.** A review that blocks, applies or edits a patch.

#### Q3. Machine profile in OpenShell reports and qualifications

**Today**

- A report records the VM driver version and SHA-256
  (`examples/openshell-pilot/pilot.py:262`) and the sandbox kernel. It records
  nothing about the host machine.
- A `qualified.json` record is keyed by an `identity` that hashes the provider
  endpoint (`examples/openshell-pilot/profiles.py:123-128`). It also stores the
  model, route, checks, date, repairs, runs, compute driver and OpenShell
  version (`:197-200`).
- `qualified.json` is tracked in git. A clone on another machine inherits all
  six qualifications, but the 18 checks include sandbox denials that depend on
  the local driver.

**Build**

1. A machine profile, made by the pilot: `os`, `os_version`, `arch`,
   `cpu_model`, `memory_gib`, `openshell_version`, `vm_driver_sha256` and
   `machine_id`. `machine_id` is 16 hex characters of a random value, created
   once in `~/.captaincode/machine-id` (mode 0600). No hostname, user name,
   serial number or MAC address.
2. Every report and every new `qualified.json` record carries the profile.
3. Selection, in `profiles.py` and `pkg/captaincode/openshell_profiles.go`: a
   profile is selectable only if a 3-of-3 record from the last 30 days has the
   same `openshell_version` and `vm_driver_sha256` as this machine. Another
   `machine_id` with the same driver still selects, and the record says that
   it came from another machine.
4. Records written before this change have no profile. They stay selectable
   until they expire (30 days after 2 October), and
   `captain openshell profiles` marks them `legacy`.
5. `examples/openshell-pilot/SECOND_MACHINE.md` is the runbook for N2:
   prepare the runtime, qualify one profile 3 of 3, run one real task from a
   public repository under `CAPTAIN_STRICT=1 CAPTAIN_MAX_COST=0.50`, and bring
   the reports back. It lists what to compare: pass counts, sandbox start
   time, worker time and Shield spend.

**Tests.** Python: the profile fields exist; no report contains
`socket.gethostname()` or `getpass.getuser()`; selection refuses a driver
mismatch, accepts another `machine_id` and marks a legacy record. Go:
`TestOpenShellProfilesNeedMatchingDriver`.

**Done when.** The pilot Python tests and the Go OpenShell tests pass. The
pilot README states the rule.

#### Q4. Live OpenShell evidence

**Today.** The whole-plan attempt-cap refusal, wall-time expiry, the brain's
own stop path and the advisory review have controller or unit tests only.
Every other OpenShell feature has a live report from 2 October in
`examples/openshell-pilot/results/`. The prepared runtime from 2 October is
incomplete: its `bin/` folder is empty.

**Build**

1. Check the runtime first. `CAPTAIN_OPENSHELL_PREPARED` must name a folder
   whose `bin/`, `generated/` and `venv/` exist, and whose binaries match
   `artifacts.lock.json`. If not, set the row to
   `blocked: prepared runtime incomplete` and stop. Do not run `prepare.py`
   without the user.
2. Build `go build -o /tmp/captain-os ./cmd/captaincode`. Use
   `captain openshell`, never the live brain.
3. Run on the public numbers fixture, with the default profile and
   `CAPTAIN_STRICT=1 CAPTAIN_MAX_COST=0.25` for each run:
   - Attempt-cap refusal: `CAPTAIN_MAX_ATTEMPTS` one below the plan's need.
     Expect a refusal before any sandbox starts, and $0.
   - Wall-time expiry: a two-stage sequence with `CAPTAIN_MAX_WALLTIME=45s`.
     Expect controller cleanup, no export and a wall-time stop reason.
   - Advisory review, after Q2: one solo run. Expect the review on the attempt.
4. Write one report per run, in the existing format, as
   `results/2026-10-<day>-<name>.json`, and add a line to the pilot README.

**Done when.** Three reports exist, or the row says why not. The total spend is
below $0.75 and the reports show it. The M3.7 open-items row moves these
features from "tests only" to "passed live once".

**Out of scope.** A live run of the brain's own stop path, which needs a brain
restart. Its unit tests stay.

**Status (7 October).** Blocked at step 1. The prepared runtime under `/tmp`
links to a state folder whose `bin/` has none of the four binaries
`prepare.py` extracts (`openshell`, the gateway, the prover and the VM
driver), whose `generated/` has no gRPC stubs, and whose venv has only a
`python` link. macOS removes old files under `/tmp`. Prepare the runtime
again in a folder outside `/tmp`, with the user, then run this item.

#### Q5. A workflow gate repair or escalation is charged once

**Today**

- A gate repair reserves an attempt (`cmd/captaincode/brain_workflow.go:554`),
  calls `runWorkflowLeg`, then reconciles (`:564`). An escalation does the same
  (`:572`, `:586`).
- `runWorkflowLeg` reaches `runWorkerRerouted`, which also reserves
  (`cmd/captaincode/brain.go:1613`) and reconciles (`:1627`). So a repair can
  count twice in the task budget. No test covers it.
- The escalation reconciles `escRes.CostUSD` (`:586`). Every other path uses
  `BilledUSD()`.
- Member lines record `CallUsage` from `CostUSD` (`brain_workflow.go:629,
  750-753`). No host workflow member has a Shield commitment today, so this
  has no effect yet.

**Build**

1. Write the tests first. If a repair counts once, record that, and change
   only the escalation field.
2. Keep one reserve and one reconcile per provider call. Either remove the
   outer pair, or let the inner pair skip when the caller holds the
   reservation. Keep the budget-exhausted message at `:554-557`.
3. Use `BilledUSD()` for the escalation and for member lines.

**Tests.** `TestWorkflowGateRepairChargesOneAttempt`,
`TestWorkflowEscalationChargesOneAttemptAtBilledAmount`,
`TestWorkflowGateRepairStopsAtBudget` (the existing message still appears).

**Done when.** The tests pass. After a stubbed repair, the task's settled
attempts equal its provider calls.

**Result (7 October).** Done. The repair and the escalation reserve the
attempt, then hand it to `runWorkerReroutedHeld`, which settles it once.
Before the fix, a repair settled 2 attempts and twice its cost, and an
escalation settled 2 attempts at `CostUSD`. An escalation that finds no
stronger leg now releases its reservation (`Budget.Release`); before, it
settled an attempt with no call. Member lines use `BilledUsage`, which
labels a Shield commitment as an estimate. Tests: the three named tests,
`TestWorkflowEscalationWithNoTargetSettlesNoAttempt`,
`TestBudgetReleaseReturnsAnUnusedReservation` and
`TestBilledUsageLabelsACommitmentAsAnEstimate`.

#### Q6. Host workflow stages hand over their tree

**Today**

- Only text passes between stages: `upstream = got`
  (`cmd/captaincode/brain_workflow.go:788`, used at `:339-343`).
- A parallel stage makes its worktrees from `CurrentRevision(req.ws.Dir)`
  (`:509-512`), which is the checkout's `HEAD`
  (`pkg/captaincode/worktree.go:148-159`). A single-leg or serialized stage
  writes into the user's checkout (`:524`).
- A task has one integration slot: `setLastIntegration` (`:738`) overwrites
  `b.lastIntegrations[taskID]` (`cmd/captaincode/brain.go:1249`). Only that
  last candidate is applied, at the end (`:889-890`).
- Parallel, then parallel: stage 2 starts at `HEAD`, and its candidate
  replaces stage 1's. Stage 1's files are lost; only its diff files remain.
- Parallel, then single: stage 2 edits the checkout without stage 1's files.
  Stage 1's candidate is applied last. Any overlap fails `git apply --check`
  (`pkg/captaincode/artifact.go:482-486`), and all of stage 1 is dropped with
  one feed note (`brain_workflow.go:891-892`).
- The repository's own skill forbids this design
  (`pkg/captaincode/skills/land_parallel_agent_work.md:150-154`). No test runs
  two parallel stages.

**Build.** Reuse the method of `runSequence`
(`pkg/captaincode/openshell_sequence.go:270-434`).

1. The base is a commit of the checkout's current tree, made with a temporary
   index (`GIT_INDEX_FILE`). Uncommitted files and untracked files that are
   not ignored are in it. The user's index and checkout do not change.
2. Every stage, single or parallel, runs in worktrees made from the current
   stage base. No stage writes into the user's checkout.
3. After a stage, apply its integration candidate (clean, or ruled as in Q7)
   in a scratch worktree at the stage base. Commit that tree with
   `commit-tree`; it becomes the next stage base. Gates run in the stage
   worktree.
4. At the end, make one diff from the base to the final tree. Check it with
   `git apply --check` against the checkout, then apply it. If the user
   changed the same files during the run, do not apply: keep the patch as a
   task artifact and name the files.
5. Replace the single slot with a per-stage list on the task (stage,
   candidate digest, files landed), so `captain task inspect` shows each stage.

**Security.** Worktrees stay under the existing worktree root. Never run
`git reset`, `git checkout` or `git stash` on the user's checkout. Reuse the
patch path checks in `artifact.go`: no `.git/` paths, no symlink escapes.

**Tests** (`cmd/captaincode/brain_workflow_test.go`, stub workers)

- `TestWorkflowParallelThenParallelKeepsStageOneFiles`
- `TestWorkflowParallelThenSingleSeesStageOneTree`
- `TestWorkflowStartsFromDirtyCheckout` (the index is unchanged after the run)
- `TestWorkflowCheckoutUntouchedUntilFinalApply`
- `TestWorkflowFinalApplyRefusesConcurrentEdit`

**Done when.** The tests pass. `docs/WORKFLOW_LANGUAGE.md` describes the stage
handoff. M3.2 gets a dated status note.

**Out of scope.** OpenShell stages, which already work this way.

#### Q7. Host `/team` rules once per conflict group

**Today**

- `cmd/captaincode/brain_arbitrate.go:45-54` sends every contested worker to
  one `doArbitrate` call. `Contested()` is one flat set across all files
  (`pkg/captaincode/artifact.go:378-395`). One winner lands, and every other
  contested worker is dropped (`:416-419`).
- Example: A and B change `x.go`; C and D change `y.go`. One worker lands and
  three are dropped.
- OpenShell already rules per group (`openShellGroups`,
  `pkg/captaincode/openshell.go:1213-1258`; one ruling per group at
  `:1165-1166`). The director prompt already asks for "one whole winner per
  conflict group" (`pkg/captaincode/manager.go:580`).
- Conflict owners are recorded by leg name (`artifact.go:332`), so two workers
  on one leg show as "claude, claude".

**Build**

1. One shared `ConflictGroups` in `artifact.go`. Two workers are linked when
   their changed-file sets overlap; a group is a connected set. The host path
   and OpenShell both use it.
2. One ruling per group, in a stable order (by first file path). Each group's
   winner lands. A worker in no group lands as it is.
3. Before the first ruling, reserve one director attempt per group plus one
   retry for a malformed reply, as OpenShell does. If the budget cannot cover
   every group, rule none and keep every diff as an artifact.
4. Record owners by worker id (attempt id, or `leg#n`), not by leg name.

**Tests.** `TestTeamRulesEachConflictGroup`,
`TestTeamDisjointWorkerLandsWithoutRuling`,
`TestTeamConflictOwnersNamedByWorker`, `TestTeamRulingsFitAttemptBudget`. The
OpenShell grouping tests pass unchanged.

**Done when.** The tests pass, and `captain task inspect` shows each ruling.
With Q6, a stage's ruled result becomes the next stage base.

#### Q8. Run records keep the full tool input and every prompt

**Today**

- A tool line is cut to 80 characters (`statusMaxDetail`,
  `pkg/captaincode/progress.go:19, 25-26`). The worker log gets only that line
  (`cmd/captaincode/brain.go:1530-1531`, `cmd/captaincode/workerlog.go:71-77`).
  The full input exists where each line is built
  (`pkg/captaincode/legs.go:2495-2499` claude, `:1204-1206` opencode,
  `pkg/captaincode/codexcli.go:152` codex).
- A reroute sends the same prompt (`brain.go:1690`), but the new log keeps 600
  characters of the last user turn (`workerlog.go:57`). `lastUserTurn` stops at
  the first `\n\n[` (`brain.go:1333-1336`), so stage outputs and assignments
  are lost. The escalation prompt (`brain_workflow.go:583-584`) is never saved.
- `docs/RUN_RECORDS.md:191-199` lists both gaps.

**Build**

1. The TUI line stays at 80 characters. The worker log gets a second line,
   `input: <text>`, with the full tool input, masked by `MaskSecrets`
   (`pkg/captaincode/redact.go:398`) and cut at 16 KiB with `[cut N bytes]`.
2. Save the exact prompt that each worker receives (first dispatch, reroute,
   escalation, stage assignment) to
   `~/.captaincode/runs/<run-id>-<leg>.prompt.md`. Mask it the same way, write
   it with mode 0600, and cut it at 256 KiB with a marker. The worker log names
   the file.
3. The journal and the ledger keep what they keep today. No prompt text goes
   into them.

**Tests.** `TestWorkerLogKeepsFullToolInput` (an input longer than 80
characters is complete, and a fake key is masked), `TestReroutedWorkerPromptSaved`,
`TestEscalationPromptSaved`, `TestPromptFileMode0600`.

**Done when.** The tests pass. `docs/RUN_RECORDS.md` replaces the two gaps with
the new files.

#### Q9. One slash namespace

**Today**

- The TUI refuses an unknown leading `/word` (`plugin/commands.ts`,
  `OPENCODE_WORDS` at `:11`). The brain does not, on `main`: that change is
  commit `fbbb339` on the unmerged branch `unknown-slash-brain` (`UnknownSlash`,
  `opencodeWords`; 4 files, 222 lines).
- Both opencode word lists are kept by hand, and no test compares them. The
  3 October review found 20 opencode palette words missing (for example
  `mcps`, `skills`, `warp`, `move`, `diff`, `debug`). So `/skills <text>` is
  refused as unknown.
- `GET /v1/commands` returns Captain words only
  (`cmd/captaincode/brain.go:226-228`).
- `defaultCommands()` (`pkg/captaincode/initcfg.go:85-121`) writes no opencode
  command for 18 Captain words: `adi auto cheap context det fast help jev local
  noslop open parallel private q run wf wfrun workflow`. `/q` collides with the
  `/exit` alias `q`. A bare `/help` opens opencode's dialog.
- `/jev <task>` is not refused. It passes the TUI gate, `/v1/models` leaves
  `jev` out (`cmd/captaincode/brain_openai.go:1255-1257`), and the turn runs on
  automatic routing with `/jev` still in the text. `docs/CONFIGURATION.md`
  ("Decision legs: jev") says that it is refused.

**Build**

1. Bring in `fbbb339` without a commit (`git cherry-pick --no-commit fbbb339`),
   and resolve it against the current `brain_openai.go`.
2. One list, in Go (`pkg/captaincode/hoist.go`). Update `opencodeWords` to the
   palette names and aliases of the pinned opencode version, and write that
   version in a comment. `GET /v1/commands` returns
   `{"commands": [...], "opencode": [...]}`. The plugin uses the brain's
   `opencode` list, and keeps its own list only for when the brain is down.
3. `TestOpencodeWordListsMatch`: a Go test reads `plugin/commands.ts` and
   compares its fallback list with the Go list.
4. Register a pass-through command (`/word $ARGUMENTS`) for each Captain word
   that can start a turn. Leave out `help` (a bare `/help` stays opencode's
   dialog, and `/captain` is Captain's cheat sheet), `q` (the `/exit` alias)
   and decision legs that refuse a turn (`jev`, `local`). Write the reason in
   a comment.
5. The brain refuses `/jev <task>` with the text that `/v1/route` uses
   (`cmd/captaincode/brain.go:2491-2493`).

**Tests.** The tests from `fbbb339`, `TestOpencodeWordListsMatch`,
`TestDefaultCommandsCoverTurnWords`, `TestJevTurnRefused`, and
`plugin/commands.test.ts` for the new response field.

**Done when.** The tests pass. `docs/TUI.md` lists the palette entries and the
`/help` and `/q` rules. The `/jev` sentence in `docs/CONFIGURATION.md` is true.
A TUI gets the plugin change when it restarts; the brain change waits for a
brain restart.

#### Q10. A new Euclid MCP server ends when its parent or its folder is gone

**Today**

- `captain euclid mcp` exits only when stdin closes or a line is longer than
  4 MiB (`cmd/captaincode/euclid_mcp.go:308-318, 358-360`). It has no parent
  check, no idle limit and no maximum lifetime.
- On 7 October: 24 processes, about 735 MiB resident. All parents are alive.
  One `opencode serve` holds 9 of them (ages from 1 minute to 18 hours). The
  oldest process is 3 days and 14 hours old. 6 of the 24 run in a folder that
  no longer exists, such as a removed worktree.
- The user asked not to stop these processes, because other TUIs use them.

**Build.** New processes only. Nothing signals a running process.

1. At start, save the absolute working folder and `os.Getppid()`. Every 60
   seconds, between requests: if the folder no longer exists, or the parent
   pid changed, exit 0. A request in progress finishes first.
2. `CAPTAIN_EUCLID_MCP_IDLE` (default off; for example `30m`): exit after that
   long with no request. It is off by default, because OpenCode may not
   restart a server it lost.
3. `captain doctor` adds one read-only line: the count and total resident
   memory of `captain euclid mcp` processes, and how many run in a folder that
   is gone.

**Tests.** `TestEuclidMCPExitsWhenFolderRemoved`,
`TestEuclidMCPExitsWhenParentChanges` (inject the clock, ppid and stat
functions), `TestEuclidMCPIdleOffByDefault`, `TestEuclidMCPIdleExit`,
`TestDoctorCountsEuclidMCP` (fake process list).

**Done when.** The tests pass. `docs/EUCLID.md` states the lifetime rules. The
change applies when OpenCode next starts a server from the new binary.

#### Q11. M1 pilot: blind review without arm names

**Today**

- The harness exists: `captain eval validate|verify|plan|run|report|review`
  (`cmd/captaincode/eval_cmd.go:22-41`). `docs/eval/pilot-12.json` has 12
  tasks, 4 arms and 3 repeats. Two tasks are blinded.
- The blinding leaks. The snapshot folder name contains the arm name
  (`pkg/captaincode/eval.go:374`), and `captain eval review` prints that path
  to the reviewer (`pkg/captaincode/eval_review.go:74`,
  `cmd/captaincode/eval_cmd.go:268-269`). The result JSON stores `arm` next to
  `arm_alias` (`eval.go:257-258`).
- Every task points at `docs/eval/fixtures/captainfix`, which is not in this
  repository (see the M1.3 correction). `captain release check` requires the
  bundle (`pkg/captaincode/release.go:176`).
- `BuildReleaseReport` holds the manifest, the checks and the compatibility
  table, and no evaluation results (`release.go:195-212`).
- The 15 September run recorded 0 charges in all 144 results, because the
  brain it ran against had no accounting.

**Build**

1. Snapshot folders use the alias: `<task>.<alias>.<repeat>-`.
2. `captain eval review --export <dir>` writes a review packet: for each
   execution, the alias, the diff and the check output. No arm, model or leg
   name in any file name or content. The alias-to-arm key goes to a separate
   file, mode 0600, outside the packet.
3. `captain release report --eval <results.json>` adds an evaluation section:
   for each arm, acceptance by checks and by review, time and cost. When any
   run has unknown usage, print "at least $X; N runs unknown", never a total.
4. `captain eval run` refuses a brain that records no charges (probe one stub
   call first), so a run cannot repeat 15 September.

**Tests.** `TestEvalSnapshotNamesUseAlias`, `TestReviewPacketHasNoArmNames`
(search every packet file for each arm, leg and model name),
`TestReleaseReportEvalSection`, `TestReleaseReportNoTotalWithUnknownUsage`,
`TestEvalRunRefusesBrainWithoutCharges`.

**Done when.** The tests pass. `docs/eval/README.md` describes the packet and
the key file. N4 can start.

**Out of scope.** Publishing the fixture bundle and running the pilot (N4).

#### Q12. Role economics counts the M5.1 verdict

**Today.** `RoleEconomics` (`pkg/captaincode/role_econ.go:81`) counts a task as
accepted when its state is `StateSucceeded` (`:107`). A reviewer rejection or
a later regression (`pkg/captaincode/outcome.go`) does not count against it.

**Build**

1. Accepted means outcome status `accepted`. `rejected` and `regressed` are not
   accepted.
2. A finished task with no outcome, or with `pending`, is "unreviewed". Report
   `finished`, `accepted`, `rejected` and `unreviewed` for each group. Cost and
   time per accepted task use accepted tasks only, and the report gives the
   number of unreviewed tasks.

**Tests.** `TestRoleEconomicsUsesVerdict`: four tasks (succeeded and accepted,
succeeded and rejected, succeeded with no outcome, failed).

**Done when.** `captain roles` shows the four counts. M5.3 gets a dated status
note.

#### Q13. Outcome commands in the TUI

**Today.** The CLI records verdicts (`captain outcome <task> review
accept|reject`, `correction`, `regression`;
`cmd/captaincode/outcome_cmd.go:188-239`). The brain serves
`GET/POST /v1/outcome` (`cmd/captaincode/brain.go:208-209`,
`outcome_cmd.go:29-103`). The TUI plugin has no outcome command. It does not
know the task id of a turn: only OpenShell replies send `X-Captain-Task-ID`
(`cmd/captaincode/brain_openshell.go:184-185`).

**Build**

1. The brain sends `X-Captain-Task-ID` on every chat completion that creates a
   task.
2. Plugin words, handled out of band like `/btw` and never sent to a model:
   `/accept [note]`, `/reject <reason>`, `/correction <minutes> [reason]` and
   `/regressed <reason>`. Each acts on the last task that this session started,
   and shows the brain's answer in one line.
3. The reviewer is `tui:<OS user>`. It is stored only in the local outcome
   record.
4. The sidebar shows the outcome of the last task: pending, accepted, rejected
   or regressed.
5. Add the four words to the slash namespace (after Q9).

**Tests.** Plugin: word parsing, the POST body, and the errors for no task and
an unknown task. Go: `TestChatCompletionSendsTaskID`,
`TestOutcomePostFromPluginShape`.

**Done when.** The tests pass. In an in-process brain test, an accept from the
plugin's request changes `captain outcomes <task>` to accepted. `docs/TUI.md`
documents the four words.

#### Q14. `/btw` reaches a running codex worker

**Today**

- Each codex turn is a new `codex exec --json` process
  (`pkg/captaincode/codexcli.go:73-74`, started at `:242`) — the exec
  transport as it stood when this section was written, and what
  `CAPTAIN_CODEX_TRANSPORT=exec` selects today.
- A `/btw` for a running codex worker using exec runs as the next turn
  (`cmd/captaincode/brain_btw.go:160, 246-249`); the app-server transport
  takes it mid-turn.
- The installed `codex-cli 0.156.0` has `codex app-server`, marked
  experimental. It speaks JSON-RPC over stdio by default and can write its
  schema (`generate-json-schema`). Its binary names `thread/start`,
  `turn/start`, `turn/steer` (with an `additionalContext` field),
  `turn/interrupt` and `turn/completed`. The event shapes in
  `codexcli.go:89` were recorded against 0.153.4.

**Build**

1. `CAPTAIN_CODEX_TRANSPORT` selects the transport: app-server is the
   default (dq-261117-5008de, 17 November 2026), `exec` opts back into
   `codex exec`.
2. One `codex app-server` process per worker turn, on stdio only:
   `initialize`, `thread/start` (the same model, effort, folder, sandbox mode
   and approval policy as the exec path), `turn/start` with the prompt, then
   read events until `turn/completed`. Map the events onto the existing
   `Result` fields: text, split token counts, and the thread id as the session
   id.
3. Register the worker with `steer.Attach`. A `/btw` sends `turn/steer` with
   the note. If the server refuses it, the note runs as the next turn, and the
   reply says why.
4. Cancel: `turn/interrupt`, close stdin, then the existing process-group kill
   after the grace period.
5. Version gate: write the schema into a temporary folder, and check the method
   and field names that this transport uses. If one is missing, use `exec`,
   and `captain doctor` says why. A test fixture pins the names.

**Security.** The sandbox mode and approval policy are never weaker than with
`exec`; a test compares them. No `--listen` socket. Each JSON line is bounded
(16 MiB). Unknown notifications are ignored.

**Tests.** A fake app-server script (JSON-RPC over stdio): a normal turn, a
steer during the turn, a refused steer, an interrupt, a malformed line (worker
error, no hang), and settings parity with `exec`.

**Done when.** The tests pass with app-server selected, and the exec tests set
`CAPTAIN_CODEX_TRANSPORT=exec` themselves now that it is the opt-out rather
than the default. `capability.go:130`, the `/btw` section of `docs/TUI.md` and
`docs/CONFIGURATION.md` describe the transport and its opt-out. M3.8 gets a
dated status note. Done 15 November 2026 (transport) and 17 November 2026
(default flip, dq-261117-5008de).

**Out of scope.** Reusing one thread across turns. (Making `app-server` the
default was out of scope until `TestLiveCodexAppServer` qualified it live on
17 November 2026; dq-261117-5008de then closed it the same day.)

#### Q15. Host certification runs its dynamic gates; editor MCP recipe

**Today**

- The Go helpers exist: `pkg/captaincode/host_adapter.go` (interface `:49`,
  lifecycle `:145-246`, `CertChecklist` `:272-377`), `host_pi.go`,
  `host_jido.go` and `host_editor.go`.
- `captain host` offers `pi`, `jido` and `cert`
  (`cmd/captaincode/host_cmd.go:35-44`). There is no `captain host editor`.
  `cert` runs four static checks (`:145-168`). The dynamic gates (cancel during
  execution, recover after a restart, refuse a conflicting retry, keep the root
  budget, deny scope widening) never run.
- No host has a drop-in package.

**Build**

1. Run the five dynamic gates in `go test`, against an in-process brain with
   stub workers.
2. `captain host cert --dynamic --brain <url>` runs the same gates against a
   brain that the user names. It refuses `127.0.0.1:14097` unless
   `--allow-live-brain` is given, because the gates cancel and restart work.
3. `captain host editor config <cursor|vscode|zed>` prints the MCP server
   entry for `captain task mcp`, with the absolute binary path. This is the
   M4.5 choice: editors that already speak MCP, with no extension to package.

**Tests.** `TestHostCertDynamicGates`, `TestHostCertRefusesLiveBrainByDefault`,
`TestHostEditorConfigJSON` (valid JSON, an absolute path, one server entry for
each editor).

**Done when.** The tests pass. The M4.3-M4.5 status names the gates that pass
in-process. `docs/TASK_MCP_CONTRACT.md` has the editor recipe.

**Out of scope.** The Pi and Jido packages (N5).

#### Q16. Measure the small-call changes

**Today**

- Both director prompts state the `cheap-capable-v1` rule
  (`pkg/captaincode/manager.go:160-162, 472`). Decisions record
  `chosen_frontier`, `preference` and `tie_policy`
  (`pkg/captaincode/decision.go:76-78, 150-156`). No command in this
  repository reads those fields.
- No code reads `examples/evals/abstention.json`. The local probe requires the
  answer `CANNOT_TELL` (`pkg/captaincode/local.go:334`), but that file expects
  an empty answer.
- `CAPTAIN_EUCLID_TOOL_PROFILE=lean` is passed to CLI workers
  (`pkg/captaincode/euclid_engine.go:296`), but not written into the OpenCode
  MCP entry (`pkg/captaincode/initcfg.go:874`). `EfficiencyRecord.Schema`
  (`pkg/captaincode/efficiency.go:28`) is never filled.

**Build**

1. `captain why --share [--days 7,30]`: the frontier share of automatic
   decisions in each period, from the decision records. Exclude explicit
   preferences, forced models and lanes. Print the sample sizes and the first
   date on which the rule appears in the records.
2. One abstention rule: `abstain: true`, an answer that is empty or
   `CANNOT_TELL`, and no citations. A test loads
   `examples/evals/abstention.json` and scores both probes with the local
   scorer.
3. When `CAPTAIN_EUCLID_TOOL_PROFILE` is set, write it into the OpenCode MCP
   entry. Fill `EfficiencyRecord.Schema` from the routing event's
   `tool_schema`.

**Tests.** `TestWhyShareExcludesExplicitChoices`,
`TestAbstentionFixtureScoresBothProbes`, `TestInitWritesEuclidToolProfile`,
`TestEfficiencyRecordCarriesSchema`.

**Done when.** The tests pass. `docs/SMALL_CALLS.md` names the command. W1 can
start to count.

#### Q17. Qualify a local helper model and measure it (blocked: N1)

After N1, run `CAPTAIN_LOCAL_MODEL=<name:tag> captain local qualify`
(`cmd/captaincode/local_cmd.go:25-39`): 3 rounds of 9 checks, and all 27 must
pass. The record goes to `~/.captaincode/local-qualified.json`. If it passes,
the user sets `CAPTAIN_LOCAL_TASKS=classify,title` for 7 days. Then report the
latency, the failures and the classify results from the routing events in
`docs/SMALL_CALLS.md`. If it fails, record which checks failed and stop. Coding
turns stay off the local helper.

#### N1. Install a local model runtime (needs you)

Install Ollama from its official source, pull one candidate model, and set
`CAPTAIN_LOCAL_MODEL`. The 5 October review suggested a 27B dense model at Q8,
or a mixture-of-experts model near 100B at Q4, on this 128 GB machine. Captain
does not install software for you.

#### N2. A second machine (needs you, after Q3)

Follow `examples/openshell-pilot/SECOND_MACHINE.md` and bring the reports back.
The loop then adds them to the pilot README and the M3.7 open-items row.

#### N3. OpenShell #3940 (blocked: maintainer)

The PR stays closed until a maintainer vouches in discussion #4079. After the
vouch, the author reopens it (`gh pr reopen 3940 -R NVIDIA/OpenShell`) and adds
a DCO sign-off comment. After an OpenShell release with the fix, the loop
moves the pin in `artifacts.lock.json` past v0.1.2, removes the `--vm-driver`
step from `prepare.py:50-53, 84-91`, requalifies every default profile 3 of 3
and updates the pilot README.

#### N4. M1 evidence (needs you, after Q11)

Three decisions:

1. Publish the fixture bundle and `setup.sh` in this repository, after
   `captain leakcheck` passes on their content.
2. Approve the spend for 144 executions against a brain that records charges.
   Estimate it from the token counts of the 15 September run first.
3. Review the blinded executions from `captain eval review --export`.

The loop then writes the M1.4 baseline report and the M1.5 dated evidence
report, and Q12 gives M5.3 its numbers.

#### N5. Pi and Jido packages (needs you)

Pi needs an npm package and Jido a hex package. Each needs a toolchain on this
machine and a registry account. Choose the first host; the loop then builds an
in-repository package that passes the Q15 gates.

#### W1. Frontier share before and after `cheap-capable-v1` (done)

This needs Q16, and 7 days of automatic turns on a brain built from v0.3.8 or
later (`built` in `GET /v1/health`). Then compare `captain why --share
--days 7,30` with the early October figure (55-60% of attempts on frontier legs),
and record the result and the sample sizes in `docs/SMALL_CALLS.md`. A drop
alone proves nothing: compare acceptance and repair counts as well.

**Readout, 28 November 2026.** The share is 0/20 automatic decisions in 7 days
and 6/1,380 since 7 October. Only 12 automatic decisions before 7 October carry
a frontier mark, so the October figure has no match in the same unit. Labeled
director acceptance fell from 95.3% (306/321) to 74.1% (137/185) while the cost
per accepted task fell from $2.34 to $0.87. Most turns now name a lane or a
model, so automatic routing is rare. The result does not support a further
routing change. The tables are in `docs/SMALL_CALLS.md`.

#### D1. Host edit, then sandbox stage (deferred)

Build it only when a real task needs a host edit before a sandbox stage. The
constraints from 5 October still apply. The VM sees only a pinned commit, so
the host diff must become a labelled commit in the snapshot repository. The
result is two patches: host-written, and sandbox-verified. The checkpoint
binds the hash of the host patch. If the user rejects the host patch, the
sandbox patch may not apply. A sandbox result never feeds a host agent.

#### P1. Trailing time window for leg statistics (proposed)

`Ledger.Stats()` (`pkg/captaincode/ledger.go:270-284`) reads every event with
no time filter. Its only bound is the 500-event buffer (`:407, 452-453`). It
feeds `ValueRank` (`pkg/captaincode/value.go:164-171`), reroutes and planning.
Proposal: `CAPTAIN_STATS_WEEKS` (default 2) filters the events by time before
aggregation. Below a minimum sample per leg, use the full buffer, and
`captain why` says so. Fairness over the turns where a leg was available is a
second step. This needs your go.

#### P2. `captain task explain <id> --html` (proposed)

One self-contained HTML file per task: the route decision, workers, stages,
gates, rulings, charges and changed files. No external assets, and every value
HTML-escaped. `captain task` has no `explain` subcommand today
(`cmd/captaincode/task_cmd.go:33-51`). This needs your go.

#### P3. `captain wf import` (proposed)

The design is in `docs/ORCHESTRATION_MAPPING.md:136-149`: read a LangGraph
topology (`get_graph().to_json()`) and a node map, and print a Captain program
without running it. Refuse stages wider than 4 legs and graphs that are not
series-parallel. This needs your go.


#### P4. A "needs you" inbox (proposed)

Source: Agentbox (`agentbox.ac`, GPL-3.0), a Mac app that collects the chats
of several coding agents into one inbox. An agent stays quiet until it needs
a decision. Do not copy its code: the license is GPL-3.0.

Today the TUI shows every turn and every `/repeat` round. The dashboard has a
"Needs you" list, but it is rebuilt every 5 minutes and holds suggestions,
not waiting turns. Proposal:

- A turn is "waiting" when it ends on a confirm line (OpenShell `confirm`), a
  refused gate after its repair, a conflict with no usable ruling, a guard
  refusal, or a round that `/repeat` stopped for the user.
- `GET /v1/inbox` lists waiting turns across folders, oldest first, with the
  task id and one line. A TUI panel shows the count. `captain inbox` prints it.
- A macOS notification is opt-in (`CAPTAIN_NOTIFY=1`), says only the folder
  and the reason, and never includes model output.

Test: each waiting reason adds one entry; an ended or answered turn removes
it; a second TUI in another folder sees the same list. This needs your go.

#### P5. An optional tool-marketplace MCP (proposed)

Source: Monid (`monid.ai`), one MCP server, CLI or skill that finds and runs
third-party tools (search, scraping, voice, email) and bills one balance. The
tool count on its site was not checked against a live account.

Today a worker gets only the MCP servers in its config. Captain writes the
Euclid entry itself (`pkg/captaincode/euclid_engine.go:320`). Each other
server is set up by hand. Proposal, opt-in only:

- `captain tools add monid` writes the server entry. The key lives in
  `~/.config/captain/env`, never in a repository.
- Each call is charged to the task budget through the ledger, at the price
  the server reports. A call with no price is unknown, never zero.
- Tool arguments leave the machine. Shield masks secrets in them before the
  call. A strict privacy setting refuses the server.
- Workers in OpenShell do not get it.

Before the build: test 10 tools on a live account for price, latency and
errors, and read the terms for data retention. This needs your go and an
account.

#### P6. Fine-tuning as a delegated task (proposed)

Source: Brewery AI (`github.com/empero-org/brewery-ai`), a console agent that
guides a fine-tune: goal, hardware, base model, data, settings, training,
test, publish. Its settings come from tested recipes, not from the model. It
asks before it spends, installs or publishes. The license is a custom MIT
variant with a revenue limit. Read it before any packaging.

Proposal: no new leg. A `/team` or program step can start Brewery as an
external command in a scratch folder, with its own confirm steps intact. The
worker guard already refuses a publish the user did not ask for. Captain
records the run, its spend and the output path. Captain does not run the
training on a remote GPU by itself.

Use case: train the P7 router, or a small-call helper for Q17. This needs
your go, and a hardware or GPU budget.

#### P7. A routing dataset and an offline router evaluation (proposed)

Decision dq-261116-9b3a84 (16 November 2026): user chose option a, P7 dataset export - Build only step 1: join routing decisions and outcomes without prompt text; no routing change. The open question on the next optional roadmap item is now closed.

Decision dq-261116-a61645 (16 November 2026): user chose option a, P7 step 2 - Split the exported dataset by date and score the current hand priors and director on acceptance rate and cost per accepted task; no routing change, no spend. The open question on the next optional roadmap item is now closed.

Decision dq-261117-f0191b (17 November 2026): user chose option a, P7 step 3 - build the offline shadow router over the exported dataset; no routing change, no spend. The open question on step 3 is now closed.

Source: the multi-harness reinforcement-learning talk (Hugging Face, Kernel
Panic Madrid, October 2026): run one task through several harnesses, keep the
preference, train a router on it.

Today `routing.jsonl` (`pkg/captaincode/journal_routing.go`) records each
decision and its candidates. Verdicts are in the outcome records
(`pkg/captaincode/outcome.go`), and conflict rulings name a winner per group
(Q7). Nothing joins them. Proposal:

1. `captain why --export dataset.jsonl` joins decision, task class, leg,
   gate result, repair count, billed cost and verdict per attempt. Prompt
   text is not exported; a hash and the class stand in for it.
2. A held-out split by date. Score the current hand priors and director on
   it first: acceptance rate and cost per accepted task.
3. A trained router runs only in shadow, beside the director, until it beats
   that baseline on the held-out split and on 7 days of shadow turns. It
   never changes a route the user typed.

Step 1 needs no model and can start after Q8. Steps 2 and 3 needed your
go; both are now chosen (dq-261116-a61645, dq-261117-f0191b).

**Step 1 delivered 16 November 2026.** `captain why --export <file>` (or
`-` for stdout) writes one JSON row per attempt from `BuildRoutingDataset`
in `pkg/captaincode/routing_dataset.go`; the command is
`cmd/captaincode/why_export.go`. Each row carries: task id, prompt SHA-256,
class, domain, path, shape, tie policy, attempt and attempt total, repair
count, the decision's chosen leg, this attempt's leg, effort, frontier flag,
gate result (the task's last `gate:` check: pass, fail or none), run
outcome, verdict, quality, this attempt's cost and cost status, the task
cost when the charge log still holds it, and the settlement with its label
and decided-by. No field holds free text: no prompt, task label, rationale,
error, reason or file path. A fan-out's aggregate event has no leg, so it
becomes no row and cannot count its cost twice. A task settled by silence
exports `settled` with an empty label, because silence is not a label
(`RoutingSample.Labeled`). The file is created 0600, its parent 0700, and an
existing path is refused with `O_EXCL`, so a symlink cannot redirect the
write. The one refused flag combination is `--share` with `--export`.

**Evidence.** Nine package tests and four command tests cover the join,
the digest, the decision-only row, the event-only row, gate results, the
silence label, file mode, file refusal and stdout streaming. `go vet ./...`
and `gofmt -l pkg cmd` are clean, and `go test ./... -count=1` exits 0 across all
five packages (`pkg/captaincode` 261.5 s; `cmd/captaincode` passes inside the
same run). A live export on the
development Mac wrote 3,755 rows for 3,423 tasks: 2,603 rows carry a 64-hex
prompt digest over 2,142 distinct digests, 495 rows carry a label (434
accepted, 61 rejected), 4 rows record a failed gate, and no row holds a
field outside the schema. A second export to the same path exits 1 with
`routing dataset already exists`. The build benchmark over 400 samples
(1,200 rows) measures 388.7-393.7 microseconds, 2,226,476 B and 2,412
allocations per run on the development Mac.

**Limits read from that export.** `task_cost_usd` was populated on 13 rows:
the ledger's charge log is bounded at 4,000 rows, so older tasks no longer
carry their cost. Per-attempt money comes from the run event instead (2,828
measured, 406 estimated, 465 unknown; 56 rows are unrun and state no cost
status). The exporter reads the whole journal and holds its rows in memory,
the same read `captain why --share` does, so a very long history wants the
date window that step 2 defines. The export is a read: no model call, no
routing change, and no label invented for a task nobody judged.

Step 2 (the held-out split by date) is delivered below; step 3, the
offline shadow router, is chosen by dq-261117-f0191b.

**Step 2 delivered 16 November 2026.** `captain why --score <file>` (or
`-` for stdin; `cmd/captaincode/why_score.go`) reads a dataset that
`--export` wrote and prints the split report. `--cutoff YYYY-MM-DD` names
the split date in UTC; without it, the first 70% of the observed time span
is the scoring split and the rest is held out, and a dataset that spans one
day or less asks for an explicit date instead of inventing a split. A
cutoff that empties either side is refused with both row counts. The
scoring lives in `pkg/captaincode/routing_score.go`: per split, the
director's overall acceptance rate and cost per accepted task, a per-leg
table (attempts, tasks, labeled, accepted, acceptance rate, cost per
accepted task, prior), and the hand priors' concordance with the observed
acceptance order over judged leg pairs.

Attribution rules, so the numbers mean one thing: a task's verdict is its
last settled label; per-leg verdicts attribute to the leg of the final
attempt; a leg's cost is the sum of its own attempt costs on tasks that
ended accepted, so a repair chain that switched legs charges each leg only
its own attempts; the split's overall cost uses the task total, with the
ledger's billed figure as the fallback when no attempt cost exists; and
pending or regressed labels count as unlabeled. The command refuses every
flag combination with `--share` or `--export`, a malformed or empty file
fails with its line number, and nothing in the path writes, calls a model
or changes routing.

**Step 2 evidence.** Four package tests cover the split boundary, the
default 70% cutoff (including the one-day refusal), the verdict and cost
attribution (two legs on one accepted task each pay their own attempt,
billed fallback, unlabeled tasks count nothing), and the prior concordance
pairs; four command tests cover the flag refusals, the cutoff parse, the
file reader's failure modes and the report's split, cost and refusal
lines. `go test ./pkg/captaincode -count=1` (230.8 s), `go test
./cmd/captaincode -count=1` (344.1 s), `go vet` and `gofmt` pass. A live
run on the development Mac scored a fresh 3,760-row export: the default
cutoff fell on 2026-10-31, the scoring split held 3,022 tasks (89.9%
acceptance over 473 labeled, $1.9528 per accepted task, priors concordant
on 35 of 83 judged leg pairs), and the held-out split held 407 tasks with
only 9 labeled verdicts - the outcome commands landed 15 November, so the
held-out window's verdict coverage is thin and its figures are indicative,
not a baseline yet. Step 3, the offline shadow router, is chosen by
dq-261117-f0191b (17 November 2026) and is delivered below.

**Step 3 delivered 17 November 2026.** `captain why --shadow <file>` reads the
same export as `--score` (`cmd/captaincode/why_shadow.go`), splits it by the
same date rule, and evaluates three policies through `EvaluateShadow` in
`pkg/captaincode/routing_shadow.go`. `director` is the decision's own pick on
each task. `prior` is the hand-prior table, ranked per domain, so it stands
for today's fixed knowledge rather than anything fit. `learned` fits on the
scoring slice only: per-domain leg statistics counted from accepted and
rejected verdicts, with a leg needing `ShadowMinLabeled = 3` settled tasks
before it is eligible and the prior rank as its fallback below that bar. The
held-out slice never trains anything, and `ShadowRouter.Legs` /
`Predict` state the legs and picks so a test can prove the leakage. Verdicts
and money reuse `--score`'s attribution (a task's verdict is its last settled
label; a policy's cost per accepted task is that policy's own attempt costs on
tasks it routed), so the two commands can be read side by side.

The table says what an offline record can and cannot show. `agree` is how often
the policy picked the director's leg; `covered` says how often its pick ran at
all, split into `first` and `later` (a repair that reached it); `unrun` and
`unpick` separate a leg that did not run from a task the policy had no leg
for; `try-ok` is the settled attempts over the attempts of the picks it covered
(a run that failed outright can hide behind an accepted label); and `pair-order`
is ranking accuracy over the observed ok-versus-fail preferences inside one
task, printed with the number of judged pairs so a `0% (1)` cannot be read as
a rate. The head-to-head below the tables counts only held-out tasks where the
policy and the director chose different legs and both of those legs ran, and
`ShadowClaimMin = 10` of them is the bar for a claim: under it the report
prints `no claim: N held-out task(s) where the shadow and the director chose
different legs and both ran, 10 needed` instead of a percentage of nothing,
and over it one raw-count line per policy with no significance test. `--shadow` refuses `--share`, `--export`
and `--score`, and the path reads rows and prints a string: no model call, no
file write, no route changed.

**Step 3 evidence.** Eight package tests cover the split train/holdout rule,
the learned pick and its fallback below the floor (out-of-slice legs can never
be picked), eligible-over-thin ranking, the coverage/position/verdict columns,
the head-to-head's own-outcome rule, cost attribution to the pick's own
attempts, the claim minimum, and prediction with no training data; four command
tests cover the flag refusals, the report, the empty/one-day/empty-slice
refusals and the default cutoff rule. `go test ./pkg/captaincode -count=1`,
`go test ./cmd/captaincode -count=1`, `go vet ./...` and `gofmt` are green.
`BenchmarkEvaluateShadow` (500 training and 300 held-out tasks, two legs)
measures 2.13-2.28 ms per evaluation, 1,695,440 B and 18,398 allocations over
three runs on the development Mac, so the whole report is cheap enough to run
after every export; the live 3,816-row run prints in 0.19 s end to end.

**Step 3 read on real data (17 November 2026).** The live export holds 3,816
rows over 3,475 tasks with a leg (3,419 of them with a run) and 496 labels
(436 accepted, 60 rejected). The default cutoff falls on 2026-10-31: 3,022
training tasks over 19 legs and 4 domains, 453 held-out. On the training slice
the director covers 2,939 tasks at 90.3% acceptance (417 of 462 labeled) and
$1.9902 per accepted task; the learned policy agrees on 652, covers 650, and
its picks' attempts are 650 ok of 650. On the held-out slice the director
covers 432 of 453 with 10 labeled (60.0%), the hand priors agree on 40 and
cover 40 of them (413 unrun), the learned policy agrees on 59 and covers 60,
and their own attempt counts read 73/73, 85/85 and 712/712 ok. Both
head-to-head rows are 0 tasks, so the claim line reads `no claim: 0 held-out
task(s) where the shadow and the director chose different legs and both ran,
10 needed`.

That zero is the finding, not a bug: the journal contains 16 multi-leg tasks
in total, one task where two legs split ok-versus-fail (`claude ok`,
`codex-cli fail`, inside the training slice), and no such task at all after
2026-10-31, while the selective-outcome cache holds the verdicts of tasks the
agent finished. A different pick and the pick the director made rarely both
ran on one task, and `unrun` shows the effect: on held-out, 393 learned picks
and 413 prior picks never ran, so the comparison has nothing to compare them
against. Offline fitting can carry the baseline numbers above; it cannot
manufacture the counterfactual. The measured next step is therefore live
shadow turns for 7 days - record what each policy would pick beside the
decision (`ShadowDecision` already writes such a record for the triage
sidecar), let the runs settle, then re-run this same report over the joined
rows. No routing change, no spend, same claim bar.

#### P8. A roadmap board and a brief after every n runs

Decision dq-261129-039681 (29 November 2026): user chose option a, Context and stop - each /repeat round starts from the brief; the loop stops and says why when every open item waits for you, is blocked or is only proposed; a new /repeat overrides. The open question on step 3 is now closed.

Source: the user's own prompts. On this machine and a second one, about 50
prompts in 58 days ask where the work stands ("where are we at in the
roadmap?", "what's left to build?"). They fall on about 25 of those days. The
figure is a pattern count over the run history; a second count with another
pattern found about 30 such prompts on one machine alone. Each one starts a
worker that reads the roadmap again (median 2 minutes, about 3 hours in
total) and returns text that links to nothing. Two of those answers said that
a fleet step waited for a decision the plan records as closed: an answer
that is derived again each time drifts from the records. In the same period each `/repeat`
round starts by reading the plan to choose its next step, and nothing checks
that the rounds move the plan: about 120 rounds went to one hardening sweep
before a status question showed it.

The records that answer the question exist already: the roadmap tables, their
git history, the decision register and the run journal. P8 joins them.

**Step 1, the captain side (built 29 November 2026).**

- `pkg/captaincode/roadmap.go` reads status tables and lifecycle matrices and
  places each row in one of five columns. A status with no state word is
  placed and marked unclear. A table with IDs and no status column is named,
  not guessed at.
- `pkg/captaincode/roadmap_board.go` adds each item's column history from the
  document's commits, the references its row and section name (decisions,
  commits, documents, files), the files of commits that name its ID, the open
  decisions (an open question moves the item it names to human review) and
  the runs that name it.
- `pkg/captaincode/roadmap_brief.go` writes the brief of the last n runs and
  flags drift: no item moved, runs that name no item, runs in one folder or in
  another repository, nothing left to build without the user, a stale
  on-going item.
- `captain roadmap` prints the board and the brief; `--json` carries
  `"schema": "captain.roadmap.v1"`. `/roadmap` answers in the TUI.
- The brain writes a brief after every `CAPTAIN_BRIEF_EVERY` runs (default 5)
  and at the end of each `/repeat` loop. The compaction leg may add up to
  five sentences (`CAPTAIN_BRIEF_NARRATIVE`). Briefs are saved in
  `~/.captaincode/briefs`, mode 0600.

**Step 4, the roadmap summary (on main, 6 December 2026).** A board
of several hundred rows did not tell its owner what was going on, and a
summary kept by hand goes stale. Captain now writes
`.captaincode/roadmap-summary.md`: the big picture, done recently, next, the
threads, and one note per item.

- `pkg/captaincode/roadmap_summary.go` reads and writes the format the board
  page reads, merges a model's answer into the file (a card needs an item on
  the board, a link needs an item or a card, old cards stay), and gathers the
  facts of one refresh: the items to write, the runs and commits since the
  summary last changed, the roadmap's opening and the open decisions.
- The brain refreshes the summary after every `CAPTAIN_SUMMARY_EVERY` runs
  (default 10) on the board it builds for the brief, in the background, one
  repository at a time. `captain roadmap --summary` asks for it now
  (`POST /v1/roadmap/summary`), and writes it in the command when the brain
  is down or older.
- The write refuses a linked `.captaincode` or summary file and is atomic. A
  public repository's summary that names a private project is not written.
  A refresh that fails waits 30 minutes before the next automatic try.
- The facts name the commits that the remote's main branch holds and the
  checkout lacks: a checkout left on an old branch made a busy repository
  look quiet.

**Step 1, second pass (built 29 November 2026).** The first brief counted
runs and could not say what they did. Three defects and two gaps:

- **Runs in a linked worktree were missing.** A workflow stage runs in a
  worktree that is removed afterwards, and its run is journaled in the main
  brain under that path. The journal entry now names the main checkout
  (`main_repo`), and the board reads every journal that can hold the
  repository's runs (`pkg/captaincode/roadmap_runs.go`). A board built in a
  linked worktree is named after the repository.
- **A run's "result" was the opening of its answer.** A streaming worker
  opens with its plan, so the brief and the model that words it read plans as
  results. The digest a `/repeat` loop writes after each round is now saved
  (`SaveRunDigest`) and attached to the run it describes; a brief written
  after n runs outside a loop digests the runs it lists from their whole
  answers in the run history. The brief prints `did` for a digest and `said`
  for an opening, and the model's prompt names the source of each line.
- **A long history lost its newest revisions.** The replay read oldest first
  and stopped at 96 MiB, so every committed status then read as a change
  that is not committed. This roadmap would reach that limit near 290
  revisions. The replay now keeps the newest revisions that fit.
- **Landing state.** The brief names what is built and not landed: files that
  are not committed and commits that no remote branch holds, in this checkout
  and in up to three repositories beside it that the last runs worked in
  (`pkg/captaincode/roadmap_landing.go`).
- **A plan with numbered steps.** A `Step` column of numbers, a `### Step 5`
  heading and an `after step 7` status read as IDs, a specification and a
  dependency. `.captaincode/roadmap.json` can keep only the tables under
  named headings. A sibling repository's fleet plan is on a board this way.

**Step 2, the board page (built in the private prototype).** A page with the
five columns, a detail panel per item, the components each item involves with
links into the component view, a time bar that shows the board on a past day,
and the saved briefs.

**Step 3 (dq-261129-039681, implemented 7 December 2026).** Each `/repeat`
round starts from the current brief, so a round does not read the whole plan
to find its next step. The loop stops and says why when nothing can start.
That is every open item waiting for the user, blocked, waiting on another
item, or only proposed. It is also a board whose items are all completed or
already built. An on-going item, or a backlog item that can start, keeps the
loop running. A new `/repeat` runs one more
round, and the loop stops after that round if the brief still says so.
`CAPTAIN_BRIEF_EVERY=0` turns the brief and this stop off. The read is the
board only: no model call, and a failed read does not stop the loop. The
brief, each decision line and each earlier round are indented in the round's
task, so a line in them cannot pose as a captain instruction
(`cmd/captaincode/brain_repeat.go`). A captain, system, or assistant
marker in that record is rewritten. A lookalike letter, a fullwidth
bracket, or an invisible prefix is rewritten the same way
(`pkg/captaincode/injection.go`). Routing drops
that record before it chooses a folder, so a name in the brief does not
move the worker. The record does not make the round a title, a route word
in it stays as written, and a round is not replaced by an abandoned answer
of the same task. The open
question is closed. Not released: the running brain does not have this
build until it is rebuilt and restarted.

**Rules.** The board never edits a roadmap. It reads documents inside the
repository only (`os.Root`), bounds every read, and starts no worker. The
landing check is the one read outside the repository: `git status` and `git
rev-list` in the top folder of a repository beside this one, named by one
folder name from the run journal, with no hook and no file-system monitor.
A digest is model text about a run: it is flattened, bounded, masked for
secret-shaped text and saved in a private file. A caller that may hold an
older binary checks it for the schema string before it runs `captain
roadmap`.

**Tests.** `go test ./pkg/captaincode -run Roadmap`, `go test
./cmd/captaincode -run 'Roadmap|Brief'` and `go test ./pkg/captaincode -run
Language` (the 3.4 conformance cases).

### Blackbox security backlog (21 October 2026)

**Outcome.** Developers can see which worker actions were checked, why a
check flagged an action, and which supported actions were refused before
execution. Security findings do not change routing quality scores.

**Scope.** Accept a limited local detector into the backlog. Captain owns
policy, identity, refusal and records. The [integration plan](AGENT_BLACKBOX_INTEGRATION.md)
owns the detailed contracts, proposed mode settings, source references and
validation cases. Its upstream review is pinned to
`7d697683e0d56608cfe3fee374d6a6866702058a`. These entries do not enable it.

Prioritize exact known-malware dependency matches, operator-selected protected
paths, and secret-exposure warnings that add coverage beyond existing masking.
Keep shell and prompt-injection heuristics advisory. A post-execution finding
does not establish prevention. Existing Captain refusals always win.

| ID | Priority | Accountable owner | Depends on | Definition of done |
|---|---|---|---|---|
| BB1 | High | Runtime engineer | Selected-category contract | One bounded Go evaluator runs offline without a decision model; synthetic fixtures define matches, benign cases, unsupported input and failures |
| BB2 | High | Host integration engineer | BB1 | Actual OpenCode worker calls reach audit hooks; final arguments and exact task identities are checked; private records expose gaps |
| BB3 | High | Security maintainer | BB1; complete upstream export | Verified, complete selected-category snapshots survive interrupted updates; forged authority, replay and revoked rules cannot become blockable |
| BB4 | Medium | Host integration engineer | BB2; BB3 for verified rule health | Claude checks the final executed arguments; the existing workspace view shows host coverage, snapshot age and disposition |
| BB5 | High, gated | Security maintainer | BB2–BB4; proof and pilot gates | Eligible trusted matches stop side effects; required-check failures stop the scoped action; retry and fallback cannot bypass the refusal |

Priority expresses value; dependencies determine build order. BB1–BB2 can use
synthetic rules before BB3. A missing authenticated export blocks production
enforcement, not the audit experiment.

| ID | Formalized | Specified | Implemented | Tested | Released |
|---|---|---|---|---|---|
| BB1 | not_applicable | done | done | done | not_started |
| BB2 | not_applicable | done | done | done | not_started |
| BB3 | done (16 November 2026: 576 acceptance, 16 rollback and 36 restart transitions; one sequential writer) | narrow sender contract (dq-261115-c32ef1): fields defined, receiver verifier done | done (16 November 2026: importer, exporter, on-disk store and export command) | done (16 November 2026: 38 signed receiver checks, 18 sender rejections, 9 importer rejections, store tests, five command tests, focused race checks and both full package suites) | not_started |
| BB4 | not_applicable | done | done | done | not_started |
| BB5 | not_started | draft (the mode/failure policy table and the rollout gates in this roadmap); operator scope (dq-261116-0cd13b answered: this host first, activated 16 November 2026); path policy (dq-261116-f9c709 answered: locations and secrets) | in progress (16 November 2026: enforce decision, plugin and Claude refusal, scoped overrides, status and sidebar rows) | in progress (16 November 2026: policy, override and hook tests, 34 plugin tests, both full package suites; 16 November 2026 adds the operator-host review: 1,000 benign actions, both hosts, two workspaces, enforce and audit, zero refusals, zero degraded, plus four env-file tests; 16 November 2026 activation: pilot re-run green, binaries rebuilt at `e5fe844`, `CAPTAIN_BLACKBOX=enforce` set, snapshot renewed to generation 2 on 16 November 2026 (expires 23 November 23:31 UTC); 16 November 2026 adds the live-traffic fix: shell-tokenizer gaps degrade only the dependency category, three regression tests) | not_started |

BB1, BB2 and BB4 only evaluate or observe. Their assurance comes from bounded
parser tests, privacy tests and host integration fixtures; no formal claim is
made about detector judgment. Before protected implementation in BB3 and BB5,
machine-check snapshot acceptance and policy-composition invariants using the
repository's formal workflow. Include replay, revocation, required-check failure,
denial precedence and retry transitions. Model assumptions must name the host
hook and worker-containment boundary. A proof cannot establish classifier accuracy.

#### BB1. Offline security evaluator and coverage contract

Use the Python detector as the semantic reference. Use the TypeScript bridge
for host mapping examples. Preserve the upstream MIT notice for derived code.
Do not install the full host application or import the bridge entry point.

Specify normalized actions, findings, snapshot identity and coverage states
before implementing the proposed JSON CLI. Bound input size, rule count, regex
work and execution time. No network request or model call belongs in evaluation.
Unknown tools, unsupported package syntax and truncated targets report incomplete
coverage. They must not report a clean check.

**Tests.** Map `filePath`, `file_path`, shell arguments, nested patch targets,
reads, edits, fetches and MCP calls. Include synthetic secrets, benign examples,
unsupported regexes, oversized inputs and detector failures. Record expected
Python/TypeScript differences. Run required parity fixtures without skips.

**Delivered 15 November 2026.** `pkg/captaincode/blackbox_*.go` implements the
bounded normalized-action and synthetic-snapshot schemas, host mapping and
offline evaluator. `cmd/captaincode/blackbox_cmd.go` adds
`captain blackbox check --snapshot <file>` before provider, registry and ledger
initialization. Exact dependency matches, selected path rules, Go patterns and
Captain's secret patterns return safe findings. Unknown or incomplete input
returns explicit coverage gaps. Disabled categories return no findings.
Results never include action text, paths, commands, URLs or secret values.
No worker hook, enforcement, network call, model call or security-record write
is enabled. The integration plan records all limits and schema boundaries.

Evidence: all 11 required host fixtures run without skips. Synthetic package,
path, secret, benign, unsupported-regex, oversized-input, cancellation and CLI
cases pass. The full `go test -p=1 -parallel=1 ./... -count=1` suite passes
(66.859 s for the package and 149.936 s for the command). Focused race tests,
`go vet ./...`, `go build ./...`, `gofmt -l` and `git diff --check` pass.
Five Linux sandbox benchmarks with 1,024 package rules and 32 candidates took
115.230–139.578 µs per call, 4,367–4,373 B and 28 allocations. The initial
parallel run exhausted its process limit; the recorded suite used one package
and one test at a time. Tests used no network, an empty allowlisted environment,
read-only source and module cache, scratch-only writes, CPU, memory, process,
file-size and wall-clock limits. No dependency changed. BB2 is next.

#### BB2. OpenCode audit hook and private security records

Compose the hook after secret restoration and before execution wrapping.
It must run without the existing model gate or routing plugin being enabled.
Keep redaction, sandboxing, sent-turn restrictions and cancellation intact.

Store bounded security metadata with workspace, task, session, run and tool-call
IDs, rule and snapshot IDs, coverage, duration and final disposition. Do not
copy raw prompts, command bodies, transcripts or secret values into this stream.
Q8's run-record work does not authorize a second copy in security records.

**Tests.** Prove hook invocation in the combined fixture runtime. Exercise two
workspaces, reused sessions, missing IDs, concurrent writes, rotation and disk
failure. Observe post-tool output separately from pre-tool decisions. Verify
that audit findings do not grant permission or claim a blocked action.

#### BB3. Authenticated rule snapshots

Decision dq-261115-c32ef1 (16 November 2026): user chose option a, Narrow sender contract. Write down the exact export fields first, then build one small exporter around the pinned upstream rule code and prove it with rejection tests. The open question on the export contract path is now closed.

Keep rule acquisition outside tool execution. Validate schema, upstream revision,
graph/network, trusted authority, generation, expiry, revocations, category counts
and export completeness before atomic replacement. A checksum or a `public`
label alone does not authenticate a publisher.

Retain the last accepted snapshot and its actual verification time on refresh
failure. Preserve revocations across restart. Restrict writes to policy and rule
state through the worker-containment boundary; same-user file permissions alone
do not establish that boundary.

**Tests.** Reject forged authority, wrong graph, partial exports, unsupported
schemas, replay and revoked rules. Exercise interrupted replacement, restart,
stale state and rollback. Export contract path selected (dq-261115-c32ef1); the
narrow sender contract question is closed.

**Delivered 16 November 2026.** The narrow sender contract is built.
`pkg/captaincode/blackbox_upstream.go` reads upstream's `ruleset.json` cache
at the pinned revision: bounded at 8 MiB, unknown fields and trailing data
rejected, `public` dependency and injection rows mapped, unsupported
ecosystems, null kinds, non-RE2 patterns and duplicates recorded in
`manifest.omitted`, revocations merged and sorted, revoked rows dropped, and a
rule-count ceiling that forces the operator to narrow the scope instead of
truncating. The test fixture is upstream's own `_serialize` output at
`7d697683e0d56608cfe3fee374d6a6866702058a`, not a hand-written copy.

`pkg/captaincode/blackbox_export.go` builds the schema 2 envelope, computes
every count from the rules it carries, signs the canonical payload and then
runs the receiver on its own output before returning, so a contradictory
export never leaves the process. `pkg/captaincode/blackbox_store.go` keeps the
accepted envelope and its metadata (generation, sequence, digest, acceptance
and verification time, expiry, revocations) with a temp file and rename at
mode `0600`; the record written before it becomes `store.prev.json` for
rollback. `Accept` refuses a replayed or older generation, a failed write
leaves the state unchanged, `Open` fails closed on a truncated record, an
unknown field or a tampered envelope, an expired snapshot is retained with its
original verification time, and `Rollback` swaps with the previous record.

Evidence: full `go test ./pkg/captaincode -count=1` (282.409 s) and
`go test ./cmd/...` (345.774 s) pass, `gofmt -l pkg cmd` is empty and
`go vet ./...` is clean. 36 receiver rejection checks, 18 sender rejections,
9 importer rejections and the store failure, replay, expiry and rollback tests
all pass. Benchmarks (300 iterations, Apple M3 Max): envelope verify 1.226 ms,
export 67.573 µs, import 35.130 µs (96 MB/s), store accept 10.830 ms of two
durably renamed writes on APFS. No dependency changed and nothing was
committed.

The command and acceptance model are also delivered. `captain blackbox export`
reads one upstream cache and one raw Ed25519 key file. The key must be a
single regular file with mode `0600`; symlinks, other file types, hard links
and wider modes are refused. The command accepts the signed envelope into the
store and writes it to a new `0600` output file. Default generation and
sequence advance from the store. An explicit sequence must also increase. The
command makes no network call and enables no enforcement.

`formal/blackbox_snapshot_model.py` checks 576 acceptance transitions, 16
rollback transitions and 36 restart states. It covers refusal, replay, expiry,
failed previous/current writes, restart and rollback under one sequential
writer. It does not claim cryptographic correctness, concurrent store safety,
filesystem crash atomicity or Go refinement.

Final command evidence: five command tests and their key-file subtests pass.
Focused race checks, `go vet ./...`, `gofmt -l pkg cmd` and `git diff --check`
pass. Full `go test ./cmd/captaincode -count=1` passes in 144.927 s and full
`go test ./pkg/captaincode -count=1` passes in 130.107 s in the offline Linux
fixture. Three 300-run command benchmarks measure 507.237–520.694 µs for cache
import, signing, receiver verification, store acceptance and output. No
dependency changed and nothing was committed.

A follow-up review on 16 November closed two fail-open gaps. An omission such as
`dependency:<rule id>` now contradicts a `dependency` completeness claim; the
old comparison checked the whole omission string against the category name.
The current store and the rollback record now both bind their duplicated
expiry and revocations to the signed envelope, in addition to generation,
sequence, snapshot id, upstream revision and digest. Each receiver rejection
case uses a fresh fixture and signs its mutation, so a shared map or stale
signature cannot make a case pass for the wrong reason. The two omission cases
and three current/rollback metadata cases failed before the fix.

Review evidence: full `go test ./pkg/captaincode -count=1` passes in 76.138 s,
full `go test ./cmd/captaincode -count=1` in 155.913 s, focused race checks in
1.253 s, and `go vet ./...` is clean in the offline Linux fixture. The formal
model still passes 576 acceptance, 16 rollback and 36 restart transitions.
Three 300-run export benchmarks measure 524.079–537.299 µs. The 1,024-rule
receiver benchmark measures 2.141–2.234 ms over three 300-run samples. These
are regression baselines, not speedup claims. No dependency changed.

BB5's enforcement build no longer waits on BB3: the export contract and the
accepted store supply the rule authority it reads.

Authenticated status integration also landed on 16 November 2026. With
`CAPTAIN_BLACKBOX_STORE` and all five explicit trust pins configured,
`captain blackbox status` and the scoped workspace endpoint verify the accepted
store and report its authenticated verification time and signed expiry. They
do not infer authority health from file modification time. Incomplete or wrong
pins, unreadable state and expired state stay explicit. The separate evaluator
file remains labelled unverified, and the API exposes no store path or public
key.

Evidence: three new CLI authority tests (including three fail-closed subtests)
and one workspace API test pass. Both full package suites pass (command
379.484 s; library 259.284 s), focused race checks pass, and `go vet ./...` is
clean. Three 300-run samples on an Apple M3 Max measure authority status at
170.206–375.837 µs. The complete machine report with 200 records costs
701.682–861.000 µs; the workspace report costs 708.417–842.665 µs. These are
local regression baselines, not speedup claims. No dependency changed.

#### BB4. Claude coverage and workspace security status

Reuse BB1 through one composed Claude hook path. Prove that the screened input
matches the executed input. Preserve unrelated user hooks. Other transports
remain explicitly uncovered until their pre-execution hooks pass the same gates.

Extend the existing workspace activity view with `blocked`, `would_block`,
`observed_after_execution`, `degraded` and `not_covered`. Show snapshot age and
supported hosts. Treat external rule text as untrusted data. Join on exact IDs.

**Tests.** Verify final-input mapping, hook coexistence, scope isolation, stale
rules, output escaping and coverage display. Reuse the current UI and scoped
read path; a separate upstream dashboard is outside this item.

#### BB5. Selective enforcement

Decision dq-261116-0cd13b (16 November 2026): user chose option a, This host first - enforce exact-package and local-path critical rules on the development Mac after its audit records stay clean; the second Mac stays audit-only until it passes the same review. The open question on enforcement hosts and rule categories is now closed.

Decision dq-261116-f9c709 (17 November 2026; dq-261117-bb5-paths): user chose option a, Locations and secrets - repo checkout roots, the captain config directory, shell and cloud key locations, written as ~/.config/captain/blackbox-paths.json at 0600. The open question on which directories the signed local path policy protects is now closed.

**Activation, 16 November 2026.** Enforce is set on the development Mac.
The installed binaries were rebuilt at `e5fe844` (the Nov 15 install predated
the enforcement code; staged backups `.prev-20261116` keep the rollback). The
pilot re-ran green in enforce mode before the flip: 1,000 actions, both
hosts, two disposable workspaces, zero refusals, zero degraded screenings,
1.678 s total, verdict `pass`. The audit record held two entries with zero
would-block findings. `CAPTAIN_BLACKBOX=enforce` is written to
`~/.config/captain/env` (mode 0600, effective at the next brain start) and
`captain blackbox status` reports `mode enforce` against the authenticated
store. The scope is what the decision named: `dependency` and
`protected_path` at critical severity only (`blackboxEnforceableCategories`),
fail-closed on evaluation errors (`security_check_unavailable`), overrides
scoped to one rule, one workspace and 24 hours. Two obligations follow.
First, `pilot-20261116-1` expires 23 November 2026 and an expired store
fails closed - renew the snapshot (fresh upstream sync, `captain blackbox
export`, store accept) before that date or unset the mode. Second, the
snapshot carries no dependency or protected_path rules today, so the
enforceable categories match nothing yet; a later snapshot that adds them
extends refusal to those rules without a further decision, because the
operator already fixed the scope. The second Mac stays audit-only.

**Live-traffic defect fixed, 16 November 2026.** The first eight real
screenings under enforce held seven degraded records. Cause: any shell
command containing a quote, `$`, pipe or semicolon set
`unsupported_shell_syntax`, the normalizer then marked the whole action
`unsupported`, and the evaluator degraded every enabled category - although
only the package extractor cannot read that syntax. The text and path
categories keep their input. Fix: the shell tokenizer's three gap names are
attributed to the `dependency` category alone
(`blackboxShellGapNames` in `pkg/captaincode/blackbox.go`), the action stays
`parsed` when a shell gap is its only gap, and `NormalizeBlackboxAction`
now fills `OmittedFields` itself instead of the hook appending them. With a
pilot-shaped snapshot (dependency and protected_path disabled) a quoted
command screens `complete`; with dependency selected the same command still
refuses as `security_check_unavailable`, so the fail-closed rule for a
selected category that cannot run is unchanged. Tests:
`TestBlackboxShellGapDegradesOnlyDependency`,
`TestBlackboxNormalizeKeepsParsedForShellGaps` and
`TestBlackboxEnforcementShellGapScopesRefusalToDependency`
(`pkg/captaincode`). Without this fix, every later snapshot that adds
dependency rules would have refused nearly every real shell command.

**Deployment of the fix, 16 November 2026.** The install that activated
enforce was built at `e5fe844`, before `0765b0f`, so the fix was
source-only until 23:17. The host binaries are now rebuilt at `0754ba0`
and installed by staged rename, with the previous build kept as
`.prev-20261116b`. `captain blackbox status` reports `mode enforce` with
authority `pilot-20261116-1` verified and expiring 23 November 2026.
Evidence that the fix is live: `captain redact --hook` screened two real
shell payloads with a pipe, then quotes and a semicolon, and recorded
`evaluated` with `status complete` and both text categories `covered`, at
2,560 µs and 2,236 µs. The rollout gate re-ran on the deployed binary
against the authenticated store: enforce and audit each replayed 1,000
benign actions across two hosts and two disposable workspaces with zero
refusals and zero degraded screenings (enforce 1,718.9 ms total, median
1.674 ms, p95 1.980 ms, max 29.764 ms; audit 1,724.9 ms total, median
1.677 ms, p95 1.997 ms, max 29.161 ms), verdict `pass` in both. The
security stream still carries 327 `degraded` records written by the old
binary; those rows are evidence of the defect this fix removed and are
never rewritten. New traffic screens complete. Still owed: the brain
restart and the `opencode serve` restart (this round ran as a worker, so
neither could be restarted), the operator's own path policy (dq-261116-f9c709 answered: locations and secrets),
the trial on the second host, and the second Mac, which stays
audit-only until it passes the same review. The snapshot itself was
renewed: generation 2, signed 16 November 2026 23:31 UTC, expires
23 November 2026 23:31 UTC, pilot re-run green (1,000 actions, zero
refusals, 1,734.9 ms total, verdict `pass`).

**Local path policy in the export, 16 November 2026.** The "explicit local
path rules" above now have an input. `captain blackbox export --paths
<policy.json>` reads one operator file (JSON array of `id`, `path`, `kind`,
`severity`), rejects an empty policy, an unknown field, trailing data, an
oversize file, a bad kind or severity, an unsafe or duplicate id, a blank or
oversize path, a null byte and an invalid glob, and carries the surviving rules
into `rules.paths` with `protected_path` selected and counted. The sender
claims `protected_path` complete only when no path-shaped source sits in
`manifest.omitted`; upstream's `fileaccess` source has no schema 1 mapping, so
the claim is withheld while it is omitted. The export's `--max-rules` bound now
counts path rules as well, so a policy cannot exceed the import scope. Without
the flag nothing changes: the category stays disabled, which is scope. The
operator's store is untouched by this work, because renewing it takes the
upstream cache that its container did not keep.

**Operator path policy live, 17 November 2026.** The policy file now exists and
the store carries it. `~/.config/captain/blackbox-paths.json` is one regular
`0600` file with the 13 rules dq-261116-f9c709 chose. Severity follows the
enforcement threshold that `dq-261116-0cd13b` fixed (critical only): the
captain config directory, `.ssh`, `.gnupg`, `.aws`, `.kube`, the two gcloud
locations, `.docker/config.json`, `.config/gh/hosts.yml`,
`.config/opencode/auth.json` and `.netrc` are `critical`, so enforce refuses a
file tool at those paths; the repository checkout roots and the captain state
directory are `high`, so they are recorded but never refused, because a
critical rule there would refuse every file tool call inside every repository.
That severity split is one edit to one file plus a re-export if the owner
wants the repository roots to refuse too.

The upstream cache is reproducible and now kept. A throwaway `node:22-bookworm`
container (Python 3.14 via uv, `dkg init --network mainnet-base`, oxigraph
store, `blackbox sync --wait --require-rules`) loaded the same 135 verified
rules at the pinned revision in 2m01s: 103 injection patterns, 32 skill rules,
135 graph threats, 0 dependency, 0 IOC, 0 fileaccess, same context graph id as
the pin. The cache and its provenance record are stored at
`~/.config/captain/blackbox-cache/` (0600), so the next renewal can re-export
without the network; a full resync still stays the refresh path. Generation 4
was renewed that way on 17 November 2026.

Evidence on this Mac: `captain blackbox export --paths` accepted generation 3
of `pilot-20261116-1` into the operator store (digest
`e9d98f923ef7827e17f42f390d42c2596d6e6460226d307a9dee522551521a9e`,
`path_rules 13`, expires 24 November 2026 08:15 UTC), the installed binary
reports the authority verified and authenticated, two live
`captain redact --hook` probes at critical paths answer
`permissionDecision: deny` with the rule id and write nothing, one probe at an
ordinary repository path stays `evaluated`, and the record stream shows 505
records with 2 `blocked`, 0 `degraded` and 0 `security_check_unavailable`.
Both rollout reviews pass on generation 3 with the path category active:
enforce 1,000 actions in 1,943.1 ms (median 1.754 ms, p95 2.743 ms, max
28.183 ms), audit 1,000 actions in 1,854.9 ms (median 1.708 ms, p95 2.160 ms,
max 45.038 ms), 834 `evaluated` and 166 `observed_after_execution` each, zero
refusals on the benign corpus, verdict `pass` in both. No code changed in this
round: `go vet ./...` and `gofmt -l cmd pkg` stay clean on the tree, and the
focused blackbox tests in both packages pass.

Tests: 14 decode rejections plus a bounded reader, 3 import cases (category,
completeness claim in both directions, rule bound), 1 end-to-end signed
envelope that decides enforcement on a critical path match, an ordinary path
and an unknown tool, and 6 export command rejections (group-readable file,
symlink, empty policy, unknown field, invalid glob, missing file).
`BenchmarkDecodeBlackboxPathPolicy` on a 256-rule policy measured 270.5-282.2
us/op, 191,297 B/op and 574 allocs/op (300 runs); the export command measured
16.365 ms/op without a policy and 16.694 ms/op with one (+2.0%, 100,904 vs
110,896 B, 615 vs 639 allocs, 20 runs).

Start with selected exact known-malware package rules and explicit local path
rules. Preserve masked secret-file reads by default. Injection and other
heuristic findings remain advisory. Use the plan's explicit mode/failure table.

An eligible denial must stop the action before a side effect. An unavailable
required check returns `security_check_unavailable`. A worker cannot retry that
action through another host to avoid refusal. Overrides must be scoped, expire
and leave a safe record. Rollback preserves all existing Captain controls.

**Tests and release gate.** Prove no side effect from a refused synthetic write
or command, including retry and fallback. Pass the plan's authority, privacy,
failure and performance gates. Review at least 1,000 benign pilot actions across
the two supported hosts and two disposable workspaces, with no unexplained
would-block results in enabled categories. This is a rollout gate, not proof of
universal detection. The operator selects hosts and categories before activation.

**Deferred Blackbox features.** Community publishing, DKG node operation,
external AI review, OSV network enrichment, exchange/token-specific detectors
and the upstream dashboard stay outside BB1–BB5. Revisit a feature only when a
measured coverage gap justifies its runtime, privacy and maintenance cost.

## First ten working days

| Days | Routing engineer | Runtime/integration engineer | Reviewable output |
|---|---|---|---|
| 1–2 | Define task/attempt/call/outcome schema and acceptance rubric | Audit brain-only/full-terminal installation and adapter contracts | Schema proposal, capability table, installation failure list |
| 3–4 | Trace all planning/worker/review/retry usage paths | Build clean macOS/Linux install checks and pinned compatibility manifest | Accounting coverage map and install report |
| 5–6 | Implement call attribution and unknown-usage handling | Add fixture project isolation and worker invocation capture | First trace with reconciled totals and reproducible fixture |
| 7–8 | Assemble development pilot and frozen baseline configurations | Automate fixture reset, output/artifact capture and deterministic checks | Dry-run evaluation package and measured cost estimate |
| 9–10 | Run the approved pilot, inspect acceptance and uncertainty | Reproduce on a second environment; fix installation blockers | Pilot report, revised estimates and prioritized M1 remainder |

Set evaluation spend from observed pilot costs before expanding the workload. Installation
and deterministic fixture checks can run without live provider calls. Issue IDs here are
backlog identifiers, not existing external issues or release commitments.

## Release gates and scope discipline

Each release includes code and migration notes, relevant unit/integration/fault tests,
compatibility records, known limitations and a rollback path. Runtime changes use the
existing Go test suites; terminal changes use package-local tests/typechecks and repository
lint. Published installation checks must run against the extracted artifact, not only
the development checkout. Feature claims update after their gate has passed.

The first tranche excludes a new editor, hosted multi-tenant platform, marketplace,
global learning service and speculative model-logo expansion. Keep the terminal useful;
ship portability through a small number of maintained integrations. Broader platform
support and new worker adapters follow user demand and conformance evidence.

Open design decisions belong to their owning milestone: M1 chooses the release/install
contract and evaluation tolerance; M2 defines strict versus admission budgets and frontier
migration; M3 defines storage/ownership/replay boundaries; M4 chooses supported host
versions; M5 defines outcome retention and promotion policy. Resolve these through short
design records before the dependent implementation.

The work is done when developers can show that Captain chose appropriate intelligence,
delivered acceptable changes within declared limits, recovered predictably and remained
useful inside the environment they already prefer.
