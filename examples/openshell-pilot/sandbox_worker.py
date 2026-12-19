"""Run one Captain worker in an OpenShell sandbox that already exists, with an MCP server.

The caller owns the sandbox, its policy and its inference provider: this command
never creates, stops or deletes one. It uploads an OpenCode config and the task
prompt, runs one `opencode run`, and keeps the transcript.

The MCP bearer token is read from the first line of stdin. It reaches the worker
the same way, on the exec's stdin, so it is never in a file, an argument, the
uploaded config or this command's output. The config names it as {env:MCP_TOKEN}.
"""
import argparse
import hashlib
import json
import re
import subprocess
import sys
import tempfile
import time
from pathlib import Path

from profiles import profile

REMOTE = "/sandbox/captain-worker"
NAME = re.compile(r"[a-z0-9][a-z0-9-]{0,62}")
HOST = re.compile(r"[A-Za-z0-9][A-Za-z0-9.-]{0,252}")
TOKEN = re.compile(r"[\x21-\x7e]{16,4096}")
TOOL = re.compile(r"[a-z][a-z0-9_]{0,63}")
# MCP hosts that keep the bearer token on the machine: the gateway's alias for
# the host, and the sandbox's own loopback. Any other host needs https.
PLAIN_HTTP_HOSTS = ("host.openshell.internal", "127.0.0.1", "localhost")
# The token stays in the shell variable read from stdin; OpenCode reads it from
# the environment. Nothing echoes it.
# OpenCode's settings in the sandbox. A project config in the work folder or
# any folder above it is merged over ours and can allow tools this run
# withholds (measured 2026-12-14), so the worker reads only its own config.
OPENCODE_ENV = {"OPENCODE_DISABLE_AUTOUPDATE": "true", "OPENCODE_DISABLE_MODELS_FETCH": "true",
                "OPENCODE_DISABLE_DEFAULT_PLUGINS": "true", "OPENCODE_DISABLE_PROJECT_CONFIG": "true"}
LAUNCH = ("IFS= read -r MCP_TOKEN || exit 97; export MCP_TOKEN; "
          f"export HOME={REMOTE}/home TMPDIR={REMOTE}/tmp OPENCODE_CONFIG={REMOTE}/opencode.json "
          + " ".join(f"{name}={value}" for name, value in OPENCODE_ENV.items()) + "; "
          f'cd "$1" && exec opencode --print-logs --log-level ERROR run --format json --model "$2" "$(cat {REMOTE}/prompt.txt)"')


def opencode_config(name, mcp_url, tools=None, mcp_tools=None):
    selected = profile(name)
    config = {
        "$schema": "https://opencode.ai/config.json", "model": "pilot/" + selected["model"],
        "share": "disabled", "autoupdate": False,
        "permission": {"*": "allow", "external_directory": "allow"},
        "provider": {"pilot": {"npm": "@ai-sdk/anthropic" if selected.get("api") == "anthropic"
                               else "@ai-sdk/openai-compatible", "name": name,
            "options": {"baseURL": "https://" + selected["host"] + selected["base_path"],
                        "apiKey": "{env:" + selected["key_env"] + "}"},
            "models": {selected["model"]: {"name": selected["model"], "limit": {
                "context": selected.get("context", 131072), "output": selected["output"]}}}}},
        # No OAuth discovery: the sandbox policy refuses /.well-known paths.
        "mcp": {MCP_SERVER: {"type": "remote", "url": mcp_url, "enabled": True, "oauth": False,
                                "headers": {"Authorization": "Bearer {env:MCP_TOKEN}"}}},
    }
    if tools is not None or mcp_tools is not None:
        # The run's tool list: every other tool, built in or from the MCP
        # server, is left out of what the model is offered.
        # OpenCode drops a denied tool from the request.
        config["permission"] = {"*": "deny", **{tool: "allow" for tool in tools or []},
                                **{mcp_tool(tool): "allow" for tool in mcp_tools or []},
                                "external_directory": "allow"}
    if (tools is None and mcp_tools is None) or "read" in (tools or []):
        # Shield refuses a request that holds a PDF, and the PDF would stay in
        # every later one. Refused here, only the read fails.
        config["permission"]["read"] = {"*": "allow", "*.pdf": "deny", "*.PDF": "deny"}
    return config


