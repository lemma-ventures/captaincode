# Signed prompts

Status: branch work, not released. The live brain is not changed by a build.

## Contract and threats

A user has a name and approved public credentials. OS account names are not
identity. A local dashboard and a hub are untrusted carriers. The brain checks
an exact prompt, machine, linked folder, validity window, nonce, origin, RP ID,
user presence, user verification, signature, and counter before it grants trust.

P1: A failed check changes no credential, counter, nonce, or inbox item.
P2: A nonce can authorize one prompt. Replay state survives a restart.
P3: Registration requires a five-minute terminal code or a trusted user's signature.
P4: A verified prompt resets the sent quota and runs as a typed turn.
P5: The always-ask list (force push, branch delete, tag or release, publish, payment) needs a separate signed decision. Prompt approval is not that decision.
P6: The client receives injection findings for the exact text before signing.
P7: Unsigned messages retain the existing sent-turn restrictions.

The finite model in `formal/presence_model.py` checks replay exclusion,
no state change for invalid input, and separation of prompt and decision authority.
It assumes correct cryptographic verification and durable serialized storage.
It does not prove cryptography, browser display, OS isolation, or shell semantics.

The attacker can edit, delay, duplicate, and route messages. The attacker cannot
use the user's passkey with user verification. A compromised browser origin,
compromised OS account, or an unjailed process that can alter the trust file is
outside this proof. Human review of findings remains a client responsibility.

## Local setup

Run these commands in a terminal on the target machine. A sent turn, a worker
process, a pipe, and HTTP cannot issue an enrollment code, import keys, remove
keys, link folders, or change settings.

```sh
captain presence link repo /path/to/repository
captain presence link tools git@github.com:example/tools.git   # not cloned here yet
captain presence enroll operator --origin http://localhost:8781
captain presence list
captain presence remove operator CREDENTIAL_ID
captain presence window 900
```

`link` takes a folder or a git remote. Given a remote (`https://`, `ssh://` or
`user@host:owner/repository`), it clones the repository into the root allowed
with `captain presence allow-root` (`--into <root>` when there are several),
under the repository's own name, then links that folder. So a repository that
is not checked out on this machine yet is offered in one command. The clone
runs in your terminal, with your credentials, and only over https or ssh
(`GIT_ALLOW_PROTOCOL=https:ssh`). A folder that already holds a clone of the
same remote is linked without cloning again; one that holds anything else is
refused.

`enroll` prints a random one-time code. It expires after 300 seconds. Enter the
code in a local dashboard. Registration binds the code, machine, user, origin,
RP ID, label, nonce, and expiry in the `webauthn.create` challenge. The code is
consumed only after validation. A failed registration leaves it usable until
expiry. The server stores its SHA-256, not its plaintext.

The default enrollment origin is `http://localhost:14097`. Set `--origin` to
the dashboard's actual origin. The brain does not serve a dashboard page.
Use `localhost`, including when an SSH tunnel carries the HTTP requests.

```sh
ssh -L 14097:127.0.0.1:14097 target-machine
```

A dashboard on `http://localhost:8781` can call `http://localhost:14097` through
that tunnel. The passkey operation occurs on the approving device. Configure
`http://localhost:8781` on the target brain. A credential's origin includes the
port; changing that port requires a credential for that origin.

A future hub uses an HTTPS origin. Add it in a terminal:

```sh
captain presence origin https://example.org
```

This implementation requires the RP ID to equal the origin's hostname. It
accepts HTTP only for `localhost` with an explicit port. It accepts HTTPS for
domain names. It refuses IP RP IDs, paths, queries, fragments, and user info.

## Public-key transfer

```sh
umask 077
captain presence export > public-credentials.json
captain presence import public-credentials.json
```

Export contains `{ "v": 1, "users": [...] }`. It contains credential public
keys and metadata. It excludes the machine ID, folder paths, origin allowlist,
nonces, tickets, grants, decisions, and audit records. Import merges users by
name and rejects duplicate credential IDs. Import never adopts another
machine's ID or adds an allowed origin. Configure the origin and folder links
on each receiving machine. The approving device must still possess the
private key. Copying this file cannot copy a passkey.

