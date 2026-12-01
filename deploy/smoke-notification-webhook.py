"""Run with a local Beacon executable. All credentials, state and listeners are disposable.

python3 deploy/smoke-notification-webhook.py /path/to/beacon
    A signed webhook notification channel: a wrong signing secret shows on the channel, a refused firing is
    retried after a restart with the same delivery and body, recovery follows, both link to the incident,
    the Test button reaches the channel, and a changed address is contacted only by an alert or a test.
python3 deploy/smoke-notification-webhook.py /path/to/beacon --pushover-cancellation
    Phone escalation through Pushover: a person's acknowledgement cancels the exact emergency receipt,
    the cancellation is retried after a restart, and recovery cancels the replacement incident's own.
"""

import contextlib
from datetime import datetime, timedelta, timezone
from hashlib import sha256
import hmac
from http.cookies import SimpleCookie
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
from queue import Empty, Queue
import re
import secrets
import socket
import subprocess
import sys
from tempfile import TemporaryDirectory
from threading import Thread
import time
from urllib.error import HTTPError, URLError
from urllib.parse import parse_qs, quote, urlsplit
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *_):
        return None


client = build_opener(ProxyHandler({}), NoRedirect())
fixture_labels = {"alertname": "ServiceDown", "service": "notification-smoke", "severity": "critical"}
channel_events = ("firing", "resolved", "test")


def signature(secret, body):
    return "sha256=" + hmac.new(secret, body, sha256).hexdigest()


def timestamp(value):
    """An RFC 3339 time with its zone, with Go's nanoseconds cut to what Python reads."""
    value = re.sub(r"(\.\d{6})\d+", r"\1", value.replace("Z", "+00:00"))
    parsed = datetime.fromisoformat(value)
    if parsed.utcoffset() is None:
        raise ValueError("missing time zone")
    return parsed


class Receiver(BaseHTTPRequestHandler):
    """A webhook channel's endpoint: checks the signature and the version 2 payload, refuses the first
    signed request once, and keeps each accepted delivery once."""

    def do_POST(self):
        self.server.paths.add(self.path)
        if self.path not in ("/notifications", "/replacement"):
            self.send_error(404)
            return
        if self.headers.get_content_type() != "application/json":
            self.send_error(415)
            return
        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            length = 0
        if not 0 < length <= 65536:
            self.send_error(400)
            return
        body = self.rfile.read(length)
        supplied = self.headers.get("X-Beacon-Signature", "")
        if not supplied.isascii() or not hmac.compare_digest(signature(self.server.secret, body), supplied):
            self.server.rejected_signatures.put(401)
            self.send_error(401)
            return
        try:
            event = json.loads(body)
            if type(event["version"]) is not int or event["version"] != 2:
                raise ValueError("unexpected version")
            if event["event"] not in channel_events or not isinstance(event["delivery"], str) or not event["delivery"]:
                raise ValueError("unexpected delivery")
            if self.headers.get("X-Beacon-Delivery") != event["delivery"]:
                raise ValueError("the delivery header does not name the payload's delivery")
            if not isinstance(event["title"], str) or not event["title"]:
                raise ValueError("missing title")
            timestamp(event["at"])
            if event["event"] != "test":
                incident = event["alert"]
                if not isinstance(incident["id"], str) or not incident["id"] or not isinstance(incident["episode"], str):
                    raise ValueError("missing incident")
        except (AttributeError, KeyError, TypeError, ValueError):
            self.send_error(400)
            return
        delivery = event["delivery"]
        duplicate = delivery in self.server.accepted
        # Reject the first signed request. Persist nothing until returning a successful code.
        code = 503 if not self.server.rejected_first else 204
        self.server.rejected_first = True
        if code == 204 and not duplicate:
            self.server.accepted[delivery] = event
        self.send_response(code)
        self.end_headers()
        self.server.attempts.put((code, duplicate, event, body, self.path))

    def log_message(self, *_):
        pass


