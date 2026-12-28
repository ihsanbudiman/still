#!/usr/bin/env python3
"""Runs Still's real agent scripts on one InstaBox machine, through REST.

trial.sh uses the InstaBox CLI and its background jobs. The runner in
server/internal/agents/runner does neither: it creates the machine through
REST, starts Claude Code or Pi detached with launch.sh and run.sh, and watches
it with peek.sh. This script takes the same path with the same request, scripts
and allowlist, so a live trial also covers what the server will do.

It always deletes its machine, which also proves the machines:delete scope.
Only the Python standard library is needed.
"""
import argparse
import base64
import http.client
import io
import json
import os
import pathlib
import re
import signal
import sys
import tarfile
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid

HERE = pathlib.Path(__file__).resolve().parent
SCRIPTS = HERE.parent.parent / "server/internal/agents/runner/scripts"
ALLOWED = ["https://registry.npmjs.org"]
# The first two are what the runner leaves out on purpose.
BLOCKED = ["https://github.com", "https://storage.googleapis.com", "https://example.com"]
LOG_LIMIT = 512 << 10
PI_PACKAGE = "@earendil-works/pi-coding-agent@1.11.0"
# Shortcuts for a trial. Still itself reads its providers from the database, and
# --base-url takes any other one here.
ANTHROPIC_URL = "https://api.anthropic.com"
PRESETS = {
    "coralbricks": {"url": "https://inference.coralbricks.ai/v1", "secret": "CORALBRICKS_KEY",
                    "model": "deepseek-v4.1-flash-abliterated-value", "prices": (0.0938, 0.375, 0.003, 0), "thinking": True},
    "fireworks": {"url": "https://api.fireworks.ai/inference/v1", "secret": "FIREWORKS_API_KEY",
                  "model": "accounts/fireworks/models/deepseek-v4p1-flash", "prices": (0.3, 1.2, 0.006, 0), "thinking": False},
}


class Problem(Exception):
    """A safe message for the operator."""

    # InstaBox's answer proves that a create request made no machine.
    refused = False


class NoRedirect(urllib.request.HTTPRedirectHandler):
    # A redirect must not carry the API key to another host.
    def redirect_request(self, *args, **kwargs):
        return None


def script(name):
    return (SCRIPTS / name).read_text(encoding="utf-8")


def domains(base_url):
    lines = (line.strip() for line in script("domains.txt").splitlines())
    return [urllib.parse.urlsplit(base_url).hostname] + [line for line in lines if line and not line.startswith("#")]


def pi_models(options):
    """The same models.json as piModels in runner/pi.go writes."""
    names = ("input", "output", "cacheRead", "cacheWrite")
    provider = {"baseUrl": options.base_url, "api": options.protocol, "apiKey": "$" + options.secret,
                "models": [{"id": options.model, "reasoning": options.thinking, "input": ["text"],
                            "cost": dict(zip(names, options.prices))}]}
    if options.protocol == "anthropic-messages":
        provider["compat"] = {"forceAdaptiveThinking": options.thinking, "supportsCacheControlOnTools": False,
                              "supportsEagerToolInputStreaming": False, "supportsLongCacheRetention": False}
    else:
        provider["compat"] = {"supportsStore": False, "supportsLongCacheRetention": False}
    return json.dumps({"providers": {"still": provider}})


def machine_request(secret, label, base_url):
    """The same machine as machineRequest in machine.go asks for."""
    return {
        "templateId": "agent-browser",
        "vcpus": 4,
        "memMiB": 8192,
        "metadata": {"session": label, "trial": "runner-path", "managed-by": "still-ops"},
        "deleteAfterSeconds": 3600,
        "vault": False,
        "secrets": [secret],
        "networkPolicy": {"outbound": "restricted", "allowDomains": domains(base_url)},
    }