A user name is an ASCII label of 1 to 128 characters: a letter or digit first,
then letters, digits, `_`, `.`, or `-`. Folder labels use the same format. Device
labels can contain Unicode and have a 128-byte limit. A label is descriptive;
`attestation: "none"` does not prove a device manufacturer or hardware model.

## Store format

The store is `~/.config/captain/presence.json`, mode `0600`. It is denied to
sent-turn file tools and shell jails. No private key is stored. The adjacent
`.lock` file serializes terminal and brain changes. Writes use a temporary
file, file sync, atomic rename, and directory sync. A symlink or a store with
permissions other than `0600` is refused.

```json
{
  "v": 1,
  "machine": "random-base64url-id",
  "allowed_origins": ["http://localhost:8781"],
  "folders": {"repo": "/path/to/repository"},
  "window_seconds": 900,
  "users": [{
    "name": "operator",
    "credentials": [{
      "id": "base64url-credential-id",
      "public_key": "base64url-COSE-public-key",
      "algorithm": "ES256",
      "rp_id": "localhost",
      "origin": "http://localhost:8781",
      "sign_count": 0,
      "device_label": "laptop",
      "created_at": "2026-10-22T12:00:00Z"
    }]
  }]
}
```

Runtime fields are `used_nonces`, `screened`, `enrollment_tickets`, `grants`,
`decisions`, and `audit`. Expired replay and screening entries are removed on
successful writes. Rejections do not prune or change the trust state. The
nonce store survives restarts. The audit records accepted prompts and signed
decisions. Prompt records include user, credential ID, device label, machine,
folder, text hash, and Unix time. They contain no prompt text or signature.
Refusals log a reason code without credential material.

Limits: 1 MiB HTTP body, 512 KiB prompt text, 64 KiB CBOR, nesting depth 8,
256 CBOR nodes, 64 members per CBOR collection, 1,024 screening receipts,
32 pending enrollment codes, and 10,000 active prompt grants/nonces. The store
has an 8 MiB limit and fails closed when full; audit entries are not silently
removed. Counter updates, nonce use, and the prompt audit entry share one
transaction. Queue delivery remains in memory, as for the existing inbox.
After a crash between acceptance and delivery, prepare and sign a new nonce.

## Prompt envelope and verification

`GET /v1/presence/info` returns the machine ID, allowed origins, window in
seconds, linked folder labels, user names, credential IDs, RP IDs, origins,
and device labels. It never returns public keys, local paths, or enrollment
codes. Browser CORS is limited to configured origins on presence routes and
the signed inbox route. CLI and relay requests can omit the HTTP Origin header;
the signed `clientDataJSON.origin` is still checked.

The canonical JSON has exactly these fields, in this order, without spaces:

```json
{"v":1,"machine":"MACHINE_ID","folder":"repo","text_sha256":"LOWERCASE_SHA256_HEX","issued_at":1792670400,"expires_at":1792671300,"nonce":"BASE64URL_RANDOM_NONCE"}
```

A prepare prompt adds `"prepare":true` at the end and names a project ID, not
a linked folder label, in `folder`. The flag is part of the hashed bytes, so a
signed prompt cannot be retargeted between a folder and a project.

Time values are integer Unix seconds. The nonce contains 16 to 64 random
bytes; clients should use 32. The challenge is the SHA-256 of these UTF-8 JSON
bytes. Strings in this envelope are ASCII. Duplicate keys, extra fields,
non-integer times, malformed base64url, and unsupported versions are refused.
There is no text normalization before hashing. All binary wire values use
unpadded base64url. The stored COSE key also uses unpadded base64url.

The validity window defaults to 900 seconds. A terminal can set 1 to 604800
seconds with `captain presence window`. `issued_at` must be no later than the
brain clock. `expires_at` must be later than that clock and `issued_at`.
The difference cannot exceed the configured window. There is no clock-skew
allowance. The machine and linked folder must match; paths from a carrier are
not used to route a signed prompt.

