import json
import os
import time
import shutil
import subprocess
import sys
import tempfile
import types
import unittest
import unittest.mock
from pathlib import Path

import attached

TOKEN = "mcp-test-token-" + "5" * 24
IMAGE = "127.0.0.1:5001/captain-worker@sha256:" + "a" * 64
# A stand-in for the openshell CLI on an existing gateway. It logs each call,
# answers `policy get` with the policy it was created with plus the provider's
# own rule (as the gateway does), and prints OpenCode JSON events for `exec`.
FAKE = r'''
import json, os, sys
from pathlib import Path
root = Path(os.environ["FAKE_ROOT"]); args = sys.argv[1:]
stdin = sys.stdin.buffer.read() if args[:2] == ["sandbox", "exec"] else b""
with open(root / "calls.jsonl", "a") as log:
    log.write(json.dumps({"argv": args, "stdin": stdin.decode()}) + "\n")
alive = root / "alive"
if args[:2] == ["sandbox", "create"]:
    alive.write_text(args[args.index("--policy") + 1])
    (root / "name").write_text(json.dumps(args[args.index("--name") + 1]))
    sys.exit(int(os.environ.get("FAKE_CREATE_EXIT", "0")))
if args[:2] == ["sandbox", "get"]:
    if not alive.exists():
        sys.exit(1)
    print(json.dumps({"id": "sb-1", "name": args[2]})); sys.exit(0)
if args[:2] == ["policy", "get"]:
    applied = json.loads(Path(alive.read_text()).read_text())
    applied["network_policies"]["_provider_lane"] = {"name": "_provider_lane", "binaries": [{"path": "/usr/local/bin/opencode"}],
        "endpoints": [{"host": "openrouter.ai", "port": 443, "protocol": "rest", "enforcement": "enforce",
                       "rules": [{"allow": {"method": "POST", "path": "/api/v1/chat/completions"}}]}]}
    if os.environ.get("FAKE_EXTRA_HOST"):
        applied["network_policies"]["extra"] = {"binaries": [{"path": "/usr/local/bin/opencode"}],
            "endpoints": [{"host": os.environ["FAKE_EXTRA_HOST"], "port": 443}]}
    print(json.dumps({"policy": applied})); sys.exit(0)
if args[:2] == ["sandbox", "upload"]:
    (root / "uploaded-opencode.json").write_text(Path("opencode.json").read_text())
    sys.exit(0)
if args[:2] == ["sandbox", "exec"]:
    import base64, time
    if os.environ.get("FAKE_HANG"):
        (root / "hanging").write_text("")
        time.sleep(60)
    token = stdin.decode().splitlines()[0]
    leak = {"raw": token, "base64": base64.b64encode(token.encode()).decode(),
            "base64-shifted": base64.b64encode(b"ab" + token.encode()).decode(), "hex": token.encode().hex(),
            "urlsafe": base64.urlsafe_b64encode(b"z" + token.encode()).decode()}.get(os.environ.get("FAKE_LEAK"))
    # Tool calls as OpenCode reports them; FAKE_TOOLS lists them, "invalid:<name>"
    # being OpenCode's event for a call to a tool it did not offer.
    for name in os.environ.get("FAKE_TOOLS", "captain-mcp_list_items").split(","):
        tool, _, asked = name.partition(":")
        if tool:
            print(json.dumps({"type": "tool_use", "part": {"type": "tool", "tool": tool,
                              "state": {"status": "completed", "input": {"tool": asked} if asked else {}}}}))
    for text in ["Found the item.", "Summary: three findings."] + ([leak] if leak else []):
        print(json.dumps({"type": "text", "part": {"type": "text", "text": text}}))
    if os.environ.get("FAKE_ERROR"):
        print(json.dumps({"type": "error", "error": {"name": "APIError", "data": {"message": os.environ["FAKE_ERROR"]}}}))
    sys.exit(int(os.environ.get("FAKE_EXEC_EXIT", "0")))
if os.environ.get("FAKE_GATEWAY_HANGS") and args[1] in ("delete", "list"):
    import time
    time.sleep(60)
if args[:2] == ["sandbox", "list"]:
    if os.environ.get("FAKE_LIST_FAILS"):
        print(json.dumps({"next_page_token": "", "sandboxes": []})); sys.exit(1)
    if os.environ.get("FAKE_LIST"):
        print(os.environ["FAKE_LIST"]); sys.exit(0)
    names = ["other-sandbox"] + ([json.loads((root / "name").read_text())] if alive.exists() else [])
    if os.environ.get("FAKE_LIST_HIDES"):
        names = ["other-sandbox"]
    print(json.dumps({"next_page_token": os.environ.get("FAKE_NEXT_PAGE", ""), "sandboxes": [{"name": n} for n in names]}))
    sys.exit(0)
if args[:2] == ["sandbox", "delete"]:
    if os.environ.get("FAKE_DELETE_IGNORED"):
        sys.exit(0)
    if os.environ.get("FAKE_DELETE_FAILS_ONCE") and not (root / "failed").exists():
        (root / "failed").write_text("")
        sys.exit(1)
    alive.unlink(missing_ok=True); sys.exit(0)
sys.exit(3)
'''


