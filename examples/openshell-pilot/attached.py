"""Answer one /openshell turn in a new sandbox on an existing OpenShell gateway, with an MCP server.

Captain runs this in place of task.py when CAPTAIN_OPENSHELL_ATTACH=1. The
gateway, its Shield and the provider that holds the model key already exist;
this command creates one sandbox from a digest-pinned image with the policy
file CAPTAIN_OPENSHELL_POLICY names. It refuses to run the worker unless the
policy the gateway applied reaches only the model route, behind Shield, and the
MCP host by the MCP protocol for the named tools. It runs OpenCode through
sandbox_worker.py, writes answer.txt and attached.json to the state directory,
and deletes the sandbox.

The MCP bearer token is read from the file CAPTAIN_OPENSHELL_MCP_TOKEN_FILE
names. It reaches the worker on the exec's stdin only, as sandbox_worker.py
does, and is never written, printed or put on a command line.

This path is not qualified: it runs only with
CAPTAIN_OPENSHELL_DEMO_WAIVER=unqualified, and every report says so.
"""
import argparse
import base64
import signal
import urllib.parse
import hashlib
import json
import os
import re
import stat
import subprocess
import sys
import time
from pathlib import Path
from urllib.parse import urlsplit

import sandbox_worker
from profiles import endpoint, profile
from response import committed_spend

IMAGE = re.compile(r"[A-Za-z0-9][A-Za-z0-9._:/-]{0,200}@sha256:[0-9a-f]{64}")
# OpenCode's own tools an attached worker is offered: bash works on what the
# MCP tools return, read pages through it.
WORKER_TOOLS = ("bash", "read")
WAIVER = "unqualified"
# Deleting the sandbox, retries and checks included. Captain kills this process
# three minutes after it stops it (openShellWaitDelay), and the report must be
# written before that.
DELETE_SECONDS = 120
# Kept back from the worker's share of the turn: sandbox_worker.py waits 30
# seconds more than the worker's limit for the exec to end.
WORKER_MARGIN = 40


def config(environ):
    """The turn's settings from Captain's environment, validated. Raises
    ValueError with a message that never contains the token."""
    name = environ.get("CAPTAIN_OPENSHELL_PROFILE", "")
    try:
        profile(name)
    except (KeyError, ValueError):
        raise ValueError("CAPTAIN_OPENSHELL_PROFILE must name a Shield profile") from None
    image = environ.get("CAPTAIN_OPENSHELL_IMAGE", "")
    if not IMAGE.fullmatch(image):
        raise ValueError("CAPTAIN_OPENSHELL_IMAGE must be an image pinned by digest (name@sha256:...)")
    provider = environ.get("CAPTAIN_OPENSHELL_PROVIDER", "")
    if not sandbox_worker.NAME.fullmatch(provider):
        raise ValueError("CAPTAIN_OPENSHELL_PROVIDER must name the OpenShell provider holding the model key")
    tools = [tool for tool in environ.get("CAPTAIN_OPENSHELL_MCP_TOOLS", "").split(",") if tool]
    if not tools or not all(sandbox_worker.TOOL.fullmatch(tool) for tool in tools) or len(tools) > 32:
        raise ValueError("CAPTAIN_OPENSHELL_MCP_TOOLS must list the MCP tools the worker may call (a-z, 0-9 and _ only)")
    policy_file = Path(environ.get("CAPTAIN_OPENSHELL_POLICY", ""))
    if not environ.get("CAPTAIN_OPENSHELL_POLICY") or not policy_file.is_file():
        raise ValueError("CAPTAIN_OPENSHELL_POLICY must name the sandbox policy file")
    # Qualification vouches for a profile on the pilot's own runtime and its
    # fixture checks. Neither covers this path, so every run here is waived.
    if environ.get("CAPTAIN_OPENSHELL_DEMO_WAIVER") != WAIVER:
        raise ValueError(f"attached mode is not qualified; set CAPTAIN_OPENSHELL_DEMO_WAIVER={WAIVER} to run it anyway")
    return {"profile": name, "image": image, "provider": provider, "tools": tools, "policy_file": policy_file,
            **mcp_url(environ.get("CAPTAIN_OPENSHELL_MCP_URL", "")),
            "token_file": token_file(environ.get("CAPTAIN_OPENSHELL_MCP_TOKEN_FILE", ""))}