class InstaBox:
    def __init__(self, url, key):
        self.url, self.key = url, key
        self.opener = urllib.request.build_opener(NoRedirect)

    def call(self, method, path, body=None, timeout=60, headers=None, raw=False):
        head = {"X-API-Key": self.key, "Accept": "application/json", "User-Agent": "Still", **(headers or {})}
        if isinstance(body, dict):
            body = json.dumps(body).encode()
            head["Content-Type"] = "application/json"
        elif body is not None:
            head["Content-Type"] = "application/octet-stream"
        request = urllib.request.Request(self.url + path, data=body, method=method, headers=head)
        try:
            with self.opener.open(request, timeout=timeout) as answer:
                data = answer.read(16 << 20)
        except urllib.error.HTTPError as error:
            text, code = describe(error)
            problem = Problem(f"{method} {path.split('?')[0]}: {text}")
            # The same answers as in CreateMachine in client.go.
            problem.refused = (400 <= error.code < 500 and error.code != 408 and code != "idempotency_conflict"
                               or error.code == 503 and code == "no_capacity")
            raise problem from None
        except (OSError, http.client.HTTPException) as error:
            raise Problem(f"{method} {path.split('?')[0]}: no answer ({type(error).__name__})") from None
        if raw:
            return data
        try:
            answer = json.loads(data or b"{}")
        except ValueError:
            answer = None
        if not isinstance(answer, dict):
            raise Problem(f"{method} {path.split('?')[0]}: unreadable answer")
        return answer

    def wait(self, operation):
        while operation.get("state") in ("queued", "running"):
            operation = self.call("GET", f"/v1/operations/{operation['id']}?wait=25s")
        if operation.get("state") != "succeeded":
            raise Problem(f"the operation failed: {safe((operation.get('error') or {}).get('code'))}")

    def run(self, machine, name, text, env, seconds=60):
        out = self.call("POST", f"/v1/machines/{machine}/exec", {"cmd": text, "envs": env, "timeoutSeconds": seconds}, timeout=seconds + 60)
        if out.get("exitCode") or out.get("timedOut") or out.get("truncated"):
            raise Problem(f"{name} failed on the machine with exit code {out.get('exitCode')}")
        return out.get("stdout", "")

    def upload(self, machine, path, data):
        self.call("PUT", f"/v1/machines/{machine}/files?" + urllib.parse.urlencode({"path": path, "parents": "true"}), data, timeout=300)


def safe(value):
    return value if isinstance(value, str) and re.fullmatch(r"[A-Za-z0-9_.:-]{1,100}", value) else "unknown"


def describe(error):
    try:
        body = json.loads(error.read(1 << 20))["error"]
        code, request = safe(body.get("code")), safe(body.get("requestId"))
    except (ValueError, TypeError, KeyError, AttributeError, OSError, http.client.HTTPException):
        code = request = "unknown"
    return f"HTTP {error.code} code={code} request={request}", code


def anonymous(member):
    # The operator's account name is nobody's business.
    member.uid = member.gid = 0
    member.uname = member.gname = ""
    return member


def fixture():
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode="w:gz") as archive:
        archive.add(HERE / "fixture", arcname="fixture", filter=anonymous)
    return out.getvalue()


