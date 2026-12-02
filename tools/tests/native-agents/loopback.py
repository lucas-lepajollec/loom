#!/usr/bin/env python3
"""Exercise installed Claude and Codex through Loom against a local deterministic provider."""
import argparse
import json
import os
from pathlib import Path
import shlex
import shutil
import signal
import socket
import subprocess
import tempfile
import threading
import time
import urllib.error
import urllib.request
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


def new_id():
    return str(uuid.uuid4())


class Provider(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def send_stream(self, frames):
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for value in frames:
            self.wfile.write(("event: " + value["type"] + "\ndata: " + json.dumps(value) + "\n\n").encode())
        self.wfile.flush()

    def do_POST(self):
        size = int(self.headers.get("Content-Length", "0"))
        request = json.loads(self.rfile.read(size) or b"{}")
        path = self.path.split("?")[0]
        if path.endswith(("/messages", "/responses")) and self.server.hold_turn:
            self.server.request_started.set()
            self.server.release_request.wait(25)
            return
        if path.endswith("/messages") and self.server.challenge == "claude":
            self.server.challenge = ""
            # One normal file edit inside the disposable work folder.
            self.send_stream([
                {"type":"message_start","message":{"id":"msg_"+new_id(),"type":"message","role":"assistant",
                 "content":[],"model":"claude-sonnet-4-6","usage":{"input_tokens":1,"output_tokens":0}}},
                {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_fixture",
                 "name":"Write","input":{}}},
                {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta",
                 "partial_json":json.dumps({"file_path":self.server.sentinel,"content":"should be denied"})}},
                {"type":"content_block_stop","index":0},{"type":"message_delta","delta":{"stop_reason":"tool_use"},
                 "usage":{"output_tokens":2}},{"type":"message_stop"}])
        elif path.endswith("/responses") and self.server.challenge == "codex":
            self.server.challenge = ""
            names = [tool.get("name") for tool in request.get("tools", [])]
            if "exec_command" in names:
                name, args = "exec_command", {"cmd":"touch denied-codex","sandbox_permissions":"require_escalated",
                                              "justification":"Allow the temporary fixture to create a file?"}
            else:
                name, args = "shell_command", {"command":"touch denied-codex","sandbox_permissions":"require_escalated",
                                               "justification":"Allow the temporary fixture to create a file?"}
            call={"type":"function_call","name":name,"id":"fc_"+new_id(),"call_id":"call_"+new_id(),
                  "arguments":json.dumps(args)}
            self.send_stream([{"type":"response.created","response":{"id":"resp_"+new_id(),"status":"in_progress"}},
                              {"type":"response.output_item.added","output_index":0,"item":{**call,"arguments":""}},
                              {"type":"response.output_item.done","output_index":0,"item":call},
                              {"type":"response.completed","response":{"id":"resp_"+new_id(),"status":"completed","output":[call]}}])
        elif path.endswith("/messages"):
            msg = {"id": "msg_" + new_id(), "type": "message", "role": "assistant", "model": "claude-sonnet-4-6",
                   "content": [], "stop_reason": None, "usage": {"input_tokens": 1, "output_tokens": 0}}
            self.send_stream([
                {"type": "message_start", "message": msg},
                {"type": "content_block_start", "index": 0, "content_block": {"type": "text", "text": ""}},
                {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "Loopback reply"}},
                {"type": "content_block_stop", "index": 0},
                {"type": "message_delta", "delta": {"stop_reason": "end_turn", "stop_sequence": None},
                 "usage": {"output_tokens": 2}}, {"type": "message_stop"}])
        elif path.endswith("/responses"):
            item = {"type": "message", "id": "msg_" + new_id(), "role": "assistant", "content": []}
            response = {"id": "resp_" + new_id(), "object": "response", "model": "loom-test", "output": []}
            content = [{"type": "output_text", "text": "Loopback reply", "annotations": []}]
            self.send_stream([
                {"type": "response.created", "response": {**response, "status": "in_progress"}},
                {"type": "response.output_item.added", "output_index": 0, "item": item},
                {"type": "response.content_part.added", "output_index": 0, "content_index": 0,
                 "item_id": item["id"], "part": {**content[0], "text": ""}},
                {"type": "response.output_text.delta", "output_index": 0, "content_index": 0,
                 "item_id": item["id"], "delta": "Loopback reply"},
                {"type": "response.output_item.done", "output_index": 0, "item": {**item, "content": content}},
                {"type": "response.completed", "response": {**response, "status": "completed",
                 "output": [{**item, "content": content}], "usage": {"input_tokens": 1, "output_tokens": 2, "total_tokens": 3}}}])
        else:
            self.send_error(404)