def mcp_url(url):
    parts = urlsplit(url)
    try:
        port = parts.port or {"https": 443, "http": 80}.get(parts.scheme)
    except ValueError:
        port = None
    host = parts.hostname or ""
    if (parts.scheme not in ("https", "http") or not sandbox_worker.HOST.fullmatch(host) or port is None
            or parts.username or parts.password or parts.query or parts.fragment
            or not parts.path.startswith("/")):
        raise ValueError("CAPTAIN_OPENSHELL_MCP_URL must be https://host[:port]/path")
    if parts.scheme == "http" and host not in sandbox_worker.PLAIN_HTTP_HOSTS:
        raise ValueError("an MCP host off this machine needs https: the token would cross the network in cleartext")
    return {"mcp_scheme": parts.scheme, "mcp_host": host, "mcp_port": port, "mcp_path": parts.path}


def token_file(name):
    """The token file's path, after checking it is the user's own private
    regular file. The token itself is read only when the worker starts."""
    if not name:
        raise ValueError("CAPTAIN_OPENSHELL_MCP_TOKEN_FILE must name the file holding the MCP token")
    path = Path(name)
    try:
        info = path.lstat()
    except OSError:
        raise ValueError("the MCP token file does not exist") from None
    if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
        raise ValueError("the MCP token file must be a regular file of yours with mode 0600")
    return path


def read_token(path):
    with path.open("rb") as stream:
        return sandbox_worker.read_token(stream)


MCP_METHODS = ("initialize", "notifications/initialized", "ping", "tools/list")
MCP_VERSIONS = {"2025-06-18", "2025-03-26"}
WORKER_BINARIES = [{"path": "/usr/local/bin/opencode"}]
POLICY_KEYS = {"version", "filesystem_policy", "landlock", "process", "network_policies", "network_middlewares"}


def check_effective(effective, settings):
    """What the gateway applied, read back from the sandbox. Every network
    entry must equal, key for key, the profile's one model route or the MCP
    route for exactly the named tools, run by OpenCode alone, and the only
    middleware must be Shield, fail-closed, on the model host. An unknown key
    anywhere in those is refused, so a field this check does not know cannot
    widen what the sandbox reaches. Raises ValueError otherwise."""
    selected = profile(settings["profile"])
    model = {"host": selected["host"], "port": 443, "protocol": "rest", "enforcement": "enforce",
             "rules": [{"allow": {"method": "POST", "path": endpoint(selected)}}]}
    mcp_rules = [{"allow": {"method": method}} for method in MCP_METHODS]
    mcp_rules.append({"allow": {"method": "tools/call", "tool": {"any": settings["tools"]}}})
    applied = effective.get("policy") if isinstance(effective, dict) else None
    if not isinstance(applied, dict) or not isinstance(applied.get("network_policies"), dict) or not applied["network_policies"]:
        raise ValueError("the gateway returned no network policy")
    if not set(applied) <= POLICY_KEYS:
        raise ValueError(f"the applied policy has keys this check does not know: {sorted(set(applied) - POLICY_KEYS)}")
    mcp_routes = 0
    for name, rule in applied["network_policies"].items():
        if (not isinstance(rule, dict) or not set(rule) <= {"name", "endpoints", "binaries"}
                or rule.get("binaries") != WORKER_BINARIES or not rule.get("endpoints")):
            raise ValueError(f"network policy {name} is not one OpenCode route")
        for item in rule["endpoints"]:
            if item == model:
                continue
            if isinstance(item, dict) and item.get("host") == settings["mcp_host"] and mcp_endpoint(item, settings, mcp_rules):
                mcp_routes += 1
                continue
            host = item.get("host") if isinstance(item, dict) else None
            raise ValueError(f"network policy {name} reaches {host} other than by the model route or the MCP route")
    if mcp_routes != 1:
        raise ValueError("the applied policy has no single MCP route")
    middlewares = applied.get("network_middlewares")
    shield = {"middleware": "captain-shield", "on_error": "fail_closed", "endpoints": {"include": [selected["host"]]}}
    if (not isinstance(middlewares, dict) or set(middlewares) != {"captain-shield"}
            or {k: v for k, v in middlewares["captain-shield"].items() if k != "name"} != shield
            or middlewares["captain-shield"].get("name", "captain-shield") != "captain-shield"):
        raise ValueError("Shield is not the only middleware, fail-closed, on the model host alone")