def trial(box, options, evidence, note):
    # Same length as a session ID, because it becomes part of every path.
    folder = "/data/home/agent/" + str(uuid.uuid4())
    env = {"STILL_DIR": folder}
    machine, unknown = None, False
    try:
        started = time.time()
        # From here on a machine may exist, until its ID or a refusal arrives. An
        # interruption counts too.
        unknown = True
        try:
            operation = box.call("POST", "/v1/machines", machine_request(options.secret, options.label, options.base_url),
                                 headers={"Idempotency-Key": uuid.uuid4().hex})
        except Problem as problem:
            unknown = not problem.refused
            raise
        machine = operation.get("machineId")
        note(f"machine_id={safe(machine)}")
        box.wait(operation)
        if not machine:
            raise Problem("InstaBox did not name the machine")
        note(f"create_seconds={time.time() - started:.0f}")

        box.upload(machine, folder + "/repo.tar.gz", fixture())
        box.upload(machine, folder + "/prompt.md", (HERE / "TICKET.md").read_bytes())
        box.upload(machine, folder + "/run.sh", script("run.sh").encode())
        box.run(machine, "setup.sh", script("setup.sh"), env, 540)
        state, _ = peek(box, machine, env, 0)
        if state != "ready":
            raise Problem(f"expected ready after setup, got {state!r}")

        launched = time.time()
        launch_env = {**env, "TOOL": options.tool, "KEY_NAME": options.secret, "MODEL": options.model, "MAX_USD": options.budget,
                      "MAX_SECONDS": str(options.seconds), "KEY_WAIT": "30"}
        if options.tool == "pi":
            launch_env.update({"PROVIDER": "still", "PI_PACKAGE": PI_PACKAGE, "PI_MODELS": pi_models(options)})
        box.run(machine, "launch.sh", script("launch.sh"), launch_env)
        note(f"launch_seconds={time.time() - launched:.0f}")

        offset, running, quiet = 0, False, None
        with open(evidence / "agent.jsonl", "wb") as log:
            while True:
                state, part = peek(box, machine, env, offset)
                log.write(part)
                offset += len(part)
                if len(part) == LOG_LIMIT:
                    continue
                if state.startswith("exited "):
                    break
                running = running or state == "running"
                # The process ID may not be written yet, but not for long.
                quiet = None if state == "running" else quiet or time.time()
                if state in ("absent", "ready") or quiet and time.time() - quiet > 20:
                    raise Problem(f"the detached agent is not there: {state!r}")
                if time.time() - launched > options.seconds + 120:
                    raise Problem("the agent did not stop at its time limit")
                time.sleep(options.poll)
        note(f"agent_state={state!r} seen_running={str(running).lower()} seconds={time.time() - launched:.0f} log_bytes={offset}")
        if state != "exited 0":
            (evidence / "stderr.txt").write_text(box.run(machine, "stderr.sh", script("stderr.sh"), {**env, "TAIL_LIMIT": "4096"}))
            raise Problem("the agent did not succeed")

        kind = box.run(machine, "key check", 'case "$(printenv "$KEY_NAME")" in ibsec_*) echo placeholder;; "") echo missing;; *) echo other;; esac',
                       {"KEY_NAME": options.secret}).strip()
        note(f"key_in_machine={safe(kind)}")
        if kind != "placeholder":
            raise Problem("the machine does not hold a placeholder for the key")

        size = box.run(machine, "collect.sh", script("collect.sh"), {**env, "MAX_FILES": "300"}, 300).strip()
        data = box.call("GET", f"/v1/machines/{machine}/files/content?" + urllib.parse.urlencode({"path": folder + "/out.tar"}), raw=True, timeout=300)
        with tarfile.open(fileobj=io.BytesIO(data)) as archive:
            names = {member.name.removeprefix("./"): member for member in archive.getmembers()}
            listing = archive.extractfile(names["changes"]).read(1 << 20) if "changes" in names else b""
        note(f"collected={size!r} changed={listing.count(b'src/calc.mjs')}")
        if b"src/calc.mjs" not in listing:
            raise Problem("the fix is not among the collected changes")
        box.run(machine, "the fixture's tests", 'cd "$STILL_DIR/repo" && node --test', env, 120)
        note("fixture_tests=passed")

        if options.network:
            allowed = list(ALLOWED)
            if options.tool == "pi":
                allowed.insert(0, options.base_url)
            for urls, want in ((allowed, True), (BLOCKED, False)):
                for url in urls:
                    out = box.run(machine, "network check", 'if curl -sS -o /dev/null --max-time 15 "$URL" 2>/dev/null; then echo yes; else echo no; fi', {"URL": url}).strip()
                    note(f"reaches {url}={out}")
                    if (out == "yes") != want:
                        raise Problem(f"the allowlist does not hold for {url}")
    finally:
        if machine:
            delete(box, machine, note)
        elif unknown:
            note("machine=unknown: InstaBox may have created one, and it can take the only place of a Free plan. "
                 f"Look in the InstaBox dashboard for a machine with the metadata session={options.label} and "
                 "trial=runner-path, and run 'instabox rm ID --yes'. Otherwise it deletes itself within an hour.")


def peek(box, machine, env, offset):
    out = box.run(machine, "peek.sh", script("peek.sh"), {**env, "LOG_OFFSET": str(offset), "LOG_LIMIT": str(LOG_LIMIT)})
    state, _, encoded = out.partition("\n")
    return state.strip()[:40], base64.b64decode(encoded.strip())


