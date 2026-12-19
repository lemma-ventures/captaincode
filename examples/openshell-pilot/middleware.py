import argparse
import concurrent.futures
import hashlib
import json
import os
import subprocess
import threading
import time
from pathlib import Path

import extension_pb2 as extension
import grpc
import jwt
import supervisor_middleware_pb2 as pb
import supervisor_middleware_pb2_grpc as rpc
from profiles import (
    PROFILES,
    anthropic_cost,
    canonical_calls,
    endpoint,
    images,
    pin_request,
    profile,
    reservation,
    response_provider,
)
from response import committed_spend, encode, rate_limited, response_usage, restore_response, tokens_only, upstream_error

LIMIT = 4 * 1024 * 1024
AUDIENCE = "urn:openshell:extension:middleware:captain-shield"
CAPABILITY = "openshell.supervisor-middleware.contract"
CANARY = "nvapi-" + "captainpilot0123456789" * 2
OPTIONS = [("grpc.max_receive_message_length", LIMIT + 131072),
           ("grpc.http2.min_ping_interval_without_data_ms", 5000),
           ("grpc.keepalive_permit_without_calls", 1)]


class Shield(rpc.SupervisorMiddlewareServicer):
    def __init__(self, binary, key, audit, model, inference="nim", max_cost_usd=None, gateway_id="captain-pilot",
                 max_requests=None):
        self.binary = str(binary)
        # Only this gateway's calls are accepted. A gateway signs as
        # openshell-gateway:<gateway_id>; the Homebrew gateway's id is "openshell".
        self.issuer = "openshell-gateway:" + gateway_id
        self.key = key
        self.audit = audit
        self.model = model
        self.inference = inference
        self.profile = profile(inference)
        self.lock = threading.Lock()
        self.pending = {}
        # A strict cap: a request is forwarded only if its worst case fits.
        # A Shield restarted for the same state resumes the committed total
        # from its audit, so a restart never grants spend twice.
        self.limit = None
        self.committed, self.breached = 0.0, False
        # Without a limit nothing is counted, so a line a crash cut short must
        # not stop Shield. With one it must: the spend so far is unknown.
        counted = max_cost_usd is not None or max_requests is not None
        rows = [json.loads(line) for line in audit.read_text().splitlines()] if counted and audit.exists() else []
        # The run's request budget, counted from the audit's forwarded
        # requests, so a restarted Shield never grants a request twice.
        if max_requests is not None and (type(max_requests) is not int or not 0 < max_requests <= 10000):
            raise ValueError("invalid request limit")
        self.max_requests = max_requests
        self.forwarded = sum(1 for row in rows if "phase" not in row)
        if max_cost_usd is not None:
            if type(max_cost_usd) not in (int, float) or not 0 <= max_cost_usd < 1000:
                raise ValueError("invalid cost limit")
            if "ceiling" not in self.profile:
                raise ValueError("a strict cost cap needs a priced lane")
            self.limit = float(max_cost_usd)
            self.committed, self.breached = committed_spend(rows)

    def settle(self, charge, usage, turned_away=False):
        """Replace a reservation with the provider's bill. A request turned away
        by a rate limit costs nothing when it asked for the model's tokens
        alone; any other reply without a price keeps the whole reservation. A
        bill above it means the bound failed, and every later request is refused."""
        if charge is None:
            return {}
        token, reserved, refundable = charge
        cost = usage.get("cost") if usage else None
        if turned_away and refundable:
            self.committed -= reserved
            return {"reservation": token, "settled_usd": 0.0, "rate_limited": True}
        if cost is None:
            return {"reservation": token, "settled_usd": reserved}
        self.committed += cost - reserved
        if cost > reserved:
            self.breached = True
            return {"reservation": token, "settled_usd": cost, "budget_breached": True}
        return {"reservation": token, "settled_usd": cost}

    def authenticate(self, context, sandbox=None):
        try:
            token = dict(context.invocation_metadata())["authorization"]
            if not token.startswith("Bearer "):
                raise ValueError()
            token = token[7:]
            header = jwt.get_unverified_header(token)
            if header.get("typ") != "openshell-ext+jwt" or header.get("alg") != "EdDSA":
                raise ValueError()
            claims = jwt.decode(token, self.key, algorithms=["EdDSA"], audience=AUDIENCE,
                                issuer=self.issuer,
                                options={"require": ["exp", "iss", "aud", "caller_kind"]})
            if sandbox is None:
                supervisor = (claims["caller_kind"] == "supervisor"
                              and isinstance(claims.get("sandbox_id"), str) and bool(claims["sandbox_id"]))
                if claims["caller_kind"] != "gateway" and not supervisor:
                    raise ValueError()
            elif claims["caller_kind"] != "supervisor" or claims.get("sandbox_id") != sandbox:
                raise ValueError()
        except (KeyError, ValueError, jwt.PyJWTError):
            context.abort(grpc.StatusCode.UNAUTHENTICATED, "invalid extension identity")

    def Describe(self, request, context):
        self.authenticate(context)
        if (request.gateway.protocol_version.major != 1
                or set(request.gateway.required_capabilities) - {CAPABILITY}
                or CAPABILITY not in request.gateway.supported_capabilities):
            context.abort(grpc.StatusCode.FAILED_PRECONDITION, "unsupported middleware protocol")
        return pb.MiddlewareManifest(
            name="captain-shield", service_version="pilot-1", expected_audience=AUDIENCE,
            extension=extension.PeerMetadata(
                protocol_version=extension.ProtocolVersion(major=1, minor=0),
                implementation_name="captain-shield", implementation_version="pilot-1",
                supported_capabilities=[CAPABILITY], required_capabilities=[CAPABILITY]),
            bindings=[pb.MiddlewareBinding(operation=1, phase=1, max_payload_bytes=LIMIT),
                      pb.MiddlewareBinding(operation=3, phase=2, max_payload_bytes=LIMIT)])

    def ValidateConfig(self, request, context):
        self.authenticate(context)
        return pb.ValidateConfigResponse(valid=not bool(request.config.fields),
                                         reason="" if not request.config.fields else "configuration is fixed for this pilot")

    def EvaluateHttpRequest(self, request, context):
        self.authenticate(context, request.context.sandbox_id)
        target = request.target
        if (request.phase != 1 or target.scheme != "https"
                or target.host != self.profile["host"] or target.port != 443
                or target.method != "POST" or target.path != endpoint(self.profile)
                or target.query or len(request.body) > LIMIT):
            return pb.HttpRequestResult(decision=2, reason_code="outside_pilot_scope")
        try:
            headers = {h.name.lower(): h.value for h in request.headers}
            if "content-encoding" in headers:
                raise ValueError()
            if not headers.get("content-type", "").lower().startswith("application/json"):
                raise ValueError()
            original = json.loads(request.body)
            if original.get("model") != self.model:
                raise ValueError()
            stream_response = original.get("stream", False)
            if type(stream_response) is not bool or not request.context.request_id:
                raise ValueError()
            upstream, call_ids = canonical_calls(pin_request(dict(original, stream=False), self.inference,
                                                             capped=self.limit is not None))
            upstream.pop("stream_options", None)
            with self.lock:
                now = time.monotonic()
                self.pending = {key: value for key, value in self.pending.items() if now - value[0] < 600}
                key = (request.context.sandbox_id, request.context.request_id)
                if len(self.pending) >= 128 or key in self.pending:
                    raise ValueError()
                if self.max_requests is not None and self.forwarded >= self.max_requests:
                    refused = {"at": time.time(), "sandbox_id": request.context.sandbox_id,
                               "request_id": request.context.request_id, "phase": "request_limit",
                               "forwarded": self.forwarded, "limit": self.max_requests}
                    with self.audit.open("a") as stream:
                        stream.write(json.dumps(refused) + "\n")
                        stream.flush()
                        os.fsync(stream.fileno())
                    return pb.HttpRequestResult(decision=2, reason_code="shield_request_limit")
                result = subprocess.run([self.binary], input=encode(upstream), capture_output=True,
                                        timeout=3, check=True)
                masked = json.loads(result.stdout)
                body = json.dumps(masked["body"], ensure_ascii=False, separators=(",", ":")).encode()
                if len(body) > LIMIT or CANARY.encode() in body:
                    raise ValueError()
                charge = None
                if self.limit is not None:
                    worst = reservation(body, upstream["max_tokens"], self.inference,
                                        sum(images(m.get("content")) for m in upstream.get("messages", [])))
                    if self.breached or self.committed + worst > self.limit:
                        refused = {"at": time.time(), "sandbox_id": request.context.sandbox_id,
                                   "request_id": request.context.request_id, "phase": "budget_refused",
                                   "reserve_usd": worst, "committed_usd": self.committed, "limit_usd": self.limit}
                        with self.audit.open("a") as stream:
                            stream.write(json.dumps(refused) + "\n")
                            stream.flush()
                            os.fsync(stream.fileno())
                        return pb.HttpRequestResult(decision=2, reason_code="shield_budget_exhausted")
                    # Kept until the reply settles: whether a rate limit may give this back.
                    charge = (os.urandom(8).hex(), worst, tokens_only(masked["body"]))
                    self.committed += worst
                event = {"at": time.time(), "sandbox_id": request.context.sandbox_id,
                         "request_id": request.context.request_id, "inference": self.inference, "model": self.model,
                         "host": self.profile["host"], "path": endpoint(self.profile),
                         "provider_policy": upstream.get("provider"), "secrets": masked["secrets"],
                         "identities": masked["identities"], "call_ids": call_ids,
                         "body_sha256": hashlib.sha256(body).hexdigest(),
                         "canary_masked": CANARY.encode() in request.body,
                         "tool_canary_masked": any(m.get("role") == "tool" and CANARY in json.dumps(m)
                                                  for m in original.get("messages", []))}
                if charge is not None:
                    event.update(body_bytes=len(body), reservation=charge[0], reserved_usd=charge[1],
                                 tokens_only=charge[2])
                with self.audit.open("a") as stream:
                    stream.write(json.dumps(event) + "\n")
                    stream.flush()
                    os.fsync(stream.fileno())
                self.forwarded += 1
                offered = {tool["function"]["name"] for tool in original.get("tools", []) if tool.get("type") == "function"}
                offered.update(function["name"] for function in original.get("functions", []))
                if self.profile.get("api") == "anthropic":
                    offered.update(tool["name"] for tool in original.get("tools", []))
                self.pending[key] = (now, stream_response, masked.get("tool_secrets", {}), offered, charge)
            return pb.HttpRequestResult(decision=1, has_body=True, body=body,
                header_mutations=[pb.HeaderMutation(write=pb.WriteHeader(
                    name="accept-encoding", value="identity", on_existing=2))])
        except (ValueError, TypeError, AttributeError, KeyError, OSError, subprocess.SubprocessError):
            return pb.HttpRequestResult(decision=2, reason_code="shield_failed")

    def restore(self, value):
        data = encode(value)
        if len(data) > LIMIT:
            raise ValueError("restoration input exceeds limit")
        result = subprocess.run([self.binary, "restore-identity"], input=data, capture_output=True,
                                timeout=3, check=True)
        restored = json.loads(result.stdout)
        return restored["body"], restored["identities"]

    def Evaluate(self, requests, context):
        self.authenticate(context)
        preflight = None
        complete = False
        trailers = False
        for request in requests:
            event = request.WhichOneof("event")
            if event == "session_end":
                return
            if event == "preflight" and preflight is None:
                preflight = request.preflight
                self.authenticate(context, preflight.context.sandbox_id)
                target = preflight.target
                types = [h.value.split(";", 1)[0].strip().lower() for h in preflight.headers
                         if h.name.lower() == "content-type"]
                target_allowed = (target.scheme == "https" and target.host == self.profile["host"]
                                  and target.port == 443 and target.method == "POST"
                                  and target.path == endpoint(self.profile) and not target.query)
                type_allowed = len(types) == 1 and types[0] == "application/json"
                inspectable = 2 in preflight.permitted_body_modes and preflight.max_payload_bytes > 0
                with self.lock:
                    pending = self.pending.pop((preflight.context.sandbox_id, preflight.context.request_id), None)
                paired = pending is not None and time.monotonic() - pending[0] < 600
                try:
                    audit = {"at": time.time(), "sandbox_id": preflight.context.sandbox_id,
                             "request_id": preflight.context.request_id, "phase": "response_preflight",
                             "status": preflight.status_code, "target_allowed": bool(target_allowed),
                             "paired": paired,
                             "type_allowed": type_allowed, "whole_body_allowed": inspectable,
                             # What answered, so a refused error can be traced: header values only.
                             "content_type": [value[:100] for value in types[:4]],
                             "server": next((h.value[:100] for h in preflight.headers if h.name.lower() == "server"), None),
                             "encoded": any(h.name.lower() == "content-encoding" for h in preflight.headers),
                             "no_transform": any(h.name.lower() == "cache-control" and "no-transform" in h.value.lower()
                                                 for h in preflight.headers)}
                    with self.lock, self.audit.open("a") as stream:
                        stream.write(json.dumps(audit) + "\n")
                        stream.flush()
                        os.fsync(stream.fileno())
                except OSError:
                    inspectable = False
                if not (target_allowed and type_allowed and inspectable and paired):
                    yield pb.HttpResponseEventResult(preflight_result=pb.HttpResponsePreflightResult(
                        block_delivery=pb.HttpResponseBlockDelivery(), reason_code="shield_response_scope"))
                    return
                limit = min(LIMIT, preflight.max_payload_bytes)
                stream_response = pending[1] and 200 <= preflight.status_code < 300
                mutations = [pb.HeaderMutation(write=pb.WriteHeader(name="content-type", value="text/event-stream", on_existing=2))] if stream_response else []
                yield pb.HttpResponseEventResult(preflight_result=pb.HttpResponsePreflightResult(
                    inspect=pb.HttpResponsePreflightInspect(body_mode=2, header_mutations=mutations)))
            elif event == "body" and preflight is not None and not complete:
                unit = request.body
                stage = "unit"
                settled = {}
                try:
                    if unit.sequence != 1 or not unit.end_of_stream or unit.WhichOneof("payload") != "data":
                        raise ValueError("invalid whole response unit")
                    stage = "provider"
                    # The bill is real even when delivery is refused below.
                    usage = response_usage(unit.data)
                    if self.profile.get("api") == "anthropic":
                        priced, unpriced = anthropic_cost(unit.data, self.inference)
                        usage = dict(usage or {}, **({"cost": priced, "cost_source": "list_price"}
                                                     if priced is not None else {"unpriced": unpriced}))
                    with self.lock:
                        settled = self.settle(pending[4], usage, rate_limited(preflight.status_code, unit.data))
                    observed_provider = response_provider(unit.data, self.inference, preflight.status_code)
                    with self.lock:
                        stage = "restore"
                        body, identities, restored_count = restore_response(
                            unit.data, self.restore, limit, stream_response,
                            tool_secrets=pending[2] if 200 <= preflight.status_code < 300 else None, allowed_tools=pending[3],
                            api=self.profile.get("api", "openai"))
                        stage = "audit"
                        audit = {"at": time.time(), "sandbox_id": preflight.context.sandbox_id,
                                 "request_id": preflight.context.request_id, "phase": "response",
                                 "provider": observed_provider, "upstream_body_sha256": hashlib.sha256(unit.data).hexdigest(),
                                 "identities": identities, "tool_secrets_restored": restored_count, "bytes": len(body), "mode": "whole_body",
                                 "latency_ms": round((time.monotonic() - pending[0]) * 1000)}
                        if usage:
                            audit["usage"] = usage
                        if not 200 <= preflight.status_code < 300:
                            audit["upstream_error"] = upstream_error(unit.data)
                        audit.update(settled)
                        with self.audit.open("a") as stream:
                            stream.write(json.dumps(audit) + "\n")
                            stream.flush()
                            os.fsync(stream.fileno())
                    complete = True
                    yield pb.HttpResponseEventResult(body_result=pb.HttpResponseBodyResult(
                        sequence=unit.sequence, transform=pb.HttpResponseBodyTransform(data=body)))
                except (ValueError, TypeError, AttributeError, KeyError, OSError,
                        RecursionError, subprocess.SubprocessError) as error:
                    blocked = {"at": time.time(), "sandbox_id": preflight.context.sandbox_id,
                               "request_id": preflight.context.request_id, "phase": "response_blocked",
                               "status": preflight.status_code, "stage": stage, "error": type(error).__name__,
                               "upstream_body_sha256": hashlib.sha256(unit.data).hexdigest(), "bytes": len(unit.data),
                               **settled}
                    if not 200 <= preflight.status_code < 300:
                        blocked["upstream_error"] = upstream_error(unit.data)
                    try:
                        with self.lock, self.audit.open("a") as stream:
                            stream.write(json.dumps(blocked) + "\n")
                            stream.flush()
                            os.fsync(stream.fileno())
                    except OSError:
                        pass
                    yield pb.HttpResponseEventResult(body_result=pb.HttpResponseBodyResult(
                        sequence=unit.sequence, block_delivery=pb.HttpResponseBlockDelivery(),
                        reason_code="shield_response_failed"))
                    return
            elif event == "trailers" and complete and not trailers:
                trailers = True
                yield pb.HttpResponseEventResult(trailers_result=pb.HttpResponseTrailersResult())
            else:
                context.abort(grpc.StatusCode.INVALID_ARGUMENT, "invalid response sequence")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--state", type=Path, required=True)
    parser.add_argument("--port", type=int, required=True)
    # One address, not every interface. A sandbox reaches the host through
    # Docker's NAT, so behind a host gateway this is the host's LAN address.
    parser.add_argument("--host", default="0.0.0.0", help="the address to listen on")
    parser.add_argument("--model", required=True)
    parser.add_argument("--profile", choices=PROFILES, default="nim")
    parser.add_argument("--max-cost-usd", type=float)
    parser.add_argument("--max-requests", type=int, help="refuse every model request after this many")
    parser.add_argument("--gateway-id", default="captain-pilot",
                        help="the gateway_id of the one gateway whose calls are accepted")
    args = parser.parse_args()
    certs = args.state / "certs"
    server = grpc.server(concurrent.futures.ThreadPoolExecutor(max_workers=2), options=OPTIONS)
    service = Shield(args.state / "shield", (certs / "jwt/public.pem").read_text(),
                     args.state / "shield-audit.jsonl", args.model, args.profile, args.max_cost_usd,
                     args.gateway_id, args.max_requests)
    rpc.add_SupervisorMiddlewareServicer_to_server(service, server)
    rpc.add_HttpResponsePreReturnServicer_to_server(service, server)
    credentials = grpc.ssl_server_credentials([((certs / "server/tls.key").read_bytes(),
                                                (certs / "server/tls.crt").read_bytes())])
    if not server.add_secure_port(f"{args.host}:{args.port}", credentials):
        raise RuntimeError("middleware listener unavailable")
    server.start()
    server.wait_for_termination()


if __name__ == "__main__":
    main()