def mcp_endpoint(item, settings, rules):
    """The MCP route, exactly: its port and path, enforced, the MCP methods
    and one tools/call rule for the named tools, and a bounded mcp block."""
    block = item.get("mcp")
    return (set(item) == {"host", "port", "path", "protocol", "enforcement", "mcp", "rules"}
            and (item["port"], item["path"], item["protocol"], item["enforcement"])
            == (settings["mcp_port"], settings["mcp_path"], "mcp", "enforce")
            and sorted(json.dumps(r, sort_keys=True) for r in item["rules"]) == sorted(json.dumps(r, sort_keys=True) for r in rules)
            and isinstance(block, dict) and set(block) <= {"versions", "max_body_bytes", "strict_tool_names"}
            and block.get("strict_tool_names") is True
            and isinstance(block.get("versions"), list) and block["versions"] and set(block["versions"]) <= MCP_VERSIONS
            and type(block.get("max_body_bytes", 0)) is int and 0 <= block.get("max_body_bytes", 0) <= 4 << 20)


def answer(transcript):
    """The worker's text, from OpenCode's JSON events."""
    texts = []
    for line in transcript.splitlines():
        try:
            event = json.loads(line)
        except (ValueError, RecursionError):
            continue
        part = event.get("part") if isinstance(event, dict) and event.get("type") == "text" else None
        if isinstance(part, dict) and isinstance(part.get("text"), str):
            texts.append(part["text"].strip())
    return "\n\n".join(text for text in texts if text)


def last_error(transcript):
    """The message of OpenCode's last error event, such as a refusal by Shield."""
    message = None
    for line in transcript.splitlines():
        try:
            event = json.loads(line)
        except (ValueError, RecursionError):
            continue
        if isinstance(event, dict) and event.get("type") == "error":
            error = event.get("error")
            data = error.get("data") if isinstance(error, dict) else None
            named = (data.get("message") if isinstance(data, dict) else None) or (
                error.get("name") if isinstance(error, dict) else error)
            message = str(named or "unnamed error")[:200]
    return message


def token_in(token, data):
    """Whether data carries the token raw or in a common encoding: base64 at
    each alignment, URL-safe base64, hex, or percent-encoding. It cannot see
    every encoding, which is why the report says the token was readable."""
    raw = token.encode()
    text = data.lower()
    forms = {raw, raw.hex().encode(), urllib.parse.quote(token, safe="").encode()}
    for shift in range(3):
        chunk = raw[shift:]
        chunk = chunk[:len(chunk) - len(chunk) % 3]
        for encoded in (base64.b64encode(chunk), base64.urlsafe_b64encode(chunk)):
            forms.add(encoded[1:-1])
    return any(form in data or form.lower() in text for form in forms if len(form) >= 12)