The verifier checks `webauthn.get`, the challenge, the credential's exact
origin and the brain's allowlist, the credential's RP ID hash, UP and UV,
the signature, and the counter. It rejects cross-origin iframe assertions.
ES256 uses P-256 and an ASN.1 DER ECDSA signature over SHA-256 of
`authenticatorData || SHA256(clientDataJSON)`. Ed25519 verifies that same
concatenation directly. Both-zero counters are accepted. If either the saved
or supplied counter is nonzero, the supplied value must be greater.

## Prepare prompts and projects

A repository the brain has not prepared can receive its first prompt without
a TUI. The owner allows repository roots from a terminal only:

```sh
captain presence allow-root ~/Gits        # terminal only; a sent turn cannot
captain presence projects                 # lists ID, name, state; never a path
```

`GET /v1/presence/projects` lists the git repositories under the allowed
roots the same way: by stable ID, name and state. A scan is bounded (depth 3,
4096 directories, 256 repositories); it enters no dot-prefixed directory and
follows no symlink. Roots may not overlap.

A signed prompt with `prepare: true` names one of those project IDs. Before
the prompt is verified and queued, the brain:

1. Admits it once per nonce (receipt, LM-16): the same nonce with the same
   text hash returns the recorded state; the same nonce with different text
   is refused (`admission_conflict`).
2. Prepares the repository with `PrepareProject` under a per-project lock:
   project files only, never machine-wide config.
3. Records the project `ready`, or `setup_failed` and refuses the prompt
   (`setup_failed`). A new prompt retries a failed setup.

Project states are `discovered`, `initializing`, `ready`, `setup_failed`.
Binding version 1 ties a project ID to its directory under an allowed root;
a bump refuses every old prepare prompt.

## Browser calls

These snippets define the wire format for a separate client. This repository
does not implement that client. `showFindingsAndWaitForApproval` and
`showNewCredentialAndWaitForApproval` are required client UI steps.

```js
const utf8 = new TextEncoder();
const b64 = bytes => btoa(String.fromCharCode(...new Uint8Array(bytes)))
  .replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
const unb64 = s => Uint8Array.from(atob(s.replaceAll("-", "+")
  .replaceAll("_", "/") + "=".repeat((4 - s.length % 4) % 4)), c => c.charCodeAt(0));
const sha = async bytes => new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
const hex = bytes => [...bytes].map(b => b.toString(16).padStart(2, "0")).join("");
const random = () => b64(crypto.getRandomValues(new Uint8Array(32)));
const canonical = value => JSON.stringify(value).replace(/[<>&\u2028\u2029]/g,
  c => "\\u" + c.charCodeAt(0).toString(16).padStart(4, "0"));
const api = "http://localhost:14097";
const post = async (path, body) => {
  const response = await fetch(api + path, {
    method: "POST", headers: {"Content-Type": "application/json"},
    body: JSON.stringify(body)
  });
  const result = await response.json();
  if (!response.ok) throw new Error(result.error);
  return result;
};
const assertion = credential => ({
  credential_id: b64(credential.rawId),
  authenticatorData: b64(credential.response.authenticatorData),
  clientDataJSON: b64(credential.response.clientDataJSON),
  signature: b64(credential.response.signature)
});
const get = async (challenge, keys, rpId) => assertion(await navigator.credentials.get({
  publicKey: {
    challenge, rpId, userVerification: "required", timeout: 60000,
    allowCredentials: keys.map(k => ({type: "public-key", id: unb64(k.id)}))
  }
}));
```

Prepare and sign a prompt:

```js
const info = await (await fetch(api + "/v1/presence/info")).json();
const user = info.users.find(u => u.name === selectedUser);
const keys = user.credentials.filter(k => k.origin === location.origin);
if (!keys.length) throw new Error("No credential for this origin");
const now = Math.floor(Date.now() / 1000);
const envelope = {
  v: 1, machine: info.machine, folder: selectedFolder,
  text_sha256: hex(await sha(utf8.encode(text))),
  issued_at: now, expires_at: now + info.window_seconds, nonce: random()
};
const challenge = await sha(utf8.encode(canonical(envelope)));
const screen = await post("/v1/presence/prepare", {envelope, text});
if (screen.challenge !== b64(challenge) || screen.text !== text)
  throw new Error("Screening response mismatch");
await showFindingsAndWaitForApproval(text, screen.findings, screen.screen);
const proof = await get(challenge, keys, keys[0].rp_id);
const signed = {envelope, text, ...proof};
await post("/v1/inbox", signed);
```

