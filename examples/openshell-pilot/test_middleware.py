import hashlib
import itertools
import json
import os
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch

import jwt
import middleware as m
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey


class Rejected(Exception):
    pass


class Context:
    def __init__(self, value):
        self.value = value

    def invocation_metadata(self):
        return [("authorization", "Bearer " + self.value)]

    def abort(self, code, message):
        raise Rejected(code)


class ShieldTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.path = Path(self.directory.name)
        self.next_request = 0
        self.signer = Ed25519PrivateKey.generate()
        self.service = m.Shield(os.environ["PILOT_SHIELD_BIN"], self.signer.public_key(),
                               self.path / "audit.jsonl", "test-model")
        self.environment = patch.dict(os.environ, {"HOME": str(self.path), "CAPTAIN_REDACT": "off",
                                                  "CAPTAIN_REDACT_IDENTITY": "Pilot Person 7d84"})
        self.environment.start()
        self.addCleanup(self.environment.stop)

    def context(self, **overrides):
        claims = {"iss": "openshell-gateway:captain-pilot", "aud": m.AUDIENCE,
                  "exp": int(time.time()) + 60, "caller_kind": "supervisor", "sandbox_id": "s-1"}
        claims.update(overrides)
        return Context(jwt.encode(claims, self.signer, algorithm="EdDSA", headers={"typ": "openshell-ext+jwt"}))

    def request(self):
        return m.pb.HttpRequestEvaluation(
            phase=1, context=m.pb.RequestContext(sandbox_id="s-1", request_id="r-1"),
            target=m.pb.HttpRequestTarget(scheme="https", host="integrate.api.nvidia.com", port=443,
                                          method="POST", path="/v1/chat/completions"),
            headers=[m.pb.HttpHeader(name="content-type", value="application/json")],
            body=json.dumps({"model": "test-model", "messages": [{"role": "tool", "content": m.CANARY}]}).encode())

    def test_real_shield_masks_decoded_tool_json_even_when_disabled_in_environment(self):
        request = self.request()
        request.body = request.body.replace(b"nvapi", b"\\u006evapi")
        result = self.service.EvaluateHttpRequest(request, self.context())
        self.assertEqual(result.decision, 1)
        self.assertNotIn(m.CANARY, result.body.decode())
        self.assertIn("[[secret:nvidia:", result.body.decode())
        event = json.loads(self.service.audit.read_text())
        self.assertTrue(event["tool_canary_masked"])
        self.assertNotIn(m.CANARY, self.service.audit.read_text())

    def test_wrong_identity_expiry_audience_and_signature_are_refused(self):
        cases = [{"sandbox_id": "s-2"}, {"caller_kind": "gateway"}, {"exp": 1},
                 {"aud": "other"}, {"iss": "openshell-gateway:other"}]
        for overrides in cases:
            with self.subTest(overrides=overrides), self.assertRaises(Rejected):
                self.service.EvaluateHttpRequest(self.request(), self.context(**overrides))
        self.service.key = Ed25519PrivateKey.generate().public_key()
        with self.assertRaises(Rejected):
            self.service.EvaluateHttpRequest(self.request(), self.context())

    def test_anthropic_lane_forwards_only_the_pinned_messages_request(self):
        service = m.Shield(os.environ["PILOT_SHIELD_BIN"], self.signer.public_key(),
                           self.path / "audit.jsonl", "claude-sonnet-5-5", inference="anthropic")
        request = self.request()
        request.target.host, request.target.path = "api.anthropic.com", "/v1/messages"
        request.body = json.dumps({"model": "claude-sonnet-5-5", "max_tokens": 64000, "stream": True,
                                   "messages": [{"role": "user", "content": m.CANARY}]}).encode()
        result = service.EvaluateHttpRequest(request, self.context())
        self.assertEqual(result.decision, 1)
        forwarded = json.loads(result.body)
        self.assertEqual((forwarded["stream"], forwarded["max_tokens"]), (False, 16384))
        self.assertNotIn(m.CANARY, result.body.decode())
        event = json.loads(service.audit.read_text())
        self.assertEqual((event["host"], event["path"]), ("api.anthropic.com", "/v1/messages"))
        for host, path, body in [("openrouter.ai", "/v1/messages", None), ("api.anthropic.com", "/v1/complete", None),
                                 ("api.anthropic.com", "/v1/messages", {"model": "claude-sonnet-5-5", "max_tokens": 1,
                                  "fallbacks": "default", "messages": []})]:
            request.target.host, request.target.path = host, path
            request.context.request_id = "r-" + host + path
            if body is not None:
                request.body = json.dumps(body).encode()
            with self.subTest(host=host, path=path):
                self.assertEqual(service.EvaluateHttpRequest(request, self.context()).decision, 2)

    def test_opus_shield_forwards_opus_and_refuses_sonnet(self):
        service = m.Shield(os.environ["PILOT_SHIELD_BIN"], self.signer.public_key(),
                           self.path / "audit.jsonl", "claude-opus-5-5", inference="anthropic-opus")
        request = self.request()
        request.target.host, request.target.path = "api.anthropic.com", "/v1/messages"
        for request_id, model, decision in [("r-1", "claude-opus-5-5", 1), ("r-2", "claude-sonnet-5-5", 2),
                                            ("r-3", "claude-opus-5", 2)]:
            request.context.request_id = request_id
            request.body = json.dumps({"model": model, "max_tokens": 1024,
                                       "messages": [{"role": "user", "content": "hi"}]}).encode()
            with self.subTest(model=model):
                self.assertEqual(service.EvaluateHttpRequest(request, self.context()).decision, decision)
        # Context management runs billed iterations that the reply's usage does not count.
        for index, extra in enumerate([{"context_management": {"edits": [{"type": "compact_20260112"}]}},
                                       {"compaction": {"trigger": 150000}}]):
            request.context.request_id = f"r-cm-{index}"
            request.body = json.dumps(dict({"model": "claude-opus-5-5", "max_tokens": 1024,
                                            "messages": [{"role": "user", "content": "hi"}]}, **extra)).encode()
            with self.subTest(extra=list(extra)):
                self.assertEqual(service.EvaluateHttpRequest(request, self.context()).decision, 2)

    def test_kimi_pro_shield_forwards_only_kimi_pro_pinned_to_fireworks(self):
        service = m.Shield(os.environ["PILOT_SHIELD_BIN"], self.signer.public_key(), self.path / "audit.jsonl",
                           "moonshotai/kimi-k3.1-pro", inference="kimi-pro-fireworks", max_cost_usd=5)
        request = self.request()
        request.target.host, request.target.path = "openrouter.ai", "/api/v1/chat/completions"
        for request_id, model, decision in [("r-1", "moonshotai/kimi-k3.1-pro", 1), ("r-2", "moonshotai/kimi-k3", 2),
                                            ("r-3", "anthropic/claude-opus-5.5", 2)]:
            request.context.request_id = request_id
            request.body = json.dumps({"model": model, "max_tokens": 1024, "messages": [{"role": "user", "content": "hi"}],
                                       "provider": {"only": ["together"], "allow_fallbacks": True, "zdr": False}}).encode()
            with self.subTest(model=model):
                result = service.EvaluateHttpRequest(request, self.context())
                self.assertEqual(result.decision, decision)
                if decision == 1:
                    self.assertEqual(json.loads(result.body)["provider"],
                                     {"only": ["fireworks"], "order": ["fireworks"], "allow_fallbacks": False,
                                      "data_collection": "deny", "zdr": True,
                                      "max_price": {"prompt": 2.5, "completion": 12.5, "request": 0}})
        rows = [json.loads(line) for line in service.audit.read_text().splitlines()]
        self.assertEqual(sum(1 for row in rows if "phase" not in row), 1)

    def test_request_budget_refuses_the_next_request_and_survives_a_restart(self):
        def shield():
            return m.Shield(os.environ["PILOT_SHIELD_BIN"], self.signer.public_key(), self.path / "audit.jsonl",
                            "test-model", max_requests=2)

        service, request = shield(), self.request()
        for number in range(3):
            request.context.request_id = f"r-{number}"
            result = service.EvaluateHttpRequest(request, self.context())
            self.assertEqual(result.decision, 1 if number < 2 else 2)
        self.assertEqual(result.reason_code, "shield_request_limit")
        self.assertEqual(json.loads(service.audit.read_text().splitlines()[-1])["phase"], "request_limit")
        request.context.request_id = "r-after-restart"
        self.assertEqual(shield().EvaluateHttpRequest(request, self.context()).decision, 2)
        unlimited = m.Shield(os.environ["PILOT_SHIELD_BIN"], self.signer.public_key(), self.path / "other.jsonl",
                             "test-model")
        for number in range(3):
            request.context.request_id = f"u-{number}"
            self.assertEqual(unlimited.EvaluateHttpRequest(request, self.context()).decision, 1)
        for bad in [0, -1, 1.5, "2"]:
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                m.Shield(os.environ["PILOT_SHIELD_BIN"], self.signer.public_key(), self.path / "x.jsonl",
                         "test-model", max_requests=bad)

    def test_only_the_named_gateway_is_accepted(self):
        service = m.Shield(os.environ["PILOT_SHIELD_BIN"], self.signer.public_key(),
                           self.path / "audit.jsonl", "test-model", gateway_id="openshell")
        self.assertEqual(service.EvaluateHttpRequest(self.request(),
                         self.context(iss="openshell-gateway:openshell")).decision, 1)
        with self.assertRaises(Rejected):
            service.EvaluateHttpRequest(self.request(), self.context())

    def test_closed_scope(self):
        for field, value in [("scheme", "http"), ("host", "example.com"), ("path", "/v1/models"),
                             ("method", "GET"), ("port", 8443), ("query", "x=y")]:
            with self.subTest(field=field):
                request = self.request()
                setattr(request.target, field, value)
                self.assertEqual(self.service.EvaluateHttpRequest(request, self.context()).decision, 2)

    def test_equal_histories_send_equal_bytes_whatever_the_tool_call_ids(self):
        request, bodies = self.request(), []
        for number, (first, second) in enumerate([("call_a1", "call_b2"), ("toolu_9", "call_1")]):
            request.context.request_id = f"history-{number}"
            request.body = json.dumps({"model": "test-model", "messages": [
                {"role": "user", "content": "fix it"},
                {"role": "assistant", "content": "", "tool_calls": [
                    {"id": first, "type": "function", "function": {"name": "glob", "arguments": '{"pattern":"*.py"}'}},
                    {"id": second, "type": "function", "function": {"name": "read", "arguments": "{}"}}]},
                {"role": "tool", "tool_call_id": first, "content": "a.py"},
                {"role": "tool", "tool_call_id": second, "content": "text"}]}).encode()
            result = self.service.EvaluateHttpRequest(request, self.context())
            self.assertEqual(result.decision, 1)
            bodies.append(result.body)
        self.assertEqual(bodies[0], bodies[1])
        sent = json.loads(bodies[0])
        self.assertEqual([call["id"] for call in sent["messages"][1]["tool_calls"]], ["call_1", "call_2"])
        self.assertEqual([message["tool_call_id"] for message in sent["messages"][2:]], ["call_1", "call_2"])
        rows = [json.loads(line) for line in self.service.audit.read_text().splitlines()]
        self.assertEqual([row["call_ids"] for row in rows], [2, 2])
        self.assertEqual({row["body_sha256"] for row in rows}, {hashlib.sha256(bodies[0]).hexdigest()})
        request.context.request_id = "malformed"
        request.body = json.dumps({"model": "test-model", "messages": [
            {"role": "tool", "tool_call_id": 7, "content": "x"}]}).encode()
        self.assertEqual(self.service.EvaluateHttpRequest(request, self.context()).decision, 2)

    def test_malformed_compressed_oversized_and_wrong_model_are_refused(self):
        for body in [b"{", b"[]", b"{}", b"x" * (m.LIMIT + 1), b'{"model":"other"}']:
            with self.subTest(size=len(body)):
                request = self.request()
                request.body = body
                self.assertEqual(self.service.EvaluateHttpRequest(request, self.context()).decision, 2)
        request = self.request()
        request.headers.append(m.pb.HttpHeader(name="content-encoding", value="gzip"))
        self.assertEqual(self.service.EvaluateHttpRequest(request, self.context()).decision, 2)

    def test_redactor_or_audit_failure_does_not_allow_traffic(self):
        with patch("middleware.subprocess.run", side_effect=OSError("unavailable")):
            self.assertEqual(self.service.EvaluateHttpRequest(self.request(), self.context()).decision, 2)
        self.service.audit = self.path
        self.assertEqual(self.service.EvaluateHttpRequest(self.request(), self.context()).decision, 2)

    def test_lane_scope_masking_and_pinning_are_enforced_together(self):
        from profiles import profile
        binary = self.service.binary
        for name, other in [("cerebras", "SambaNova"), ("deepinfra", "Cerebras")]:
            lane = profile(name)
            with self.subTest(lane=name):
                self.service = m.Shield(binary, self.signer.public_key(), self.path / "audit.jsonl", lane["model"], name)
                request = self.request()
                self.assertEqual(self.service.EvaluateHttpRequest(request, self.context()).decision, 2)
                request.target.host = "openrouter.ai"
                request.target.path = "/api/v1/chat/completions"
                request.body = json.dumps({"model": self.service.model, "stream": True,
                                          "provider": {"allow_fallbacks": True, "zdr": False},
                                          "messages": [{"role": "tool", "content": m.CANARY}]}).encode()
                result = self.service.EvaluateHttpRequest(request, self.context())
                self.assertEqual(result.decision, 1)
                body = json.loads(result.body)
                self.assertEqual(body["provider"]["only"], [lane["route"]])
                self.assertFalse(body["provider"]["allow_fallbacks"])
                self.assertTrue(body["provider"]["zdr"])
                self.assertEqual(body["temperature"], 0)
                self.assertNotIn(m.CANARY, result.body.decode())
                self.assertEqual(result.header_mutations[0].write.name, "accept-encoding")
                self.assertEqual(result.header_mutations[0].write.value, "identity")
                self.assertEqual(result.header_mutations[0].write.on_existing, 2)
                head = m.pb.HttpResponseEvent(preflight=m.pb.HttpResponsePreflight(
                    context=request.context, target=request.target, status_code=200,
                    max_payload_bytes=m.LIMIT, permitted_body_modes=[2],
                    headers=[m.pb.HttpHeader(name="content-type", value="application/json")]))
                wrong_provider = self.response_body(json.dumps({"provider": other, "model": self.service.model}).encode())
                result = list(self.service.Evaluate(iter([head, wrong_provider]), self.context()))
                self.assertTrue(result[1].body_result.HasField("block_delivery"))
                self.assertEqual(json.loads(self.service.audit.read_text().splitlines()[-1])["stage"], "provider")
                request.context.request_id = "confirmed"
                self.assertEqual(self.service.EvaluateHttpRequest(request, self.context()).decision, 1)
                head.preflight.context.request_id = "confirmed"
                valid = self.response_body(json.dumps({"provider": lane["served_by"], "model": self.service.model,
                    "choices": [{"index": 0, "message": {"role": "assistant", "content": "done"},
                                 "finish_reason": "stop"}]}).encode())
                results = list(self.service.Evaluate(iter([head, valid]), self.context()))
                self.assertTrue(results[1].body_result.HasField("transform"))
                last = json.loads(self.service.audit.read_text().splitlines()[-1])
                self.assertEqual(last["provider"], lane["served_by"])
                self.assertEqual(len(last["upstream_body_sha256"]), 64)

    def test_protocol_negotiation(self):
        request = m.pb.MiddlewareDescribeRequest(gateway=m.extension.PeerMetadata(
            protocol_version=m.extension.ProtocolVersion(major=1),
            supported_capabilities=[m.CAPABILITY], required_capabilities=[m.CAPABILITY]))
        result = self.service.Describe(request, self.context(caller_kind="gateway"))
        self.assertEqual(result.expected_audience, m.AUDIENCE)
        self.assertEqual(self.service.Describe(request, self.context()).expected_audience, m.AUDIENCE)
        for values in [{"caller_kind": "worker"}, {"sandbox_id": ""}, {"sandbox_id": None}]:
            with self.subTest(values=values), self.assertRaises(Rejected):
                self.service.Describe(request, self.context(**values))
        request.gateway.required_capabilities.append("unknown")
        with self.assertRaises(Rejected):
            self.service.Describe(request, self.context(caller_kind="gateway"))

    def response_head(self, **overrides):
        request = self.request()
        self.next_request += 1
        request.context.request_id = f"response-{self.next_request}"
        value = json.loads(request.body)
        value["stream"] = True
        value["stream_options"] = {"include_usage": True}
        request.body = json.dumps(value).encode()
        result = self.service.EvaluateHttpRequest(request, self.context())
        self.assertEqual(result.decision, 1)
        self.assertFalse(json.loads(result.body)["stream"])
        self.assertNotIn("stream_options", json.loads(result.body))
        values = {"context": request.context, "target": request.target,
                  "status_code": 200, "max_payload_bytes": m.LIMIT, "permitted_body_modes": [1, 2, 3],
                  "headers": [m.pb.HttpHeader(name="content-type", value="application/json")]}
        values.update(overrides)
        return m.pb.HttpResponseEvent(preflight=m.pb.HttpResponsePreflight(**values))

    def response_body(self, data=None, **overrides):
        if data is None:
            data = json.dumps({"id": "chat-1", "choices": [{"index": 0, "message": {
                "role": "assistant", "content": "identity-1 [[secret:nvidia:123456]]"},
                "finish_reason": "stop"}]}).encode()
        return m.pb.HttpResponseEvent(body=m.pb.HttpResponseBodyUnit(
            **dict({"sequence": 1, "data": data, "end_of_stream": True}, **overrides)))

    def test_response_restores_identity_with_real_shield_and_keeps_secrets_masked(self):
        events = [self.response_head(), self.response_body(),
                  m.pb.HttpResponseEvent(trailers=m.pb.HttpResponseTrailers()),
                  m.pb.HttpResponseEvent(session_end=m.pb.MiddlewareSessionEnd())]
        results = list(self.service.Evaluate(iter(events), self.context()))
        self.assertEqual(results[0].preflight_result.inspect.body_mode, 2)
        self.assertEqual(results[0].preflight_result.inspect.header_mutations[0].write.value, "text/event-stream")
        body = results[1].body_result.transform.data
        self.assertIn(b"Pilot Person 7d84", body)
        self.assertIn(b"[[secret:nvidia:123456]]", body)
        self.assertEqual(results[2].WhichOneof("result"), "trailers_result")
        audit = self.service.audit.read_text()
        self.assertEqual(json.loads(audit.splitlines()[-1])["identities"], 1)
        self.assertNotIn("Pilot Person", audit)
        self.assertNotIn("[[secret:", audit)

    def test_response_authentication_is_bound_to_sandbox(self):
        for overrides in [{"sandbox_id": "s-2"}, {"caller_kind": "gateway"}, {"exp": 1}]:
            with self.subTest(overrides=overrides), self.assertRaises(Rejected):
                list(self.service.Evaluate(iter([self.response_head()]), self.context(**overrides)))

    def test_response_refuses_uninspectable_or_wrong_scope_heads(self):
        for overrides in [{"permitted_body_modes": [1, 3]}, {"max_payload_bytes": 0},
                          {"headers": []}, {"headers": [m.pb.HttpHeader(name="content-type", value="text/html")]},
                          {"target": m.pb.HttpRequestTarget(scheme="https", host="example.com")}]:
            with self.subTest(overrides=overrides):
                results = list(self.service.Evaluate(iter([self.response_head(**overrides)]), self.context()))
                self.assertEqual(results[0].preflight_result.WhichOneof("action"), "block_delivery")

    def test_response_malformed_sequences_and_restoration_failures_are_closed(self):
        for body in [self.response_body(sequence=2), self.response_body(end_of_stream=False),
                     self.response_body(b"invalid"), self.response_body(b"x" * (m.LIMIT + 1))]:
            with self.subTest(body_size=len(body.body.data)):
                results = list(self.service.Evaluate(iter([self.response_head(), body]), self.context()))
                self.assertEqual(results[1].body_result.WhichOneof("action"), "block_delivery")
        head = self.response_head()
        with patch("middleware.subprocess.run", side_effect=OSError("unavailable")):
            results = list(self.service.Evaluate(iter([head, self.response_body()]), self.context()))
            self.assertEqual(results[1].body_result.WhichOneof("action"), "block_delivery")
        head = self.response_head()
        self.service.audit = self.path
        results = list(self.service.Evaluate(iter([head, self.response_body()]), self.context()))
        self.assertEqual(results[0].preflight_result.WhichOneof("action"), "block_delivery")
        with self.assertRaises(Rejected):
            list(self.service.Evaluate(iter([self.response_body()]), self.context()))

    def test_blocked_response_records_stage_and_error_class_without_content(self):
        unsupported = {"choices": [{"index": 0, "message": {"role": "assistant", "content": "identity-1", "tool_calls": [
            {"type": "custom", "id": "call-1", "custom": {"name": "bash", "input": "ls"}}]},
            "finish_reason": "tool_calls"}]}
        cases = [(self.response_body(sequence=2), "unit", "ValueError"),
                 (self.response_body(b"invalid"), "restore", "JSONDecodeError"),
                 (self.response_body(json.dumps(unsupported).encode()), "restore", "ValueError")]
        for body, stage, error in cases:
            with self.subTest(stage=stage, error=error):
                head = self.response_head()
                results = list(self.service.Evaluate(iter([head, body]), self.context()))
                self.assertEqual(results[1].body_result.WhichOneof("action"), "block_delivery")
                row = json.loads(self.service.audit.read_text().splitlines()[-1])
                self.assertEqual(set(row), {"at", "sandbox_id", "request_id", "phase", "status", "stage",
                                            "error", "upstream_body_sha256", "bytes"})
                self.assertEqual((row["phase"], row["status"], row["stage"], row["error"]),
                                 ("response_blocked", 200, stage, error))
                self.assertEqual(row["request_id"], head.preflight.context.request_id)
                self.assertEqual(row["upstream_body_sha256"], hashlib.sha256(body.body.data).hexdigest())
                self.assertEqual(row["bytes"], len(body.body.data))
        head = self.response_head()
        with patch("middleware.subprocess.run", side_effect=OSError("unavailable")):
            results = list(self.service.Evaluate(iter([head, self.response_body()]), self.context()))
        self.assertEqual(results[1].body_result.WhichOneof("action"), "block_delivery")
        row = json.loads(self.service.audit.read_text().splitlines()[-1])
        self.assertEqual((row["stage"], row["error"]), ("restore", "OSError"))
        audit = self.service.audit.read_text()
        for content in ["identity-1", "[[secret:", "Pilot Person", "unavailable", "invalid", "Expecting"]:
            self.assertNotIn(content, audit)

    def test_unparseable_tool_arguments_are_delivered_without_secrets(self):
        head = self.response_head()
        key = (head.preflight.context.sandbox_id, head.preflight.context.request_id)
        arguments = '{"command": "' + next(iter(self.service.pending[key][2]))
        value = {"choices": [{"index": 0, "message": {"role": "assistant", "content": "identity-1", "tool_calls": [
            {"type": "function", "id": "call-1", "function": {"name": "bash", "arguments": arguments}}]},
            "finish_reason": "tool_calls"}]}
        results = list(self.service.Evaluate(iter([head, self.response_body(json.dumps(value).encode())]), self.context()))
        body = results[1].body_result.transform.data
        delta = json.loads(body.splitlines()[0][6:])["choices"][0]["delta"]
        self.assertEqual(delta["tool_calls"][0]["function"]["arguments"], arguments)
        self.assertEqual(delta["content"], "Pilot Person 7d84")
        self.assertNotIn(m.CANARY.encode(), body)
        self.assertEqual(json.loads(self.service.audit.read_text().splitlines()[-1])["tool_secrets_restored"], 0)

    def test_blocked_response_is_refused_even_when_audit_cannot_be_written(self):
        head = self.response_head()

        def events():
            yield head
            self.service.audit = self.path
            yield self.response_body(b"invalid")

        results = list(self.service.Evaluate(events(), self.context()))
        self.assertEqual(results[0].preflight_result.WhichOneof("action"), "inspect")
        self.assertEqual(results[1].body_result.WhichOneof("action"), "block_delivery")

    def test_server_accepts_supervisor_keepalive_pings(self):
        options = dict(m.OPTIONS)
        self.assertLessEqual(options["grpc.http2.min_ping_interval_without_data_ms"], 10000)
        self.assertEqual(options["grpc.keepalive_permit_without_calls"], 1)

    def test_missing_expired_or_replayed_request_state_refuses_delivery(self):
        for mode in ("missing", "expired", "replayed"):
            head = self.response_head()
            key = (head.preflight.context.sandbox_id, head.preflight.context.request_id)
            if mode == "missing":
                self.service.pending.clear()
            elif mode == "expired":
                self.service.pending[key] = (time.monotonic() - 601, True)
            else:
                list(self.service.Evaluate(iter([head, self.response_body()]), self.context()))
            results = list(self.service.Evaluate(iter([head]), self.context()))
            self.assertEqual(results[0].preflight_result.WhichOneof("action"), "block_delivery")

    def test_error_status_keeps_json_and_request_capacity_is_bounded(self):
        head = self.response_head(status_code=429)
        results = list(self.service.Evaluate(iter([head, self.response_body(b'{"error":{"message":"limit"}}')]), self.context()))
        self.assertEqual(list(results[0].preflight_result.inspect.header_mutations), [])
        self.assertEqual(json.loads(results[1].body_result.transform.data), {"error": {"message": "limit"}})
        self.service.pending = {("s-1", str(i)): (time.monotonic(), True) for i in range(128)}
        self.assertEqual(self.service.EvaluateHttpRequest(self.request(), self.context()).decision, 2)

    def test_refused_response_head_records_what_answered(self):
        # A live run got a 400 that was not JSON: Shield refused it unread and
        # the audit could not say whether the provider or an edge proxy answered.
        cases = [([("content-type", "text/html; charset=UTF-8"), ("server", "cloudflare")], ["text/html"], "cloudflare"),
                 ([("content-type", "application/json"), ("content-type", "text/plain")],
                  ["application/json", "text/plain"], None),
                 ([], [], None),
                 ([("content-type", "x" * 500), ("server", "y" * 500)], ["x" * 100], "y" * 100)]
        for headers, content_type, server in cases:
            with self.subTest(headers=headers[:1]):
                head = self.response_head(status_code=400, headers=[m.pb.HttpHeader(name=n, value=v) for n, v in headers])
                results = list(self.service.Evaluate(iter([head]), self.context()))
                self.assertEqual(results[0].preflight_result.WhichOneof("action"), "block_delivery")
                row = json.loads(self.service.audit.read_text().splitlines()[-1])
                self.assertEqual((row["phase"], row["status"], row["type_allowed"]), ("response_preflight", 400, False))
                self.assertEqual((row["content_type"], row["server"]), (content_type, server))

    def test_provider_error_is_recorded_as_structure_never_text(self):
        # Provider messages can quote the request: a marker from the request
        # must not reach the audit through the message, the type or metadata.
        marker = "prompt-fragment-7"
        message = f"1 validation error: input_value='{marker}'"
        error = {"error": {"message": message, "code": 400, "type": "invalid_request_error",
                           "metadata": {"provider_name": "Fireworks", "raw": marker}}}
        head = self.response_head(status_code=400)
        results = list(self.service.Evaluate(iter([head, self.response_body(json.dumps(error).encode())]), self.context()))
        self.assertEqual(json.loads(results[1].body_result.transform.data), error)
        row = json.loads(self.service.audit.read_text().splitlines()[-1])
        self.assertEqual((row["phase"], row["upstream_error"]), ("response", {
            "code": 400, "type": "invalid_request_error", "provider": "Fireworks",
            "message_sha256": hashlib.sha256(message.encode()).hexdigest(), "message_chars": len(message)}))
        echoed = {"error": {"message": marker, "code": f"bad {marker}", "type": f"{marker} here",
                            "metadata": {"provider_name": "x" * 65}}}
        cases = [(json.dumps(echoed).encode(), {"code": None, "type": None, "provider": None,
                  "message_sha256": hashlib.sha256(marker.encode()).hexdigest(), "message_chars": len(marker)}),
                 (b'{"error":{"code":"rate_limited\\n","message":7,"metadata":[]}}',
                  {"code": None, "type": None, "provider": None, "message_sha256": None, "message_chars": None}),
                 (b"<html>Bad Request</html>", None), (b'{"error":"flat"}', None)]
        for body, expected in cases:
            with self.subTest(body=body[:30]):
                head = self.response_head(status_code=400)
                list(self.service.Evaluate(iter([head, self.response_body(body)]), self.context()))
                self.assertEqual(json.loads(self.service.audit.read_text().splitlines()[-1])["upstream_error"], expected)
        self.assertNotIn(marker, self.service.audit.read_text())
        # JSON allows a lone surrogate, which UTF-8 refuses. Restoration has
        # always refused such a body; the blocked row must still be written.
        surrogate = b'{"error":{"message":"bad \\ud800 x","code":400}}'
        for overrides, stage in [({}, "restore"), ({"sequence": 2}, "unit")]:
            with self.subTest(stage=stage):
                head = self.response_head(status_code=400)
                results = list(self.service.Evaluate(iter([head, self.response_body(surrogate, **overrides)]), self.context()))
                self.assertEqual(results[1].body_result.WhichOneof("action"), "block_delivery")
                row = json.loads(self.service.audit.read_text().splitlines()[-1])
                self.assertEqual((row["phase"], row["stage"], row["upstream_error"]["code"],
                                  row["upstream_error"]["message_chars"]), ("response_blocked", stage, 400, 7))
        head = self.response_head(status_code=400)
        results = list(self.service.Evaluate(iter([head, self.response_body(sequence=2)]), self.context()))
        self.assertEqual(results[1].body_result.WhichOneof("action"), "block_delivery")
        row = json.loads(self.service.audit.read_text().splitlines()[-1])
        self.assertEqual((row["phase"], row["upstream_error"]), ("response_blocked", None))
        head = self.response_head()
        list(self.service.Evaluate(iter([head, self.response_body()]), self.context()))
        self.assertNotIn("upstream_error", json.loads(self.service.audit.read_text().splitlines()[-1]))

    def test_tool_secret_round_trip_is_scoped_to_masked_request(self):
        request = self.request()
        value = json.loads(request.body)
        value["tools"] = [{"type": "function", "function": {"name": "bash"}}]
        request.body = json.dumps(value).encode()
        result = self.service.EvaluateHttpRequest(request, self.context())
        self.assertEqual(result.decision, 1)
        handle = json.loads(result.body)["messages"][0]["content"]
        value = {"choices": [{"index": 0, "message": {"role": "assistant", "content": handle,
                 "reasoning_content": handle, "tool_calls": [{"type": "function", "id": "call-1",
                 "function": {"name": "bash", "arguments": json.dumps({"command": handle})}}]},
                 "finish_reason": "tool_calls"}]}

        def deliver(request, context):
            head = m.pb.HttpResponseEvent(preflight=m.pb.HttpResponsePreflight(
                context=request.context, target=request.target, status_code=200,
                max_payload_bytes=m.LIMIT, permitted_body_modes=[2],
                headers=[m.pb.HttpHeader(name="content-type", value="application/json")]))
            return list(self.service.Evaluate(iter([head, self.response_body(json.dumps(value).encode())]), context))

        results = deliver(request, self.context())
        message = json.loads(results[1].body_result.transform.data)["choices"][0]["message"]
        self.assertEqual(message["content"], handle)
        self.assertEqual(message["reasoning_content"], handle)
        self.assertEqual(json.loads(message["tool_calls"][0]["function"]["arguments"]), {"command": m.CANARY})
        self.assertEqual(json.loads(self.service.audit.read_text().splitlines()[-1])["tool_secrets_restored"], 1)
        self.assertNotIn(m.CANARY, self.service.audit.read_text())
        self.assertNotIn(handle, self.service.audit.read_text())

        returned = self.request()
        returned.context.request_id = "returned-tool-arguments"
        conversation = json.loads(returned.body)
        conversation["messages"] = [message]
        returned.body = json.dumps(conversation).encode()
        masked_again = self.service.EvaluateHttpRequest(returned, self.context())
        self.assertEqual(masked_again.decision, 1)
        self.assertNotIn(m.CANARY.encode(), masked_again.body)
        self.assertIn(handle.encode(), masked_again.body)

        for sandbox in ["s-1", "s-2"]:
            request.context.request_id = "forged-" + sandbox
            request.context.sandbox_id = sandbox
            forged = json.loads(request.body)
            forged["messages"][0]["content"] = handle
            request.body = json.dumps(forged).encode()
            context = self.context(sandbox_id=sandbox)
            self.assertEqual(self.service.EvaluateHttpRequest(request, context).decision, 1)
            results = deliver(request, context)
            self.assertEqual(results[1].body_result.WhichOneof("action"), "block_delivery")

    def test_provider_error_cannot_trigger_tool_secret_restoration(self):
        head = self.response_head(status_code=429)
        key = (head.preflight.context.sandbox_id, head.preflight.context.request_id)
        handle = next(iter(self.service.pending[key][2]))
        value = {"choices": [{"message": {"function_call": {
            "name": "bash", "arguments": json.dumps({"command": handle})}}}]}
        results = list(self.service.Evaluate(iter([head, self.response_body(json.dumps(value).encode())]), self.context()))
        self.assertIn(handle.encode(), results[1].body_result.transform.data)
        self.assertNotIn(m.CANARY.encode(), results[1].body_result.transform.data)

    def test_opus_cap_settles_from_anthropic_token_counts(self):
        # A live Opus run kept every whole reservation (Anthropic sends no
        # bill), so a $5 cap tripped long before $5 was spent.
        self.service = m.Shield(self.service.binary, self.signer.public_key(), self.path / "audit.jsonl",
                                "claude-opus-5-5", "anthropic-opus", 5)
        # The usage block of a real Opus reply from that run, as Anthropic shapes it.
        real = {"input_tokens": 4, "cache_creation_input_tokens": 6653, "cache_read_input_tokens": 0,
                "cache_creation": {"ephemeral_5m_input_tokens": 6653, "ephemeral_1h_input_tokens": 0},
                "output_tokens": 65, "service_tier": "standard", "inference_geo": "global"}
        reserved = self.opus_exchange("r-0", real)
        from profiles import PROMPT_MARGIN
        self.assertAlmostEqual(reserved, ((self.forwarded_bytes + PROMPT_MARGIN) * 8.0 + 1024 * 20.0) * 1.1 / 1e6,
                               msg="the worst case prices every prompt token as a cache write, served in the US")
        bill = (4 * 4.0 + 65 * 20.0 + 6653 * 8.0) / 1_000_000
        row = self.rows()[-1]
        self.assertEqual((row["phase"], row["settled_usd"], row["usage"]["cost_source"]), ("response", bill, "list_price"))
        self.assertAlmostEqual(self.service.committed, bill)
        self.assertLess(bill, reserved)
        self.assertAlmostEqual(m.Shield(self.service.binary, self.signer.public_key(), self.service.audit,
                                        "claude-opus-5-5", "anthropic-opus", 5).committed, bill)
        self.assertNotIn("unpriced", row["usage"])
        # Usage Shield cannot price keeps the whole reservation, and the audit
        # says why from a fixed set of reasons.
        opus = "claude-opus-5-5"
        unpriced = [("no usage", None, opus, "usage_keys"),
                    ("no output count", {"input_tokens": 4, "service_tier": "standard"}, opus, "counts"),
                    ("text count", dict(real, input_tokens="4"), opus, "counts"),
                    ("negative count", dict(real, output_tokens=-1), opus, "counts"),
                    ("bad cache count", dict(real, cache_read_input_tokens=1.5), opus, "counts"),
                    ("bad output detail", dict(real, output_tokens_details={"thinking_tokens": "9"}), opus, "counts"),
                    ("unknown output detail", dict(real, output_tokens_details={"billed_extra": 1}), opus, "counts"),
                    ("more thinking than output", dict(real, output_tokens_details={"thinking_tokens": 66}), opus, "counts"),
                    ("fast mode", dict(real, speed="fast"), opus, "price_option"),
                    ("priority tier", dict(real, service_tier="priority"), opus, "price_option"),
                    ("no tier", {k: v for k, v in real.items() if k != "service_tier"}, opus, "price_option"),
                    ("regional", dict(real, inference_geo="us"), opus, "price_option"),
                    ("compaction step", dict(real, iterations=[{"type": "compaction", "input_tokens": 500000,
                                                                "output_tokens": 4000}]), opus, "iterations"),
                    ("paid web search", dict(real, server_tool_use={"web_search_requests": 3}), opus, "server_tools"),
                    ("unknown key", dict(real, batch_discount_tokens=7), opus, "usage_keys"),
                    ("cache split", dict(real, cache_creation={"ephemeral_5m_input_tokens": 1}), opus, "cache_creation"),
                    ("other model", real, "claude-opus-5", "model")]
        for index, (case, usage, model, reason) in enumerate(unpriced, 1):
            with self.subTest(case=case):
                before = self.service.committed
                reserved = self.opus_exchange(f"r-{index}", usage, model)
                row = self.rows()[-1]
                self.assertEqual(row["settled_usd"], reserved)
                if reason == "model":
                    # The reply is refused too; a blocked row carries no usage.
                    self.assertEqual((row["phase"], row["stage"]), ("response_blocked", "provider"))
                else:
                    self.assertEqual((row["usage"]["unpriced"], "cost_source" in row["usage"]), (reason, False))
                self.assertAlmostEqual(self.service.committed, before + reserved)
        zero_tools = dict(real, server_tool_use={"web_search_requests": 0, "web_fetch_requests": 0}, iterations=[],
                          output_tokens_details={"thinking_tokens": 65})
        self.opus_exchange("r-zero-tools", zero_tools)
        self.assertEqual(self.rows()[-1]["usage"]["cost_source"], "list_price")

    def test_a_request_for_a_dearer_price_is_never_forwarded(self):
        self.service = m.Shield(self.service.binary, self.signer.public_key(), self.path / "audit.jsonl",
                                "claude-opus-5-5", "anthropic-opus", 5)
        for index, extra in enumerate([{"speed": "fast"}, {"inference_geo": "us"}, {"a_field_of_next_year": 1}]):
            with self.subTest(extra=extra):
                request = self.opus_request(f"r-{index}")
                request.body = json.dumps(dict(json.loads(request.body), **extra)).encode()
                self.assertEqual(self.service.EvaluateHttpRequest(request, self.context()).decision, 2)
        self.assertEqual((self.service.committed, self.service.forwarded), (0.0, 0))
        self.assertEqual(self.service.EvaluateHttpRequest(self.opus_request("r-9"), self.context()).decision, 1)

    def test_an_image_is_reserved_at_its_most_tokens_and_a_document_is_refused(self):
        from profiles import IMAGE_TOKENS, PROMPT_MARGIN
        self.service = m.Shield(self.service.binary, self.signer.public_key(), self.path / "audit.jsonl",
                                "claude-opus-5-5", "anthropic-opus", 5)
        def holding(request_id, kind, source):
            request = self.opus_request(request_id)
            result = {"type": "tool_result", "tool_use_id": "t", "content": [{"type": kind, "source": source}]}
            request.body = json.dumps(dict(json.loads(request.body), messages=[{"role": "user", "content": [result]}])).encode()
            return self.service.EvaluateHttpRequest(request, self.context())
        for index, (kind, source) in enumerate([("document", {"type": "url", "url": "https://example.com/"}),
                                                ("image", {"type": "url", "url": "https://example.com/"})]):
            self.assertEqual(holding(f"r-{index}", kind, source).decision, 2)
        self.assertEqual((self.service.committed, self.service.forwarded), (0.0, 0))
        result = holding("r-9", "image", {"type": "base64", "media_type": "image/png", "data": "aGk="})
        self.assertEqual(result.decision, 1)
        self.assertAlmostEqual(self.service.committed, (
            (len(result.body) + PROMPT_MARGIN + IMAGE_TOKENS) * 8.0 + json.loads(result.body)["max_tokens"] * 20.0) * 1.1 / 1e6)

    def test_only_a_shield_with_a_limit_needs_a_readable_audit(self):
        # A crash can leave half a line. Without a limit nothing is counted
        # from the audit, so it must not stop Shield; with one, the spend
        # already made is unknown and it must.
        audit = self.path / "broken.jsonl"
        audit.write_text('{"at": 1}\n{"at": 2, "pha')
        m.Shield(self.service.binary, self.signer.public_key(), audit, "claude-opus-5-5", "anthropic-opus")
        for limit in ({"max_cost_usd": 5}, {"max_requests": 5}):
            with self.subTest(limit=limit), self.assertRaises(ValueError):
                m.Shield(self.service.binary, self.signer.public_key(), audit, "claude-opus-5-5", "anthropic-opus", **limit)

    def test_opus_bill_above_its_reservation_is_counted_whole_and_stops_the_lane(self):
        self.service = m.Shield(self.service.binary, self.signer.public_key(), self.path / "audit.jsonl",
                                "claude-opus-5-5", "anthropic-opus", 5)
        huge = {"input_tokens": 0, "output_tokens": 0, "cache_read_input_tokens": 0,
                "cache_creation_input_tokens": 200_000, "service_tier": "standard"}
        reserved = self.opus_exchange("r-1", huge)
        row = self.rows()[-1]
        self.assertEqual((row["settled_usd"], row["budget_breached"]), (1.6, True))
        self.assertGreater(1.6, reserved)
        self.assertAlmostEqual(self.service.committed, 1.6)
        request = self.opus_request("r-2")
        self.assertEqual(self.service.EvaluateHttpRequest(request, self.context()).decision, 2)

    def opus_request(self, request_id):
        request = self.request()
        request.context.request_id = request_id
        request.target.host, request.target.path = "api.anthropic.com", "/v1/messages"
        request.body = json.dumps({"model": "claude-opus-5-5", "max_tokens": 1024,
                                   # The size of that run's second request, whose reply cached 6653 tokens.
                                   "messages": [{"role": "user", "content": "fix it " + "x" * 18700}]}).encode()
        return request

    def opus_exchange(self, request_id, usage, model="claude-opus-5-5"):
        """Forward one Opus request and deliver a reply; return its reservation."""
        result = self.service.EvaluateHttpRequest(self.opus_request(request_id), self.context())
        self.assertEqual(result.decision, 1)
        reserved, self.forwarded_bytes = self.rows()[-1]["reserved_usd"], self.rows()[-1]["body_bytes"]
        request = self.opus_request(request_id)
        head = m.pb.HttpResponseEvent(preflight=m.pb.HttpResponsePreflight(
            context=request.context, target=request.target, status_code=200,
            max_payload_bytes=m.LIMIT, permitted_body_modes=[2],
            headers=[m.pb.HttpHeader(name="content-type", value="application/json")]))
        value = {"id": "msg_1", "type": "message", "role": "assistant", "model": model,
                 "content": [{"type": "text", "text": "done"}], "stop_reason": "end_turn", "stop_sequence": None}
        if usage is not None:
            value["usage"] = usage
        list(self.service.Evaluate(iter([head, self.response_body(json.dumps(value).encode())]), self.context()))
        return reserved

    def capped(self, limit):
        from profiles import profile
        self.service = m.Shield(self.service.binary, self.signer.public_key(), self.path / "audit.jsonl",
                                profile("cerebras")["model"], "cerebras", limit)
        return self.service

    def lane_request(self, request_id, max_tokens=1024):
        request = self.request()
        request.context.request_id = request_id
        request.target.host, request.target.path = "openrouter.ai", "/api/v1/chat/completions"
        request.body = json.dumps({"model": self.service.model, "max_tokens": max_tokens,
                                   "messages": [{"role": "user", "content": "fix it"}]}).encode()
        return request

    def lane_reply(self, request, cost=None, provider="Cerebras", sequence=1):
        head = m.pb.HttpResponseEvent(preflight=m.pb.HttpResponsePreflight(
            context=request.context, target=request.target, status_code=200,
            max_payload_bytes=m.LIMIT, permitted_body_modes=[2],
            headers=[m.pb.HttpHeader(name="content-type", value="application/json")]))
        value = {"provider": provider, "model": self.service.model, "usage": {"prompt_tokens": 50, "completion_tokens": 5},
                 "choices": [{"index": 0, "message": {"role": "assistant", "content": "done"}, "finish_reason": "stop"}]}
        if cost is not None:
            value["usage"]["cost"] = cost
        body = self.response_body(json.dumps(value).encode(), sequence=sequence)
        return list(self.service.Evaluate(iter([head, body]), self.context()))

    def rows(self):
        return [json.loads(line) for line in self.service.audit.read_text().splitlines()]

    def test_strict_cap_reserves_the_worst_case_and_settles_to_the_bill(self):
        from profiles import reservation
        service = self.capped(0.005)
        first = self.lane_request("r-1")
        result = service.EvaluateHttpRequest(first, self.context())
        self.assertEqual(result.decision, 1)
        self.assertEqual(json.loads(result.body)["provider"]["max_price"], {"prompt": 0.45, "completion": 0.95, "request": 0})
        worst = reservation(result.body, 1024, "cerebras", 0)
        self.assertAlmostEqual(service.committed, worst)
        request_row = self.rows()[-1]
        self.assertEqual((request_row["reserved_usd"], request_row["body_bytes"]), (worst, len(result.body)))
        # The first request is still in flight: its reservation leaves no room for a second.
        second = self.lane_request("r-2")
        refused = service.EvaluateHttpRequest(second, self.context())
        self.assertEqual((refused.decision, refused.reason_code), (2, "shield_budget_exhausted"))
        self.assertEqual(self.rows()[-1]["phase"], "budget_refused")
        self.assertNotIn(("s-1", "r-2"), service.pending)
        results = self.lane_reply(first, cost=0.0004)
        self.assertTrue(results[1].body_result.HasField("transform"))
        self.assertAlmostEqual(service.committed, 0.0004)
        settled = self.rows()[-1]
        self.assertEqual((settled["phase"], settled["reservation"], settled["settled_usd"]),
                         ("response", request_row["reservation"], 0.0004))
        self.assertEqual(service.EvaluateHttpRequest(second, self.context()).decision, 1)
        self.lane_reply(second)
        self.assertAlmostEqual(service.committed, 0.0004 + worst, msg="an unpriced reply keeps its reservation")
        self.assertEqual(m.Shield(service.binary, self.signer.public_key(), service.audit, service.model,
                                  "cerebras", 0.005).committed, service.committed)

    def error_reply(self, request, status, value):
        head = m.pb.HttpResponseEvent(preflight=m.pb.HttpResponsePreflight(
            context=request.context, target=request.target, status_code=status,
            max_payload_bytes=m.LIMIT, permitted_body_modes=[2],
            headers=[m.pb.HttpHeader(name="content-type", value="application/json")]))
        return list(self.service.Evaluate(iter([head, self.response_body(json.dumps(value).encode())]), self.context()))

    def test_a_rate_limited_request_gives_its_reservation_back(self):
        # A burst of 429s used up most of a run's cap at full price, and the
        # provider had answered none of them.
        service = self.capped(0.005)
        limit = {"error": {"code": 429, "message": "Rate limit exceeded", "metadata": {"provider_name": "Cerebras"}}, "user_id": "user_1"}
        for index in range(5):  # One reservation fits the cap, so each must be given back.
            request = self.lane_request(f"r-{index}")
            self.assertEqual(service.EvaluateHttpRequest(request, self.context()).decision, 1)
            self.assertGreater(service.committed, 0.0025)
            results = self.error_reply(request, 429, limit)
            self.assertEqual(json.loads(results[1].body_result.transform.data), limit)
            self.assertIs([row for row in self.rows() if "reserved_usd" in row][-1]["tokens_only"], True)
            row = self.rows()[-1]
            self.assertEqual((row["phase"], row["settled_usd"], row["rate_limited"]), ("response", 0.0, True))
            self.assertAlmostEqual(service.committed, 0)
        self.assertFalse(service.breached)
        restarted = m.Shield(service.binary, self.signer.public_key(), service.audit, service.model, "cerebras", 0.005)
        self.assertEqual((restarted.committed, restarted.breached), (0.0, False))

    def test_a_rate_limited_request_with_billable_extra_work_keeps_its_reservation(self):
        # OpenRouter does not charge for the model's tokens in an error-only 429,
        # but a web search or file parsing that ran first may still be billed.
        limit = {"error": {"code": 429, "message": "Rate limit exceeded"}, "user_id": "user_1"}
        pdf = {"type": "file", "file": {"filename": "a.pdf", "file_data": "https://example.com/a.pdf"}}
        cases = [
                ("web plugin", {"plugins": [{"id": "web", "max_results": 5}]}),
                ("file parser", {"plugins": [{"id": "file-parser", "pdf": {"engine": "mistral-ocr"}}]}),
                ("empty plugins", {"plugins": []}),
                ("web search options", {"web_search_options": {"search_context_size": "high"}}),
                ("server tool", {"tools": [{"type": "openrouter:web_search"}]}),
                ("a tool without a type", {"tools": [{"function": {"name": "bash", "parameters": {}}}]}),
                ("a field of next year", {"a_field_of_next_year": 1}),
                ("file part", {"messages": [{"role": "user", "content": [{"type": "text", "text": "read"}, pdf]}]}),
                ("file part in a tool result", {"messages": [{"role": "tool", "tool_call_id": "c", "content": [pdf]}]}),
                ("image URL", {"messages": [{"role": "user", "content": [
                    {"type": "image_url", "image_url": {"url": "https://example.com/a.png"}}]}]}),
                ("audio", {"messages": [{"role": "user", "content": [{"type": "input_audio", "input_audio": {}}]}]}),
                ("a text part with more", {"messages": [{"role": "user", "content": [
                    {"type": "text", "text": "read", "file": {"url": "https://example.com/a.pdf"}}]}]}),
                ("a message field of next year", {"messages": [{"role": "user", "content": "hi", "attachments": []}]})]
        # The lane's pin_request may refuse such a request before it reaches the
        # provider, which is also safe. Passed through, it must keep its reservation.
        for (name, extra), lane in itertools.product(cases, (True, False)):
            with self.subTest(name, pin_request="lane" if lane else "passed through"), \
                    patch.object(m, "pin_request", m.pin_request if lane else lambda body, name, capped: body):
                (self.path / "audit.jsonl").unlink(missing_ok=True)
                service = self.capped(0.5)
                request = self.lane_request("r-1")
                request.body = json.dumps(dict(json.loads(request.body), **extra)).encode()
                result = service.EvaluateHttpRequest(request, self.context())
                if lane and result.decision == 2:
                    self.assertEqual((result.reason_code, service.committed), ("shield_failed", 0))
                    continue
                self.assertEqual(result.decision, 1)
                reserved = self.rows()[-1]["reserved_usd"]
                self.assertIs(self.rows()[-1]["tokens_only"], False)
                results = self.error_reply(request, 429, limit)
                self.assertEqual(json.loads(results[1].body_result.transform.data), limit)
                self.assertAlmostEqual(service.committed, reserved)
                row = self.rows()[-1]
                self.assertEqual((row["phase"], row["settled_usd"]), ("response", reserved))
                self.assertNotIn("rate_limited", row)
                restarted = m.Shield(service.binary, self.signer.public_key(), service.audit, service.model, "cerebras", 0.5)
                self.assertAlmostEqual(restarted.committed, reserved)

    def test_a_rate_limited_request_to_an_online_model_keeps_its_reservation(self):
        # A lane an operator names with OpenRouter's :online suffix runs a
        # billed web search with every request, so a 429 may follow a charge.
        import profiles
        online = dict(profiles.PROFILES["cerebras"], model="openai/gpt-oss-120b:online")
        with patch.dict(profiles.PROFILES, {"cerebras-online": online}):
            service = self.service = m.Shield(self.service.binary, self.signer.public_key(), self.path / "audit.jsonl",
                                              online["model"], "cerebras-online", 0.5)
            request = self.lane_request("r-1")
            result = service.EvaluateHttpRequest(request, self.context())
            self.assertEqual((result.decision, json.loads(result.body)["model"]), (1, online["model"]))
            reserved = self.rows()[-1]["reserved_usd"]
            self.assertIs(self.rows()[-1]["tokens_only"], False)
            self.error_reply(request, 429, {"error": {"code": 429, "message": "Rate limit exceeded"}})
        self.assertAlmostEqual(service.committed, reserved)
        self.assertEqual(self.rows()[-1]["settled_usd"], reserved)
        self.assertNotIn("rate_limited", self.rows()[-1])

    def test_a_rate_limited_request_of_a_worker_session_gives_its_reservation_back(self):
        # What a worker sends mid-session: its own tools, earlier calls and
        # their results, text parts and reasoning. All of it is model tokens.
        limit = {"error": {"code": 429, "message": "Rate limit exceeded"}}
        service = self.capped(0.5)
        request = self.lane_request("r-1")
        call = {"id": "call_x", "type": "function", "function": {"name": "bash", "arguments": "{}"}}
        request.body = json.dumps({
            "model": service.model, "max_tokens": 1024, "stream": True, "stream_options": {"include_usage": True},
            "temperature": 0.2, "reasoning": {"effort": "low"}, "usage": {"include": True}, "tool_choice": "auto",
            "parallel_tool_calls": True,
            "tools": [{"type": "function", "function": {"name": "bash", "parameters": {"type": "object"}}}],
            "messages": [
                {"role": "system", "content": [{"type": "text", "text": "be brief", "cache_control": {"type": "ephemeral"}}]},
                {"role": "user", "content": [{"type": "text", "text": "fix it"}]},
                {"role": "assistant", "content": None, "reasoning": "look first", "tool_calls": [call]},
                {"role": "tool", "tool_call_id": "call_x", "content": "ok"},
                {"role": "user", "content": "go on"}]}).encode()
        self.assertEqual(service.EvaluateHttpRequest(request, self.context()).decision, 1)
        self.assertIs(self.rows()[-1]["tokens_only"], True)
        self.error_reply(request, 429, limit)
        self.assertEqual((self.rows()[-1]["settled_usd"], self.rows()[-1]["rate_limited"]), (0.0, True))
        self.assertAlmostEqual(service.committed, 0)

    def test_the_documented_rate_limit_bodies_are_recognised(self):
        from response import rate_limited
        for body in ({"error": {"code": 429, "message": "Rate limit exceeded"}},
                     {"type": "error", "error": {"type": "rate_limit_error", "message": "Rate limit exceeded"}, "request_id": "r-1"}):
            self.assertTrue(rate_limited(429, json.dumps(body).encode()), body)

    def test_every_other_failure_keeps_its_reservation(self):
        error = {"code": 429, "message": "Rate limit exceeded"}
        # The model may have run before each of these, so its price is unknown.
        for name, status, value in [
                ("server error", 500, {"error": dict(error, code=500)}), ("overloaded", 503, {"error": error}),
                ("bad request", 400, {"error": error}), ("429 inside a reply", 200, {"error": error}),
                ("with usage", 429, {"error": error, "usage": {"prompt_tokens": 50}}),
                ("with unreadable usage", 429, {"error": error, "usage": "some"}),
                ("with part of a reply", 429, {"error": error, "choices": []}),
                ("with Anthropic content", 429, {"error": error, "content": []}),
                ("with a cost", 429, {"error": error, "cost": 0.4}),
                ("with other output", 429, {"error": error, "output": [{"text": "part"}]}),
                ("with a delta", 429, {"error": error, "delta": {"content": "hi"}}),
                ("with metadata", 429, {"error": error, "openrouter_metadata": {"attempt": 2}}),
                ("empty error", 429, {"error": {}}), ("no error", 429, {}), ("error is text", 429, {"error": "limit"}), ("not an object", 429, [])]:
            with self.subTest(name):
                (self.path / "audit.jsonl").unlink(missing_ok=True)
                service = self.capped(0.5)
                request = self.lane_request("r-1")
                self.assertEqual(service.EvaluateHttpRequest(request, self.context()).decision, 1)
                reserved = self.rows()[-1]["reserved_usd"]
                self.error_reply(request, status, value)
                self.assertAlmostEqual(service.committed, reserved)
                self.assertNotIn("rate_limited", self.rows()[-1])
        # A bill is a bill, whatever the status.
        (self.path / "audit.jsonl").unlink(missing_ok=True)
        service = self.capped(0.5)
        request = self.lane_request("r-1")
        service.EvaluateHttpRequest(request, self.context())
        self.error_reply(request, 429, {"error": error, "usage": {"cost": 0.0001}})
        self.assertAlmostEqual(service.committed, 0.0001)

    def test_strict_cap_counts_bills_of_refused_deliveries_and_stops_after_a_breach(self):
        service = self.capped(0.5)
        wrong = self.lane_request("wrong")
        self.assertEqual(service.EvaluateHttpRequest(wrong, self.context()).decision, 1)
        results = self.lane_reply(wrong, cost=0.001, provider="SambaNova")
        self.assertTrue(results[1].body_result.HasField("block_delivery"))
        self.assertEqual((self.rows()[-1]["phase"], self.rows()[-1]["settled_usd"]), ("response_blocked", 0.001))
        self.assertAlmostEqual(service.committed, 0.001)
        partial = self.lane_request("partial")
        self.assertEqual(service.EvaluateHttpRequest(partial, self.context()).decision, 1)
        reserved = self.rows()[-1]["reserved_usd"]
        self.lane_reply(partial, cost=0.0001, sequence=2)
        self.assertAlmostEqual(service.committed, 0.001 + reserved, msg="a malformed reply settles nothing")
        breach = self.lane_request("breach")
        self.assertEqual(service.EvaluateHttpRequest(breach, self.context()).decision, 1)
        self.lane_reply(breach, cost=0.2)
        self.assertTrue(service.breached)
        self.assertTrue(self.rows()[-1]["budget_breached"])
        after = service.EvaluateHttpRequest(self.lane_request("after"), self.context())
        self.assertEqual((after.decision, after.reason_code), (2, "shield_budget_exhausted"))
        restarted = m.Shield(service.binary, self.signer.public_key(), service.audit, service.model, "cerebras", 0.5)
        self.assertTrue(restarted.breached)
        self.assertAlmostEqual(restarted.committed, service.committed)

    def test_strict_cap_needs_a_priced_lane_and_a_consistent_audit(self):
        for limit in [-0.01, 1000, float("nan"), True]:
            with self.subTest(limit=limit), self.assertRaises(ValueError):
                self.capped(limit)
        with self.assertRaisesRegex(ValueError, "priced lane"):
            m.Shield(self.service.binary, self.signer.public_key(), self.path / "audit.jsonl", "test-model", "nim", 0.5)
        self.service.audit.write_text(json.dumps({"phase": "response", "reservation": "x", "settled_usd": 0.1}) + "\n")
        with self.assertRaisesRegex(ValueError, "invalid budget audit"):
            self.capped(0.5)


if __name__ == "__main__":
    unittest.main()
