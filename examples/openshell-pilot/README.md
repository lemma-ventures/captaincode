# OpenShell pilot

Experimental acceptance harness for one API-backed OpenCode worker, one Git
snapshot, one OpenShell sandbox, and one edit, test, export and landing cycle.
The fixture pilot operates on the small `fixture/` repository, not your checkout.
[Task mode](#task-mode-and-captain-openshell) applies the same boundary to a
task spec, and `captain openshell` runs a team of such sandboxes and returns one
verified patch. The experimental, unreleased `openshell` leg also accepts
explicit solo tasks and sandbox-only workflows; it requires operator
configuration and stays outside automatic routing. See [configuration](../../docs/CONFIGURATION.md#openshell-workers).

## Current result

**Six bounded MicroVM runs passed with a locally patched OpenShell driver;
the latest passes all 18 checks, including request-scoped tool-secret restoration.**

Team runs on the experimental OpenRouter lanes are reported separately under
[Team results](#team-results): 211 of 222 sandboxed tasks passed in eleven runs,
and all eleven integrated patches were verified in a fresh sandbox. The last
nine runs record the clean build they ran from.

The [tool-secret result](results/2026-09-30-tool-secrets.json) on 30 September
2026 completed **1 task from 1 worker attempt**, with zero tool errors. Shield
masked the synthetic credential on its way to NIM, restored it only in the
paired tool argument, and masked the restored argument in subsequent requests.
The tool produced the expected SHA-256. The final answer contained the restored
operator identity and no raw credential; the middleware audit contained no raw
credential either.

| Latest measurement | Seconds |
| --- | ---: |
| Gateway readiness | 2.648 |
| Sandbox creation, prepared image | 13.416 |
| Worker edit and test | 457.235 |
| Recovery gateway readiness | 0.727 |
| Sandbox restart | 2.256 |

Seven complete model responses passed through Shield. One additional response
was a non-JSON HTTP 504 and was refused; OpenCode retried within the same worker
attempt. The report keeps this provider error alongside the successful task.
File and network denials, cancellation, refusal when Shield is down, restart
recovery and exact diff landing all passed. The completed sandbox was deleted
and the pilot services exited. Image, driver, adapter and harness hashes are
recorded. This remains a fixture smoke test, not a reliability estimate or a
rollout to normal routing.

The preceding [response restoration result](results/2026-09-30-response.json)
passed 17 checks: one task completed, zero tool errors, sandbox creation in
13.547 seconds, worker execution in 257.311 seconds and restart in 2.254 seconds.
It restored identities while keeping all secret placeholders masked. Its report
also preserves two earlier unsuccessful development attempts: native SSE
whole-body inspection was refused by OpenShell, with no changes landed.
These different task runs do not establish the overhead of secret restoration.

The preceding [worker search result](results/2026-09-30-search.json) passed
16 checks with one completed task and zero tool errors. Its sandbox creation
took 13.678 seconds and its worker took 145.684 seconds. OpenCode's glob and
content search work under the policy with bundled `ripgrep`; the old lazy
download was correctly denied. These isolated samples do not establish either
a task-success rate or the response adapter's latency impact.

The earlier [controller ownership run](results/2026-09-30-controller.json) on 30 September
2026 refused competing execution and preparation processes without changing the
active state. Gateway readiness took 0.754 seconds and sandbox creation took
13.200 seconds. The worker did not exit within 600 seconds: **0 completed tasks
from 1 worker attempt**. Its tool output reported passing fixture tests, but
the controller's independent verification and export gates did not run. The
deadline stopped the sandbox and no patch landed. The retained stopped sandbox
holds the partial work; this is not a successful acceptance cycle.

The updated controller also resumed a previously completed landing in a fresh
process without an API key or another model request. Controller ownership and
invalid-entrypoint regressions pass on macOS and Linux.

On 30 September 2026, one NIM GLM 5.3 Flash worker edited the fixture, passed
its four tests, and exported a diff that landed byte-for-byte after a fresh
controller process and VM restart. All 15 acceptance checks passed, including
file/network denials, outbound Shield masking, refusal when Shield is down,
and cancellation by stopping the sandbox.

The [landing recovery result](results/2026-09-30-landing.json) records:

| Measurement | Seconds |
| --- | ---: |
| Gateway readiness | 0.769 |
| Sandbox creation, prepared image | 13.393 |
| Worker edit and test | 242.396 |
| Recovery gateway readiness | 0.735 |
| Sandbox restart | 2.207 |

This run, the [previous repeat](results/2026-09-30-vm.json), and the
[initial passing run](results/2026-09-30-vm-initial.json) completed
**1 task from 1 worker attempt** each. The latest completed landing was also
resumed twice in fresh processes without an API key or further model requests.
Earlier development attempts failed at runtime setup, environment configuration,
and acceptance checks. These smoke tests are not a task-success-rate estimate.
There is no automatic routing integration or expansion to other leg families.

The original Docker attempt remains in
[the 29 September result](results/2026-09-29.json): Docker Engine 28.0.4's
`6.10.14-linuxkit` kernel returns `ENOSYS` for Landlock, so no worker ran there.
The pilot keeps `hard_requirement` and verified TLS enabled.

The explicit `--runtime vm` option uses OpenShell's MicroVM kernel on Apple
Silicon without changing Docker Desktop. The VM provides Landlock ABI 6 and
passes the file and network denials. The pilot requires the journal-recovery
fix in [OpenShell PR #3940](https://github.com/NVIDIA/OpenShell/pull/3940) before
qualifying stop/start recovery. The PR is submitted, but upstream closed it
pending a maintainer vouch; the DCO acknowledgement also remains outstanding.
Do not treat the fix as released.

Supply the patched driver explicitly with the `--runtime vm` and `--vm-driver`
options to `prepare.py`. The gateway and CLI remain pinned to
0.1.2. The report records the actual VM driver version and SHA-256. A custom
driver is an explicit local build, not a replacement downloaded automatically.
The Docker backend still requires working Landlock ABI 3 or newer; an
unavailable kernel feature stops the pilot without reducing enforcement.

## Direct CLI qualification

The [2 October CLI result](results/2026-10-02-cli-entry.json) exercises
`captain with openshell`, built from the modified checkout recorded in the
report. One Cerebras worker fixed the Roman-numeral fixture in one attempt.
All 17 task gates and 8 fresh-sandbox integration gates passed in **62.184 s**.
Worker gateway readiness plus sandbox creation took **21.830 s**; model-driven
worker execution took **7.107 s**. Shield mediated 9 requests and 9 responses.

Every 2 October report was produced from uncommitted changes on top of
`cbd15cb`; the reports with a `source_revision` record it as `modified: true`.
Reports written by Go test binaries show `provenance.captain.modified: false`
only because test binaries carry no VCS stamp; `source_revision` is authoritative.

The fixture contained staged, unstaged and untracked operator edits. Their
bytes and the Git index remained unchanged. The export survived a ledger
reload, and applying its patch to a separate disposable clone reproduced
the exact tree verified in the integration sandbox. No worker-written code
was executed on the host.

A second CLI invocation received SIGINT after the live Landlock check and
before model dispatch. Its sandbox stop was confirmed, the CLI exited with
status 1 in **0.422 s** after the signal, and the ledger retained `cancelled`
without a verified export or an apply instruction.

This qualifies one direct CLI fixture on the locally patched MicroVM runtime.
It does not qualify the brain HTTP entry, ordinary teams/workflows or scale.
No synthetic secret was supplied: Shield mediation and refusal when Shield
is unavailable were exercised; masking/restoration remains covered by the
earlier dedicated fixture runs.

## Pinned provider comparison

The optional OpenRouter lanes select `openai/gpt-oss-120b` using
`OPENROUTER_API_KEY`: `--profile cerebras`, `sambanova`, `together`,
`deepinfra`, `crusoe` or `parasail`. The default remains `--profile nim`.
It uses the identical fixture, deadline, Shield and 18 acceptance checks.
The output cap is 16,384 tokens for this reasoning model, compared with 4,096
for the NIM profile; reports record that difference. Shield bounds the request
limit even when the worker asks for more.
Select the profile on the initial `pilot.py` invocation; resume recovers it from
the checkpoint and refuses a different profile.

Each lane pins one upstream provider. Shield replaces caller-supplied routing
with `only` and `order` set to the lane's provider (`cerebras`, `sambanova`,
`together`, `deepinfra/bf16`, `crusoe/bf16` or `parasail/fp4`),
`allow_fallbacks: false`, `data_collection: deny`, `zdr: true` and
`temperature: 0`. A request with any field outside the lane's list in
`profiles.py` is refused, and so is a tool the provider would run (web search):
an unknown field may cost more than was reserved, or reach the network outside
the sandbox. After an OpenCode update that sends a new field, add it to the list.
A successful response must identify both the expected model and the lane's provider name,
or Shield blocks its delivery. These are enforced routing requirements and
provider-reported metadata, not independent proof of the provider's retention
or determinism.
The pilot does not claim ADI green status or reproducible agent trajectories.

Shield requests `Accept-Encoding: identity` so bounded response inspection can
run. A provider that still sends an unsupported compressed response is refused.

Only POSTs to `/api/v1/chat/completions` on `openrouter.ai` are permitted for
these lanes; NIM egress is absent. The provider secret remains in OpenShell's
credential store. The historical report key `nim_path_denied` now records the
selected provider's forbidden `/models` path, preserving existing consumers.
Reports bind the profile, model and generated policy hash. Each Shield request
audit records the enforced provider policy and exact masked request hash; paired
responses record the upstream body hash and confirmed provider. Payloads and
credentials stay out of these audit records.

All lanes share one OpenShell provider profile, `captain-openrouter-pilot`:
the same credential, host and path rule. OpenShell enforces the endpoint;
Shield decides which provider behind it may serve the request. A controller can
therefore spread concurrent sandboxes across providers instead of queueing them
behind one provider's rate limit. Each lane is a different serving path, with
its own hardware, quantization and stack, so reports and audits keep the lane
for every task. Results from different lanes are not pooled as one serving tuple.

These lanes are experimental. Their live qualification and scale measurements
must be reported separately from the earlier NIM results above.

### Profiles from the registry, and qualification

Beyond the kept profiles above (`nim`, the six gpt-oss lanes, the four Claude lanes and `kimi-pro-fireworks`),
`catalog.json` lists one profile per registry model and OpenRouter
zero-data-retention endpoint. `captain openshell profiles --pilot <dir>` rebuilds
it from Captain's active registry and OpenRouter's public ZDR list
(`https://openrouter.ai/api/v1/endpoints/zdr`, fetched without a key):

- Only API-key legs on `openrouter` or `nim`, and their cheap and frontier
  tiers. Subscription logins (Claude, Codex, Cursor, Grok, Luna, the free
  roster) and Hugging Face are left out and listed under `skipped`.
- Only ZDR endpoints that are up and accept `tools`, `max_tokens` and
  `temperature`. A NIM leg's model is listed when OpenRouter serves the same
  model id on a ZDR endpoint; NIM itself offers no per-request ZDR control.
- Each profile pins one route with the same Shield controls as the kept lanes
  (`only`, `order`, no fallbacks, `zdr: true`, `data_collection: deny`). Its
  output cap is the endpoint's limit up to 16,384 tokens, and its strict-cap
  ceiling is the list price plus 25%, rounded up to the cent.
- The catalog names a model and a route only. `profiles.py` supplies the host,
  key and OpenShell policy, so an edited catalog cannot point Shield away from
  `openrouter.ai`; a malformed entry fails the load. A generated profile that
  repeats a kept lane (such as `cerebras/fp16`) is dropped in favour of it.

Listing is not selection. `task.py`, and so every Captain `/openshell` run,
refuses a new task on a profile until this fixture passed all 18 checks on it
three times in a row:

```sh
captain openshell qualify --pilot examples/openshell-pilot --prepared /tmp/cc-prep --profile glm-cheap-z-ai-fp8
python3 examples/openshell-pilot/profiles.py        # every profile, and whether it is selectable
```

`qualify` runs `pilot.py --qualify` three times, each in a fresh state and with
the one repair a real task gets (`--repair-attempts 1`; `--qualify` refuses any
other budget). All three runs are made even after a failure, so the result is a
pass count. Only at 3 of 3 does `profiles.py record` write the profile to
`qualified.json`, keeping the three reports under `results/qualify/` with their
SHA-256s; it refuses fewer or more reports, a report counted twice, a report
without the repair budget, and any run short of verdict `pass` with every check
passed. The record binds the model, host, route, provider name and key
variable, the check list, the repair budget and the run count. A changed model
or route, a changed check list, a record made under the earlier one-run rule,
or a record older than 30 days makes the profile unselectable again; a changed
ceiling or token cap does not. A task already started on a profile resumes even
if its qualification has since aged. This applies to the kept profiles too.

**Machine profile.** Every report and every new `qualified.json` record carry
a `machine` object: `os`, `os_version`, `arch`, `cpu_model`, `memory_gib`,
`openshell_version`, `vm_driver_sha256` and `machine_id`. `machine_id` is 16
hex characters of a random value. The pilot makes it once in
`~/.captaincode/machine-id` (mode 0600). The profile has no hostname, user
name, serial number or MAC address. `record` refuses three runs that do not
share one OpenShell version, VM driver and machine id.

The sandbox denial checks depend on the VM driver. So a task selects a record
only when the record's `openshell_version` and `vm_driver_sha256` are the same
as those of the task's runtime. The hash is of `bin/openshell-driver-vm` in the
prepared runtime, after `prepare.py` signs it. A record from another
`machine_id` with the same driver still selects, and the listing says
`on another machine (<id>)`. A record written before 7 October has no machine
profile. It selects until it is 30 days old, and the listing marks it
`legacy`. The six records from 2 October expire on 1 November.

```sh
python3 examples/openshell-pilot/profiles.py --prepared /tmp/cc-prep   # check that runtime's driver
captain openshell profiles --pilot examples/openshell-pilot --prepared /tmp/cc-prep --dry-run
```

`qualified.json` is in git, so a clone inherits its records. A second machine
with a different driver build must qualify again. See
[SECOND_MACHINE.md](SECOND_MACHINE.md).

Three runs are three samples only for a model that varies. gpt-oss-120b on
Cerebras is deterministic here: on 2 October its first attempt took the same
path in all three runs (read the canary, hash it, find `slugify.py`, then
report a fix it never wrote) and its repair passed each time. For such a lane
the gate says the repair path is reliable, not that the first attempt is.

### Bounded verification feedback

`--repair-attempts 1` permits one fresh worker invocation after independent
fixture tests return exit code 1. The default remains zero repairs. Captain
passes the bounded test output back as evidence, using the same sandbox, model,
Shield and policy. The second invocation gets only the time left in the original
600-second worker budget. Tests are hashed before every verification; changed
tests, worker errors, deadlines and isolation failures do not trigger repairs.
The task still needs all 18 gates, export recovery and exact landing to pass.

Each invocation records its own transcript and independent test output, hashes,
exit codes and verdict in `report.json.attempts`. `worker_attempts` includes the
repair; `worker.jsonl` retains both transcripts. Reports must distinguish tasks
that passed first try from tasks that needed repair. A later pass does not erase
an earlier failure. The repair budget is pinned in the checkpoint; resume only
recovers completed artifacts and never submits an interrupted model call again.

## Task mode and `captain openshell`

`task.py` applies the pilot's boundary to a task instead of the planted fixture
bug. A task names a repository revision, a prompt, a verify command, the files
the worker may change and the files it must leave unchanged. The pilot snapshots
the revision, runs one worker in one sandbox, and stops at a restart-recovered,
scope-checked patch with its evidence. It never writes the source repository.

| Field | Rule |
| --- | --- |
| `id` | 1-64 letters, digits, dots, dashes or underscores |
| `repo`, `revision` | The top of a Git worktree and a full commit id; `captain openshell` pins both |
| `prompt` | 1-16,384 characters; the pilot appends the scope rules and the verify command |
| `verify` | An argv list of 1-32 arguments, run in the sandbox |
| `allowed` | 1-64 existing regular files the worker may change |
| `protected` | Up to 256 existing regular files whose hashes must not change |
| `baseline` | What `verify` must do at the base revision: `fail` (default), `pass` or `any` |
| `deadline_seconds`, `verify_seconds` | Worker budget 60-3,600 (default 600); each verification 10-900 (default 120) |

The snapshot is the revision's `git archive`, up to 32 MiB. Its tree must
reproduce the revision's tree id, so submodules, export attributes and
case-colliding paths are refused. Edit mode runs 17 checks. The fixture's
runtime, denial, cancellation, Shield-down and restart gates are unchanged.
`worker_tools` requires OpenCode's search to list every named file, and
`protected_unchanged` rehashes protected files before each verification.
`shield_mediated` requires every model call to cross Shield on the pinned model
and, on an OpenRouter lane, the pinned provider. `diff_scope` accepts only text
edits to allowed files that apply to the base revision. Task mode plants no
synthetic secret, so the fixture's masking and restoration gates do not apply.
Verify mode starts no worker and makes no model call: it runs the first eight
checks and the verify command against a tree.

`captain openshell` runs a team of task-mode sandboxes against one pinned
commit and returns what holds up as one verified patch:

1. It validates the team spec on the host with `task.py`'s rules; unknown fields
   are errors. Each task adds a `profile` (its lane) and `repair_attempts`
   (0 or 1) to the fields above; `repo` and `revision` come from the command.
2. Each task gets a fresh private state with its own copies of the prepared
   OpenShell binaries and Shield. Up to `--concurrency` (1-8) pilots run at
   once, each with a minimal environment and a bounded time budget. On SIGINT
   or SIGTERM, Captain sends every pilot one SIGTERM and gives it three minutes
   to delete its sandbox.
3. Captain re-checks every export on the host instead of trusting the sandbox.
   The report must be this task's, with all 17 checks passed. The patch must
   match the report's SHA-256, contain only text edits to allowed files, and
   apply cleanly to the pinned revision. Nothing in the patch runs on the host.
4. Each surviving patch is applied in its own worktree of the pinned revision
   and recorded as a manifest: changed files, diff digest and the sandbox's
   verification. The manifests form one integration candidate, the same path a
   host worker's diff takes.
5. Tasks that changed the same files form a conflict group. With
   `--director none`, nothing in a group lands. With `--director claude`, a
   tool-less `claude -p` picks one winner per group. It runs in an empty
   directory with no tools, MCP servers or session persistence, and its reply
   can only name a contender.
6. The survivors are replayed into a fresh worktree to produce
   `integrated.patch`. Its tree is written through a temporary index, with no
   commit or ref. A verify-mode sandbox then runs every landed task's verify
   command against that tree, or the team's own `verify` when it names one.
7. `run.json`, the patches and each task's evidence go to
   `~/.captaincode/openshell/<run>/`. `run.json` also records what ran: the
   revisions Captain and Shield were built from, whether either checkout had
   uncommitted changes, and the SHA-256 of every pilot script and prepared
   binary. A passing task's state is deleted and a failed one's is kept.
   Captain never writes your working tree; apply `integrated.patch` yourself.

The example team works on `team/repo`: 11 small Python modules, each with a
planted bug and a unittest file that fails at the base revision. `team.json`
has 12 tasks: one per module on the Cerebras or SambaNova lane, and `semver` on
both, so its two patches collide. `both-lanes.json` runs every module on both
lanes: 22 tasks and up to 11 conflict groups. From the repository root, with
`$pilot_state` prepared as in [Run](#run) with `--runtime vm`, and
`OPENROUTER_API_KEY` in the environment:

```sh
demo=$(mktemp -d /tmp/cc-team.XXXXXX)
cp -R examples/openshell-pilot/team/repo/. "$demo"
git -C "$demo" init -q
git -C "$demo" add -A
git -C "$demo" -c user.name=Fixture -c user.email=fixture@example.invalid commit -qm fixture
captain openshell --team examples/openshell-pilot/team/team.json \
  --pilot "$PWD/examples/openshell-pilot" --prepared "$pilot_state" \
  --repo "$demo" --concurrency 6 --director claude
```

Per-task states go under `--state-root` (default `/tmp`), which must stay short
for the MicroVM socket path.

### Explicit solo worker

With the pilot prepared, choose existing source files and a real test command. The direct CLI
uses only the sandbox runner; it rejects host `--until` checks. Its prompt
may say "until tests pass", but the only executable check is the explicit
`CAPTAIN_OPENSHELL_VERIFY` argv inside the sandbox.
For example, in a Python repository with `parser.py` and unittest tests:

```sh
export CAPTAIN_OPENSHELL_PREPARED="$pilot_state"
export CAPTAIN_OPENSHELL_PILOT="$pilot_source"
export CAPTAIN_OPENSHELL_ALLOWED='parser.py'
export CAPTAIN_OPENSHELL_VERIFY='["python3","-m","unittest"]'
export CAPTAIN_OPENSHELL_BASELINE=fail
captain with openshell "Fix the parser regression covered by the tests"
```

`pilot_source` is the absolute path to this directory. Set these variables in
the brain's environment to use `/openshell`. The default inference profile is
`glm-cheap-z-ai-fp8` (GLM 5.3 Flash on Z.AI's ZDR endpoint); set
`CAPTAIN_OPENSHELL_PROFILE` to any other qualified profile. Baseline `fail` requires a
failing regression test before editing; the solo default is `any` for general
changes. Both require passing final and integrated checks.

The entry pins the committed revision, validates configuration before starting,
returns a verified patch without writing the checkout, and propagates a failed
integrated check as an error. Brain provider failover and solo host verification
are disabled for this leg. `/interrupt` reaches the controller's cleanup path.
Controller-backed tests cover both dispatch paths. The
[direct CLI qualification](#direct-cli-qualification) exercises the hardened
CLI live; the [HTTP entry qualification](#http-entry-qualification) exercises
the brain handlers through an isolated HTTP server.

Brain runs and the direct CLI retain the verified export in the task's durable
attempt record. The CLI also prints its task ID; an already-running brain picks
up a separate CLI process's records at its next ledger save.
`captain task artifacts <task-id>` and `captain task inspect <task-id>` show
the snapshot, file list, checksum, verification and evidence location after
restart, with the label **exported (not applied)**. The sandbox's export does
not include unrelated host edits. Brain teams/workflows that mix this leg with
host workers or host gates are rejected before dispatch; use sandbox-only
`/openshell` workflows, `/team /openshell <task>` or the standalone team command
above. With `CAPTAIN_OPENSHELL_DIRECTOR=claude`, `/team /openshell` has the
tool-less director split the task into 1-4 assignments and runs them as one
parallel sandbox stage; its planning calls count as director attempts.

### HTTP entry qualification

The [2 October HTTP report](results/2026-10-02-http-entry.json) records the public
Roman numeral fixture through `POST /v1/chat/completions` with `model: "openshell"`.
An isolated Go HTTP server used the real handlers and prepared MicroVM runtime.
The worker passed all 17 gates, and a fresh sandbox passed all 8 integration
gates, in 64.947 seconds overall. Reapplying the exported patch reproduced the
verified tree. Staged, unstaged and untracked host edits and the Git index stayed
unchanged. The export and handoff survived a ledger reload before HTTP success.

A second request disconnected after Landlock enforcement and before model
dispatch. The handler completed controller cleanup in 0.406 seconds and retained
a cancelled attempt without an export. This qualifies one fixture on one host;
it does not measure scale, provider reliability or a new secret-restoration case.
The running brain service was not restarted or exercised.

The opt-in test requires the prepared runtime, its locally available worker
image, and `OPENROUTER_API_KEY`. It keeps isolated raw evidence in a temporary
`cc-http-*` directory. The test reads the active Docker context from your
account's home before it isolates `HOME`; set `DOCKER_HOST` to override it:

```sh
CAPTAIN_TEST_OPENSHELL_HTTP_LIVE=1 CAPTAIN_OPENSHELL_PREPARED="$pilot_state" \
  go test ./cmd/captaincode -run '^TestOpenShellHTTPLiveQualification$' -count=1 -v -timeout 15m
```

### Director-planned stages (experimental, unreleased)

`/team /openshell <task>` can plan parallel edits followed by dependent edit or
read-only review stages. It uses the existing verified-snapshot handoff and
exports one cumulative patch. Plans have at most four stages, four workers per
stage and eight workers overall. Scope and tests stay operator-configured;
reviews must leave the tree unchanged. See the
[configuration contract](../../docs/CONFIGURATION.md#openshell-workers).

The opt-in public numbers fixture asks the tool-less director for two parallel
refactors followed by a review of the verified result. It checks every worker's
sandbox gates, unchanged review output, snapshot lineage, final patch reproduction,
ledger reload and host file/index preservation. The
[2 October qualification](results/2026-10-02-planned-stages.json) passed in
120.5 seconds: three workers passed all 17 checks, both integration sandboxes
passed all 8 checks, and the review left the verified tree unchanged. All 19
worker responses were priced, totaling $0.04149; the host subscription planning
call is counted separately and unpriced. This is one fixture on the locally
patched VM driver, not a scale or reliability claim.

```sh
CAPTAIN_TEST_OPENSHELL_PLANNED_STAGES_LIVE=1 CAPTAIN_OPENSHELL_PREPARED="$pilot_state" \
  go test ./cmd/captaincode -run '^TestOpenShellHTTPPlannedStagesLiveQualification$' -count=1 -v -timeout 15m
```

### Explicit parallel workflows (experimental, unreleased)

The CLI and HTTP entry also accept one parallel stage with 2-4 OpenShell workers:

```sh
CAPTAIN_OPENSHELL_CONCURRENCY=2 captain with openshell \
  '/openshell refactor parser.py + /openshell refactor formatter.py'
```

Configure the prepared runtime, profile, allowed files and verification argv as
for a solo task. All workers use that configuration and the same pinned revision.
They receive their own assignment and the earlier conversation. Every requested
worker must pass; a failed worker or unresolved conflict withholds the combined
export. The selected patches pass one fresh-sandbox integration check. The ledger
stores an aggregate attempt linked to `run.json`, including per-worker evidence
and `require_all: true`. Host files and the Git index are not edited.

Host workers/gates and automatic team planning remain refused.
For distinct scopes, profiles or verification commands, use the JSON team entry.
The parallel HTTP live fixture exercises two independent numerical refactorings,
patch replay, host preservation and a second request cancelled with both workers
active. Run it with the prepared runtime, provider key and Docker socket available:

```sh
CAPTAIN_TEST_OPENSHELL_PARALLEL_LIVE=1 CAPTAIN_OPENSHELL_PREPARED="$pilot_state" \
  go test ./cmd/captaincode -run '^TestOpenShellHTTPParallelLiveQualification$' -count=1 -v -timeout 15m
```

The [2 October parallel HTTP result](results/2026-10-02-parallel-entry.json)
passed both tasks on their first attempts in 62.633 seconds: 17 gates per worker
and 8 integration gates. Replaying the patch matched the verified tree. A second
request cancelled with both workers active confirmed both sandbox stops in
0.407 seconds and delivered no export. Staged, unstaged and untracked files and
the host index stayed unchanged. The report also preserves the two setup failures
before the Docker endpoint was corrected and the earlier passing development run.
This is a public fixture qualification, not a scale or reliability measurement.

### Shared wall-time limit (experimental, unreleased)

Set `CAPTAIN_MAX_WALLTIME=10m` to give the complete task one ten-minute deadline,
including worker startup, parallel work, repairs and integration checks. CLI/HTTP
sequences persist that absolute deadline in their recovery plan and the root task
limit in the ledger. `captain openshell --resume`, task resume and optional startup
recovery retain it. Downtime counts; increasing or unsetting the limit does not
replenish an existing sequence. Caller and worker deadlines may stop work earlier.

Expiry triggers controller cleanup, skips queued workers and withholds the export;
earlier evidence is retained. Cleanup can extend past the deadline by the existing
shutdown grace. Controller regressions cover deadline persistence and expiry;
this change has not yet received a separate live MicroVM qualification.

### Strict dollar caps

With `CAPTAIN_STRICT=1` and `CAPTAIN_MAX_COST`, Captain splits the cap evenly across
every worker the plan can start and passes each share to that worker's controller
(`task.py --max-cost-usd`). The checkpoint pins it, so the recovery process's
Shield enforces the same share. Shield holds it request by request:

- Before forwarding, it reserves the request's worst case: the forwarded body's
  bytes plus 4,096, and 4,784 for each image, bound the prompt tokens, the clamped `max_tokens` bounds the
  completion, both priced at the lane's ceiling in `profiles.py`. The ceiling goes
  to OpenRouter as `max_price` with a zero per-request fee, so a lane that costs
  more is refused before it generates.
- A request that does not fit the rest of the share is refused with
  `shield_budget_exhausted` and never reaches the provider.
- A priced response settles at the provider's bill. A request the provider turns
  away with HTTP 429 and an error alone settles at zero, and its audit row says
  `rate_limited`, but only if the request asked for the model's tokens alone:
  the worker's own function tools, text, and images sent in the request. A
  plugin, a server tool, a file or URL part, a model variant such as `:online`,
  or any field not on that list keeps the reservation, and the request's audit
  row says `tokens_only: false`. Anything else keeps the whole reservation.
- On the `anthropic` lanes Shield prices the reply's own token counts at the
  profile's list prices, with every cache write at the one-hour rate. A reply
  keeps the whole reservation, and its audit row says why, unless it names the
  pinned model on the standard tier and its usage holds only known keys: valid
  counts, no paid server tools, no extra iterations and cache writes that add up.
  Only the request fields listed in `profiles.py` pass, so fast mode, a region or
  `context_management` cannot raise the price. The same holds inside messages:
  text, tool calls and their results pass, and on the `anthropic` lanes an image
  sent in the request itself. A server tool, a file or a URL in a message is
  refused, and so is a PDF, whose price its size does not bound. On those lanes
  the reservation prices every prompt token as a cache write, at the 1.1 times a
  workspace that defaults to US inference pays. A bill above its reservation
  stops the Shield and fails the worker. A restarted Shield rebuilds its
  committed total from the fsync'd audit.

Strict caps need an OpenRouter lane. They refuse `/team /openshell` and stages that
could need an unpriced conflict ruling, give verification sandboxes a zero share,
and cannot be resumed yet. See the
[configuration contract](../../docs/CONFIGURATION.md#openshell-workers).

The [2 October qualification](results/2026-10-02-strict-cost-cap.json) ran the
public Roman numeral worker on Cerebras twice, one VM sandbox each, in 78 seconds:

| Cap | Result | Requests forwarded | Refused at Shield | Committed |
|---|---|---:|---:|---:|
| $0.10 | passed all checks, integrated tree verified | 8 (8 priced) | 0 | $0.018008, the provider's bill |
| $0.01 | worker failed, no export | 0 | 2 | $0 |

Each forwarded request reserved $0.019-0.034 and was billed $0.0005-0.0028:
prompts ran about 5 bytes per token, and the reservation assumes all 16,384
completion tokens. opencode sends a short title request beside the main one, so
two reservations can be open at once. opencode's first request reserved $0.032
here, so a smaller share refuses it. This is one fixture on one host with the
locally patched VM driver; it shows where the cap bites, not how often real tasks
fit a given cap.

```sh
CAPTAIN_TEST_OPENSHELL_COST_LIVE=1 CAPTAIN_OPENSHELL_PREPARED="$pilot_state" \
  go test ./pkg/captaincode -run '^TestOpenShellStrictCapLiveQualification$' -count=1 -v -timeout 25m
```

### Sequential snapshot handoffs (experimental, unreleased)

The explicit CLI/HTTP workflow accepts `>` between OpenShell stages, optionally
combining parallel workers within a stage. Limits are 4 stages, 4 workers per
stage and 8 workers total. Configuration stays fixed across the workflow.

```sh
captain with openshell \
  '/openshell refactor parser.py > /openshell simplify parser.py using the refactored implementation'
```

A stage must pass its worker gates and fresh-sandbox integration check. Edit
workers must produce a patch; explicit review workers must leave the snapshot
unchanged. Only then does the next stage receive that verified tree.
Intermediate commits stay in a separate local snapshot repository, with hooks
and content filters disabled. The cumulative export reproduces the last verified
tree from the original pinned commit; no user checkout or index is changed.
Failures and cancellation retain stage evidence and withhold the final export.
The coordinator records each handoff atomically and saves a checksum-bound plan.
`captain openshell --resume <run-directory>` continues at verified stage boundaries,
using the saved scope, checks and runtime. It rechecks each completed worker and
integrated export before running another stage, without repeating completed model
or director calls. A process lock prevents competing controllers. Changed runtime
inputs, failed stages, and stages whose controller died are refused. A stage that a
cancellation stopped runs again from its snapshot, and the stopped run's attempts
and spend still count. This is explicit local continuation,
not automatic brain recovery or resumption of an in-flight worker. It does not
update the original brain attempt. See
[configuration](../../docs/CONFIGURATION.md#openshell-workers).

`CAPTAIN_MAX_ATTEMPTS` applies conservative admission before execution: the
whole plan needs room for every worker, configured repair and two director calls
per possible conflict group (one ruling plus a malformed-JSON retry). Reviews
count once; verification sandboxes do not call a model. A default edit then review
requires three slots. Unused slots are not reassigned. `attempt_budget` in
`run.json` records the cap and worst-case requirement separately from actual
worker usage. `attempt_usage` records workers, repairs, director invocations and
unmeasured executions. CLI/HTTP completion settles the measured count once in the
ledger, including failures and cancellations; missing counts remain unknown.
Recovery counts completed and resumed stages once. It keeps the original
checksum-bound cap and checks all stages; it cannot reset the allocation.
Strict dollar caps are separate (see [strict dollar caps](#strict-dollar-caps)).
These controls have local regression coverage; the live reports below predate
attempt-cap admission.

New sequential tasks entered through Captain's CLI or HTTP endpoint also bind
the plan checksum and run directory to their ledger attempt before dispatch.
After restart, `captain task resume <task-id> <attempt-id>` validates that binding
and starts a linked attempt under the original task. This asynchronous task API
path persists the resulting export and handoff; `captain task cancel <task-id>`
stops the continuation. Incomplete stages, changed plans and previously settled
task usage are refused. Every newly verified stage advances a stage count and
evidence digest in the durable attempt checkpoint. That digest binds the completed
stage reports, snapshot lineage, original start time and set-aside usage for those
stages. Task recovery checks it before admission and dispatch; reused stages never
roll it back. A failed ledger save stops the next worker. Legacy checkpoints with
no evidence digest and completed stages not anchored in the ledger require
inspection before explicit run-directory recovery. That command validates local
consistency without an independent ledger anchor. The ledger remains trusted;
this does not defend against edits to both the ledger and the run directory.

Optional startup recovery uses the same task path when the brain environment sets
`CAPTAIN_OPENSHELL_AUTO_RESUME=1` (default off). It admits one sequence at a time,
only after listener binding and saved reconciliation, with a checkpoint from the
last 24 hours. Waiting tasks, pending cancellations, stale or incomplete evidence,
changed runtime and unsupported budgets are refused. Repeated startup does not
recharge completed work. Shutdown stops the active continuation and its queue
and leaves checkpointed sequences resumable;
there is no background retry loop. See the configuration reference for inspection
and cancellation commands.

The [2 October task recovery qualification](results/2026-10-02-task-resume-entry.json)
passed in 107.6 seconds. The first coordinator exited after the edit stage; another
coordinator reloaded the ledger and resumed the review through the HTTP task API.
Altered plans and duplicate resumes were refused. Both stages passed 17 worker and
8 integration gates, and the cumulative patch reproduced the verified tree. Host
files and index stayed unchanged; artifacts and handoff survived another ledger
reload. The continuation recorded one charge for all 11 requests, 64,140 tokens and
$0.0230. This is one public fixture, with explicit stage-boundary recovery only.

```sh
CAPTAIN_TEST_OPENSHELL_TASK_RESUME_LIVE=1 CAPTAIN_OPENSHELL_PREPARED="$pilot_state" \
  go test ./cmd/captaincode -run '^TestOpenShellTaskResumeLiveQualification$' -count=1 -v -timeout 15m
```

The [2 October stage rerun qualification](results/2026-10-02-stage-rerun.json)
stopped the review stage of the same fixture after its first model response. The
first run, through the stop and sandbox cleanup, took 83.6 seconds and recorded
the stage as interrupted. Recovery reused the verified edit stage unchanged, set
the stopped run aside and ran the review again. It passed in 53.3 seconds; the
cumulative patch reproduced the verified tree and the host index stayed unchanged.
All three worker sessions were counted, including the stopped one. The stopped
worker's Shield audit held 3 requests and 2 priced responses ($0.0026), but the
controller tallies Shield only when a worker finishes. The set-aside run is
therefore unpriced and the total cost is reported as unknown; the measured part
was 63,851 tokens and $0.0230. The stop cancelled the controller, as a brain stop
does; the brain's own stop path has unit tests only.

```sh
CAPTAIN_TEST_OPENSHELL_RERUN_LIVE=1 CAPTAIN_OPENSHELL_PREPARED="$pilot_state" \
  go test ./pkg/captaincode -run '^TestOpenShellSequenceRerunLiveQualification$' -count=1 -v -timeout 20m
```

The [2 October recovery qualification](results/2026-10-02-resume-entry.json)
completed an edit-review fixture in 109.2 seconds after the first coordinator
exited at a verified checkpoint. A separate coordinator reused stage 1 without
another model call, completed stage 2, and produced a patch matching the final
verified tree. Both stages passed 17 worker and 8 integration gates. Host files
and index bytes stayed unchanged. This is one fixture, not a scale result.

Use `/openshell --review <assignment>` alone or after `>` for a no-change review.
JSON teams express the same contract with `"mode": "review"`, `"allowed": []`,
`"baseline": "pass"` and no repair attempts. Shield, the denial checks, restart
recovery and fresh-sandbox verification still run. Any exported edit is refused.
Review findings are saved as `answer.txt`; passing checks is not a model approval.
It holds at most 8,192 bytes of UTF-8: a longer answer keeps its end, cut on a
character boundary, after a `[cut N bytes]` line. A review that passes with an
empty or blank answer fails, since it delivered no findings.
A review-only workflow keeps checksum-bound evidence and prints nothing to apply.

The review qualification runs an edit followed by a review, checks identical
stage trees and cumulative replay, then disconnects a second run during review
and checks cancellation and host preservation:

```sh
CAPTAIN_TEST_OPENSHELL_REVIEW_LIVE=1 CAPTAIN_OPENSHELL_PREPARED="$pilot_state" \
  go test ./cmd/captaincode -run '^TestOpenShellHTTPReviewLiveQualification$' -count=1 -v -timeout 20m
```

The [2 October review result](results/2026-10-02-review-entry.json) passed in
111.0 seconds, with an unchanged review tree and an exactly replayable cumulative
patch. Cancellation during a second review stopped its sandbox in 0.406 seconds
without an export. Host files and index stayed unchanged; the completed run cost
$0.0443 for 123,394 tokens. The report includes the earlier incomplete billing
response and the corrected accounting assertion. This is one fixture on one host.

Controller regressions cover parallel-to-sequential inheritance, successive
edits to the same file, exact cumulative replay, invalid exports, cancellation,
pre-dispatch validation, and refusal to execute Git hooks or content filters.
The opt-in HTTP fixture also checks a real two-stage MicroVM chain:

```sh
CAPTAIN_TEST_OPENSHELL_SEQUENTIAL_LIVE=1 CAPTAIN_OPENSHELL_PREPARED="$pilot_state" \
  go test ./cmd/captaincode -run '^TestOpenShellHTTPSequentialLiveQualification$' -count=1 -v -timeout 15m
```

The [2 October sequential result](results/2026-10-02-sequential-entry.json)
passed one two-stage chain through HTTP in 114.0 seconds. Each stage's worker
passed 17 gates on its first attempt and each stage tree passed 8 gates in a
fresh sandbox. Stage 2 started from stage 1's snapshot commit, whose tree was
stage 1's verified tree. Replaying the cumulative patch on a clone of the original
commit reproduced the final tree. Host files and the Git index stayed unchanged.

The worker patches and final tree are byte-identical to the parallel result for
the same two tasks (tree `efad0ba6`). Shield saw 15 requests and all 15 came back
priced: the ledger charged a measured $0.0326 for 91,166 tokens. A second request
was disconnected after stage 1 passed and stage 2's worker reached Landlock
enforcement. Its sandbox stopped in 0.405 seconds, the attempt was recorded as
cancelled with no export, and its charge was stage 1's bill alone ($0.0178,
the same 49,583 tokens as in the completed run). An earlier passing run, before
Shield recorded usage, produced the same patches and tree. This is one fixture
with one worker per stage, not a scale or reliability measurement.

Three earlier attempts stopped before any sandbox existed. The isolated test
`HOME` had no Docker context, so the lookup returned `/var/run/docker.sock`,
which Docker Desktop does not create. The VM driver then asked Docker Hub for
the local-only worker image. The live tests now resolve the context from your
account's home, and the pilot refuses an endpoint without a socket.

### Team results

On 30 September 2026, the example teams ran eleven times on the OpenRouter lanes
for `openai/gpt-oss-120b`: `fixture-12` twice and `fixture-both-lanes` nine
times, with one repair attempt allowed per task. They used the patched MicroVM
driver on one Apple M3 Max (16 cores, 128 GB). These lanes are experimental, and
these results are separate from the NIM results above.

The first two runs predate the provenance record in `run.json`. Their binaries'
build stamps, read afterwards, show Captain built from `186868f` and Shield from
`5bea2e2`, both from checkouts with uncommitted changes, so no commit names the
code they ran. The next two ran from clean builds of `22eccb6`. The three after
that ran Captain from a clean build of `7925bff` and Shield from `22eccb6`;
`7925bff` changed only the file times in the worker's payload and was later
reverted (see below). The last four ran Captain and Shield from a clean build
of `6108154`, which lists sandbox files in path order and sends tool-call IDs
in first-use order. Their `run.json` records all of that. One more run, built
from `73a1a4c`, is not counted: the shell that launched it was killed during
the director's rulings.

| | [fixture-12](results/2026-09-30-team.json) | [fixture-both-lanes](results/2026-09-30-both-lanes.json) | [fixture-12](results/2026-09-30-team-22eccb6.json) | [fixture-both-lanes](results/2026-09-30-both-lanes-22eccb6.json) |
| --- | ---: | ---: | ---: | ---: |
| Built from | not recorded | not recorded | `22eccb6`, clean | `22eccb6`, clean |
| Tasks; sandboxes at once | 12; 6 | 22; 8 | 12; 6 | 22; 8 |
| Passed in their sandbox | 11 | 21 | 12 | 21 |
| Landed / dropped by ruling / failed | 10 / 1 / 1 | 11 / 10 / 1 | 11 / 1 / 0 | 11 / 10 / 1 |
| Wall time | 186.8 s | 263.4 s | 143.1 s | 242.0 s |
| Sum of task times | 712.1 s | 1,227.9 s | 610.9 s | 1,143.5 s |
| Task, median (max) | 50.7 s (104.0) | 58.1 s (115.8) | 50.7 s (65.8) | 48.7 s (71.3) |
| Sandbox creation, median (max) | 22.6 s (24.6) | 24.9 s (30.7) | 22.1 s (24.6) | 23.2 s (29.4) |
| Worker, median (max) | 12.7 s (67.1) | 11.0 s (70.7) | 10.0 s (23.8) | 11.2 s (19.6) |
| Model requests through Shield | 91 | 168 | 91 | 165 |
| Integrated verification in a fresh sandbox | 10 files, 23.8 s | 11 files, 23.6 s | 11 files, 23.0 s | 11 files, 23.8 s |

| | [fixture-both-lanes](results/2026-09-30-both-lanes-7925bff-1.json) | [fixture-both-lanes](results/2026-09-30-both-lanes-7925bff-2.json) | [fixture-both-lanes](results/2026-09-30-both-lanes-7925bff-3.json) |
| --- | ---: | ---: | ---: |
| Built from | `7925bff`, clean | `7925bff`, clean | `7925bff`, clean |
| Tasks; sandboxes at once | 22; 8 | 22; 8 | 22; 8 |
| Passed in their sandbox | 20 | 21 | 21 |
| Landed / dropped by ruling / failed | 11 / 9 / 2 | 11 / 10 / 1 | 11 / 10 / 1 |
| Wall time | 238.5 s | 374.2 s | 238.8 s |
| Sum of task times | 1,168.9 s | 1,374.2 s | 1,118.8 s |
| Task, median (max) | 57.5 s (65.6) | 47.4 s (297.6) | 45.3 s (79.6) |
| Sandbox creation, median (max) | 23.1 s (28.8) | 18.6 s (29.7) | 20.6 s (28.1) |
| Worker, median (max) | 12.6 s (25.7) | 11.2 s (248.8) | 10.4 s (31.0) |
| Model requests through Shield | 159 | 167 | 168 |
| Integrated verification in a fresh sandbox | 11 files, 23.7 s | 11 files, 22.9 s | 11 files, 23.5 s |

| | [fixture-both-lanes](results/2026-09-30-both-lanes-6108154-1.json) | [fixture-both-lanes](results/2026-09-30-both-lanes-6108154-2.json) | [fixture-both-lanes](results/2026-09-30-both-lanes-6108154-3.json) | [fixture-both-lanes](results/2026-09-30-both-lanes-6108154-4.json) |
| --- | ---: | ---: | ---: | ---: |
| Built from | `6108154`, clean | `6108154`, clean | `6108154`, clean | `6108154`, clean |
| Tasks; sandboxes at once | 22; 8 | 22; 8 | 22; 8 | 22; 8 |
| Passed in their sandbox | 21 | 21 | 21 | 21 |
| Landed / dropped by ruling / failed | 11 / 10 / 1 | 11 / 10 / 1 | 11 / 10 / 1 | 11 / 10 / 1 |
| Wall time | 235.3 s | 230.6 s | 224.9 s | 231.6 s |
| Sum of task times | 1,091.0 s | 1,116.3 s | 1,072.5 s | 1,113.2 s |
| Task, median (max) | 46.8 s (70.6) | 52.5 s (60.8) | 43.1 s (74.3) | 49.1 s (63.0) |
| Sandbox creation, median (max) | 22.0 s (28.5) | 23.8 s (29.0) | 20.6 s (28.9) | 22.5 s (28.4) |
| Worker, median (max) | 9.6 s (18.6) | 9.0 s (16.0) | 9.4 s (22.4) | 9.6 s (16.3) |
| Model requests through Shield | 160 | 160 | 160 | 160 |
| Integrated verification in a fresh sandbox | 11 files, 22.9 s | 11 files, 23.6 s | 11 files, 23.7 s | 11 files, 23.7 s |

All eleven runs passed. On the host, every exported patch matched its report's
SHA-256. Applying each `integrated.patch` to a fresh clone reproduced the tree
the fresh sandbox verified (`5b249cf`, `ee80834`, `12a8efa`, `deefbc0`,
`c407b0d`, `bb4faaa`, `da6eaf8`, then `acb0151` and `57a9000` twice each).

Most of a task's time is the boundary, not the model. The worker's median was
9-13 seconds of a 43-58-second task. The rest is gateway readiness, sandbox
creation, the denial and cancellation tests (which stop and restart the VM),
the Shield-down refusal and the restart before export. The lone integrated
verification sandbox was created in 13.2-13.8 seconds. The medians were
22.1-22.6 seconds with 6 sandboxes at once and 18.6-24.9 with 8. Wall time was
20-27% of the summed task time. The second `7925bff` run took 374 seconds
because one worker waited out four HTTP 429 responses (below).

Eleven tasks failed, all on the SambaNova lane. Ten failed `sandbox_verify`
after two attempts. `csvline` in the first run raised `SyntaxError` both times.
`interval` failed in all nine `fixture-both-lanes` runs the same way: its only
edit, identical each time, added a docstring to `merge` and changed no code, and
the repair attempt edited nothing. The three tests that fail before any edit
still failed, and `merge([(8, 10), (1, 3), (2, 6)])` still returned
`[(8, 10)]`. `interval` passed on Cerebras all eleven times, and `csvline`
passed on SambaNova in the other ten runs. Of the 211 tasks that passed, 209
passed on their first attempt. The repair budget rescued two, both `humanize`
on Cerebras, in the second `fixture-12` run and the second `7925bff` run. The
failed states were kept for inspection.

The other, `duration` in the first `7925bff` run, never got an answer.
OpenCode opens a session with two requests. Shield passed the first, and then
the TLS link between the sandbox and Shield's middleware failed
(`SSLV3_ALERT_BAD_RECORD_MAC`, then `TSI_DATA_CORRUPTED`). The sandbox refused
the second with `403 middleware_failed` and logged a middleware-failure finding.
The worker stopped on that error after 2.3 seconds, before the first was
answered. The middleware forks a Shield process
for every request and response while gRPC serves TLS on other threads. By
default grpcio 1.84.0 hooks every fork; twice in the 300 milliseconds before the
corruption it logged that other threads were calling into gRPC and skipped its
fork handlers. The forked child only runs Shield and never uses gRPC, so the
middleware now starts with `GRPC_ENABLE_FORK_SUPPORT=0`. A stress test on the
host drove the real middleware and Shield with 300 request and response cycles
from 4 threads, each cycle on a new TLS connection. With the default, 8 of 12
runs logged corruption and 11 of their 3,600 cycles failed. With the setting,
none of 12 did, and each ran faster than its paired default run (22.5 seconds
against 26.1 on average). At 20 cycles on 2 threads, neither setting corrupted
any of 30 runs. TLS and the token checks are unchanged.

All 1,649 model requests crossed Shield with the pinned model and provider
policy, and none were blocked. The lane's pinned provider completed 1,626 with
HTTP 200, and no successful response came from another provider. HTTP 429 came
back 15 times, 11 on Cerebras and 4 on SambaNova, and Shield delivered each as
a provider error with no fallback. After the three in the first two runs,
OpenCode sent its next request about 60 seconds later, and those tasks had the
three slowest workers of those runs (66-71 seconds). In the second `7925bff`
run, `roman` on Cerebras got four, and its worker ran 249 seconds. The four
`6108154` runs got none. Eight requests have no response record and were not
blocked. Each was one of the two requests OpenCode opens when a session starts.
Five got HTTP 200 headers but no completed response. Three got nothing:
`duration`'s two (above) and one in the first run, whose task passed and whose
logs were not kept. Task mode plants no secrets, so nothing was masked.

The tool-less director made 91 rulings, and none failed. The 22 in the first
four runs mostly preferred the smaller change, and eight of them were checked
by reading the patches. Of the 69 later rulings, only `csvline` in the
`6108154` runs was checked (below):

- `hexcolor`: the dropped patch checks digits with `int(x, 16)`, which accepts
  a sign or a space: `parse_hex("#-12345")` returns `(-1, 35, 69)`. This holds,
  and the tests do not cover it.
- `csvline`, twice: the landed patch keeps a quote in the middle of a field
  literally, as Python's `csv` module does, and the dropped one opens quoting
  there and can swallow commas. This holds, with the lanes swapped between the
  two runs, and the tests do not cover it.
- `semver`: the dropped patch's leading-zero check runs on `str(int(...))` and
  can never fire. This holds.
- `roman`, twice on the same SambaNova patch: it refuses inputs the original
  accepted. This holds: `4.0` is now refused.
- `humanize`: the dropped patch adds non-ASCII characters (a non-breaking
  hyphen, a narrow no-break space and an arrow). This holds.
- `camel`: it kept the leading underscore of `_fooBar`, although the prompt
  says the result never starts with one. This was a judgment call.

A ruling chooses among candidates that already passed their own tests; it is
not verification.

Repeats show where two runs of one task part. Before `6108154`, each task ran
five or seven times on its lane with the same prompt: 352 pairs of the same
task on the same lane. Of these, 27 involved a repair attempt and 20 opened
with different requests, which leaves 305 compared step by step. OpenCode gives
every tool call a random ID and sends it back in the next request, so no two
repeats sent the same request bytes after their first tool call. Apart from those IDs,
whenever two workers had seen the same history (prompt, tool calls and tool
outputs), they gave the same answer: 1,197 of 1,197 steps, on both lanes.
Every split started outside the model. In 138 pairs it was the first `glob`,
whose file list OpenCode returns in the order ripgrep's parallel walk finds the
files. In 11 it was a test run whose output differed only in its numbers, such
as timings. The 156 pairs that saw the same tool outputs throughout produced
byte-identical patches, and 25 of the 149 that split still converged on the
same patch.

`7925bff` assumed OpenCode lists `glob` results newest first, and gave each
payload file its own modification time. OpenCode 1.18.32 does not sort them:
its glob tool prints `rg --no-config --files` output in the order ripgrep
writes it. In the three runs built from `7925bff`, the first `glob` still split
31 of 59 compared pairs, so it was reverted. `--no-config` also rules out a
ripgrep config file, so `f4efeaa` puts a wrapper ahead of `/usr/bin/rg` in the
sandbox image that adds `--sort=path`. The worker gate checks that the listing
is in path order before any model call.

`6108154` also renames the tool-call IDs in each upstream request to `call_1`,
`call_2`... in order of first use, one-to-one within the request; responses
keep the provider's IDs. In the four runs built from it, there were 132 pairs.
The six of `interval` on SambaNova involved a repair attempt, and 120 of the
other 126 matched step for step from the first request to the patch. While two
histories matched, all 642 requests after the opening pair were byte-identical,
and in all 768 steps with byte-identical requests the answers matched. That is
the question [ADI](../../docs/ADI.md) asks of one call, asked inside the agent
loop. The body hash in Shield's audit now identifies a trajectory. The other six
pairs split at step 5, a unittest run whose output differed only in its elapsed
time (`0.000s` against `0.001s`): `semver` on Cerebras in the fourth run, which
still produced the same patch, and `wrap` on SambaNova in the third, which did
not (the director dropped SambaNova's `wrap` in every run). Failures repeat too:
`interval` on SambaNova made the same edit in all nine runs.

What still varies is the director. Each lane wrote the same `csvline` patch and
the same report in all four runs, so the director got the same prompt four
times. The two patches differ only in the docstring, comments and one error
message. Each time it called their logic identical. Twice it preferred
SambaNova's error message; twice it broke the tie "by stable id order" and
landed Cerebras's. Its other nine rulings were the same in all four runs, so the
integrated tree followed `csvline`: `acb0151` in the first and third runs,
`57a9000` in the second and fourth. A later change treats a ruling that calls
the patches equivalent as a tie and lands the lowest contender id, so that
flip is the harness's, not the model's. This is an observation on one fixture,
not a determinism test; the lanes stay separate.

Limits:

- Only text edits to existing regular files land: no new, deleted or renamed
  files, mode changes or binaries.
- There is one winner per conflict group; overlapping patches are never merged.
- The director sees each patch truncated to 2,000 characters and the worker's
  unverified report. A ruling that prefers one contender is still a model
  call, so the same prompt can land a different worker. A ruling that calls
  the patches equivalent lands the lowest contender id.
- A change that breaks another landed task through a different file is caught
  only by the integrated verification. That failure fails the run; Captain does
  not retry without the culprit.
- The integrated tree has no ref, so `git gc` may prune it; the patch is the
  durable result.
- These are 222 tasks on one small fixture and one host. They exercise the
  harness at 6 and 8 sandboxes at once; they are not a task-success rate or a
  provider ranking.

## One worker in an existing sandbox

`sandbox_worker.py` runs one OpenCode worker in a sandbox that someone else
created, with one MCP server. It never creates, stops or deletes the sandbox.
The caller's sandbox must already have the inference provider attached and a
policy that allows the model host and the MCP route.

```sh
printf '%s\n' "$MCP_TOKEN" | python3 sandbox_worker.py --sandbox NAME \
  --mcp-port 8765 --prompt-file task.txt --out worker.jsonl
```

- The MCP token is the first line of stdin. It reaches the worker on the
  exec's stdin, never in an argument, a file or the uploaded config. The config
  names it as `{env:MCP_TOKEN}`. A transcript that contains it is not kept.
- `--mcp-host` defaults to `host.openshell.internal`, `--mcp-path` to `/mcp`.
  `--mcp-scheme https` reaches an MCP server outside the host; OpenShell
  terminates the sandbox's TLS with its per-sandbox CA. The default is `http`,
  which is refused for any host but `host.openshell.internal`, `127.0.0.1` and
  `localhost`, so the token never leaves the machine in cleartext.
- `--profile` defaults to `anthropic`: `claude-sonnet-5-5` from Anthropic's
  own API. `claude-bedrock` and `claude-vertex` request
  `anthropic/claude-sonnet-5.5` through OpenRouter, served by Amazon Bedrock or
  Google Vertex with ZDR. OpenRouter lists no Claude ZDR endpoint served by
  Anthropic directly. `anthropic-opus` is the same lane with `claude-opus-5-5`.
- `--tools` and `--mcp-tools` list the tools the model may use, comma-separated
  (`--tools bash --mcp-tools list_items,get_item`). With either, every
  other OpenCode tool and MCP tool is denied, and OpenCode leaves it out of the
  model request. Without them, every tool is allowed.
- The MCP entry has OAuth off, so OpenCode never asks for `/.well-known/...`.
  OpenCode 1.18.32 sends `initialize` with `protocolVersion` `2025-11-25` and
  no `MCP-Protocol-Version` header. It then sends the version the server
  answered in that header on every later request, and `notifications/cancelled`
  after a tool call it no longer waits for.
- **This command does not pin the route.** It writes the profile's model and
  host into OpenCode's config and records them as `requested_route`. The pin is
  enforced only by Shield on the sandbox's gateway, which must run the same
  `--profile`. If Shield runs another profile, the request is refused (wrong
  model). If the sandbox's policy sends the model host through no Shield,
  nothing is pinned.
- It uploads `opencode.json` and the prompt to `/sandbox/captain-worker`.
  `HOME` and `TMPDIR` point there too, because the sandbox keeps `/tmp`
  read-only. It runs
  one `opencode run --format json` in `--workdir` and writes the transcript to
  `--out`. It prints one JSON line with the sandbox, profile, requested route, MCP URL,
  exit code and transcript SHA-256.
- `--timeout` (default 1800 seconds) is one limit for the whole run. The
  sandbox check gets at most 30 seconds of it and the upload at most 90, never
  more than is left; the worker gets the rest. When the limit runs out before
  the worker starts, during a step or before one, the run ends as out of time:
  the line's exit is 124, the transcript is empty and the worker never starts.
  A check or upload that reaches its own 30 or 90 seconds with time left is an
  error, because the gateway is slow or stuck.
- The line's `usage` totals OpenCode's own events: one `step_finish` per model
  turn (`part.tokens`, `part.cost`) and one `tool_use` per tool call
  (`part.tool`). It is the worker's account. Shield's audit is the record of
  model requests, and it also counts the title request, which has no
  `step_finish`.

`test_sandbox_worker.py` checks the calls against a stand-in `openshell`. With
`opencode` installed it also runs a real OpenCode against a stub model and a
stub MCP server. It checks that the tool call carries the token and that the
model is offered only the listed tools. It passes with OpenCode 1.18.32
inside the worker image and with 1.19.3. No provider key is used.

## Shield on an existing OpenShell 0.1.12 gateway

The pilot starts its own 0.1.2 gateway. Shield also works behind an OpenShell
0.1.12 gateway that is already running, such as the Homebrew service. 0.1.12
still calls the legacy `EvaluateHttpRequest` and `HttpResponsePreReturn` hooks
Shield implements. They are deprecated and removed in 0.2.0. Every message
Shield uses is unchanged; 0.1.12 adds the `HttpHooks` service and new enums.

Checked on 13 December 2026 with a separate 0.1.12 gateway on another port,
configured like the Homebrew one:

- The gateway registered Shield from a `gateway.d` drop-in at start-up.
- A sandbox's POST to `openrouter.ai/api/v1/chat/completions` with an unpinned
  model reached Shield with the supervisor's token and was refused:
  `403 middleware_denied`, `middleware: captain-shield`. Nothing reached
  OpenRouter.

What it needs:

- **The gateway's identity.** Shield accepts calls signed only by
  `openshell-gateway:<id>`. Start it with `--gateway-id openshell` for the
  Homebrew gateway. The default is the pilot's `captain-pilot`.
- **The gateway's public JWT key** at `<state>/certs/jwt/public.pem`. For
  Homebrew it is `/opt/homebrew/var/openshell/tls/jwt/public.pem`. No private
  key is copied.
- **Its own server certificate**, at `<state>/certs/server/tls.{crt,key}`, for an
  address that both the host and the sandbox containers can reach: the host's
  LAN address, not `127.0.0.1`. From inside a container, `127.0.0.1` is the
  container itself. The supervisor then fails closed with
  `binding_not_described`.
- **Stubs from the 0.1.12 protos** (`extension.proto`,
  `supervisor_middleware.proto` at `v0.1.12`), and the Shield binary at
  `<state>/shield`.
- Start Shield with `--host` set to that LAN address, so it listens on that
  one address and not on every interface. The default, `0.0.0.0`, is kept for
  the pilot's own gateway. Every call must still carry the gateway's signed
  token.
- A drop-in `gateway.d/captain-shield.toml` next to the gateway's base config:

  ```toml
  [openshell]
  version = 2

  [[openshell.supervisor.middleware]]
  name = "captain-shield"
  grpc_endpoint = "https://HOST_IP:18901"
  tls_ca_cert_path = "/path/to/shield-pki/ca.crt"
  max_payload_bytes = 4194304
  timeout = "5s"
  ```

- A sandbox policy with a `network_middlewares` entry that sends the model host
  through `captain-shield`, with `on_error: fail_closed`.

The `anthropic` profile is the lane for Anthropic's own API:

- Only `POST https://api.anthropic.com/v1/messages` is accepted.
- The request must name `claude-sonnet-5-5`. `fallbacks`, `mcp_servers`,
  `container` and server tools (web fetch, code execution) are refused,
  because they would let the provider pick another model or reach the network
  for the model. `max_tokens` is clamped to the profile's output limit.
- Shield asks for the whole response and checks that it names the model. It
  then sends the worker the same events a streaming request gets.
- Each audit record names the host, path and model, and the response record
  adds the usage and the latency. No body is written.
- `--profile anthropic-opus` is the same lane for `claude-opus-5-5`, priced at
  $4 and $20 per million tokens, $0.20 for a cache read and $8 for a cache write. A Shield on it refuses every other model,
  Sonnet included.
- `--profile kimi-pro-fireworks` sends `moonshotai/kimi-k3.1-pro` through
  OpenRouter to Fireworks only, with zero data retention and no fallbacks.
  Shield replaces any routing the caller sends with that block. A response
  that names another model or provider is refused. Zero data retention is
  requested, not verified: no response shows it, so Captain relies on
  OpenRouter to enforce it. The cap prices it at
  $2.50 and $12.50 per million tokens.
- `--max-requests N` refuses every model request after the Nth with
  `shield_request_limit`, and `--max-cost-usd` refuses one whose worst case
  passes the cap. Both count from the audit file, so a restart grants nothing
  twice. Use a new state folder, or a new audit file, for each run.
- This route has no per-request retention flag. Zero data retention is a
  setting of the Anthropic organisation, checked outside Shield.
- `anthropic.yaml` is the OpenShell provider profile for this lane. It sends
  the key as `x-api-key`. It passes `openshell profile lint` on 0.1.12. It has
  not been used with a key.

Cautions:

- **`openshell-gateway generate-certs` overwrites the CLI's client
  certificates.** Even with `--output-dir`, 0.1.12 also writes them to
  `$XDG_CONFIG_HOME/openshell/gateways/openshell/mtls`. Run it with
  `XDG_CONFIG_HOME` set to a scratch folder.
- The gateway registers middleware at start-up and refuses to start if Shield
  does not answer. Start Shield first. If Shield stops later, requests through
  it are refused.
- A change of the host's LAN address breaks the registration until the drop-in
  and the certificate are updated.
- To undo: delete the drop-in, restart the gateway, then stop Shield.

## Boundary

| Component | Location and authority |
| --- | --- |
| Controller | Host; creates only a disposable fixture repository and private run state |
| Worker and tests | OpenShell sandbox; fresh OpenCode process, no shared host server |
| NIM credential | OpenShell's encrypted credential store; workload receives a placeholder |
| Shield | Host middleware; authenticates gateway/supervisor JWTs over verified TLS, calls Captain's existing redaction engine |
| Network | Only approved binaries may POST to the selected provider's chat-completions path; all other destinations are denied |
| Files | `/sandbox` and runtime scratch paths are writable; system paths have explicit read access; `/outside` is excluded |
| Landing | Only the bounded text edit to the fixture's existing `slugify.py` is accepted |

Middleware runs **before credential injection**. It decodes JSON before masking
strings, preserving integer precision and catching Unicode-escaped secrets in
tool output. Masking remains enabled even if `CAPTAIN_REDACT=off` is inherited.
Malformed, compressed, oversized, wrong-model or out-of-scope requests are
refused. Redactor or audit-write failures also deny the request.

The middleware masks outbound requests and restores identities in complete JSON
responses. For OpenCode's streaming requests, it explicitly requests
`stream: false` from NIM, removes `stream_options`, restores the complete JSON,
and returns equivalent SSE content/tool, finish, usage and `[DONE]` events to
OpenCode. Tool arguments are decoded before restoration and encoded again, so
quotes in an original identity do not corrupt the tool's JSON. Arguments that do
not decode to a JSON object are delivered as text and never regain secrets;
OpenCode reports them to the model as an invalid tool call instead of the run
failing. Secret placeholders in prose, reasoning and error responses remain
masked.
Only structured arguments for a tool offered in the paired request can regain
secrets that Shield actually masked in that request. A placeholder alone never
authorizes a vault lookup. Invented handles, handles from a different request
or sandbox, and unoffered tools are refused. Replacement walks parsed argument
values and keys, rejects key collisions and bounds expansion before emitting
JSON. The worker receives no partial answer before the complete response is
checked.

Both response input and replacement must fit 4 MiB. OpenShell bounds whole-body
collection after response headers to two minutes; the worker still has its
overall ten-minute deadline. Unsupported, compressed, partial, `no-transform`,
malformed or oversized responses are refused, as are restoration or audit-write
failures. There is no fallback to uninspected responses. Provider error statuses
keep their JSON format rather than being converted into successful SSE events.

The request/response association is keyed by authenticated sandbox and request
IDs, limited to 128 pending entries, and expires after ten minutes. Each entry
holds at most 1,024 observed secret handles and their original values. This
per-request authorization map exists only in middleware memory and is consumed
at response preflight. Shield's existing owner-only vault remains on disk.
The Go adapter returns this private mapping separately from the outbound model
body. It is never copied into audit records or sent to the provider. Missing,
replayed or expired associations refuse response delivery. Restarting middleware
during inference loses this transient association and fails closed; it does not
resume an in-flight model call. Completed-worker artifact recovery is unchanged.

The fixture uses synthetic secrets, a synthetic operator identity, and paths
under `/sandbox`. The live gates require a response restoration audit event and
the original synthetic identity in the worker's final answer. The tool-secret
gate additionally requires an audited restoration and a tool output containing
the SHA-256 of the synthetic credential. Final answers must not contain that
credential. Tool arguments and worker transcripts are private local artifacts:
restored values can appear there, just as they can in the files the worker reads.
Normal filesystem and network enforcement still applies to every tool call.
General repository snapshots, task routing and broader qualification remain
outside this fixture pilot.

OpenShell 0.1.2 excludes `text/event-stream` and `multipart/x-mixed-replace` from
`WHOLE_BODY_BYTES`, even for responses within the size cap. Its `STREAM_BYTES`
mode forbids holding input across units. A native SSE-buffering attempt was
therefore refused at preflight, with no changes landed. The JSON-to-SSE adapter
uses the existing supported response modes; low-latency streaming restoration
remains unresolved.

No prompts, bodies or credentials are written to the middleware audit. It
records request/sandbox IDs, masking counts, hashes, and synthetic-canary
observations. The gateway retains its own policy/network logs. The private
state directory also contains a credential store, TLS keys and Shield vault;
do not publish that directory. The checked-in result is sanitized.

## Run

Prerequisites: Python 3.12+, Go matching this repository, `uv`, `curl`, Git and
Docker. Supported bootstrap platforms are Apple Silicon macOS and Linux
arm64/x86_64. A Linux worker image is used on either host. Ports are dedicated
to the pilot; the gateway uses client-certificate authentication and Shield
requires signed, audience-checked extension tokens. Telemetry is disabled.

From the repository root:

```sh
pilot_state=$(mktemp -d /tmp/cc-openshell.XXXXXX)
python3 examples/openshell-pilot/prepare.py --state "$pilot_state"
"$pilot_state/venv/bin/python" examples/openshell-pilot/pilot.py --state "$pilot_state"
```

`NVIDIA_API_KEY` must already be in the controller's environment. It is passed
only to the provider-registration process, never through command arguments,
the snapshot, image build or worker environment. The selected model is fixed
to `z-ai/glm-5.3-flash`; there is no provider fallback. This makes a real NIM
request only after the runtime and pre-worker checks pass.

`prepare.py` verifies the pinned archive hashes, installs hash-locked Python
wheels into the private virtual environment, generates protocol bindings from
two pinned NVIDIA proto files, builds the Shield adapter, and builds the worker
image. It does not run downloaded install scripts or modify the host's PATH.
The image's Debian packages are installed by apt from its signed repositories;
the base image and OpenCode binary are pinned in the Dockerfile and artifact lock.
The image also includes a pinned Debian `ripgrep` package. OpenCode otherwise
tries to download that tool on its first glob or content search, which the
network policy denies. Both searches run through OpenCode inside the sandbox
before the first model request; missing tools or incorrect results stop the run.

For the MicroVM backend, pass `--runtime vm` to both commands, and pass the
locally built driver to `prepare.py --vm-driver`. The bootstrap signs that
local binary with the macOS hypervisor entitlement. This does not grant the
workload additional filesystem or network access.

Use a short state path under `/tmp`: macOS's default `$TMPDIR` path can exceed
the MicroVM driver's Unix socket limit. The pilot checks this before starting
services and reports a shorter-path remedy.

Sandbox environment settings are supplied through OpenShell's `--env` API.
The VM backend does not inherit the worker image's Dockerfile `ENV` values.
The explicit settings select the NIM configuration, disable external model
catalog/plugin updates, and prevent Python bytecode from entering the diff.

All work runs in the foreground. Worker execution has a 10-minute deadline;
SIGINT and SIGTERM request sandbox cleanup. The controller shuts down its services before
returning. A completed run deletes its sandbox. An unsuccessful worker retains
its sandbox workspace and requests a stop; inspect `cleanup.log` if that stop
cannot be confirmed. A failed startup has no worker artifacts and is deleted.

Each state directory has one controller owner. Both preparation and execution
acquire a nonblocking OS file lock before reading checkpoints or starting
services. A competing invocation exits without modifying the active run.
The lock releases when its owner exits, including after a crash; do not delete
`controller.lock` to override an active owner. Preparation refuses a directory
that already contains a checkpoint. Invalid start/resume requests leave the
previous report and checkpoint unchanged.

After exporting, the first controller stops its services and releases ownership
before starting the recovery controller. Only the new owner may update the
checkpoint or perform cleanup. This prevents a second resume from interfering
with the first controller's gateway, middleware or landing operation.

## Acceptance gates

1. Qualify the runtime kernel, exercise OpenCode's glob and content search without
   a model call, and verify the unmodified fixture has three failing tests.
   This proves the worker tools function under policy and the task is not vacuous.
2. Require explicit permission errors for reads and writes under `/outside`.
   The canary is world-readable and its directory world-writable in the image,
   so ordinary Unix permissions cannot account for those denials.
3. Require explicit refusals for an unrelated network destination and an
   unapproved NVIDIA API path. A timeout is not a passing denial test.
4. Time out a remote parent with a sleeping child, require a successful
   `sandbox stop`, then verify the recovered VM has a new boot identity.
   OpenShell 0.1.2's exec timeout alone leaves a descendant alive. The controller
   therefore cancels the whole sandbox on remote or local transport deadlines;
   it never treats disconnection as cancellation.
5. Run one OpenCode worker; require the unchanged fixture tests to pass. Require
   audit observations that Shield masked the synthetic secret from tool output
   and restored the synthetic operator identity in the worker's final answer.
   Require a request-scoped tool-secret restoration, the correct synthetic
   credential hash in tool output, and no raw credential in final answers.
6. Stop Shield and require the next otherwise valid model request to be refused.
7. Flush the completed snapshot and export with `sync`, save the pending-export
   checkpoint, stop the first controller's services, and
   launch a fresh controller process against the same gateway database. Restart
   the sandbox and rerun tests before downloading the diff.
8. Reject changed target HEAD/worktree, altered tests, extra files, symlinks,
   mode changes, binary diffs or oversized exports. Check and apply the patch
   against the starting revision in an isolated Git index, then compare the
   resulting bytes with the exported file before changing the landing file.
   Save the validated hashes durably and replace the file atomically.

The controlled restart point is after successful worker completion, diff
capture against the recorded starting commit, and a successful guest `sync`,
before download. VM stop is abrupt: unflushed guest writes can be lost. It does not claim mid-inference resumption. A pending
export can be resumed manually without submitting another model task:

```sh
"$pilot_state/venv/bin/python" examples/openshell-pilot/pilot.py --state "$pilot_state" --resume
```

Recovery also covers interruption immediately before or after the local file
replacement. The saved `landing_pending` checkpoint pins the patch, original
file and expected result. Resume accepts either the unchanged original or the
exact recorded result, while refusing changed exports, staged changes, other
files, mode changes or subsequent edits. It does not submit another model task
or restart the worker. A completed landing can be verified again with the same
command; after confirmed sandbox deletion this needs neither OpenShell services
nor an API key. Runtime cleanup is still required for a retained sandbox.

The report records gateway readiness, sandbox creation, worker duration and
sandbox restart duration separately, plus attempts and successful tasks. A
single passing task would establish a functional smoke test, not a reliability
estimate. Expansion remains gated on all live checks passing.

## Artifacts and tests

`report.json` contains verdicts and timings. `checkpoint.json` pins the sandbox
name, base revision and snapshot/test hashes. `snapshot.tar`, `result.patch`,
`recovered-slugify.py`, the disposable `landing/` repository, worker output,
test logs, Shield audit and gateway/sandbox logs remain in the private state.
The report returns `inconclusive` for infrastructure errors or worker/transport
deadlines and `fail` for an observed acceptance failure. Expired workers retain
their captured output and elapsed time, stop the sandbox, and skip verification
and landing; tool-reported test success does not count as completion. The process
exits nonzero for either verdict.

```sh
go test ./examples/openshell-pilot/shield
PYTHONPATH="$pilot_state/generated" PILOT_SHIELD_BIN="$pilot_state/shield" \
  "$pilot_state/venv/bin/python" -m unittest discover \
  -s examples/openshell-pilot -p 'test_*.py' -v
```

Adapter tests cover cancellation on both remote and local deadlines, real Captain masking, malformed input, credential identity,
JWT expiry/audience/signature, protocol negotiation, closed request/response scope,
redactor/audit failure, patch validation, checkpoint persistence, strict-cap
reservation, refusal, settlement, breach and audit rebuild, and a middleware
started without gRPC fork handlers. These are not substitutes for live OpenShell
enforcement tests.

Landing regressions cover mismatched exports without modifying the checkout,
interruptions on either side of atomic replacement, repeated completion in a
fresh process, and preservation of user edits. Controller regressions cover
competing entrypoints, lock release after exceptions and process death, unsafe
lock files, and preparation over an existing checkpoint. CI runs the controller,
landing and diff tests on Linux and macOS without model calls or OpenShell.
Worker regressions cover missing or broken search tools, refusal to submit a
model task after a failed gate, and deadline verdicts with retained partial output.
Response regressions cover completion-to-SSE conversion, separate choices/tool
calls and reasoning, escaped identities in tool arguments, legacy function calls,
large integers, preserved secret placeholders, input/output caps, request pairing,
provider errors, and fail-closed service or audit errors. Tool-secret regressions
cover forged handles after vault population, cross-request and cross-sandbox
refusal, offered-tool restrictions, JSON escaping, colliding keys, bounded
expansion, and keeping secrets out of prose, reasoning, errors and audits.
The standard-library
response tests also run in CI.

Task-mode regressions cover spec validation and bounds, patch scope, snapshot
pinning and refused sources, protected files, baseline expectations, worker-tool
visibility, Shield mediation on the pinned model and provider, the repair loop,
recovery export and verify mode. They also check that every example team task
is valid and fails at the base revision; these tests run in CI. Captain's side,
`go test ./pkg/captaincode -run 'OpenShell|ShellJoin|ToolLessClaude'`, drives a
fake pilot through landing, conflicts with and without a director, a failing
integrated tree, cancellation and refused setups.
Python lint runs with
`ruff check examples/openshell-pilot`; Go checks use `go vet ./...` and the
Shield test command above.

## Optional dependencies

The repository's `go.mod` and `go.sum` are unchanged. Everything below is used
only by this example and is pinned in `artifacts.lock.json`, `requirements.txt`
or the Dockerfile:

- NVIDIA OpenShell CLI, gateway, prover and runtime images: 0.1.2 (Apache-2.0).
- OpenCode: 1.18.32 (MIT), downloaded as its platform binary without npm scripts.
- Python image: 3.12 slim Bookworm, pinned by image digest; Git, curl and CA
  certificates are installed inside that image.
- ripgrep: Debian Bookworm `13.0.0-4+b2`, from the signed Debian archive,
  maintained by Debian Rust Maintainers (MIT/Unlicense; completion files BSD-3-Clause).
- Python wheels: grpcio 1.84.0, grpcio-tools 1.84.0, protobuf 7.36.2,
  PyJWT 2.15.1, cryptography 50.0.1, cffi 2.1.1, pycparser 3.0,
  setuptools 84.0.0 and typing-extensions 4.16.0.

Package names and publisher/source metadata were checked on PyPI and npm.
The wheels use Apache-2.0, BSD, MIT or PSF licenses. NVIDIA's proto files retain
their Apache-2.0 notices in the downloaded run directory.

Upstream references are pinned to
[OpenShell v0.1.2](https://github.com/NVIDIA/OpenShell/tree/v0.1.2):
[support requirements](https://github.com/NVIDIA/OpenShell/blob/v0.1.2/docs/about/support-matrix.mdx),
[middleware](https://github.com/NVIDIA/OpenShell/blob/v0.1.2/docs/extensibility/supervisor-middleware/index.mdx),
and [extension authentication](https://github.com/NVIDIA/OpenShell/blob/v0.1.2/docs/extensibility/overview.mdx).

### Startup recovery qualification

Run the opt-in public fixture with a prepared MicroVM runtime, local worker image,
provider key and Docker socket available:

```sh
CAPTAIN_TEST_OPENSHELL_STARTUP_LIVE=1 CAPTAIN_OPENSHELL_PREPARED="$pilot_state" \
  go test ./cmd/captaincode -run '^TestOpenShellStartupLiveQualification$' -count=1 -v -timeout 15m
```

The test exits the initial coordinator after its first verified stage, reloads
and reconciles the isolated ledger, rejects an altered plan, and runs the startup
recovery queue. It checks stage reuse, duplicate refusal, one cumulative charge,
durable export/handoff, patch replay, and unchanged host files and index. It does
not restart the user's brain.

The [2 October startup recovery report](results/2026-10-02-startup-recovery.json)
passed in 138.9 seconds: 57.8 for the initial stage and 81.1 for recovery. Both
stages passed 17 worker and 8 integration gates, with one cumulative charge for
11 requests, 64,140 tokens and $0.0230. It qualifies the startup queue after ledger
reload on one public fixture and one host; it is not a full brain-process restart
or release qualification.