`prepare` runs the existing pattern screen and the configured model panel.
It returns findings even when the panel would hold an unsigned message.
When model screening is disabled, its response says so. The brain records the
screening receipt only after screening completes. The user can approve flagged
text after reviewing it. The signed text is not sanitized or rewritten.
A carrier cannot prove that a client actually displayed a warning; that is part
of the client's trusted UI.

To approve a held inbox item, use that item's exact stored `text`, its linked
folder label, and a new nonce. Add `held_id` to the signed request. Before
consuming the signature, the brain checks that the ID names a held item with
the same text and folder. The ID can only select an identical item; it cannot
change signed execution. Successful approval removes that held item.

A saved request uses the same verifier:

```sh
captain send --signed signed-prompt.json
```

`--cwd`, `--reply`, `--leg`, and extra text cannot accompany `--signed`.
Put route directives in the signed prompt text. A signed request cannot fall
back to unsigned delivery after a verification failure.

## Browser registration

Construct this registration request. For terminal enrollment, `code` is the
one-time code. For approval by an existing credential, `code` is empty.
`origin` is the new credential's browser origin. `rp_id` is its hostname.

```js
const r = {
  machine: info.machine, user: selectedUser, origin: location.origin,
  rp_id: location.hostname, device_label: deviceLabel,
  nonce: random(), expires_at: Math.floor(Date.now() / 1000) + 240,
  ...(code ? {code} : {}), credential_id: "", clientDataJSON: "",
  attestationObject: ""
};
const binding = {
  purpose: "captain.presence.create.v1", machine: r.machine, user: r.user,
  origin: r.origin, rp_id: r.rp_id, device_label: r.device_label,
  nonce: r.nonce, expires_at: r.expires_at, code: code || ""
};
const created = await navigator.credentials.create({publicKey: {
  challenge: await sha(utf8.encode(canonical(binding))),
  rp: {id: r.rp_id, name: "Captain"},
  user: {id: await sha(utf8.encode("captain.user.v1:" + r.user)),
    name: r.user, displayName: r.user},
  pubKeyCredParams: [{type: "public-key", alg: -7}, {type: "public-key", alg: -8}],
  authenticatorSelection: {residentKey: "preferred", userVerification: "required"},
  attestation: "none", timeout: 60000,
  excludeCredentials: (info.users.find(u => u.name === r.user)?.credentials || [])
    .filter(k => k.rp_id === r.rp_id)
    .map(k => ({type: "public-key", id: unb64(k.id)}))
}});
Object.assign(r, {credential_id: b64(created.rawId),
  clientDataJSON: b64(created.response.clientDataJSON),
  attestationObject: b64(created.response.attestationObject)});
```

Only `fmt: "none"` with an empty `attStmt` is accepted. The brain validates
attested credential data, credential ID, RP hash, UP, UV, and the COSE public
key. ES256 requires EC2/P-256; Ed25519 requires OKP/Ed25519. Unknown key shapes,
private key members, indefinite CBOR, duplicate CBOR keys, and trailing data
are rejected.

For terminal-code enrollment:

```js
await post("/v1/presence/register", r);
```

For approval by a credential already trusted for this user:

```js
await showNewCredentialAndWaitForApproval(r);
const approvalChallenge = await sha(utf8.encode(
  "captain.presence.enroll.v1\n" + canonical(r)));
r.approval = await get(approvalChallenge, trustedKeysForThisOrigin,
  trustedKeysForThisOrigin[0].rp_id);
await post("/v1/presence/register", r);
```

If approval happens on another device or origin, relay `r` there unchanged.
That device reconstructs the registration object in the field order shown
above, excludes `approval`, displays the new key and metadata, and signs it.
The approval must come from the same named user. A relay cannot issue a code,
import a key, or add a key using an unsigned message.

## Login repair