class PushoverReceiver(BaseHTTPRequestHandler):
    def reply(self, status, value):
        body = json.dumps(value).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        form = parse_qs(self.rfile.read(int(self.headers["Content-Length"])).decode())
        if form.get("token") != [self.server.token]:
            self.reply(401, {"status": 0})
            self.server.attempts.put(("invalid", "", False))
            return
        if self.path == "/1/messages.json":
            if form.get("user") != [self.server.user] or form.get("priority") != ["2"]:
                self.reply(400, {"status": 0})
                self.server.attempts.put(("invalid", "", False))
                return
            receipt = secrets.token_hex(15)
            self.server.receipts.add(receipt)
            self.reply(200, {"status": 1, "receipt": receipt})
            self.server.attempts.put(("sent", receipt, True))
            return
        match = re.fullmatch(r"/1/receipts/([a-f0-9]{30})/cancel\.json", self.path)
        if not match or match[1] not in self.server.receipts:
            self.reply(404, {"status": 0})
            self.server.attempts.put(("invalid", "", False))
            return
        accepted = self.server.rejected_first_cancel
        self.server.rejected_first_cancel = True
        self.reply(200, {"status": int(accepted)})
        self.server.attempts.put(("cancel", match[1], accepted))

    def do_GET(self):
        target = urlsplit(self.path)
        match = re.fullmatch(r"/1/receipts/([a-f0-9]{30})\.json", target.path)
        if match and match[1] in self.server.receipts and parse_qs(target.query).get("token") == [self.server.token]:
            self.reply(200, {"status": 1, "acknowledged": 0, "expired": 0})
            return
        self.reply(404, {"status": 0})

    def log_message(self, *_):
        pass


def request(url, *, data=None, headers=None, method=None):
    with client.open(Request(url, data=data, headers=headers or {}, method=method), timeout=4) as r:
        return r.read()


def api(base, token, path, payload=None, method=None):
    headers = {"Authorization": "Bearer " + token}
    data = None
    if payload is not None:
        headers["Content-Type"] = "application/json"
        data = json.dumps(payload).encode()
    return json.loads(request(base + "/api/v1" + path, data=data, headers=headers, method=method))


def wait_for(description, condition, seconds=20):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            if condition():
                return
        except (URLError, TimeoutError):
            pass
        time.sleep(0.2)
    raise RuntimeError(f"Timed out waiting for {description}")


def attempt(receiver, description, seconds):
    try:
        return receiver.attempts.get(timeout=seconds)
    except Empty as err:
        raise RuntimeError(f"Timed out waiting for {description}") from err


@contextlib.contextmanager
def beacon(binary, args, log_path, base_url, *, env=None):
    run_env = {**os.environ, **(env or {})}
    with log_path.open("ab") as log:
        process = subprocess.Popen([binary, "serve", *args], stdout=log, stderr=log, env=run_env)
        try:
            def ready():
                if process.poll() is not None:
                    raise RuntimeError(f"Beacon exited with code {process.returncode}")
                request(base_url + "/healthz")
                return True

            wait_for("Beacon health", ready)
            yield
        finally:
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()


def port_reservation():
    reserved = socket.socket()
    reserved.bind(("127.0.0.1", 0))
    return reserved


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def show_fixture_log(log, values):
    if not log.exists():
        return
    output = log.read_text(errors="replace")
    for value in values:
        if value:
            output = output.replace(value, "[fixture value]")
    output = re.sub(r'([?&](?:code|s)=)[^&"\s]+', r'\1[fixture link]', output)
    print(output[-6000:], file=sys.stderr)


def cookie_header(headers):
    cookies = SimpleCookie()
    for value in headers.get_all("Set-Cookie", []):
        cookies.load(value)
    return "; ".join(f"{name}={c.coded_value}" for name, c in cookies.items() if c.value)


def cli(binary, state, *args):
    return subprocess.run([binary, *args], env={**os.environ, "BEACON_DATA_DIR": str(state)},
        capture_output=True, check=True, text=True, timeout=10).stdout.strip()


def call(url, payload=None, *, headers=None, method=None):
    """A JSON request that answers its status, headers and JSON body, errors included."""
    headers = dict(headers or {})
    data = None
    if payload is not None:
        headers["Content-Type"] = "application/json"
        data = json.dumps(payload).encode()
    try:
        with client.open(Request(url, data=data, headers=headers, method=method), timeout=4) as r:
            return r.status, r.headers, json.loads(r.read() or b"null")
    except HTTPError as err:
        try:
            return err.code, err.headers, json.loads(err.read() or b"null")
        finally:
            err.close()


