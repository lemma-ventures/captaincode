import contextlib
import io
import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import types
import unittest
import unittest.mock
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import attached
import sandbox_worker
from profiles import pin_request

PNG = ("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
TOKEN = "mcp-test-token-" + "7" * 24
# A stand-in for the openshell CLI. It logs each call, keeps uploads in a folder,
# and runs `sandbox exec` locally with the sandbox paths moved into that folder.
FAKE = r'''
import json, os, shutil, subprocess, sys
from pathlib import Path
root = Path(os.environ["FAKE_ROOT"]); args = sys.argv[1:]
stdin = sys.stdin.buffer.read() if args[:2] == ["sandbox", "exec"] else b""
with open(root / "calls.jsonl", "a") as log:
    log.write(json.dumps({"argv": args, "stdin": stdin.decode()}) + "\n")
if args[:2] == ["sandbox", "get"]:
    sys.exit(0 if args[2] == os.environ["FAKE_SANDBOX"] else 1)
if args[:2] == ["sandbox", "upload"]:
    target = root / "sandbox" / os.path.relpath(args[4], "/sandbox")
    shutil.copytree(".", target, dirs_exist_ok=True)
    sys.exit(0)
if args[:2] == ["sandbox", "exec"]:
    command = args[args.index("--") + 1:]
    script = command[2].replace("/sandbox", str(root / "sandbox"))
    config = root / "sandbox/captain-worker/opencode.json"
    if os.environ.get("FAKE_MODEL_URL") and config.exists():
        data = json.loads(config.read_text())
        data["provider"]["pilot"]["options"]["baseURL"] = os.environ["FAKE_MODEL_URL"]
        config.write_text(json.dumps(data))
    if os.environ.get("FAKE_RUN") != "1":
        sys.exit(0)
    result = subprocess.run(["sh", "-c", script, *command[3:4], str(root / "sandbox"), command[5]], input=stdin)
    sys.exit(result.returncode)
sys.exit(3)
'''


class SandboxWorkerTests(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.root)
        (self.root / "sandbox").mkdir()
        self.cli = self.root / "openshell"
        self.cli.write_text("#!" + sys.executable + "\n" + FAKE)
        self.cli.chmod(0o755)
        self.prompt = self.root / "prompt.txt"
        self.prompt.write_text("List the items.")
        os.environ.update(FAKE_ROOT=str(self.root), FAKE_SANDBOX="sandbox-a")
        self.addCleanup(lambda: [os.environ.pop(k, None) for k in ("FAKE_ROOT", "FAKE_SANDBOX", "FAKE_RUN", "FAKE_MODEL_URL")])

    def main(self, sandbox="sandbox-a", stdin=TOKEN + "\n", port="8765", extra=()):
        argv = ["--sandbox", sandbox, "--mcp-port", port, "--prompt-file", str(self.prompt),
                "--out", str(self.root / "out.jsonl"), *extra]
        return sandbox_worker.main(argv, io.StringIO(stdin), str(self.cli))

    def calls(self):
        path = self.root / "calls.jsonl"
        return [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []

    def test_the_launch_script_turns_off_project_config_and_reads_the_token_from_stdin(self):
        # A project config in the work folder or above it widens the tool list
        # (measured 2026-12-14); the worker's OpenCode reads only its own.
        root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, root, True)
        (root / "bin").mkdir()
        fake = root / "bin" / "opencode"
        # Records the environment only: the prompt argument is empty here, since
        # /sandbox/captain-worker/prompt.txt exists only inside a sandbox.
        fake.write_text("#!/bin/sh\nenv > \"$PWD/env.txt\"\n")
        fake.chmod(0o755)
        subprocess.run(["sh", "-c", sandbox_worker.LAUNCH, "worker", str(root), "pilot/m"], input=b"tok\n",
                       env={"PATH": f"{root / 'bin'}:/usr/bin:/bin"}, stdout=subprocess.DEVNULL,
                       stderr=subprocess.DEVNULL, check=True)
        seen = dict(line.split("=", 1) for line in (root / "env.txt").read_text().splitlines() if "=" in line)
        self.assertEqual(seen.get("OPENCODE_DISABLE_PROJECT_CONFIG"), "true")
        for name, value in sandbox_worker.OPENCODE_ENV.items():
            self.assertEqual(seen.get(name), value, name)
        self.assertEqual(seen.get("MCP_TOKEN"), "tok")

    def test_config_names_the_mcp_server_and_never_holds_the_token(self):
        config = sandbox_worker.opencode_config("claude-bedrock", "http://host.openshell.internal:8765/mcp")
        self.assertEqual(config["mcp"]["captain-mcp"], {
            "type": "remote", "url": "http://host.openshell.internal:8765/mcp", "enabled": True, "oauth": False,
            "headers": {"Authorization": "Bearer {env:MCP_TOKEN}"}})
        self.assertEqual(config["model"], "pilot/anthropic/claude-sonnet-5.5")
        self.assertEqual(config["provider"]["pilot"]["options"]["apiKey"], "{env:OPENROUTER_API_KEY}")

    def test_a_tool_list_withholds_every_other_tool(self):
        config = sandbox_worker.opencode_config("anthropic-opus", "http://h:1/mcp", ["bash"],
                                                ["list_items", "save_item"])
        self.assertEqual(config["permission"], {"*": "deny", "bash": "allow", "captain-mcp_list_items": "allow",
                                                "captain-mcp_save_item": "allow", "external_directory": "allow"})
        self.assertFalse(config["mcp"]["captain-mcp"]["oauth"])
        self.assertEqual(sandbox_worker.opencode_config("anthropic", "http://h:1/mcp")["permission"]["*"], "allow")
        no_pdf = {"*": "allow", "*.pdf": "deny", "*.PDF": "deny"}
        for tools in (None, ["bash", "read"]):
            self.assertEqual(sandbox_worker.opencode_config("anthropic", "http://h:1/mcp", tools)["permission"]["read"], no_pdf)
        # Either list alone withholds read too, unless it names read.
        for tools, mcp_tools in ((None, ["list_items"]), ([], None), (["bash"], None)):
            with self.subTest(tools=tools, mcp_tools=mcp_tools):
                permission = sandbox_worker.opencode_config("anthropic", "http://h:1/mcp", tools, mcp_tools)["permission"]
                self.assertEqual(permission["*"], "deny")
                self.assertNotIn("read", permission)
        with self.assertRaises(SystemExit):
            sandbox_worker.arguments(["--sandbox", "s", "--mcp-port", "1", "--prompt-file", "p",
                                      "--out", str(self.root / "o"), "--mcp-tools", "list_items,../x"])

    def test_usage_totals_come_from_opencode_step_and_tool_events(self):
        events = [{"type": "step_finish", "part": {"tokens": {"input": 10, "output": 3}, "cost": 0.25}},
                  {"type": "tool_use", "part": {"tool": "captain-mcp_list_items"}},
                  {"type": "step_finish", "part": {"tokens": {"input": 20, "output": 4}, "cost": 0.5}},
                  {"type": "text", "part": {"text": "done"}}]
        transcript = "\n".join(json.dumps(e) for e in events) + "\nnot json\n"
        self.assertEqual(sandbox_worker.usage(transcript),
                         {"steps": 2, "input_tokens": 30, "output_tokens": 7, "cost_usd": 0.75,
                          "tool_calls": {"captain-mcp_list_items": 1}})

    def test_usage_skips_values_that_are_not_plain_numbers(self):
        events = [{"type": "step_finish", "part": {"tokens": {"input": "5", "output": None}, "cost": "0.1"}},
                  {"type": "step_finish", "part": {"tokens": {"input": True, "output": -1}, "cost": float("nan")}},
                  {"type": "step_finish", "part": {"tokens": {"input": 7, "output": 2}, "cost": float("inf")}},
                  {"type": "step_finish", "part": {"tokens": [], "cost": 0.5}},
                  {"type": "tool_use", "part": {"tool": ["x"]}}]
        lines = [json.dumps(e) for e in events] + ["[" * 100000 + "]" * 100000]
        self.assertEqual(sandbox_worker.usage("\n".join(lines)),
                         {"steps": 4, "input_tokens": 7, "output_tokens": 2, "cost_usd": 0.5, "tool_calls": {}})

    def test_claude_routes_are_pinned_with_zdr(self):
        from profiles import pin_request
        for name, route in (("claude-bedrock", "amazon-bedrock"), ("claude-vertex", "google-vertex/global")):
            body = pin_request({"model": "anthropic/claude-sonnet-5.5", "messages": []}, name)
            self.assertEqual(body["provider"], {"only": [route], "order": [route], "allow_fallbacks": False,
                                                "data_collection": "deny", "zdr": True})

    def test_runs_in_the_named_sandbox_with_the_token_only_on_stdin(self):
        self.assertEqual(self.main(), 0)
        calls = self.calls()
        self.assertEqual([call["argv"][:2] for call in calls],
                         [["sandbox", "get"], ["sandbox", "upload"], ["sandbox", "exec"]])
        self.assertTrue(all(TOKEN not in arg for call in calls for arg in call["argv"]))
        self.assertEqual(calls[2]["stdin"], TOKEN + "\n")
        uploaded = self.root / "sandbox/captain-worker"
        self.assertEqual(sorted(p.name for p in uploaded.iterdir()), ["home", "opencode.json", "prompt.txt", "tmp"])
        # The sandbox keeps /tmp read-only, so Bun's temp folder must be in the upload.
        launch = calls[2]["argv"][calls[2]["argv"].index("-c") + 1]
        self.assertIn(f"TMPDIR={sandbox_worker.REMOTE}/tmp ", launch)
        self.assertTrue(all(TOKEN not in p.read_text() for p in uploaded.glob("*.*")))
        self.assertIn("--name", calls[2]["argv"])
        self.assertEqual(calls[2]["argv"][calls[2]["argv"].index("--name") + 1], "sandbox-a")

    def test_an_exec_the_gateway_never_ends_counts_as_the_time_limit(self):
        ran, clock = [], [0.0]

        def run(argv, **options):
            ran.append(argv)
            clock[0] += 25 if argv[2] == "upload" else 0
            if argv[2] == "exec":
                raise subprocess.TimeoutExpired(argv, options["timeout"], output=b"so far")
            return subprocess.CompletedProcess(argv, 0, b"")

        printed = io.StringIO()
        with unittest.mock.patch.object(sandbox_worker.subprocess, "run", run), contextlib.redirect_stdout(printed), \
                unittest.mock.patch.object(sandbox_worker, "time", types.SimpleNamespace(monotonic=lambda: clock[0])):
            self.assertEqual(self.main(extra=["--timeout", "100"]), 1)
        self.assertEqual(json.loads(printed.getvalue())["exit"], 124)
        self.assertEqual((self.root / "out.jsonl").read_bytes(), b"so far")
        # A slow upload comes out of the worker's own time, not the caller's margin.
        self.assertEqual(ran[-1][ran[-1].index("--timeout") + 1], "75")

    def test_no_worker_starts_once_the_check_and_the_upload_used_up_the_time(self):
        for upload, status, calls in ((99, 0, ["get", "upload", "exec"]), (100, 1, ["get", "upload"]),
                                      (170, 1, ["get", "upload"])):
            with self.subTest(upload=upload):
                ran, clock = [], [0.0]

                def run(argv, **options):
                    ran.append(argv)
                    clock[0] += upload if argv[2] == "upload" else 0
                    return subprocess.CompletedProcess(argv, 0, b"")

                printed = io.StringIO()
                with unittest.mock.patch.object(sandbox_worker.subprocess, "run", run), \
                        contextlib.redirect_stdout(printed), unittest.mock.patch.object(
                            sandbox_worker, "time", types.SimpleNamespace(monotonic=lambda: clock[0])):
                    self.assertEqual(self.main(extra=["--timeout", "100"]), status)
                self.assertEqual([argv[2] for argv in ran], calls)
                self.assertEqual(json.loads(printed.getvalue())["exit"], 124 if status else 0)
                (self.root / "out.jsonl").unlink()  # written either way: attached.py reads it

    def setup_run(self, step_seconds, raise_at=None, timeout="100"):
        """main() with a fake clock: each step takes step_seconds[name] seconds,
        and the step named raise_at times out after them instead."""
        (self.root / "out.jsonl").unlink(missing_ok=True)
        ran, timeouts, clock = [], {}, [0.0]

        def run(argv, **options):
            ran.append(argv[2])
            timeouts[argv[2]] = options.get("timeout")
            clock[0] += step_seconds.get(argv[2], 0)
            if argv[2] == raise_at:
                raise subprocess.TimeoutExpired(argv, options["timeout"])
            return subprocess.CompletedProcess(argv, 0, b"")

        printed = io.StringIO()
        with unittest.mock.patch.object(sandbox_worker.subprocess, "run", run), contextlib.redirect_stdout(printed), \
                contextlib.redirect_stderr(io.StringIO()), \
                unittest.mock.patch.object(sandbox_worker, "time", types.SimpleNamespace(monotonic=lambda: clock[0])):
            status = self.main(extra=["--timeout", timeout])
        report = json.loads(printed.getvalue()) if printed.getvalue() else None
        return status, report, ran, timeouts

    def test_the_check_and_the_upload_get_only_the_time_left(self):
        _, _, ran, timeouts = self.setup_run({"get": 0, "upload": 0}, timeout="1800")
        self.assertEqual((timeouts["get"], timeouts["upload"]), (30, 90))
        _, _, ran, timeouts = self.setup_run({"get": 0}, timeout="20")
        self.assertEqual(timeouts["get"], 20)
        _, _, ran, timeouts = self.setup_run({"get": 15}, timeout="20")
        self.assertEqual(timeouts["upload"], 5)

    def test_a_setup_step_that_reaches_the_deadline_is_out_of_time(self):
        # The step's timeout is the time left: when it fires, the turn is over.
        for step, seconds, calls in (("get", {"get": 20}, ["get"]), ("upload", {"get": 5, "upload": 15}, ["get", "upload"])):
            with self.subTest(step=step):
                status, report, ran, _ = self.setup_run(seconds, raise_at=step, timeout="20")
                self.assertEqual((status, report["exit"]), (1, 124))
                self.assertEqual(ran, calls)
                self.assertEqual((self.root / "out.jsonl").read_bytes(), b"")

    def test_no_setup_step_starts_once_the_time_is_up(self):
        # The check used it all without timing out: the upload never runs.
        status, report, ran, _ = self.setup_run({"get": 20}, timeout="20")
        self.assertEqual((status, report["exit"], ran), (1, 124, ["get"]))
        self.assertEqual((self.root / "out.jsonl").read_bytes(), b"")

    def test_a_setup_step_that_times_out_at_its_own_cap_is_an_error(self):
        # Time is left: the gateway is slow or stuck, which is not the turn's limit.
        for step, seconds in (("get", {"get": 30}), ("upload", {"upload": 90})):
            with self.subTest(step=step):
                status, report, ran, _ = self.setup_run(seconds, raise_at=step, timeout="1800")
                self.assertEqual((status, report), (2, None))
                self.assertNotIn("exec", ran)

    def test_a_missing_sandbox_is_never_created(self):
        self.assertEqual(self.main(sandbox="sandbox-b"), 2)
        self.assertEqual([call["argv"][:2] for call in self.calls()], [["sandbox", "get"]])

    def test_a_missing_or_short_token_stops_before_the_sandbox(self):
        for stdin in ("", "\n", "short\n"):
            with self.subTest(stdin=stdin):
                self.assertEqual(self.main(stdin=stdin), 2)
        self.assertEqual(self.calls(), [])

    def test_the_mcp_url_is_plain_http_unless_https_is_asked_for(self):
        def url():
            config = json.loads((self.root / "sandbox/captain-worker/opencode.json").read_text())
            return config["mcp"]["captain-mcp"]["url"]
        self.assertEqual(self.main(), 0)
        self.assertEqual(url(), "http://host.openshell.internal:8765/mcp")
        (self.root / "out.jsonl").unlink()
        self.assertEqual(self.main(port="443", extra=("--mcp-scheme", "https", "--mcp-host", "mcp.example.org")), 0)
        self.assertEqual(url(), "https://mcp.example.org:443/mcp")

    def test_the_token_never_goes_off_the_host_in_cleartext(self):
        for host in ("mcp.example.org", "10.0.0.5", "host.openshell.internal.example.org"):
            with self.subTest(host=host), self.assertRaises(SystemExit) as stop:
                self.main(extra=("--mcp-host", host))
            self.assertEqual(stop.exception.code, 2)
        self.assertEqual(self.calls(), [])
        # The gateway's host alias and the sandbox's own loopback keep it on the machine.
        for host in ("host.openshell.internal", "127.0.0.1", "localhost"):
            (self.root / "out.jsonl").unlink(missing_ok=True)
            with self.subTest(host=host):
                self.assertEqual(self.main(extra=("--mcp-host", host)), 0)

    def test_bad_arguments_are_refused(self):
        for kwargs in ({"sandbox": "../x"}, {"port": "0"}, {"extra": ("--mcp-scheme", "ftp")}):
            with self.subTest(**kwargs), self.assertRaises(SystemExit):
                self.main(**kwargs)
        self.assertEqual(self.calls(), [])

    @unittest.skipUnless(shutil.which("opencode"), "needs the opencode binary")
    def test_opencode_calls_the_mcp_tool_with_the_token(self):
        offered, report = self.openai_round_trip()
        self.assertEqual(attached.mcp_calls(report["usage"]["tool_calls"], ["list_items"]), 1)
        # Every request that offers tools offers the MCP tool (a title request offers none).
        self.assertTrue(offered and all("captain-mcp_list_items" in tools for tools in offered if tools), offered)

    @unittest.skipUnless(shutil.which("opencode"), "needs the opencode binary")
    def test_opencode_waits_for_a_slow_mcp_tool_list_before_asking_the_model(self):
        # A review suspected OpenCode could ask the model before the MCP tools were
        # listed. It waits (measured with OpenCode 1.19.3, 2026-12-14); this keeps it so.
        offered, _ = self.openai_round_trip(list_delay=3)
        self.assertTrue(offered and all("captain-mcp_list_items" in tools for tools in offered if tools), offered)

    @unittest.skipUnless(shutil.which("opencode"), "needs the opencode binary")
    def test_a_failed_mcp_tool_list_leaves_attached_no_mcp_call_to_count(self):
        # OpenCode goes on without the server and exits 0; attached mode fails
        # such a run because no MCP call is in the transcript.
        offered, report = self.openai_round_trip(list_fails=True)
        self.assertTrue(offered and not any("captain-mcp_list_items" in tools for tools in offered), offered)
        self.assertEqual(report["exit"], 0)
        self.assertEqual(attached.mcp_calls(report["usage"]["tool_calls"], ["list_items"]), 0)

    def openai_round_trip(self, list_delay=0, list_fails=False):
        offered, sent = [], []

        class Model(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_POST(self):
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                offered.append(sorted(tool["function"]["name"] for tool in body.get("tools", [])))
                sent.append(body)
                done = any(m.get("role") == "tool" for m in body["messages"])
                delta = ({"content": "Found item-one."} if done else {"tool_calls": [{
                    "index": 0, "id": "call_1", "type": "function",
                    "function": {"name": "captain-mcp_list_items", "arguments": "{}"}}]})
                chunks = [{"choices": [{"index": 0, "delta": dict(role="assistant", **delta)}]},
                          {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop" if done else "tool_calls"}],
                           "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}}]
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                for chunk in chunks:
                    chunk.update(id="c1", object="chat.completion.chunk", created=0, model=body["model"])
                    self.wfile.write(b"data: " + json.dumps(chunk).encode() + b"\n\n")
                self.wfile.write(b"data: [DONE]\n\n")

        report = self.round_trip(Model, "claude-bedrock", "OPENROUTER_API_KEY", list_delay=list_delay, list_fails=list_fails)
        self.assert_shield_forwards(sent, "claude-bedrock")
        return [tools for tools in offered if tools], report

    @unittest.skipUnless(shutil.which("opencode"), "needs the opencode binary")
    def test_opencode_on_the_anthropic_lane_reads_shields_event_stream(self):
        from response import message_events
        offered, sent = [], []
        pdf = self.root / "sandbox/a.pdf"
        pdf.write_bytes(b"%PDF-1.4\n%%EOF")
        calls = [{"name": "captain-mcp_list_items", "input": {}}, {"name": "read", "input": {"filePath": str(pdf)}}]

        class Model(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_POST(self):
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                offered.append(sorted(tool["name"] for tool in body.get("tools", [])))
                sent.append(body)
                results = sum(b.get("type") == "tool_result" for m in body["messages"] if isinstance(m["content"], list)
                              for b in m["content"])
                done = results == len(calls) or not body.get("tools")
                content = [{"type": "text", "text": "Found item-one."}] if done else [
                    {"type": "thinking", "thinking": "", "signature": "c2ln"},
                    dict(calls[results], type="tool_use", id=f"toolu_{results}", caller={"type": "direct"})]
                # The bytes Shield sends the worker for one whole response.
                data = message_events({"id": "msg_1", "type": "message", "role": "assistant", "model": body["model"],
                                       "content": content, "stop_reason": "end_turn" if done else "tool_use",
                                       "stop_sequence": None, "usage": {"input_tokens": 1, "output_tokens": 1}})
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                self.wfile.write(data)

        report = self.round_trip(Model, "anthropic-opus", "ANTHROPIC_API_KEY",
                                 ["--tools", "bash,read", "--mcp-tools", "list_items"])
        self.assert_shield_forwards(sent, "anthropic-opus")
        # The MCP tool's image is sent whole. A PDF would be too, and Shield
        # would then refuse every later request: OpenCode refuses the read.
        kinds = {b["type"] for body in sent for m in body["messages"] if isinstance(m["content"], list) for r in m["content"]
                 if r["type"] == "tool_result" and isinstance(r["content"], list) for b in r["content"]}
        self.assertEqual(kinds, {"text", "image"})
        # The run's list is all the model is offered (a title request offers none).
        self.assertEqual({tuple(tools) for tools in offered if tools}, {("bash", "captain-mcp_list_items", "read")})
        self.assertEqual(report["usage"]["tool_calls"], {"captain-mcp_list_items": 1, "read": 1})
        self.assertEqual(report["model"], "claude-opus-5-5")

    def assert_shield_forwards(self, sent, profile):
        """Shield refuses a field it does not know. OpenCode's own requests
        must pass, also after an update that adds one."""
        self.assertTrue(sent)
        for body in sent:
            pin_request(body, profile, capped=True)

    def round_trip(self, Model, profile, key_env, extra=(), list_delay=0, list_fails=False):
        seen = []

        class Mcp(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                # OpenCode opens an event stream after connecting. A server without
                # one answers 405 (MCP spec); the default 501 is not what servers send.
                self.send_response(405)
                self.end_headers()

            def do_POST(self):
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                seen.append((body.get("method"), self.headers.get("Authorization")))
                if self.headers.get("Authorization") != "Bearer " + TOKEN:
                    self.send_response(401); self.end_headers(); return
                if "id" not in body:
                    self.send_response(202); self.end_headers(); return
                if body["method"] == "tools/list":
                    time.sleep(list_delay)
                    if list_fails:
                        self.send_response(500); self.end_headers(); return
                result = {
                    "initialize": {"protocolVersion": "2025-06-18", "capabilities": {"tools": {}},
                                   "serverInfo": {"name": "stub", "version": "1"}},
                    "tools/list": {"tools": [{"name": "list_items", "description": "List items",
                                              "inputSchema": {"type": "object", "properties": {}}}]},
                    "tools/call": {"content": [{"type": "text", "text": "item-one"},
                                               {"type": "image", "mimeType": "image/png", "data": PNG}]},
                }.get(body["method"], {})
                data = json.dumps({"jsonrpc": "2.0", "id": body["id"], "result": result}).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)

        servers = [ThreadingHTTPServer(("127.0.0.1", 0), handler) for handler in (Mcp, Model)]
        for server in servers:
            threading.Thread(target=server.serve_forever, daemon=True).start()
            self.addCleanup(server.server_close)
            self.addCleanup(server.shutdown)
        os.environ.update(FAKE_RUN="1", FAKE_MODEL_URL=f"http://127.0.0.1:{servers[1].server_port}/v1",
                          **{key_env: "stub-key-no-real-provider"})
        self.addCleanup(os.environ.pop, key_env, None)
        argv = ["--sandbox", "sandbox-a", "--mcp-host", "127.0.0.1", "--mcp-port", str(servers[0].server_port),
                "--prompt-file", str(self.prompt), "--out", str(self.root / "out.jsonl"), "--timeout", "120", "--profile", profile, *extra]
        printed = io.StringIO()
        with contextlib.redirect_stdout(printed):
            self.assertEqual(sandbox_worker.main(argv, io.StringIO(TOKEN + "\n"), str(self.cli)), 0)
        self.assertEqual(("tools/call", "Bearer " + TOKEN) in seen, not list_fails)
        self.assertTrue(all(auth == "Bearer " + TOKEN for _, auth in seen))
        transcript = (self.root / "out.jsonl").read_text()
        if not list_fails:
            self.assertIn("item-one", transcript)
        self.assertNotIn(TOKEN, transcript)
        return json.loads(printed.getvalue())

if __name__ == "__main__":
    unittest.main()