def delete(box, machine, note):
    # Creating may still be going on, and then deleting is refused for a while.
    for left in range(5, -1, -1):
        try:
            box.wait(box.call("DELETE", f"/v1/machines/{machine}", headers={"Idempotency-Key": uuid.uuid4().hex, "X-Confirm-Delete": machine}))
            note("deleted=yes")
            return
        except Problem as problem:
            if "code=not_found" in str(problem):
                note("deleted=yes")
                return
            if not left or "code=missing_scope" in str(problem):
                note(f"deleted=no ({problem})")
                raise Problem(f"machine {safe(machine)} is still there. Delete it in the InstaBox dashboard or run 'instabox rm {safe(machine)} --yes'. Otherwise it deletes itself within an hour.") from None
            time.sleep(5)


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--evidence", default=str(HERE / "evidence/runner-path"))
    parser.add_argument("--label", default="still-runner-path")
    parser.add_argument("--seconds", type=int, default=1200, help="time limit of the agent")
    parser.add_argument("--poll", type=float, default=5)
    parser.add_argument("--skip-network", dest="network", action="store_false")
    parser.add_argument("--tool", choices=("claude-code", "pi"), default=os.environ.get("TRIAL_RUNNER_TOOL") or "claude-code",
                        help="runner tool (default: TRIAL_RUNNER_TOOL or claude-code)")
    parser.add_argument("--provider", choices=sorted(PRESETS), default=os.environ.get("TRIAL_PI_PROVIDER") or "coralbricks",
                        help="ready-made Pi provider (default: TRIAL_PI_PROVIDER or coralbricks)")
    parser.add_argument("--base-url", default="", help="any other Pi provider; needs --model, --input-price and --output-price")
    parser.add_argument("--protocol", choices=("openai-completions", "anthropic-messages"), default="openai-completions",
                        help="what --base-url speaks (default: openai-completions)")
    parser.add_argument("--input-price", type=float, default=0, help="US dollars for a million tokens")
    parser.add_argument("--output-price", type=float, default=0, help="US dollars for a million tokens")
    parser.add_argument("--thinking", action="store_true", help="the model of --base-url can think")
    parser.add_argument("--model", default="", help="override the tool's default model")
    options = parser.parse_args()
    own_prices = (options.input_price, options.output_price, options.input_price, options.input_price)
    if options.tool != "pi":
        options.base_url = ANTHROPIC_URL
        options.model = options.model or os.environ.get("TRIAL_CLAUDE_MODEL") or "claude-opus-5-6"
        default_secret = "CALVIN_KEY"
    elif options.base_url:
        options.base_url = options.base_url.rstrip("/")
        parts = urllib.parse.urlsplit(options.base_url)
        if parts.scheme != "https" or not parts.hostname or parts.netloc != parts.hostname or parts.query or parts.fragment:
            raise Problem("--base-url must look like https://ai.example.com/v1")
        if not options.model or min(own_prices) <= 0:
            raise Problem("--base-url needs --model, --input-price and --output-price")
        options.prices, default_secret = own_prices, ""
        if not os.environ.get("TRIAL_RUNNER_SECRET"):
            raise Problem("--base-url needs TRIAL_RUNNER_SECRET, the name of its key in InstaBox")
    else:
        preset = PRESETS[options.provider]
        options.base_url, options.protocol = preset["url"], "openai-completions"
        options.model = options.model or os.environ.get("TRIAL_RUNNER_PI_MODEL") or preset["model"]
        options.prices, options.thinking = preset["prices"], preset["thinking"]
        if min(own_prices) > 0:
            options.prices = own_prices
        elif options.model != preset["model"]:
            raise Problem("another model needs its --input-price and --output-price")
        default_secret = preset["secret"]
    options.secret = os.environ.get("TRIAL_RUNNER_SECRET") or default_secret
    options.budget = os.environ.get("TRIAL_CLAUDE_MAX_BUDGET_USD") or "5"
    if not re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]{0,99}", options.secret):
        raise Problem("TRIAL_RUNNER_SECRET must be a valid environment variable name")
    if not re.fullmatch(r"[A-Za-z0-9_.:-]{1,200}", options.label):
        raise Problem("the label is invalid")
    url = (os.environ.get("INSTABOX_API_URL") or "https://api.instabox.sh").rstrip("/")
    parts = urllib.parse.urlsplit(url)
    if parts.scheme != "https" and parts.hostname not in ("127.0.0.1", "localhost"):
        raise Problem("INSTABOX_API_URL must start with https://")
    if options.dry_run:
        print("  POST /v1/machines", json.dumps(machine_request(options.secret, options.label, options.base_url)))
        for step in ("PUT files: repo.tar.gz, prompt.md, run.sh", "exec setup.sh", "exec launch.sh (starts run.sh detached)",
                     "exec peek.sh until the agent has exited", "exec: the key is a placeholder", "exec collect.sh, GET out.tar",
                     "exec: the fixture's tests", "exec: " + ", ".join(([options.base_url] if options.tool == "pi" else []) + ALLOWED) + " reachable; " + ", ".join(BLOCKED) + " not",
                     "DELETE /v1/machines/<machine-id>, always"):
            print("  " + step)
        return
    key = os.environ.get("INSTABOX_API_KEY", "").strip()
    if not key:
        raise Problem("the runner path needs INSTABOX_API_KEY: a CLI login cannot make REST calls")
    evidence = pathlib.Path(options.evidence)
    evidence.mkdir(parents=True, exist_ok=True)
    # End through the deletion when the terminal closes or someone interrupts.
    for number in (signal.SIGTERM, signal.SIGHUP):
        signal.signal(number, lambda *_: sys.exit(130))
    with open(evidence / "summary.txt", "w", encoding="utf-8") as summary:
        def note(line):
            print("runner-path: " + line, flush=True)
            summary.write(line + "\n")
            summary.flush()
        try:
            trial(InstaBox(url, key), options, evidence, note)
        except Problem as problem:
            note(f"result=failed ({problem})")
            sys.exit(1)
        note("result=passed")


if __name__ == "__main__":
    try:
        main()
    except Problem as stop:
        sys.exit(f"runner-path: {stop}")
    except KeyboardInterrupt:
        sys.exit(130)