def owner_session(binary, state, base):
    """The owner's console session from the one-time setup link, as the console's setup page makes it: the
    session cookie and the CSRF secret its writes carry."""
    setup = cli(binary, state, "setup")
    target = urlsplit(setup)
    require(setup.startswith(base + "/workspace/setup?"), "The setup link does not open the console's setup page")
    code = parse_qs(target.query)["code"][0]
    link = base + "/api/v1/links/" + quote(code, safe="")
    status, _, info = call(link)
    require(status == 200 and info["kind"] == "setup" and info["role"] == "owner", "The setup link is not an owner's setup")
    password = secrets.token_hex(16)
    status, headers, signed_in = call(link, {"username": "fixture-owner", "password": password},
                                      headers={"Origin": base}, method="POST")
    require(status == 200 and signed_in["status"] == "signed_in" and signed_in["user"]["username"] == "fixture-owner",
            "Owner setup did not sign the owner in")
    session = cookie_header(headers)
    require(session and signed_in["csrf"], "Owner setup did not establish a console session")
    status, _, me = call(base + "/api/v1/me", headers={"Cookie": session})
    require(status == 200 and me["kind"] == "person" and me["username"] == "fixture-owner" and me["csrf"] == signed_in["csrf"],
            "The console session does not name the owner")
    return session, signed_in["csrf"]


def put_database_settings(base, admin_token, mutate_settings=None, secrets_update=None):
    headers = {"Authorization": "Bearer " + admin_token, "Content-Type": "application/json"}
    current = json.loads(request(base + "/api/v1/settings", headers=headers))
    settings_obj = current["settings"]
    if mutate_settings is not None:
        mutate_settings(settings_obj)
    payload = {"if_version": current["version"], "settings": settings_obj}
    if secrets_update is not None:
        payload["secrets"] = secrets_update
    request(base + "/api/v1/settings", data=json.dumps(payload).encode(), headers=headers, method="PUT")


def routing_only(cfg, base, vm_url):
    """Fast grouping, and no chat or phone of the bridge's own: the channel is the only way out."""
    cfg["language"] = "en"
    cfg["public_url"] = base
    cfg["victoriametrics"]["url"] = vm_url
    cfg["routing"] = {
        "group_by": ["alertname", "service"],
        "group_wait": "1s",
        "group_interval": "2m",
        "resolve_timeout": "5m",
        "routes": [],
        "inhibit": [],
    }
    quiet = {"channel": "none", "buzz": "0s", "pushover": "0s", "bark": "0s"}
    cfg["escalation"] = {"critical": dict(quiet), "warning": dict(quiet), "info": dict(quiet)}


def channel_secrets_hidden(view, values):
    text = json.dumps(view)
    return all(value not in text for value in values)