A browser client may repair a lapsed CLI login on the machine the brain owns,
without copying any credential. The flow covers the CLIs whose documented
login prints a verification URL and a user code headlessly (`codex login
--device-auth`, `grok login --device-auth`); Claude and Cursor log in through
a browser or the Keychain with no code to return, so they stay terminal-only.
The request never carries an argv: the brain runs one fixed command per CLI.

1. `POST /v1/presence/login/challenge` `{"cli":"codex"}` answers the
   challenge `SHA-256("captain.presence.login.v1", machine, cli)`.
2. `POST /v1/presence/login/repair` `{"cli","assertion"}` verifies the
   assertion against that challenge with any enrolled owner, refuses a second
   repair for the same CLI while one runs (`409 repair_busy`), starts the
   fixed command with `HOME`, `PATH`, `TERM=dumb` and `LC_ALL=C` only, and
   answers the URL and code once it parses both (bounded scan, 30 s; the
   process may then wait for the browser for 15 minutes). A CLI that prints
   no usable pair answers `502 no_code`.
3. `GET /v1/presence/login/status?cli=` reports `none`, `running`,
   `waiting`, `done` or `failed` and never repeats the URL or code.
4. `POST /v1/presence/login/cancel` `{"cli","assertion"}` stops a repair
   with the owner's passkey and forgets it.

Only the strict URL and code shapes leave the process: anything else the CLI
prints is dropped. Neither value is logged, written to a run record, kept
after the process ends, or repeated by the status route. The audit trail
records `login:<cli>` with the signing user and credential only.

## Trust and separate decisions

When an open TUI takes a signed prompt, it receives the original text inside
a delivery receipt. The prompt stays pending until the brain receives that
receipt from the same session and checks the original folder, text and live
grant. Identical prompts have separate delivery IDs. An accepted receipt is
consumed once. The worker receives the original task and its grant ID.
An expired approval is recorded as failed. A TUI acknowledgment records
admission to the brain, not the outcome of the worker.

A verified signed prompt is a typed turn (operator decision, 23 October): the
same tools, folders, task routing and publishing rules as a prompt typed in
that TUI. The signature, the machine and folder binding, the envelope window
and the one-use nonce are the checks; nothing guesses at each command. An
unsigned prompt still receives the sent-turn contract and jail.

An accepted signed prompt is also written to `~/.captaincode/queue/pending/`,
so it survives a brain restart. The folder's TUI gets it as before. When no
TUI for that folder has asked for prompts in the last 20 seconds and a minute
has passed, the brain runs the prompt itself as a typed turn in that folder,
with the same approval; its output is a run log like any other. A run that
fails before doing any work (a dead CLI login, a provider that is down, or a
worker that fails within seconds with no answer) keeps the prompt pending
with a `failures` count and its `last_error`, and the brain tries it again
after a backoff (2 minutes, then 4), under the same approval: a retry needs
no new signature and never outlives the grant. After three such failures, or
once the grant has expired, the prompt moves to `queue/failed/`, not to
`done/`. `captain queue` lists pending (with their failed tries), failed and
recent entries, `captain queue show ID` prints one, and `captain queue drop
ID` removes a pending one before it runs. A
hub's link will write to the same queue. A folder's decision records go
first: its other pending prompts wait while one is pending, and a record may
run while the folder's `/repeat` loop waits for it between rounds.

## Hub read-only prompts

A paired hub relays the exact envelope, assertion and text as a signed `prompt`
event. The hub account and link signature authorize transport only. The brain
performs the same local screening receipt, passkey, machine, folder, text,
expiry, origin, RP ID, counter and nonce checks as a direct signed prompt.
The folder must also have opted in with `captain link add`, or carry a presence label while `captain link auto queue|active` is on.

`VerifyPromptReadOnly` records the read-only scope in the durable grant. The
worker is a sent turn with an additional read-only contract, not a typed turn.
It can read and search inside the linked repository and use read-only Git
history commands. `git branch` and `git remote` are limited to their listing
forms. `git status` and `git blame` are refused because repository
configuration can start helper programs. `git log`, `git diff` and `git show`
require `--no-ext-diff --no-textconv`; `--textconv`, `--show-signature`,
signature fields in pretty formats, and `--no-index` are refused. These rules keep configured helpers and
outside-repository diff inputs outside the remote scope. Git output-file
options and `--ext-diff` are refused because they can write files or start
another program. It cannot write, run project code or tests, use the network,
start a loop or team, call MCP tools, or read outside that repository. Shell commands use the sent-turn jail. Codex uses its own
read-only sandbox and no MCP servers. Cursor and Grok CLI refuse this scope
because their adapters do not enforce the same tool contract.

