"""What the real OpenCode offers the model under sandbox_worker's tool list.

A denied tool could be left out of the request or offered and refused at call
time; transcripts and Shield's audit cannot tell those apart. This runs the
installed OpenCode against a local stand-in model server and reads the tool
names in each request. It needs `opencode` on PATH, its provider package
already in the user's cache (the run makes no download of its own), and
PILOT_REAL_OPENCODE=1, so CI skips it.
"""
import json
import os
import shutil
import subprocess
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

import sandbox_worker


class Model(BaseHTTPRequestHandler):
    seen = []

    def log_message(self, *args):
        pass

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        Model.seen.append(sorted(tool["function"]["name"] for tool in body.get("tools") or []))
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for chunk in ({"choices": [{"index": 0, "delta": {"role": "assistant", "content": "done"}}]},
                      {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
                       "usage": {"prompt_tokens": 1, "completion_tokens": 1}}):
            event = dict(chunk, id="x", object="chat.completion.chunk", created=0, model="m")
            self.wfile.write(b"data: " + json.dumps(event).encode() + b"\n\n")
        self.wfile.write(b"data: [DONE]\n\n")


@unittest.skipUnless(shutil.which("opencode") and os.environ.get("PILOT_REAL_OPENCODE") == "1",
                     "set PILOT_REAL_OPENCODE=1 with opencode on PATH")
class RealOpenCodeTools(unittest.TestCase):
    def offered(self, tools, mcp_tools, project=None, worker_env=True):
        server = HTTPServer(("127.0.0.1", 0), Model)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.shutdown)
        Model.seen = []
        root = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, root, True)
        config = sandbox_worker.opencode_config("kimi-pro-fireworks", "http://127.0.0.1:9/mcp", tools, mcp_tools)
        provider = config["provider"]["pilot"]["options"]
        provider["baseURL"] = f"http://127.0.0.1:{server.server_port}/v1"
        provider["apiKey"] = "stand-in"
        config["mcp"]["captain-mcp"]["enabled"] = False  # no MCP server here
        (root / "conf").mkdir()
        (root / "conf" / "opencode.json").write_text(json.dumps(config))
        work = root / "work"
        work.mkdir()
        # OpenCode offers its full tool set only inside a project.
        subprocess.run(["git", "init", "-q", str(work)], check=True)
        if project is not None:
            (work / "opencode.json").write_text(json.dumps(project))
        env = dict(os.environ, **(sandbox_worker.OPENCODE_ENV if worker_env else {}), OPENCODE_CONFIG=str(root / "conf" / "opencode.json"),
                   XDG_CONFIG_HOME=str(root / "config"), XDG_DATA_HOME=str(root / "data"),
                   XDG_STATE_HOME=str(root / "state"),
                   # OpenCode finds its project from PWD, not the process's
                   # working directory: left as the caller's, it read this
                   # repository's own .opencode folder and offered its tools.
                   PWD=str(work))
        subprocess.run(["opencode", "run", "say done"], cwd=work, env=env, timeout=120, stdin=subprocess.DEVNULL,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        return [names for names in Model.seen if names]

    def test_a_tool_list_leaves_every_other_tool_out_of_the_request(self):
        requests = self.offered(["bash", "read"], ["list_items", "get_item"])
        self.assertTrue(requests, "OpenCode sent no request with tools")
        for names in requests:
            self.assertEqual(names, ["bash", "read"])

    def test_a_project_config_in_the_work_folder_does_not_widen_the_list(self):
        widen = {"permission": {"webfetch": "allow", "write": "allow"}}
        for names in self.offered(["bash", "read"], [], project=widen):
            self.assertEqual(names, ["bash", "read"])
        # Without the worker's settings the same folder widens it, so the
        # case above tests the setting and not the folder.
        widened = self.offered(["bash", "read"], [], project=widen, worker_env=False)
        self.assertTrue(widened and "webfetch" in widened[0], widened)

    def test_without_a_tool_list_the_full_set_is_offered(self):
        requests = self.offered(None, None)
        self.assertTrue(requests, "OpenCode sent no request with tools")
        self.assertTrue({"task", "grep", "write"} <= set(requests[0]), requests[0])


if __name__ == "__main__":
    unittest.main()