def exercise(binary, work, receiver, *, mismatched_secret=False):
    with port_reservation() as console_socket, port_reservation() as gateway_socket:
        console = f"127.0.0.1:{console_socket.getsockname()[1]}"
        gateway = f"127.0.0.1:{gateway_socket.getsockname()[1]}"
    base, gateway_base = f"http://{console}", f"http://{gateway}"
    receiver_base = f"http://127.0.0.1:{receiver.server_port}"
    endpoint = receiver_base + "/notifications"
    replacement = receiver_base + "/replacement"
    state = work / "data"
    state.mkdir()
    signing_secret = (receiver.secret + b"-mismatch" if mismatched_secret else receiver.secret).decode()
    serve_args = ["-data-dir", str(state), "-listen", console, "-gateway-listen", gateway, "-ssh-listen", "off"]
    serve_env = {"BEACON_PUBLIC_URL": base, "BEACON_LANGUAGE": "en", "BEACON_VM_URL": receiver_base}
    start = datetime.now(timezone.utc) - timedelta(seconds=1)
    rules = []

    def report(ends_at):
        post = {
            "labels": fixture_labels,
            "annotations": {"summary": "Notification smoke test"},
            "startsAt": start.isoformat(),
            "endsAt": ends_at.isoformat(),
        }
        request(
            gateway_base + "/api/v2/alerts",
            data=json.dumps([post]).encode(),
            headers={"Content-Type": "application/json", "Authorization": "Bearer " + rules[0]},
        )

    log = work / "beacon.log"
    with beacon(binary, serve_args, log, base, env=serve_env):
        rules.append(cli(binary, state, "config", "rules-token"))
        admin_token = cli(binary, state, "token", "create", "notification-admin", "-scopes", "accounts:write,config:write")
        read_token = cli(binary, state, "token", "create", "notification-smoke", "-scopes", "status:read")
        put_database_settings(base, admin_token, lambda cfg: routing_only(cfg, base, receiver_base))
        channel = api(base, admin_token, "/notification-channels", {
            "name": "Notification smoke", "type": "webhook", "default": True,
            "secrets": {"url": endpoint, "signing_secret": signing_secret},
        })
        channel_id = channel["id"]
        require(channel["type"] == "webhook" and channel["default"] and channel["settings"] == {} and
                sorted(channel["secrets_set"]) == ["signing_secret", "url"] and channel["pending"] == 0,
                "The new channel did not keep its address and signing secret as secrets")
        require(channel_secrets_hidden(channel, (endpoint, signing_secret)), "The channel showed a secret value")
        require(receiver.rejected_signatures.empty() and receiver.attempts.empty(), "Saving the channel sent a notification")

        def channel_view():
            return api(base, read_token, f"/notification-channels/{channel_id}")

        report(start + timedelta(minutes=10))
        if mismatched_secret:
            try:
                rejected = receiver.rejected_signatures.get(timeout=20)
            except Empty as err:
                raise RuntimeError("The receiver did not observe the rejected signature") from err
            require(rejected == 401, "The receiver accepted the wrong signing secret")

            def rejection_shown():
                view = channel_view()
                return view["pending"] >= 1 and view.get("last_error") == "webhook: HTTP 401"

            wait_for("the rejected delivery on the channel", rejection_shown)
            require(channel_secrets_hidden(channel_view(), (endpoint, signing_secret)),
                    "The channel's error showed its address or secret")
            require(receiver.attempts.empty(), "A delivery was accepted with the wrong signing secret")
            print("A mismatched signing secret was accepted as a setting, then the receiver's HTTP 401 showed on the channel.",
                  flush=True)
            return

        code, duplicate, first, first_body, _ = attempt(receiver, "the first signed firing", 30)
        refused_at = time.monotonic()
        require(code == 503 and not duplicate and first["event"] == "firing", "Expected the first firing to be refused")
        group, episode = first["alert"]["id"], first["alert"]["episode"]
        require(re.fullmatch(r"[0-9a-f]{12}", group) and re.fullmatch(r"[0-9a-f]{16}", episode),
                "Missing incident or episode ID")
        wait_for("the refusal on the channel", lambda: channel_view().get("last_error") == "webhook: HTTP 503")
        report(start)

        def resolved_in_beacon():
            alert = api(base, read_token, f"/alerts/{group}")["alert"]
            return alert["status"] == "resolved" and alert["episode"] == episode

        wait_for("the resolved incident to be recorded before restart", resolved_in_beacon)
        print("Receiver refused a signed firing; Beacon recorded recovery before restart.", flush=True)

    deliveries = {}
    with beacon(binary, serve_args, log, base, env=serve_env):
        while "firing" not in deliveries or "resolved" not in deliveries:
            code, duplicate, event, raw, path = attempt(receiver, "the firing retry and the recovery", 100)
            require(code == 204 and not duplicate and path == "/notifications" and event["event"] in ("firing", "resolved") and
                    event["event"] not in deliveries, "Expected one accepted firing and one accepted recovery")
            deliveries[event["event"]] = (event, raw, time.monotonic())
        retry, raw, retried_at = deliveries["firing"]
        resolved, _, recovered_at = deliveries["resolved"]
        require(retry["delivery"] == first["delivery"], "Retry changed the firing delivery ID")
        require(raw == first_body, "Retry changed the signed firing payload")
        elapsed = retried_at - refused_at
        require(elapsed >= 55, "Failed delivery retried before the one-minute retry interval")
        print(f"Firing retry accepted after {elapsed:.1f}s with the same delivery ID and payload.", flush=True)
        require(retried_at < recovered_at, "The channel delivered the recovery before the retried firing it ends")
        require(timestamp(retry["at"]) <= timestamp(resolved["at"]), "The recovery is dated before the firing it ends")
        require(resolved["delivery"] != first["delivery"], "Recovery reused the firing delivery ID")
        # The incident's page, which the console opens once the recipient signs in.
        incident_path = f"/console/alerts/{group}/episodes/{episode}"
        incident_url = f"{base}/workspace/sign-in?next={quote(incident_path, safe='')}"
        for event in (first, retry, resolved):
            incident = event["alert"]
            require(incident["id"] == group and incident["episode"] == episode, "Delivery changed incident or episode")
            require(incident["severity"] == "critical" and incident["service"] == fixture_labels["service"] and
                    "Notification smoke test" in event["title"], "Wrong incident details")
            require(incident["url"] == incident_url, "Notification must link to the incident through sign-in")
        target = urlsplit(incident_url)
        require(parse_qs(target.query).get("next") == [incident_path], "The sign-in link must name the incident page")
        headers = {"Content-Type": "application/json", "X-Beacon-Signature": signature(receiver.secret, raw),
                   "X-Beacon-Delivery": retry["delivery"]}
        request(endpoint, data=raw, headers=headers)
        code, duplicate, _, _, _ = attempt(receiver, "local duplicate replay", 5)
        require(code == 204 and duplicate and len(receiver.accepted) == 2, "Receiver processed an already accepted delivery again")
        try:
            request(endpoint, data=raw + b" ", headers=headers)
        except HTTPError as err:
            require(err.code == 401, "Receiver returned the wrong status for a modified signed body")
        else:
            raise RuntimeError("Receiver accepted a modified signed body")

        def delivered():
            view = channel_view()
            return view["pending"] == 0 and not view.get("last_error")

        wait_for("the channel to have nothing pending", delivered)
        print("Signed firing and recovery passed across restart with matching incident links and idempotent acceptance.",
              flush=True)

    with beacon(binary, serve_args, log, base, env=serve_env):
        require(api(base, read_token, f"/alerts/{group}")["alert"]["status"] == "resolved", "Restart reopened the incident")
        view = channel_view()
        require(view["pending"] == 0 and not view.get("last_error") and channel_secrets_hidden(view, (endpoint, signing_secret)),
                "Restart brought back a delivered notice or an error")
        result = api(base, admin_token, f"/notification-channels/{channel_id}/test", {}, method="POST")
        require(result["ok"] is True and not result.get("error"), "The channel's test did not reach the receiver")
        code, duplicate, test, _, path = attempt(receiver, "the channel's test", 5)
        require(code == 204 and not duplicate and test["event"] == "test" and path == "/notifications",
                "The receiver did not accept the signed test")
        changed = api(base, admin_token, f"/notification-channels/{channel_id}", {
            "name": "Notification smoke", "default": True, "secrets": {"url": replacement},
        }, method="PUT")
        require(sorted(changed["secrets_set"]) == ["signing_secret", "url"] and
                channel_secrets_hidden(changed, (replacement, signing_secret)),
                "Changing the address lost the signing secret or showed a secret")
        time.sleep(6)
        require("/replacement" not in receiver.paths and receiver.attempts.empty(),
                "Beacon contacted the new address without an alert or a test")
        result = api(base, admin_token, f"/notification-channels/{channel_id}/test", {}, method="POST")
        require(result["ok"] is True, "The test of the changed address failed")
        code, _, test, _, path = attempt(receiver, "the test at the changed address", 5)
        require(code == 204 and test["event"] == "test" and path == "/replacement",
                "The test did not reach the changed address with the kept signing secret")
    print("The channel kept nothing pending across restart; its test reached the address, and a changed address "
          "heard nothing until it was tested.", flush=True)