def shield_usage(audit, sandbox_id):
    """What Shield forwarded for this sandbox and what it cost, from this
    sandbox's audit rows. Charges and commitments are kept apart:

    charged_usd is what priced responses cost: the provider's usage.cost, or on
    an Anthropic lane Shield's price for the provider's token counts
    (cost_source "list_price"). charged_by_source says which. The charge is the
    whole bill only when priced_responses equals requests.

    committed_usd is what a capped Shield holds against its cap: each request at
    its bill once a priced response settled it, else at its whole reservation.
    It is an upper bound, never a bill. None when Shield has no cap, or when its
    reservations do not add up.

    A request a capped Shield refunded, because the provider turned it away
    with HTTP 429, is priced at $0 under the source "rate_limited": Shield
    settled it at zero and says so in the row. A blocked delivery's row keeps
    the settled amount but not the price behind it, so its response counts as
    unpriced."""
    if not audit or not sandbox_id:
        return None
    try:
        rows = [json.loads(line) for line in Path(audit).read_text().splitlines()]
    except (OSError, ValueError):
        return None
    mine = [row for row in rows if isinstance(row, dict) and row.get("sandbox_id") == sandbox_id]
    responses = [row for row in mine if row.get("phase") == "response"]
    priced = []  # (source, cost) for each priced response
    for row in responses:
        usage = row.get("usage")
        if isinstance(usage, dict) and type(usage.get("cost")) in (int, float) and 0 <= usage["cost"] < 1000:
            priced.append((usage.get("cost_source") if isinstance(usage.get("cost_source"), str) else "provider",
                           usage["cost"]))
        elif row.get("rate_limited") is True and type(row.get("settled_usd")) in (int, float) and row["settled_usd"] == 0:
            priced.append(("rate_limited", 0))
    by_source = {}
    for source, cost in priced:
        by_source[source] = by_source.get(source, 0) + cost
    committed = None
    if any("reservation" in row for row in mine):
        try:
            committed = round(committed_spend(mine)[0], 6)
        except (ValueError, TypeError):
            committed = None
    return {"requests": sum(1 for row in mine if "phase" not in row),
            "refused": sum(1 for row in mine if row.get("phase") in ("request_limit", "budget_refused")),
            "responses": len(responses),
            "blocked": sum(1 for row in mine if row.get("phase") == "response_blocked"),
            "priced_responses": len(priced),
            "charged_usd": round(sum(by_source.values()), 6),
            "charged_by_source": {source: round(usd, 6) for source, usd in by_source.items()},
            "committed_usd": committed}