An `active` folder runs after the normal one-minute headless wait. A
`--queue` folder waits for its TUI. Every accepted prompt is durable before
its `prompt.receipt` goes back. A refused prompt gets a signed refusal code.
An exact redelivery returns the existing receipt without consuming the nonce
again; a different nonce or different content cannot reuse the queue entry.
The result stays in the local queue and run log. A completed headless hub
prompt also stores a `turn.summary` beside that result. An accepted prompt
whose grant expires before execution, or which the operator drops from the
pending queue, stores a failed summary so the browser does not wait forever.
A handoff to a TUI is not a result and stores no summary. The stream sends the
bounded, secret-masked 160-character outcome and completion state, never the
prompt, transcript or tool output. Cost is `unknown` until the queue has a
billed total. Unlinking the folder stops later delivery. A fresh envelope can
retry the same summary after a restart; the hub accepts that exact retry and
refuses changed content. The owner's existing prompt-status route returns the
summary.

Only the always-ask list needs a separate signed decision, whatever the prompt
says: a force push (`-f`, `--force*`, a `+` refspec, `--mirror`), deleting a
remote branch (`--delete`, a `:` refspec) or force-deleting a local one
(`git branch -D`), a tag or a release (pushing tags, creating a tag,
`gh release`, `goreleaser`), publishing a package or an image, and payments.
A plain push, to the default branch too, a merge, a reset, `rm` and any other
command run as typed. The gate runs independently of `CAPTAIN_ACTION_GATE`.

`GET /v1/presence/decisions` returns pending decisions and their challenges.
The decision binds its random ID, grant ID, exact action, and expiry to the
machine. Non-shell actions bind the complete tool argument object. Simple
shell invocations bind the parsed argument vector and working directory.
Its challenge is SHA-256 of canonical JSON in this field order:

```json
{"purpose":"captain.presence.decision.v1","machine":"MACHINE_ID","decision":{"id":"DECISION_ID","grant_id":"GRANT_ID","action":"EXACT_ACTION_JSON","expires_at":1792671300,"approved":false}}
```

Display the action, then call the same `get` helper with that challenge.
Send `{ "id": "DECISION_ID", "assertion": proof }` to
`POST /v1/presence/decision`. Only a credential of the original user can approve
it. A Claude Code worker's hook waits up to nine minutes for the approval
(checking every two seconds), so the same command goes on in the same turn;
Galaxy's review button shows how many decisions are waiting. Other workers
retry the exact action. Approval is consumed once. A fresh decision gets a
new random ID, so a zero-counter authenticator cannot replay the old approval.
A text reply such as `yes` has no effect.

`POST /v1/presence/decisions/approve` with `{ "ids": [...], "assertion": proof }`
approves up to 32 pending decisions with one passkey assertion. Its challenge is
SHA-256 of `{"purpose":"captain.presence.decisions.v1","machine":"MACHINE_ID","decisions":[...]}`
with the decisions sorted by ID (`POST /v1/presence/decisions/challenge` with
`{ "ids": [...] }` returns it); all must belong to the same user, and only
that user's credential can approve them. `POST /v1/presence/decisions/purge`
with `{ "ids": [...] }` removes pending decisions without approving them; it
needs no passkey because it can only refuse.

An exhausted recorded task cost cap creates a separate `increase_task_cap`
decision before another worker dispatch. It binds the task ID, previous cap,
new cap, settled cost, and reserved cost. The proposed cap is the old cap plus
the larger of that cap and recorded/reserved spend. Approval cannot override
an attempt or wall-time limit. Cost changes during approval require a fresh
decision. Charges within an already delegated call remain adapter-dependent.