def main(binary):
    with TemporaryDirectory(prefix="beacon-notifications-") as tmp, HTTPServer(("127.0.0.1", 0), Receiver) as receiver:
        work = Path(tmp)
        receiver.secret = secrets.token_hex(32).encode()
        receiver.attempts = Queue()
        receiver.rejected_signatures = Queue()
        receiver.accepted = {}
        receiver.paths = set()
        receiver.rejected_first = False
        thread = Thread(target=receiver.serve_forever, daemon=True)
        thread.start()
        try:
            mismatch = work / "mismatch"
            mismatch.mkdir()
            exercise(binary, mismatch, receiver, mismatched_secret=True)
            exercise(binary, work, receiver)
        except Exception:
            for log in (work / "beacon.log", work / "mismatch/beacon.log"):
                show_fixture_log(log, (receiver.secret.decode(),))
            raise
        finally:
            receiver.shutdown()
            thread.join()


def acknowledge_as_owner(binary, state, base, incident):
    """The owner acknowledges the incident in the console: its session, through REST."""
    cookie, csrf = owner_session(binary, state, base)
    group, episode = incident["id"], incident["episode"]
    status, _, detail = call(base + f"/api/v1/alerts/{group}", headers={"Cookie": cookie})
    require(status == 200 and detail["alert"]["episode"] == episode and detail["alert"]["status"] == "firing",
            "The owner's console did not show the firing incident")
    ack = base + f"/api/v1/alerts/{group}/ack"
    status, _, refused = call(ack, {}, headers={"Cookie": cookie, "Origin": base}, method="POST")
    require(status == 403 and refused["code"] == "auth.csrf", "An acknowledgement without the CSRF secret was not refused")
    status, _, acked = call(ack, {}, headers={"Cookie": cookie, "Origin": base, "X-CSRF-Token": csrf}, method="POST")
    require(status == 200 and acked["episode"] == episode and acked["ack"]["by"] == "fixture-owner" and
            acked["ack"]["via"] == "console", "Beacon did not confirm the human acknowledgement")