MCP_SERVER = "captain-mcp"


def mcp_tool(name):
    """The name OpenCode gives a tool of the MCP server."""
    return f"{MCP_SERVER}_{name}"


def usage(transcript):
    """What OpenCode's own JSON events say the run used: one step_finish per
    model turn, one tool_use per tool call. Shield's audit is the record of
    model requests; this is the worker's account."""
    steps, tools = [], {}
    for line in transcript.splitlines():
        try:
            event = json.loads(line)
        except (ValueError, RecursionError):
            continue
        part = event.get("part") if isinstance(event, dict) else None
        if not isinstance(part, dict):
            continue
        if event.get("type") == "step_finish":
            steps.append(part)
        elif event.get("type") == "tool_use" and isinstance(part.get("tool"), str):
            tools[part["tool"]] = tools.get(part["tool"], 0) + 1
    tokens = [step.get("tokens") if isinstance(step.get("tokens"), dict) else {} for step in steps]
    return {"steps": len(steps), "input_tokens": sum(count(t.get("input")) for t in tokens),
            "output_tokens": sum(count(t.get("output")) for t in tokens),
            "cost_usd": sum(dollars(step.get("cost")) for step in steps), "tool_calls": tools}


# Anything in the sandbox can print lines OpenCode's way, so a value that is
# not a plain number in range counts as zero rather than breaking the report.
# The same range checks as response_usage: they refuse NaN, infinity and bool.
def count(value):
    return value if type(value) is int and 0 <= value < 1 << 32 else 0


def dollars(value):
    return float(value) if type(value) in (int, float) and 0 <= value < 1000 else 0.0


def read_token(stream):
    line = stream.readline(4098)
    token = line.rstrip("\r\n") if isinstance(line, str) else line.decode("ascii", "replace").rstrip("\r\n")
    if not TOKEN.fullmatch(token):
        raise ValueError("stdin must start with the MCP token on one line")
    return token


def run(args, token, cli="openshell"):
    def openshell(*argv, **kwargs):
        return subprocess.run([cli, *argv], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, **kwargs)

    # One deadline for the check, the upload and the worker. A setup step gets
    # its own cap or the time left, whichever is less. When the time left runs
    # out, before a step or during one, the run ends as out of time and the
    # worker never starts. A step that hits its own cap with time left is an
    # error: the gateway is slow or stuck, which is not the turn's limit.
    deadline = time.monotonic() + args.timeout

    def setup(*argv, cap, **kwargs):
        timeout = min(cap, deadline - time.monotonic())
        if timeout <= 0:
            return None
        try:
            return openshell(*argv, timeout=timeout, **kwargs)
        except subprocess.TimeoutExpired:
            if timeout < cap or time.monotonic() >= deadline:
                return None
            raise

    result = subprocess.CompletedProcess([], 124, b"")
    checked = setup("sandbox", "get", args.sandbox, stdin=subprocess.DEVNULL, cap=30)
    if checked is not None and checked.returncode:
        raise RuntimeError(f"no sandbox named {args.sandbox}; this command never creates one")
    selected = profile(args.profile)
    url = f"{args.mcp_scheme}://{args.mcp_host}:{args.mcp_port}{args.mcp_path}"
    uploaded = None
    if checked is not None:
        with tempfile.TemporaryDirectory() as tmp:
            payload = Path(tmp)
            (payload / "home").mkdir()
            (payload / "tmp").mkdir()  # the sandbox keeps /tmp read-only
            (payload / "opencode.json").write_text(json.dumps(
                opencode_config(args.profile, url, split(args.tools), split(args.mcp_tools)), indent=2) + "\n")
            (payload / "prompt.txt").write_bytes(args.prompt_file.read_bytes())
            uploaded = setup("sandbox", "upload", args.sandbox, ".", REMOTE, cwd=payload,
                             stdin=subprocess.DEVNULL, cap=90)
            if uploaded is not None and uploaded.returncode:
                raise RuntimeError("upload into the sandbox failed")
    limit = int(deadline - time.monotonic())
    try:
        if uploaded is not None and limit >= 1:
            result = openshell("sandbox", "exec", "--name", args.sandbox, "--no-tty", "--no-login-shell",
                               "--timeout", str(limit), "--", "sh", "-c", LAUNCH, "worker",
                               args.workdir, "pilot/" + selected["model"],
                               input=(token + "\n").encode(), timeout=limit + 30)
    except subprocess.TimeoutExpired as late:
        # The gateway did not end the exec at its limit: the same ending, and
        # what the worker printed so far is kept.
        result = subprocess.CompletedProcess(late.cmd, 124, late.output or b"")
    if token.encode() in result.stdout:
        raise RuntimeError("the worker printed the MCP token; transcript not kept")
    args.out.write_bytes(result.stdout)
    return {"sandbox": args.sandbox, "profile": args.profile, "model": selected["model"],
            # What was asked for. Shield on the sandbox's gateway enforces it;
            # this command neither applies nor checks the pin.
            "requested_route": selected.get("route", selected["host"]), "mcp_url": url, "exit": result.returncode,
            "transcript_sha256": hashlib.sha256(result.stdout).hexdigest(),
            "usage": usage(result.stdout.decode("utf-8", "replace"))}