def run(args, environ, cli="openshell"):
    def openshell(*argv, timeout=120):
        return subprocess.run([cli, *argv], stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                              stderr=subprocess.STDOUT, timeout=timeout)

    start = time.monotonic()
    report = {"schema": 1, "verdict": "fail", "mode": "attached", "pilot_revision": revision(Path(__file__))}
    report_path = args.state / "attached.json"
    sandbox = None
    try:
        settings = config(environ)
        report.update({key: settings[key] for key in ("profile", "image", "provider", "tools")},
                      waiver="attached mode is not qualified; run under the demo waiver",
                      mcp_url=f'{settings["mcp_scheme"]}://{settings["mcp_host"]}:{settings["mcp_port"]}{settings["mcp_path"]}')
        # The sandbox gets the copy whose digest is recorded.
        text = settings["policy_file"].read_bytes()
        (args.state / "policy.yaml").write_bytes(text)
        report["policy_sha256"] = hashlib.sha256(text).hexdigest()
        name = "cc-mcp-" + os.urandom(4).hex()
        # Checked before the sandbox exists, so a refusal leaves nothing behind.
        try:
            worker = sandbox_worker.arguments([
                "--sandbox", name, "--profile", settings["profile"], "--mcp-scheme", settings["mcp_scheme"],
                "--mcp-host", settings["mcp_host"], "--mcp-port", str(settings["mcp_port"]), "--mcp-path", settings["mcp_path"],
                # Bash and read, and the MCP tools the gateway's policy allows;
                # every other tool is withheld from the model. With OpenCode's full
                # tool set a worker spends many requests on a task subagent, grep
                # and read.
                "--tools", ",".join(WORKER_TOOLS), "--mcp-tools", ",".join(settings["tools"]),
                "--prompt-file", str(args.prompt_file), "--out", str(args.state / "transcript.jsonl")])
        except SystemExit:  # argparse has printed why, which Captain keeps in attached.log
            raise ValueError("sandbox_worker.py refused its arguments; the reason is in the log") from None
        sandbox = name
        # Named before it exists: a run killed outright still says which
        # sandbox to delete.
        report["sandbox"] = sandbox
        report_path.write_text(json.dumps(report, indent=2, sort_keys=True) + "\n")
        created = openshell("sandbox", "create", "--name", sandbox, "--from", settings["image"],
                            "--policy", str(args.state / "policy.yaml"), "--no-auto-providers",
                            "--provider", settings["provider"], "--approval-mode", "manual", "--detach", timeout=300)
        report["sandbox"] = sandbox
        if created.returncode:
            raise RuntimeError("sandbox creation failed: " + created.stdout.decode("utf-8", "replace")[-400:])
        details = json.loads(openshell("sandbox", "get", sandbox, "--output", "json").stdout)
        report["sandbox_id"] = details.get("id")
        effective = json.loads(openshell("policy", "get", sandbox, "--full", "--output", "json").stdout)
        check_effective(effective, settings)
        report["policy_checked"] = True
        report["not_checked"] = ("the network policy is checked; filesystem_policy, landlock and process are applied "
                                 "as the policy file gives them, unchecked")
        # What is left of the turn. Given the whole of it, the worker would still
        # be running when Captain ends the turn, and its work would be lost.
        worker.timeout = int(args.timeout - (time.monotonic() - start)) - WORKER_MARGIN
        if worker.timeout < 1:
            report["timed_out"] = True
            raise RuntimeError("the turn reached its time limit before the worker started")
        token = read_token(settings["token_file"])
        # OpenCode holds the token in its environment and the worker has
        # bash, so the agent can read it. Revoke it after the run.
        report["token_readable_by_agent"] = True
        result = sandbox_worker.run(worker, token, cli=cli)
        report["worker"] = result
        transcript = (args.state / "transcript.jsonl").read_bytes()
        if token_in(token, transcript):
            (args.state / "transcript.jsonl").unlink()
            raise RuntimeError("the worker's output carries the MCP token in some encoding; answer and transcript withheld")
        (args.state / "answer.txt").write_text(answer(transcript.decode("utf-8", "replace")))
        report["verdict"] = "pass" if result["exit"] == 0 else "fail"
        if result["exit"] == 124:
            report["timed_out"] = True
            report["error"] = f"the worker reached its time limit of {worker.timeout} seconds"
        elif result["exit"]:
            report["error"] = f"OpenCode exited {result['exit']}: {last_error(transcript) or 'no error event'}"
        elif not mcp_calls(result["usage"]["tool_calls"], settings["tools"]):
            # OpenCode drops an MCP server whose tools/list fails, or a connection it
            # gives up on, and still exits 0 with an answer made without the data.
            report["verdict"] = "fail"
            report["error"] = ("no MCP tool was called, so the answer is not based on the data; "
                               "if the MCP server's tool list failed, OpenCode went on without it")
    except Exception as error:  # whatever went wrong, the report says so
        report["error"] = str(error) or type(error).__name__
    finally:
        # A second SIGTERM must not cut the deletion short.
        if signal.getsignal(signal.SIGTERM) is stopped:
            signal.signal(signal.SIGTERM, signal.SIG_IGN)
        if sandbox:
            report["cleanup"] = delete(openshell, sandbox)
        report["shield"] = shield_usage(environ.get("CAPTAIN_OPENSHELL_SHIELD_AUDIT"), report.get("sandbox_id"))
        report["seconds"] = round(time.monotonic() - start, 1)
        report_path.write_text(json.dumps(report, indent=2, sort_keys=True) + "\n")
    return report