def exercise_pushover(binary, work, receiver):
    with port_reservation() as console_socket, port_reservation() as gateway_socket:
        console = f"127.0.0.1:{console_socket.getsockname()[1]}"
        gateway = f"127.0.0.1:{gateway_socket.getsockname()[1]}"
    base, gateway_base = f"http://{console}", f"http://{gateway}"
    receiver_base = f"http://127.0.0.1:{receiver.server_port}"
    state = work / "data"
    state.mkdir()
    serve_args = ["-data-dir", str(state), "-listen", console, "-gateway-listen", gateway, "-ssh-listen", "off"]
    serve_env = {"BEACON_PUBLIC_URL": base, "BEACON_LANGUAGE": "en", "BEACON_VM_URL": "http://127.0.0.1:1"}
    rules = []

    def report(start, firing):
        post = {
            "labels": fixture_labels,
            "annotations": {"summary": "Phone cancellation smoke test"},
            "startsAt": start.isoformat(),
            "endsAt": (start + timedelta(minutes=10) if firing else start).isoformat(),
        }
        request(gateway_base + "/api/v2/alerts", data=json.dumps([post]).encode(),
                headers={"Content-Type": "application/json", "Authorization": "Bearer " + rules[0]})

    def current():
        data = json.loads(request(base + "/api/v1/alerts?state=all", headers=headers))
        return next((a for a in data["alerts"] if a.get("service") == fixture_labels["service"]), {})

    log = work / "beacon.log"
    with beacon(binary, serve_args, log, base, env=serve_env):
        rules.append(cli(binary, state, "config", "rules-token"))
        admin_token = cli(binary, state, "token", "create", "phone-admin", "-scopes", "accounts:write,config:write")

        def configure_pushover(cfg):
            cfg["language"] = "en"
            cfg["public_url"] = base
            cfg["victoriametrics"]["url"] = "http://127.0.0.1:1"
            cfg["routing"] = {
                "group_by": ["alertname", "service"],
                "group_wait": "1s",
                "group_interval": "1s",
                "resolve_timeout": "5m",
                "routes": [],
                "inhibit": [],
            }
            cfg["pushover"] = {"api": receiver_base, "retry": "30s", "expire": "10m"}
            cfg["escalation"] = None

        put_database_settings(base, admin_token, configure_pushover, {
            "pushover_token": receiver.token,
            "pushover_user_key": receiver.user,
        })

        token = cli(binary, state, "token", "create", "phone-smoke", "-scopes", "status:read")
        headers = {"Authorization": "Bearer " + token}
        start = datetime.now(timezone.utc) - timedelta(seconds=1)
        report(start, True)
        kind, first_receipt, accepted = attempt(receiver, "the original emergency", 25)
        require(kind == "sent" and accepted, "The receiver did not accept the original emergency")
        wait_for("the original emergency in the console", lambda: current().get("pushover_at") is not None)
        first = current()
        acknowledge_as_owner(binary, state, base, first)
        require(current().get("ack", {}).get("by") == "fixture-owner", "The named owner did not take ownership")
        require(attempt(receiver, "the refused cancellation", 25) == ("cancel", first_receipt, False),
                "The first cancellation did not address the exact original receipt")
        refused_at = time.monotonic()
        pending = current()
        require(pending.get("pushover_cancellation") == "pending" and first_receipt not in json.dumps(pending),
                "The pending cancellation was missing or exposed the receipt")
        print("Pushover refused the receipt cancellation after a named owner acknowledged.", flush=True)
        report(start, False)
        wait_for("the first episode to resolve", lambda: current().get("status") == "resolved")

    with beacon(binary, serve_args, log, base, env=serve_env):
        new_start = datetime.now(timezone.utc) - timedelta(seconds=1)
        report(new_start, True)
        kind, new_receipt, accepted = attempt(receiver, "the replacement emergency", 25)
        require(kind == "sent" and accepted and new_receipt != first_receipt, "Expected a separate replacement emergency")

        def replacement_saved():
            incident = current()
            return (incident.get("id") == first["id"] and incident.get("episode") != first["episode"] and
                    incident.get("status") == "firing" and incident.get("pushover_at") is not None)

        # The receiver can accept a page before Beacon finishes saving the replacement incident.
        wait_for("the replacement incident and its emergency to be saved", replacement_saved)
        next_incident = current()
        require(next_incident["id"] == first["id"] and next_incident["episode"] != first["episode"] and
                next_incident["status"] == "firing" and not next_incident.get("ack"),
                "The replacement emergency did not belong to a fresh episode of the same alert group")
        require(attempt(receiver, "the retained receipt cancellation after restart", 105) == ("cancel", first_receipt, True),
                "The retained cancellation did not address only the original receipt")
        require(time.monotonic() - refused_at >= 55, "Pushover cancellation retried before the backoff")
        replacement = current()
        require(replacement["episode"] == next_incident["episode"] and replacement["status"] == "firing" and
                not replacement.get("pushover_cancellation"),
                "Cancelling the old emergency changed the new incident")
        print("Pushover accepted the original receipt cancellation after restart while the replacement stayed firing.", flush=True)
        report(new_start, False)
        require(attempt(receiver, "the replacement receipt to be cancelled on recovery", 25) == ("cancel", new_receipt, True),
                "Resolution did not cancel the replacement incident's own receipt")
        wait_for("confirmed cancellation on the resolved incident", lambda:
                 current().get("status") == "resolved" and current().get("pushover_cancellation") == "confirmed")
        print("Rule recovery cancelled the replacement incident's separate receipt.", flush=True)


def pushover_main(binary):
    with TemporaryDirectory(prefix="beacon-phone-cancellation-") as tmp, HTTPServer(("127.0.0.1", 0), PushoverReceiver) as receiver:
        work = Path(tmp)
        receiver.token, receiver.user = (secrets.token_hex(15) for _ in range(2))
        receiver.attempts = Queue()
        receiver.receipts = set()
        receiver.rejected_first_cancel = False
        thread = Thread(target=receiver.serve_forever, daemon=True)
        thread.start()
        try:
            exercise_pushover(binary, work, receiver)
        except Exception:
            show_fixture_log(work / "beacon.log", (receiver.token, receiver.user, *receiver.receipts))
            raise
        finally:
            receiver.shutdown()
            thread.join()


if __name__ == "__main__":
    if len(sys.argv) not in (2, 3) or (len(sys.argv) == 3 and sys.argv[2] != "--pushover-cancellation"):
        sys.exit("usage: python3 deploy/smoke-notification-webhook.py /path/to/beacon [--pushover-cancellation]")
    binary = Path(sys.argv[1]).resolve(strict=True)
    if len(sys.argv) == 3:
        pushover_main(binary)
    else:
        main(binary)