def lane_policy(mcp_host="data.example.org", tools=("list_items", "get_item")):
    """An MCP-host policy in the shape the gateway returns it."""
    calls = [{"allow": {"method": m}} for m in ("initialize", "notifications/initialized", "ping", "tools/list")]
    return {"version": 1, "network_policies": {
        "items_mcp": {"name": "items-mcp", "binaries": [{"path": "/usr/local/bin/opencode"}], "endpoints": [{
            "host": mcp_host, "port": 443, "path": "/mcp", "protocol": "mcp", "enforcement": "enforce",
            "mcp": {"versions": ["2025-06-18"], "strict_tool_names": True},
            "rules": calls + [{"allow": {"method": "tools/call", "tool": {"any": list(tools)}}}]}]},
        "model_lane": {"name": "model-lane", "binaries": [{"path": "/usr/local/bin/opencode"}], "endpoints": [{
            "host": "openrouter.ai", "port": 443, "protocol": "rest", "enforcement": "enforce",
            "rules": [{"allow": {"method": "POST", "path": "/api/v1/chat/completions"}}]}]}},
        "network_middlewares": {"captain-shield": {"middleware": "captain-shield", "on_error": "fail_closed",
                                                   "endpoints": {"include": ["openrouter.ai"]}}}}


class AttachedTests(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.root)
        self.cli = self.root / "openshell"
        self.cli.write_text("#!" + sys.executable + "\n" + FAKE)
        self.cli.chmod(0o755)
        self.state = self.root / "state"
        self.state.mkdir()
        self.prompt = self.root / "prompt.txt"
        self.prompt.write_text("Fetch the report and summarise it.")
        self.token = self.root / "token"
        self.token.write_text(TOKEN + "\n")
        self.token.chmod(0o600)
        self.policy = self.root / "policy.yaml"
        self.policy.write_text(json.dumps(lane_policy()))
        os.environ["FAKE_ROOT"] = str(self.root)
        self.addCleanup(lambda: [os.environ.pop(k, None) for k in
                                 ("FAKE_ROOT", "FAKE_EXTRA_HOST", "FAKE_EXEC_EXIT", "FAKE_CREATE_EXIT", "FAKE_TOOLS")])
        self.env = {"CAPTAIN_OPENSHELL_PROFILE": "kimi-pro-fireworks", "CAPTAIN_OPENSHELL_IMAGE": IMAGE,
                    "CAPTAIN_OPENSHELL_PROVIDER": "kimi-lane", "CAPTAIN_OPENSHELL_MCP_URL": "https://data.example.org/mcp",
                    "CAPTAIN_OPENSHELL_MCP_TOOLS": "list_items,get_item",
                    "CAPTAIN_OPENSHELL_MCP_TOKEN_FILE": str(self.token), "CAPTAIN_OPENSHELL_DEMO_WAIVER": "unqualified",
                    "CAPTAIN_OPENSHELL_POLICY": str(self.policy)}

    def main(self, **env):
        status = attached.main(["--state", str(self.state), "--prompt-file", str(self.prompt)],
                               environ=dict(self.env, **env), cli=str(self.cli))
        return status, json.loads((self.state / "attached.json").read_text())

    def calls(self):
        path = self.root / "calls.jsonl"
        return [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []

    def test_answers_over_mcp_and_deletes_the_sandbox(self):
        status, report = self.main()
        self.assertEqual((status, report["verdict"], report["cleanup"]), (0, "pass", "deleted"))
        self.assertEqual((self.state / "answer.txt").read_text(), "Found the item.\n\nSummary: three findings.")
        self.assertEqual(report["mcp_url"], "https://data.example.org:443/mcp")
        self.assertTrue(report["policy_checked"])
        self.assertIn("not qualified", report["waiver"])
        create = next(c["argv"] for c in self.calls() if c["argv"][:2] == ["sandbox", "create"])
        self.assertEqual(create[create.index("--from") + 1], IMAGE)
        self.assertEqual(create[create.index("--provider") + 1], "kimi-lane")
        self.assertIn("--no-auto-providers", create)
        self.assertEqual((self.state / "policy.yaml").read_bytes(), self.policy.read_bytes())
        self.assertEqual(create[create.index("--policy") + 1], str(self.state / "policy.yaml"))
        # The token travels only on the exec's stdin.
        execs = [c for c in self.calls() if c["argv"][:2] == ["sandbox", "exec"]]
        self.assertEqual(len(execs), 1)
        self.assertTrue(execs[0]["stdin"].startswith(TOKEN + "\n"))
        self.assertFalse(any(TOKEN in arg for c in self.calls() for arg in c["argv"]))
        for path in self.state.iterdir():
            self.assertNotIn(TOKEN, path.read_text(), path.name)
        self.assertFalse((self.root / "alive").exists())

    def test_the_worker_is_offered_bash_read_and_the_listed_mcp_tools_only(self):
        # With OpenCode's full tool set a worker spends many requests on a
        # task subagent, grep and read.
        status, report = self.main()
        self.assertEqual(status, 0, report)
        permission = json.loads((self.root / "uploaded-opencode.json").read_text())["permission"]
        allowed = {tool for tool, rule in permission.items() if rule == "allow" or tool == "read" and rule["*"] == "allow"} - {"external_directory"}
        listed = self.env["CAPTAIN_OPENSHELL_MCP_TOOLS"].split(",")
        self.assertEqual(allowed, {"bash", "read", *("captain-mcp_" + tool for tool in listed)})
        self.assertEqual(permission["*"], "deny")
        for tool in ("task", "grep", "glob", "edit", "write", "webfetch", "list", "patch", "todowrite"):
            self.assertNotEqual(permission.get(tool, permission["*"]), "allow", tool)

    def test_bad_settings_create_no_sandbox_and_never_show_the_token(self):
        link = self.root / "link"
        link.symlink_to(self.token)
        loose = self.root / "loose"
        loose.write_text(TOKEN + "\n")
        loose.chmod(0o644)
        cases = {
            "no token file": {"CAPTAIN_OPENSHELL_MCP_TOKEN_FILE": ""},
            "missing token file": {"CAPTAIN_OPENSHELL_MCP_TOKEN_FILE": str(self.root / "absent")},
            "token file readable by others": {"CAPTAIN_OPENSHELL_MCP_TOKEN_FILE": str(loose)},
            "token file is a link": {"CAPTAIN_OPENSHELL_MCP_TOKEN_FILE": str(link)},
            "plain http off the machine": {"CAPTAIN_OPENSHELL_MCP_URL": "http://data.example.org/mcp"},
            "not a URL": {"CAPTAIN_OPENSHELL_MCP_URL": "data.example.org/mcp"},
            "credentials in the URL": {"CAPTAIN_OPENSHELL_MCP_URL": "https://u:" + TOKEN + "@data.example.org/mcp"},
            "a query": {"CAPTAIN_OPENSHELL_MCP_URL": "https://data.example.org/mcp?x=1"},
            "another scheme": {"CAPTAIN_OPENSHELL_MCP_URL": "ftp://data.example.org/mcp"},
            "a bad port": {"CAPTAIN_OPENSHELL_MCP_URL": "https://data.example.org:99999/mcp"},
            "no tools": {"CAPTAIN_OPENSHELL_MCP_TOOLS": ""},
            "no policy file": {"CAPTAIN_OPENSHELL_POLICY": ""},
            "a missing policy file": {"CAPTAIN_OPENSHELL_POLICY": str(self.root / "absent.yaml")},
            "a bad tool name": {"CAPTAIN_OPENSHELL_MCP_TOOLS": "get item"},
            # sandbox_worker.py refuses these, so no sandbox may be made first.
            "a tool name with a capital": {"CAPTAIN_OPENSHELL_MCP_TOOLS": "getItem"},
            "a tool name with a hyphen": {"CAPTAIN_OPENSHELL_MCP_TOOLS": "get-item"},
            "a tool name with a dot": {"CAPTAIN_OPENSHELL_MCP_TOOLS": "list.items"},
            "an unpinned image": {"CAPTAIN_OPENSHELL_IMAGE": "captain-worker:latest"},
            "no provider": {"CAPTAIN_OPENSHELL_PROVIDER": ""},
            "an unknown profile": {"CAPTAIN_OPENSHELL_PROFILE": "nope"},
            "no waiver": {"CAPTAIN_OPENSHELL_DEMO_WAIVER": ""},
            "no waiver for a qualified profile": {"CAPTAIN_OPENSHELL_DEMO_WAIVER": "", "CAPTAIN_OPENSHELL_PROFILE": "kimi-fireworks"},
            "another waiver word": {"CAPTAIN_OPENSHELL_DEMO_WAIVER": "yes"},
        }
        for case, env in cases.items():
            with self.subTest(case=case):
                (self.root / "calls.jsonl").unlink(missing_ok=True)
                status, report = self.main(**env)
                self.assertEqual((status, report["verdict"]), (1, "fail"))
                self.assertTrue(report["error"])
                self.assertNotIn(TOKEN, json.dumps(report))
                self.assertEqual(self.calls(), [])

    def test_an_applied_policy_that_reaches_another_host_stops_before_the_worker(self):
        os.environ["FAKE_EXTRA_HOST"] = "example.com"
        status, report = self.main()
        self.assertEqual((status, report["verdict"], report["cleanup"]), (1, "fail", "deleted"))
        self.assertIn("example.com", report["error"])
        self.assertFalse(any(c["argv"][:2] == ["sandbox", "exec"] for c in self.calls()))

    def test_the_effective_policy_check_is_structural(self):
        settings = attached.config(self.env)
        attached.check_effective({"policy": lane_policy()}, settings)

        def changed(edit):
            policy = lane_policy()
            edit(policy, policy["network_policies"]["items_mcp"]["endpoints"][0],
                 policy["network_policies"]["model_lane"]["endpoints"][0])
            return {"policy": policy}

        bad = {
            "MCP host over rest": changed(lambda p, mcp, model: mcp.update(protocol="rest")),
            "MCP rules audited only": changed(lambda p, mcp, model: mcp.update(enforcement="audit")),
            "another MCP path": changed(lambda p, mcp, model: mcp.update(path="/admin")),
            "another MCP port": changed(lambda p, mcp, model: mcp.update(port=8443)),
            "an extra tool": changed(lambda p, mcp, model: mcp["rules"][-1]["allow"]["tool"]["any"].append("delete_all")),
            "any tool": changed(lambda p, mcp, model: mcp["rules"][-1]["allow"].pop("tool")),
            "a second tools/call rule": changed(lambda p, mcp, model: mcp["rules"].append(
                {"allow": {"method": "tools/call", "tool": {"any": ["delete_all"]}}})),
            "another model path": changed(lambda p, mcp, model: model["rules"].append(
                {"allow": {"method": "GET", "path": "/api/v1/keys"}})),
            "model host over mcp": changed(lambda p, mcp, model: model.update(protocol="mcp")),
            "an extra host": changed(lambda p, mcp, model: p["network_policies"].update(
                extra={"endpoints": [{"host": "example.com", "port": 443}]})),
            "no MCP route": changed(lambda p, mcp, model: p["network_policies"].pop("items_mcp")),
            "Shield fails open": changed(lambda p, mcp, model: p["network_middlewares"]["captain-shield"].update(on_error="fail_open")),
            "Shield misses the model host": changed(lambda p, mcp, model: p["network_middlewares"]["captain-shield"]["endpoints"].update(include=[])),
            "no policy": {"policy": {}},
            "model route only audited": changed(lambda p, mcp, model: model.update(enforcement="audit")),
            "extra ports": changed(lambda p, mcp, model: model.update(ports=[443, 22, 8080])),
            "allowed IPs": changed(lambda p, mcp, model: model.update(allowed_ips=["10.0.0.0/8"])),
            "uninspected credentials": changed(lambda p, mcp, model: model.update(allow_uninspected_credentials=True)),
            "an MCP wildcard method": changed(lambda p, mcp, model: mcp["rules"].append({"allow": {"method": "*"}})),
            "a GET on the MCP host": changed(lambda p, mcp, model: mcp["rules"].append({"allow": {"method": "GET", "path": "/**"}})),
            "a tool rule with extra fields": changed(lambda p, mcp, model: mcp["rules"][-1]["allow"].update(path="/**")),
            "MCP block without strict names": changed(lambda p, mcp, model: mcp["mcp"].update(strict_tool_names=False)),
            "MCP block unknown key": changed(lambda p, mcp, model: mcp["mcp"].update(passthrough=True)),
            "Shield excludes the model host": changed(lambda p, mcp, model: p["network_middlewares"]["captain-shield"]["endpoints"].update(exclude=["openrouter.ai"])),
            "an extra middleware": changed(lambda p, mcp, model: p["network_middlewares"].update(other={"middleware": "other"})),
            "an entry with no endpoints": changed(lambda p, mcp, model: p["network_policies"].update(empty={"name": "empty"})),
            "another binary": changed(lambda p, mcp, model: p["network_policies"]["model_lane"]["binaries"].append({"path": "/usr/bin/curl"})),
            "an unknown entry key": changed(lambda p, mcp, model: p["network_policies"]["model_lane"].update(tls="skip")),
            "an unknown policy key": changed(lambda p, mcp, model: p.update(network_overrides={})),
            "no MCP versions": changed(lambda p, mcp, model: mcp["mcp"].update(versions=[])),
        }
        for case, effective in bad.items():
            with self.subTest(case=case), self.assertRaises(ValueError):
                attached.check_effective(effective, settings)

    def test_the_real_shape_with_gateway_fields_is_accepted(self):
        settings = attached.config(self.env)
        policy = lane_policy()
        policy.update(filesystem_policy={}, landlock={}, process={})
        policy["network_middlewares"]["captain-shield"]["name"] = "captain-shield"
        attached.check_effective({"policy": policy}, settings)

    def test_a_token_in_the_output_withholds_the_answer(self):
        import base64
        for encoding in ["raw", "base64", "base64-shifted", "hex", "urlsafe"]:
            with self.subTest(encoding=encoding):
                os.environ["FAKE_LEAK"] = encoding
                self.addCleanup(os.environ.pop, "FAKE_LEAK", None)
                for name in ("answer.txt", "transcript.jsonl", "attached.json"):
                    (self.state / name).unlink(missing_ok=True)
                status, report = self.main()
                self.assertEqual((status, report["verdict"], report["cleanup"]), (1, "fail", "deleted"))
                self.assertIn("token", report["error"])
                self.assertFalse((self.state / "answer.txt").exists())
                self.assertFalse((self.state / "transcript.jsonl").exists())
        self.assertTrue(attached.token_in(TOKEN, b"ok " + base64.b64encode(b"x" + TOKEN.encode())))
        self.assertFalse(attached.token_in(TOKEN, b"Summary: three findings."))

    def test_the_report_says_the_agent_could_read_the_token(self):
        status, report = self.main()
        self.assertTrue(report["token_readable_by_agent"])

    def test_a_run_passes_only_when_it_called_an_allowed_mcp_tool(self):
        # OpenCode can drop the MCP server (a failed tools/list, or a connection
        # it gives up on) and still exit 0 with an answer made without the data.
        cases = {"captain-mcp_list_items": "pass", "bash,captain-mcp_get_item": "pass",
                 "": "fail", "bash,read": "fail",
                 "invalid:captain-mcp_list_items": "fail",  # asked for, never offered
                 "captain-mcp_save_item": "fail",  # an MCP tool the run does not allow
                 "list_items": "fail"}  # the bare name is not the MCP server's tool
        for tools, verdict in cases.items():
            with self.subTest(tools=tools):
                os.environ["FAKE_TOOLS"] = tools
                shutil.rmtree(self.state); self.state.mkdir()
                status, report = self.main()
                self.assertEqual((status, report["verdict"], report["cleanup"]),
                                 (0 if verdict == "pass" else 1, verdict, "deleted"))
                if verdict == "fail":
                    self.assertIn("no MCP tool was called", report["error"])
                else:
                    self.assertIsNone(report.get("error"))

    def test_a_worker_failure_names_its_cause(self):
        os.environ["FAKE_EXEC_EXIT"] = "1"
        os.environ["FAKE_ERROR"] = "Forbidden: middleware_denied"
        self.addCleanup(os.environ.pop, "FAKE_ERROR", None)
        status, report = self.main()
        self.assertEqual(report["error"], "OpenCode exited 1: Forbidden: middleware_denied")

    def test_sigterm_still_deletes_the_sandbox_and_writes_the_report(self):
        import signal
        import subprocess
        os.environ["FAKE_HANG"] = "1"
        self.addCleanup(os.environ.pop, "FAKE_HANG", None)
        env = dict(os.environ, **self.env, PYTHONDONTWRITEBYTECODE="1")
        runner = ("import sys, attached; sys.exit(attached.main(['--state', sys.argv[1], '--prompt-file', sys.argv[2]], "
                  "cli=sys.argv[3]))")
        child = subprocess.Popen([sys.executable, "-c", runner, str(self.state), str(self.prompt), str(self.cli)],
                                 cwd=Path(attached.__file__).parent, env=env, stdout=subprocess.DEVNULL)
        for _ in range(200):
            if (self.root / "hanging").exists():
                break
            time.sleep(0.05)
        child.send_signal(signal.SIGTERM)
        self.assertEqual(child.wait(timeout=60), 1)
        report = json.loads((self.state / "attached.json").read_text())
        self.assertEqual((report["verdict"], report["cleanup"]), ("fail", "deleted"))
        self.assertIn("SIGTERM", report["error"])
        self.assertFalse((self.root / "alive").exists())

    def test_failures_after_creation_still_delete_the_sandbox(self):
        for variable in ["FAKE_EXEC_EXIT", "FAKE_CREATE_EXIT"]:
            with self.subTest(failure=variable):
                (self.state / "transcript.jsonl").unlink(missing_ok=True)
                os.environ[variable] = "1"
                status, report = self.main()
                os.environ.pop(variable)
                self.assertEqual((status, report["verdict"], report["cleanup"]), (1, "fail", "deleted"))
                self.assertFalse((self.root / "alive").exists())

    def test_a_sandbox_counts_as_deleted_only_when_the_gateway_list_says_so(self):
        sleeps = []
        # Replace attached's own clock, not time.sleep: subprocess calls time.sleep
        # while it reaps a child, and those calls were counted 1 run in about 75.
        self.addCleanup(setattr, attached, "time", attached.time)
        # Its clock moves only when it sleeps, so the limit is reached by polling.
        attached.time = types.SimpleNamespace(sleep=sleeps.append, monotonic=lambda: sum(sleeps))
        # A list with more pages may not have reached this sandbox's name yet,
        # and output without a list of sandboxes says nothing about it.
        for case in [{"FAKE_LIST_FAILS": "1"}, {"FAKE_DELETE_IGNORED": "1"},
                     {"FAKE_LIST": "not json"}, {"FAKE_LIST": "[]"}, {"FAKE_LIST": '{"next_page_token": ""}'},
                     {"FAKE_LIST": '{"next_page_token": "", "sandboxes": null}'}, {"FAKE_LIST": '{"sandboxes": []}'},
                     {"FAKE_DELETE_IGNORED": "1", "FAKE_LIST_HIDES": "1", "FAKE_NEXT_PAGE": "more"}]:
            with self.subTest(case=case), unittest.mock.patch.dict(os.environ, case):
                sleeps.clear()
                (self.state / "transcript.jsonl").unlink(missing_ok=True)
                status, report = self.main()
                self.assertEqual((status, report["cleanup"]), (1, "delete not confirmed"))
                self.assertEqual(sum(sleeps), attached.DELETE_SECONDS)
        sleeps.clear()
        (self.state / "transcript.jsonl").unlink()
        status, report = self.main()
        self.assertEqual((status, report["cleanup"], sleeps), (0, "deleted", []))

    def test_a_failed_delete_is_tried_again(self):
        with unittest.mock.patch.dict(os.environ, {"FAKE_DELETE_FAILS_ONCE": "1"}):
            status, report = self.main()
        self.assertEqual((status, report["cleanup"]), (0, "deleted"))
        self.assertFalse((self.root / "alive").exists())
        self.assertEqual(sum(c["argv"][:2] == ["sandbox", "delete"] for c in self.calls()), 2)

    def test_a_hanging_gateway_still_leaves_a_report_in_time(self):
        with unittest.mock.patch.dict(os.environ, {"FAKE_GATEWAY_HANGS": "1"}), \
                unittest.mock.patch.object(attached, "DELETE_SECONDS", 2):
            start = time.monotonic()
            status, report = self.main()
        self.assertLess(time.monotonic() - start, 20)
        self.assertEqual((status, report["verdict"], report["cleanup"]), (1, "pass", "delete not confirmed"))
        self.assertIn("seconds", report)

    def test_deletion_as_a_whole_has_one_limit(self):
        now = [0.0]

        def hanging(*argv, timeout):
            now[0] += timeout
            raise subprocess.TimeoutExpired(argv, timeout)

        clock = types.SimpleNamespace(sleep=lambda s: now.__setitem__(0, now[0] + s), monotonic=lambda: now[0])
        with unittest.mock.patch.object(attached, "time", clock):
            self.assertEqual(attached.delete(hanging, "cc-mcp-1"), "delete not confirmed")
        self.assertLessEqual(now[0], attached.DELETE_SECONDS + 2)

    def test_lines_that_are_not_events_are_skipped(self):
        event = json.dumps({"type": "text", "part": {"text": "Found."}})
        lines = "\n".join(["[]", "1", "null", '"text"', '{"type": "text", "part": []}', event, "not json"])
        self.assertEqual(attached.answer(lines), "Found.")
        self.assertEqual(attached.last_error('[]\n{"type": "error", "error": "refused"}'), "refused")
        self.assertEqual(attached.last_error('{"type": "error", "error": {"name": "APIError", "data": "x"}}'), "APIError")
        self.assertEqual(attached.last_error('{"type": "error"}'), "unnamed error")

    def test_arguments_the_worker_refuses_create_no_sandbox_and_are_reported(self):
        (self.state / "transcript.jsonl").write_text("from an earlier run")
        status, report = self.main()
        self.assertEqual((status, report["verdict"]), (1, "fail"))
        self.assertIn("sandbox_worker.py refused", report["error"])
        self.assertEqual(self.calls(), [])

    def test_the_worker_stops_before_the_turn_does_and_the_report_says_why(self):
        # Captain stops the whole turn at --timeout. A worker given the same
        # limit, after the sandbox took its time, could never reach its own.
        os.environ["FAKE_EXEC_EXIT"] = "124"
        status, report = self.main()
        self.assertEqual((status, report["cleanup"], report["timed_out"]), (1, "deleted", True))
        self.assertIn("time limit", report["error"])
        self.assertTrue((self.state / "answer.txt").exists(), "what the worker had written is kept")
        exec_ = next(c["argv"] for c in self.calls() if c["argv"][:2] == ["sandbox", "exec"])
        limit = int(exec_[exec_.index("--timeout") + 1])
        self.assertLessEqual(limit + 30, 1800)  # sandbox_worker.py waits 30 seconds more for the exec
        self.assertGreater(limit, 1700)
        os.environ["FAKE_EXEC_EXIT"] = "0"
        (self.state / "transcript.jsonl").unlink()
        self.assertNotIn("timed_out", self.main()[1])

    def test_a_worker_out_of_time_before_it_starts_is_reported_as_timed_out(self):
        # sandbox_worker.py's own clock finds the turn over before its first step.
        ticks = iter([0.0])
        clock = types.SimpleNamespace(monotonic=lambda: next(ticks, 10.0 ** 9))
        with unittest.mock.patch.object(attached.sandbox_worker, "time", clock):
            status, report = self.main()
        self.assertEqual((status, report["verdict"], report["cleanup"], report["timed_out"]), (1, "fail", "deleted", True))
        self.assertIn("time limit", report["error"])
        self.assertNotIn(["sandbox", "exec"], [c["argv"][:2] for c in self.calls()])

    def test_the_worker_gets_what_the_sandbox_left_of_the_turn(self):
        given, clock = [], [0.0]
        real = attached.subprocess.run

        def slow(argv, **options):
            if list(argv[1:3]) == ["sandbox", "create"]:
                clock[0] += 300
            return real(argv, **options)

        def worker(args, token, cli):
            given.append(args.timeout)
            raise RuntimeError("enough")

        with unittest.mock.patch.object(attached.subprocess, "run", slow), \
                unittest.mock.patch.object(attached.sandbox_worker, "run", worker), \
                unittest.mock.patch.object(attached, "time", types.SimpleNamespace(
                    monotonic=lambda: clock[0], sleep=lambda s: clock.__setitem__(0, clock[0] + s))):
            self.main()
        self.assertEqual(given, [1800 - 300 - attached.WORKER_MARGIN])

    def test_no_worker_starts_when_the_turn_has_no_time_left(self):
        status = attached.main(["--state", str(self.state), "--prompt-file", str(self.prompt), "--timeout", "20"],
                               environ=self.env, cli=str(self.cli))
        report = json.loads((self.state / "attached.json").read_text())
        self.assertEqual((status, report["cleanup"], report["timed_out"]), (1, "deleted", True))
        self.assertFalse(any(c["argv"][:2] == ["sandbox", "exec"] for c in self.calls()))

    def test_the_report_names_the_revision_of_the_scripts_that_ran(self):
        def git(*args):
            return subprocess.run(["git", "-C", str(repo), "-c", "user.name=t", "-c", "user.email=t@example.org",
                                   "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", *args],
                                  check=True, capture_output=True, text=True).stdout.strip()
        repo = self.root / "repo"
        pilot = repo / "pilot"
        pilot.mkdir(parents=True)
        script = pilot / "attached.py"
        self.assertIsNone(attached.revision(script), "no checkout")
        git("init", "-q")
        git("commit", "-q", "--allow-empty", "-m", "someone else's repository")
        script.write_text("one")
        self.assertIsNone(attached.revision(script), "a copy inside an unrelated checkout is not that commit's code")
        git("add", ".")
        git("commit", "-q", "-m", "pilot")
        head = git("rev-parse", "HEAD")
        self.assertEqual(attached.revision(script), {"commit": head, "modified": False})
        (repo / "elsewhere").write_text("not the pilot's")
        git("add", "elsewhere")
        self.assertEqual(attached.revision(script), {"commit": head, "modified": False})
        script.write_text("two")
        self.assertEqual(attached.revision(script), {"commit": head, "modified": True})
        with unittest.mock.patch.dict(os.environ, {"PATH": str(self.root)}):
            self.assertIsNone(attached.revision(script), "no git")
        # A run records its own, and an unknown revision does not fail it.
        for known in (attached.revision(Path(attached.__file__)), None):
            with self.subTest(known=known), unittest.mock.patch.object(attached, "revision", lambda path: known):
                (self.state / "transcript.jsonl").unlink(missing_ok=True)
                status, report = self.main()
                self.assertEqual((status, report["pilot_revision"]), (0, known))

    def test_a_second_sigterm_does_not_cut_cleanup_short(self):
        import signal
        seen = []

        def deleting(*argv, **kwargs):
            # The second stop arrives while the sandbox is being deleted.
            if argv[:2] == ("sandbox", "delete"):
                os.kill(os.getpid(), signal.SIGTERM)
                seen.append("delete")
            return real(*argv, **kwargs)

        real = None
        original = attached.delete

        def wrapped(openshell, sandbox):
            nonlocal real
            real = openshell
            return original(deleting, sandbox)

        attached.delete = wrapped
        self.addCleanup(setattr, attached, "delete", original)
        os.environ["FAKE_EXEC_EXIT"] = "1"
        status, report = self.main()
        self.assertEqual(seen, ["delete"])
        self.assertEqual(report["cleanup"], "deleted")

    def shield_usage(self, rows, sandbox="sb-1"):
        audit = self.root / "audit.jsonl"
        audit.write_text("".join(json.dumps(row) + "\n" for row in rows))
        return attached.shield_usage(str(audit), sandbox)

    def test_shield_usage_counts_only_this_sandbox(self):
        rows = [{"sandbox_id": "sb-1"}, {"sandbox_id": "sb-1", "phase": "response", "usage": {"cost": 0.01}},
                {"sandbox_id": "sb-2"}, {"sandbox_id": "sb-2", "phase": "response", "usage": {"cost": 5}},
                {"sandbox_id": "sb-1", "phase": "request_limit"}]
        self.assertEqual(self.shield_usage(rows), {
            "requests": 1, "refused": 1, "responses": 1, "blocked": 0, "priced_responses": 1,
            "charged_usd": 0.01, "charged_by_source": {"provider": 0.01}, "committed_usd": None})

    def test_an_uncapped_shield_reports_the_providers_charge(self):
        # Without a cap Shield settles nothing: the bill is in usage.cost alone.
        usage = self.shield_usage([{"sandbox_id": "sb-1"},
                                   {"sandbox_id": "sb-1", "phase": "response", "usage": {"cost": 0.0123}}])
        self.assertEqual((usage["charged_usd"], usage["priced_responses"], usage["committed_usd"]), (0.0123, 1, None))

    def test_a_kept_reservation_is_committed_not_charged(self):
        # A capped Shield keeps the whole reservation of a reply it cannot price.
        rows = [{"sandbox_id": "sb-1", "reservation": "r1", "reserved_usd": 0.5},
                {"sandbox_id": "sb-1", "phase": "response", "reservation": "r1", "settled_usd": 0.5,
                 "usage": {"unpriced": "speed"}},
                {"sandbox_id": "sb-1", "reservation": "r2", "reserved_usd": 0.4},
                {"sandbox_id": "sb-1", "phase": "response", "reservation": "r2", "settled_usd": 0.02,
                 "usage": {"cost": 0.02, "cost_source": "list_price"}},
                # Forwarded, never answered: its reservation stays committed.
                {"sandbox_id": "sb-1", "reservation": "r3", "reserved_usd": 0.3}]
        usage = self.shield_usage(rows)
        self.assertEqual(usage["requests"], 3)
        self.assertEqual(usage["priced_responses"], 1)
        self.assertEqual(usage["charged_usd"], 0.02)
        self.assertEqual(usage["charged_by_source"], {"list_price": 0.02})
        self.assertEqual(usage["committed_usd"], 0.82)

    def test_a_blocked_delivery_is_not_a_priced_charge(self):
        # A blocked row keeps settled_usd without the usage that priced it.
        rows = [{"sandbox_id": "sb-1", "reservation": "r1", "reserved_usd": 0.5},
                {"sandbox_id": "sb-1", "phase": "response_blocked", "reservation": "r1", "settled_usd": 0.01}]
        usage = self.shield_usage(rows)
        self.assertEqual((usage["blocked"], usage["responses"], usage["priced_responses"], usage["charged_usd"],
                          usage["committed_usd"]), (1, 0, 0, 0, 0.01))

    def test_a_commitment_counts_only_this_sandboxs_reservations(self):
        # The gateway's Shield serves every sandbox from one audit.
        rows = [{"sandbox_id": "sb-1", "reservation": "r1", "reserved_usd": 0.5},
                {"sandbox_id": "sb-2", "reservation": "r2", "reserved_usd": 0.7},
                {"sandbox_id": "sb-1", "phase": "response", "reservation": "r1", "settled_usd": 0.02,
                 "usage": {"cost": 0.02}},
                {"sandbox_id": "sb-2", "reservation": "r3", "reserved_usd": 0.4},
                {"sandbox_id": "sb-2", "phase": "response", "reservation": "r3", "settled_usd": 0.4}]
        self.assertEqual(self.shield_usage(rows)["committed_usd"], 0.02)
        self.assertEqual(self.shield_usage(rows, "sb-2")["committed_usd"], 1.1)

    def test_charges_keep_their_source(self):
        rows = [{"sandbox_id": "sb-1"}, {"sandbox_id": "sb-1", "phase": "response", "usage": {"cost": 0.25}},
                {"sandbox_id": "sb-1"}, {"sandbox_id": "sb-1", "phase": "response",
                                         "usage": {"cost": 0.125, "cost_source": "list_price"}},
                # Not a price: neither counted nor allowed to break the report.
                {"sandbox_id": "sb-1"}, {"sandbox_id": "sb-1", "phase": "response", "usage": {"cost": True}},
                {"sandbox_id": "sb-1"}, {"sandbox_id": "sb-1", "phase": "response", "usage": {"cost": -1}}]
        usage = self.shield_usage(rows)
        self.assertEqual(usage["charged_by_source"], {"provider": 0.25, "list_price": 0.125})
        self.assertEqual((usage["requests"], usage["priced_responses"], usage["charged_usd"]), (4, 2, 0.375))

    def test_a_request_shield_refunded_after_a_429_is_priced_at_zero(self):
        # A capped Shield settles a request the provider turned away with HTTP
        # 429 at zero and says rate_limited. The reply has no usage.cost, but
        # its price is known: nothing.
        priced = [{"sandbox_id": "sb-1", "reservation": "r1", "reserved_usd": 0.5},
                  {"sandbox_id": "sb-1", "phase": "response", "reservation": "r1", "settled_usd": 0.01,
                   "usage": {"cost": 0.01}}]
        refunded = [{"sandbox_id": "sb-1", "reservation": "r2", "reserved_usd": 0.4},
                    {"sandbox_id": "sb-1", "phase": "response", "reservation": "r2", "settled_usd": 0.0,
                     "rate_limited": True, "upstream_error": {"type": "rate_limit"}}]
        usage = self.shield_usage(priced + refunded)
        self.assertEqual({key: usage[key] for key in ["requests", "responses", "priced_responses", "charged_usd",
                                                       "charged_by_source", "committed_usd"]},
                         {"requests": 2, "responses": 2, "priced_responses": 2, "charged_usd": 0.01,
                          "charged_by_source": {"provider": 0.01, "rate_limited": 0}, "committed_usd": 0.01})
        # Every request turned away: priced, at $0 in all. Captain reads that as unknown.
        usage = self.shield_usage(refunded)
        self.assertEqual((usage["requests"], usage["priced_responses"], usage["charged_usd"], usage["charged_by_source"]),
                         (1, 1, 0, {"rate_limited": 0}))

    def test_only_a_refund_shield_made_is_priced_at_zero(self):
        request = {"sandbox_id": "sb-1", "reservation": "r1", "reserved_usd": 0.5}
        refund = {"sandbox_id": "sb-1", "phase": "response", "reservation": "r1", "settled_usd": 0.0, "rate_limited": True}
        for change in [{"settled_usd": 0.5},  # a kept reservation is not a refund
                       {"rate_limited": False}, {"rate_limited": "true"}, {"rate_limited": 1},
                       {"settled_usd": False}, {"settled_usd": "0"}, {"settled_usd": None},
                       {"phase": "response_blocked"}]:
            with self.subTest(change=change):
                usage = self.shield_usage([request, dict(refund, **change)])
                self.assertEqual((usage["priced_responses"], usage["charged_by_source"]), (0, {}))
        unmarked = dict(refund)
        del unmarked["rate_limited"]
        usage = self.shield_usage([request, unmarked])
        self.assertEqual((usage["priced_responses"], usage["charged_by_source"]), (0, {}), "settled at zero is not enough")

    def test_an_audit_that_does_not_add_up_reports_no_commitment(self):
        rows = [{"sandbox_id": "sb-1", "phase": "response", "reservation": "r9", "settled_usd": 0.1}]
        self.assertIsNone(self.shield_usage(rows)["committed_usd"])

if __name__ == "__main__":
    unittest.main()
