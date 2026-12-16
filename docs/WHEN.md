# Conditional instructions

Language version 3.5 adds a bounded wait before a program.

```text
/when /tick 1000 github branch example/repo feature/x /then /repeat 5 /frontier implement the next item
```

Captain checks whether `feature/x` exists in `example/repo` on GitHub.
The first check starts immediately. Each later check starts 1,000 milliseconds
after the previous check ends. A match starts the saved action once.
The action uses the normal program runner, including its shared turn budget.

## Syntax

```text
/when [/tick MILLISECONDS] [/checks COUNT] [/timeout SECONDS] github branch OWNER/REPO BRANCH /then ACTION
```

Options precede the condition and can occur in any order, once each.
The condition and `/then` must be on the first line. The action can span lines.
`/then` owns the complete action, including chains, groups and fallbacks.
For example, a fallback after the action cannot bypass a failed condition.
The action must parse as a program step, such as `/frontier task` or
`/repeat 5 /frontier task`. `/when` cannot nest inside another program.
`/then` and `/tick` cannot start a standalone turn.

| Option | Default | Accepted range |
|---|---|---|
| `/tick` | 30,000 milliseconds | 1,000–3,600,000 milliseconds |
| `/checks` | 100 | 1–1,000 checks |
| `/timeout` | 3,600 seconds | 1–86,400 seconds |

The timeout covers waiting, including each check. It does not cover the action.
Each GitHub request also has a 10-second timeout and a 64 KiB response limit.
One workspace can have one active instruction. A brain can have 16.
The full instruction is limited to 64 KiB. Its condition is limited to 1,024 bytes.

Only the fixed `github branch OWNER/REPO BRANCH` condition is supported in this
version. Arbitrary English, shell commands and agent checks return an error.
Put `/frontier` after `/then` to select the action's model.
Checks make no model calls. Action turns can incur normal model charges.

## Branch checks

Install and authenticate GitHub CLI (`gh`) before use. Captain uses its existing
credentials and makes a fixed `GET` request to GitHub's exact-ref API.
Captain does not install tools, request new permissions, or store credentials.
GitHub Enterprise hosts are not supported.

Repository and branch names are literal validated identifiers. Branch names can
contain letters, digits, underscores, dots, hyphens and slashes. A branch must
start with a letter, digit or underscore. Empty components, leading dots in
components, `..`, `.lock` suffixes and a final dot are refused.
No user text is passed to a shell. The API response must confirm the exact
`refs/heads/BRANCH`, object type `commit`, and a valid commit hash.
Response text never becomes a worker instruction or changes the saved action.

HTTP 404 means no confirmed match. This includes a private repository that the
current account cannot see. Authentication errors, rate limits, other HTTP
errors, malformed responses and process errors stop the instruction.
No error, timeout, exhausted limit or cancellation starts the action.

An existing branch matches on the first check. This is an existence check,
not proof that the branch was created after the instruction started.
Polling can miss a branch created and deleted between checks. The check does
not check out the branch, validate its contents, or grant its author permission.
State can change after a match. The action must verify any state it relies on.

## Supervision and retries

The launch response shows a thread ID. Checks and action progress appear in
that thread. Esc ends the watch; it does not cancel the instruction.

```text
/repeat status
/repeat watch rp_<id>
/repeat show rp_<id>
/repeat finish rp_<id>
/repeat abort rp_<id>
```

`finish` cancels a pending wait. During the action, it lets the current turn end
and prevents the next turn. `abort` cancels the wait or action immediately.
`captain stop` uses the same controls. The condition and action cannot be edited
in place. Cancel the thread and type a new instruction to change them.

Only a typed user turn can start `/when`. Inbox, remote read-only and internal
worker turns cannot start it. A queued typed turn retains its typed authority.
The normal checks on worker actions still apply after the condition matches.
A match gives no new publication, credential or sandbox permissions.

Before the first check, Captain exclusively creates a private claim file under
`~/.captaincode/when-claims/`. Its name is the existing conversation request hash;
it stores no prompt, API response or credential. The file and directory are
synced before the wait starts. A storage error refuses the instruction.
Claims remain after completion, cancellation and restart. A retry joins the
existing thread, or is refused if that thread is no longer in memory.

Waits do not resume after a brain restart. Type a new turn with new conversation
context to rearm one. A crash can lose pending work, but does not automatically
replay it. This is at-most-once admission, not guaranteed action completion.
Removing claim files removes this replay protection.

## Model and validation

`formal/CommandSafety/When.lean` proves bounded checks, at most one action start,
no start without a match, no start for untyped input, and the existing action
turn budget. The model assumes a fixed action and trusted observation results.
It does not prove GitHub behavior, credential safety, filesystem durability,
concurrent Go execution, or correctness of the action's model output.

The Go tests cover parser boundaries, response validation, cancellation at a
match, exhausted limits, failed checks, shared action budget, admission limits,
retry joins, exclusive persistent claims and rejection of untrusted turns.
Fixtures use no live GitHub request or paid model call.

OpenCode's [command documentation](https://opencode.ai/docs/commands/), checked
on 16 December 2026, describes prompt templates and background child sessions.
It does not document a built-in `/when` or `/then` conditional runner.
Captain registers `/when` as a pass-through command template.