def revision(script):
    """The commit the pilot's scripts come from, and whether tracked files in
    their folder differ from it. CAPTAIN_OPENSHELL_PILOT can be any checkout,
    so without this a record cannot say which code ran. None when git does not
    track the script: a copy inside another repository is not that commit."""
    def git(*argv):
        return subprocess.run(["git", "-C", str(script.resolve().parent), *argv], stdin=subprocess.DEVNULL,
                              capture_output=True, text=True, timeout=10, check=True).stdout.strip()
    try:
        git("ls-files", "--error-unmatch", "--", script.name)
        return {"commit": git("rev-parse", "--verify", "HEAD"),
                "modified": bool(git("status", "--porcelain", "--untracked-files=no", "--", "."))}
    except (OSError, subprocess.SubprocessError):
        return None


def mcp_calls(tool_calls, tools):
    """Calls to the MCP tools the run allows. A call to a tool OpenCode did not offer
    is an "invalid" event, so a counted call shows the server's tools were there."""
    return sum(tool_calls.get(sandbox_worker.mcp_tool(tool), 0) for tool in tools)


def delete(openshell, sandbox):
    """Delete the sandbox and wait until the gateway's own list no longer
    names it. A failed get proves nothing: a gateway or TLS error fails too,
    and a sandbox counted gone while alive still holds the worker. Nor does one
    page of a longer list: the name may be on the next. A delete that failed is
    tried again, and a gateway that hangs or fails never raises: the report
    that names the sandbox is written after this."""
    deadline = time.monotonic() + DELETE_SECONDS

    def gateway(*argv):
        try:
            return openshell(*argv, timeout=max(1, min(30, deadline - time.monotonic())))
        except (OSError, subprocess.SubprocessError) as error:
            return subprocess.CompletedProcess(argv, 1, str(error).encode())

    while time.monotonic() < deadline:
        # Each time: a delete the gateway accepted can still fail.
        gateway("sandbox", "delete", sandbox)
        listed = gateway("sandbox", "list", "--page-size", "1000", "--output", "json")
        try:
            page = json.loads(listed.stdout)
            whole = page["next_page_token"] == "" and isinstance(page["sandboxes"], list)
        except (ValueError, KeyError, TypeError):
            whole = False
        if listed.returncode == 0 and whole and json.dumps(sandbox).encode() not in listed.stdout:
            return "deleted"
        time.sleep(2)
    return "delete not confirmed"


class Stopped(Exception):
    pass


def stopped(signum, frame):
    raise Stopped("stopped by SIGTERM")


def main(argv=None, environ=None, cli="openshell"):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--state", type=Path, required=True, help="an existing directory for the report and answer")
    parser.add_argument("--prompt-file", type=Path, required=True)
    parser.add_argument("--timeout", type=int, default=1800,
                        help="seconds for the turn, from creating the sandbox to the answer; deleting it comes on top")
    args = parser.parse_args(argv)
    if not args.state.is_dir() or not 0 < args.timeout <= 86400:
        parser.error("--state must be a directory and --timeout 1-86400 seconds")
    # Captain stops a turn with SIGTERM. Python's default would exit at once
    # and skip run()'s finally, leaving the sandbox and its worker running.
    signal.signal(signal.SIGTERM, stopped)
    try:
        report = run(args, os.environ if environ is None else environ, cli)
    finally:
        signal.signal(signal.SIGTERM, signal.SIG_DFL)
    print(json.dumps({key: report.get(key) for key in ("verdict", "sandbox", "cleanup", "error")}, sort_keys=True))
    return 0 if report["verdict"] == "pass" and report.get("cleanup") == "deleted" else 1


if __name__ == "__main__":
    sys.exit(main())