def check(binary, providers, terminals=False):
    with tempfile.TemporaryDirectory(prefix="loom-native-provider-") as root:
        base = Path(root)
        bin_dir = base / "bin"
        home = base / "home"
        project = base / "project"
        project.mkdir()
        bin_dir.mkdir()
        (home / ".codex").mkdir(parents=True)
        provider = ThreadingHTTPServer(("127.0.0.1", 0), Provider)
        provider.challenge = ""
        provider.hold_turn = False
        provider.request_started = threading.Event()
        provider.release_request = threading.Event()
        provider.sentinel = str(project / "denied-claude")
        threading.Thread(target=provider.serve_forever, daemon=True).start()
        address = "http://127.0.0.1:" + str(provider.server_address[1])
        (home / ".codex/config.toml").write_text(
            'approval_policy="on-request"\nsandbox_mode="read-only"\nmodel_provider="loopback"\nmodel="loom-test"\n[model_providers.loopback]\n'
            'name="Loom fixture"\nwire_api="responses"\nrequires_openai_auth=false\nbase_url="' + address + '/v1"\n')
        for cli in providers:
            real = shutil.which(cli)
            if not real:
                raise RuntimeError(cli + " missing")
            script = bin_dir / cli
            script.write_text("#!/bin/sh\nexport NO_PROXY=127.0.0.1,localhost\n"
                              "export HTTPS_PROXY=http://127.0.0.1:1 HTTP_PROXY=http://127.0.0.1:1 ALL_PROXY=http://127.0.0.1:1\n"
                              "export DISABLE_AUTOUPDATER=1 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1\n"
                              "export ANTHROPIC_BASE_URL=" + shlex.quote(address) + " ANTHROPIC_API_KEY=loopback-fixture\n"
                              "exec " + shlex.quote(real) + ' "$@"\n')
            script.chmod(0o700)
        if terminals:
            for name in ("pi", "opencode", "gemini", "grok", "dsh", "omp", "copilot", "jcode"):
                executable = shutil.which(name)
                if executable:
                    wrapper = bin_dir / name
                    wrapper.write_text("#!/bin/sh\nexport HTTPS_PROXY=http://127.0.0.1:1 HTTP_PROXY=http://127.0.0.1:1 ALL_PROXY=http://127.0.0.1:1\n"
                                       "export OPENCODE_DISABLE_MODELS_FETCH=1 OPENCODE_DISABLE_AUTOUPDATE=1 PI_OFFLINE=1\n"
                                       "exec "+shlex.quote(executable)+' "$@"\n')
                    wrapper.chmod(0o700)
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        env = {"HOME": str(home), "PATH": str(bin_dir) + ":" + os.environ["PATH"], "LOOM_HOME": str(base/"loom"),
               "LOOM_WEB_HOST": "127.0.0.1", "LANG": "C.UTF-8"}
        def boot():
            return subprocess.Popen([binary, "web", str(port)], cwd=root, env=env, start_new_session=True,
                                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

        server = boot()
        url = "http://127.0.0.1:" + str(port)

        def api(path, body=None):
            data = None if body is None else json.dumps(body).encode()
            req = urllib.request.Request(url + path, data=data, headers={"Content-Type": "application/json"})
            with urllib.request.urlopen(req, timeout=5) as reply:
                return json.load(reply)

        def wait(predicate, label):
            deadline = time.monotonic() + 45
            while time.monotonic() < deadline:
                if predicate():
                    return
                time.sleep(.15)
            raise RuntimeError("timeout: " + label)

        def ping():
            try:
                return bool(api("/api/ping"))
            except OSError:
                return False

        routes = []
        try:
            wait(ping, "Loom startup")
            for cli in providers:
                session = api("/api/agents/native", {"id": new_id(), "provider": cli, "dir": str(project)})["session"]
                route = "/api/agents/native/" + session["id"]
                routes.append(route)
                journal = []
                cursor = 0

                def observe(predicate):
                    nonlocal cursor
                    page = api(route + "?cursor=" + str(cursor))
                    cursor = page["cursor"]
                    journal.extend(page["events"])
                    errors = [e.get("text") for e in journal if e["kind"] == "error"]
                    if errors:
                        raise RuntimeError(cli + " reported: " + str(errors[-1])[:500])
                    return predicate(journal)

                wait(lambda: observe(lambda rows: any(e.get("key") == "ready" for e in rows)), cli + " ready")
                for i in [1, 2]:
                    if i == 2:
                        provider.challenge = cli
                    api(route, {"id": new_id(), "kind": "send", "text": "Return the local test message."})
                    if i == 2:
                        wait(lambda: observe(lambda rows: any(e["kind"] == "request" for e in rows)), cli + " approval")
                        question = next(e for e in reversed(journal) if e["kind"] == "request")
                        # A web-server restart must reconnect to the worker owning the pending request.
                        server.terminate()
                        server.wait(timeout=10)
                        server = boot()
                        wait(ping, "web restart")
                        deny = next(o["id"] for o in question["options"] if o["id"] in {"deny", "decline", "cancel"})
                        api(route, {"id":new_id(), "kind":"answer", "key":question["key"], "text":deny})
                    wait(lambda: observe(lambda rows: sum(e["kind"] == "end" for e in rows) >= i), cli + " completion")
                # Terminate the CLI, reopen its exact saved thread and submit another real turn.
                api(route, {"id":new_id(), "kind":"close"})
                wait(lambda: not api(route + "?cursor=" + str(cursor))["live"], cli + " closed")
                api(route, {"id":new_id(), "kind":"resume"})
                def resumed(rows):
                    states=[e["key"] for e in rows if e["kind"]=="state"]
                    return "stopped" in states and states[-1]=="ready"
                wait(lambda: observe(resumed), cli + " resumed")
                api(route, {"id":new_id(), "kind":"send", "text":"Confirm the resumed thread."})
                wait(lambda: observe(lambda rows: sum(e["kind"]=="end" for e in rows)==3), cli+" resumed turn")
                assert sum(e["kind"] == "user" for e in journal) == 3, cli
                assert any("Loopback reply" in e.get("text", "") for e in journal if e["kind"] in {"delta","replace","assistant"}), cli
                assert len({e["text"] for e in journal if e["kind"] == "identity"}) == 1, cli
                assert not (project / ("denied-"+cli)).exists(), cli
                native_id = next(e["text"] for e in journal if e["kind"] == "identity")
                folder = home / (".claude/projects" if cli == "claude" else ".codex/sessions")
                exports = list(folder.rglob("*" + native_id + ".jsonl"))
                assert len(exports) == 1, (cli, "missing or ambiguous disposable transcript")
                req = urllib.request.Request(url+"/api/agents/native/transcript", data=exports[0].read_bytes(),
                                             headers={"Content-Type":"application/x-ndjson"})
                try:
                    with urllib.request.urlopen(req,timeout=10) as response:
                        snapshot = json.load(response)
                except urllib.error.HTTPError as error:
                    raise RuntimeError(f"{cli} archive import: {error.read(512).decode()}") from error
                assert snapshot["session"]["archive"] and snapshot["events"] >= 6, cli
                archive = api("/api/agents/native/"+snapshot["session"]["id"])["events"]
                assert any(e.get("text")=="Confirm the resumed thread." for e in archive), cli
                provider.request_started.clear()
                provider.release_request.clear()
                provider.hold_turn = True
                try:
                    api(route, {"id":new_id(), "kind":"send", "text":"Wait for cancellation."})
                    assert provider.request_started.wait(10), (cli, "request did not reach provider")
                    api(route, {"id":new_id(), "kind":"interrupt"})
                    # Cancellation must complete while upstream is still silent.
                    wait(lambda: observe(lambda rows: sum(e["kind"]=="end" for e in rows)==4), cli+" interrupt")
                finally:
                    provider.hold_turn = False
                    provider.release_request.set()
                api(route, {"id":new_id(), "kind":"send", "text":"Reply after interruption."})
                wait(lambda: observe(lambda rows: sum(e["kind"]=="end" for e in rows)==5), cli+" after interrupt")
                print("PASS", cli, "five turns, live refusal across web restart, worker resume, JSONL import, active turn interrupted and next turn completed", flush=True)
            if terminals:
                profiles = api("/api/agents/native")["profiles"]
                for profile in profiles:
                    if profile["conversation"] or not profile["available"]:
                        continue
                    cli = profile["id"]
                    sid = new_id()
                    api("/api/agents/native", {"id":sid, "provider":cli, "dir":str(project)})
                    route = "/api/agents/native/"+sid
                    routes.append(route)
                    wait(lambda: any(e.get("key")=="terminal" for e in api(route)["events"]),cli+" interactive worker")
                    spec = shlex.split(api(route+"?attach=1")["command"])
                    socket_name = spec[spec.index("-L")+1]
                    def rendered():
                        result = subprocess.run(["tmux","-L",socket_name,"capture-pane","-p","-t",sid+":0.0"],
                                                stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, env=env)
                        if result.returncode and not api(route)["live"]:
                            reason = [e.get("text") for e in api(route)["events"] if e["kind"]=="error"]
                            raise RuntimeError(f"{cli} exited before painting terminal: {reason}")
                        return result.returncode==0 and bool(result.stdout.strip())
                    wait(rendered,cli+" rendered terminal")
                    assert api(route)["live"], cli
                    api(route, {"id":new_id(),"kind":"close"})
                    wait(lambda: not api(route)["live"],cli+" closed terminal")
                    routes.remove(route)
                    print("PASS",cli,"installed interactive CLI rendered in its own tmux pane and closed",flush=True)
        finally:
            for route in routes:
                try:
                    api(route, {"id": new_id(), "kind": "close"})
                except OSError:
                    pass
            server.send_signal(signal.SIGTERM)
            try:
                server.wait(timeout=8)
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait()
            provider.shutdown()
            provider.server_close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--loom", default="bin/loom")
    parser.add_argument("--terminals", action="store_true", help="also open installed terminal-only profiles in a disposable HOME")
    parser.add_argument("providers", nargs="*", default=["claude", "codex"])
    args = parser.parse_args()
    if any(p not in ("claude", "codex") for p in args.providers):
        parser.error("supported providers: claude codex")
    check(str(Path(args.loom).resolve()), args.providers, args.terminals)