The current execution boundary is the existing tool hooks and CLI command
shims. It is not an OS sandbox for a signed worker. Interpreted code, an
absolute executable path, a tool that bypasses hooks, or a compromised full
trust worker can bypass command classification. The existing budget controller
also cannot bound charges inside every delegated provider run. This branch
must not be described as complete containment of high-tier actions or a hard
spending guarantee across all adapters. Those adapter boundaries need further
work before such a guarantee can ship.

## Hub references

A hub can also route a **reference**: items it found for a linked folder (a
paper, a page, an entry of a daily recap), as a signed `reference` event on
the stream. A reference carries no passkey assertion, so it is never the
owner's words and never typed trust. Its payload:

```json
{"stream_id":"...","reference_id":"...","folder":"<presence label>","kind":"relevant|watch",
 "subject":"...","origin":"email via relay","received_at":1796000000,
 "items":[{"title":"...","url":"https://...","gist":"...","why":"...","first_step":"..."}]}
```

The brain decodes it strictly (no unknown field, no trailing data) and checks
the bounds: 1 to 20 items; subject and title single-line, at most 200 bytes;
gist 1,500, why 800 and first step 500 bytes, newlines allowed; an optional
absolute `http(s)` URL of at most 2,048 bytes without user information; no
control characters; and the payload JSON at most 46 KiB, so the signed
envelope fits 64 KiB. It accepts a reference only on the stream the hub
opened, with the stream's one-time message ids, then answers with
`reference.receipt` `{reference_id, status: accepted|refused, code}`, and the
hub with a signed `reference.acknowledged` `{reference_id, status}`.

The folder must be linked. Each linked folder has a references mode
(`captain link references <dir> off|note|run`, or `captain link add <dir>
--references ...`), stored by folder root, so a folder linked through its
presence label has one too:

| Mode | What the brain does |
|---|---|
| `off` | Refuses it: `references_off`. |
| `note` (default) | Holds it for the owner (`captain inbox`, the TUI's held list). `captain inbox release` starts it as a turn. |
| `run` | Queues it for the folder's open TUI, which submits it as a turn. It waits up to seven days for a TUI and does not spend the sent-prompt quota. |

The turn text is a fixed preamble the brain writes (for `relevant`: judge what
matters here and record it; for `watch`: analyse each item and record what to
keep), then the items as fenced data under a backtick fence longer than any in
the data. The injection patterns read the items and the hidden-character
sanitizer cleans them; a high finding or a closed inbox holds the reference
whatever the mode, and the model judge reads a queued one before the TUI
gets it, like a sent prompt. The turn is a sent turn with the sent-turn
policy and jail. Because the jail keeps it away from the decision register, it
proposes owner decisions by writing JSON files to
`.captaincode/proposed-decisions/` in the folder (title, question, context,
options, recommend, why, record; strict, 16 KiB each). Once a minute the brain
posts those from folders that received a reference in the last seven days, at
most 20 per folder a day, with a note in the context that a reference turn
proposed it; a posted file moves to `posted/`, a refused one to `refused/`
with the reason beside it.

Accepted references are kept in `~/.captaincode/link-references.json` (mode
0600, at most 500, finished ones dropped first). An exact redelivery, on any
stream, is accepted again without a second item; the same id with different
content is refused with `reference_conflict`. A held or queued reference
survives a brain restart. Other refusal codes: `unknown_folder`,
`folder_not_linked`, `invalid_reference`.

## Hub carriage

A future hub `prompt` message carries the entire signed request unchanged:

```json
{"type":"prompt","payload":{"envelope":{},"text":"...","credential_id":"...","authenticatorData":"...","clientDataJSON":"...","signature":"..."}}
```

The empty envelope above denotes the full v1 envelope defined earlier. The hub
must not change text, folder, timestamps, or nonce. It can queue, forward, and
return status and findings. It cannot grant trust. The receiving brain runs
the same verifier used by the local inbox and `captain send --signed`.
No transport authentication substitutes for the passkey assertion.

Prepare on the target brain before signing. If it is offline before preparation,
there is no screening receipt. If it is offline after preparation, the queued
assertion remains usable only until expiry. A longer window must be set on the
brain in advance. Do not re-sign or extend an envelope at the hub.

## Error codes

All signature and registration refusals return HTTP 403 with `{"error":"CODE"}`.
Oversized inbox requests return 413. Malformed unsigned JSON returns 400.
Unsupported methods return 405. Unknown presence routes return 404.

| Codes | Meaning |
|---|---|
| `not_configured`, `unsafe_store`, `invalid_store`, `storage_error`, `store_full` | Local store unavailable or invalid. |
| `invalid_json`, `invalid_encoding`, `invalid_envelope`, `invalid_nonce` | Invalid wire data or canonical envelope. |
| `wrong_machine`, `unknown_folder`, `text_mismatch` | Wrong destination or changed text. |
| `future_envelope`, `expired_envelope`, `window_exceeded`, `replayed_nonce` | Time or replay check failed. |
| `screen_required`, `capacity` | Screening missing/expired or a bounded store is full. |
| `unknown_credential`, `wrong_user`, `invalid_credential`, `invalid_key`, `duplicate_credential` | Credential check failed. |
| `invalid_client_data`, `wrong_type`, `cross_origin`, `origin_not_allowed`, `credential_origin_mismatch`, `challenge_mismatch` | Client data check failed. |
| `invalid_authenticator_data`, `wrong_rp_id`, `user_presence_required`, `user_verification_required` | Authenticator data check failed. |
| `counter_not_increased`, `bad_signature` | Counter or cryptographic check failed. |
| `terminal_required`, `invalid_user`, `invalid_import` | Local management request refused. |
| `expired_registration`, `invalid_enrollment_code`, `enrollment_proof_required`, `invalid_attestation`, `unsupported_attestation` | Registration proof failed. |
| `held_text_mismatch`, `expired_grant`, `unknown_decision` | Held item, execution grant, or decision no longer valid. |
| `unknown_project`, `project_not_allowed`, `admission_conflict`, `setup_failed`, `unknown_admission`, `invalid_state`, `root_not_found`, `root_not_directory`, `root_overlaps` | Project discovery, allowed roots, or the prepare admission failed. |
| `unknown_cli` | Login repair asked for a CLI outside the fixed allowlist. `repair_busy` (409) and `no_code` (502) answer the repair itself. |

Tool refusals use `signed_decision_required: ID`. They do not execute the
action. Store failures refuse instead of falling back to full trust. The
envelope window bounds delivery: a signed prompt must be accepted before it
expires. An accepted prompt keeps its typed trust for 24 hours
(`GrantLifetime`), and its later `/repeat` rounds keep it too; after that a
round runs with sent-turn restrictions. A hub prompt never inherits typed
trust: its durable grant keeps read-only scope for the same period.

## Evidence and open decisions

The implementation uses only Go standard-library dependencies. Tests generate
P-256 and Ed25519 keys at run time. No private-key fixtures are checked in.
`formal/presence_model.py` checks all 768 transitions in a finite abstraction
with four nonce classes and six quota states. This is not a cryptographic proof
or an unbounded proof of the Go implementation. The local Lean toolchain was
unavailable; no Lean proof is claimed.

| Requirement | Evidence | Status |
|---|---|---|
| P1–P3 | `internal/presence/*_test.go` | Tree only; automated checks required. |
| P4, P6, P7 | `cmd/captaincode/brain_presence_test.go` | Tree only; generated-key integration. |
| P5 | Decision and action-gate tests | Tree only; hook/shim boundary, not complete containment. |
| Browser device approval | Exact calls above | Not tested with a physical passkey. |
| Hub transport | `pkg/captaincode/link_prompt*_test.go`, `pkg/captaincode/link_summary_test.go`, `cmd/captaincode/brain_link_prompt_test.go`, `cmd/captaincode/brain_link_summary_test.go`, `formal/link_prompt_model.py` | Tree only; 203 model transitions, generated-key verification, replay, summary and read-only policy tests. |

Open decision for the operator: the maximum window for an offline hub queue.
Decided on 23 October: a signed prompt runs as a typed turn with the
always-ask list; accepted tasks keep trust for 24 hours; later `/repeat`
rounds inherit it. The delivery window stays 900 seconds.

Formalized: finite model checked. Specified: this contract. Implemented: branch
work. Tested: see the command evidence reported with the change. Released:
not released; no push, binary replacement, or live-brain restart.