def split(value):
    return None if value is None else [item for item in value.split(",") if item]


def arguments(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--sandbox", required=True, help="an existing OpenShell sandbox, by name")
    parser.add_argument("--profile", default="anthropic",
                        help="the inference profile; Shield on the sandbox's gateway must run the same one")
    # https when the MCP server is outside the host: OpenShell terminates the
    # sandbox's TLS with its per-sandbox CA.
    parser.add_argument("--mcp-scheme", choices=("http", "https"), default="http")
    parser.add_argument("--mcp-host", default="host.openshell.internal")
    parser.add_argument("--mcp-port", type=int, required=True)
    parser.add_argument("--mcp-path", default="/mcp")
    parser.add_argument("--prompt-file", type=Path, required=True)
    parser.add_argument("--workdir", default="/sandbox")
    parser.add_argument("--timeout", type=int, default=1800)
    parser.add_argument("--tools", help="comma-separated OpenCode tools the model may use, such as bash; "
                        "with this or --mcp-tools, every tool not listed is withheld")
    parser.add_argument("--mcp-tools", help="comma-separated tools of the MCP server the model may use")
    parser.add_argument("--out", type=Path, required=True, help="where the JSON transcript goes; must not exist")
    args = parser.parse_args(argv)
    profile(args.profile)
    if not NAME.fullmatch(args.sandbox) or not HOST.fullmatch(args.mcp_host):
        parser.error("invalid sandbox name or MCP host")
    if args.mcp_scheme == "http" and args.mcp_host not in PLAIN_HTTP_HOSTS:
        parser.error("an MCP host off this machine needs --mcp-scheme https")
    if not 0 < args.mcp_port < 65536 or not args.mcp_path.startswith("/") or not 0 < args.timeout <= 86400:
        parser.error("invalid MCP port, path or timeout")
    names = (split(args.tools) or []) + (split(args.mcp_tools) or [])
    if not all(TOOL.fullmatch(name) for name in names):
        parser.error("invalid tool name")
    if not args.workdir.startswith("/sandbox") or args.out.exists():
        parser.error("the workdir must be under /sandbox, and --out must be a new file")
    return args


def main(argv=None, stdin=None, cli="openshell"):
    args = arguments(argv)
    try:
        token = read_token(stdin or sys.stdin)
        report = run(args, token, cli)
    except (ValueError, RuntimeError, subprocess.TimeoutExpired) as error:
        print("sandbox_worker:", error, file=sys.stderr)
        return 2
    print(json.dumps(report, sort_keys=True))
    return 0 if report["exit"] == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
