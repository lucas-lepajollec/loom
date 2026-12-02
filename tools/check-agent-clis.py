#!/usr/bin/env python3
"""Exercise the local CLI protocol handshakes with disposable homes and no model turns."""
import argparse
import json
import os
from pathlib import Path
import selectors
import shutil
import signal
import subprocess
import sys
import tempfile
import time

PROBES = {
    "claude": (
        ["-p", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json",
         "--permission-prompts", "host", "--permission-prompt-tool", "stdio"],
        {"type": "control_request", "request_id": "loom-test", "request": {"subtype": "initialize"}},
    ),
    "codex": (
        ["app-server", "--stdio"],
        {"id": 1, "method": "initialize", "params": {"clientInfo": {"name": "loom", "version": "1"}}},
    ),
    "agy": (
        ["acp", "--disable-telemetry"],
        {"jsonrpc": "2.0", "id": 1, "method": "initialize",
         "params": {"protocolVersion": 1, "clientCapabilities": {}}},
    ),
}


def validate(name, frame):
    if name == "claude":
        response = frame.get("response", {})
        if response.get("request_id") != "loom-test":
            return False
        return response.get("subtype") == "success" and {"models", "commands", "current_permission_mode"} <= response.get("response", {}).keys()
    if frame.get("id") != 1:
        return False
    result = frame.get("result", {})
    if name == "codex":
        return isinstance(result.get("userAgent"), str)
    return result.get("protocolVersion") == 1 and isinstance(result.get("agentCapabilities"), dict)


def check(name):
    exe = shutil.which(name)
    if not exe:
        raise RuntimeError("executable missing")
    args, request = PROBES[name]
    with tempfile.TemporaryDirectory(prefix="loom-cli-check-") as home:
        env = {"HOME": home, "XDG_DATA_HOME": home, "XDG_CONFIG_HOME": home, "PATH": os.environ["PATH"],
               "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1", "DISABLE_AUTOUPDATER": "1", "TERM": "dumb"}
        version = subprocess.run([exe, "--version"], env=env, cwd=home, stdout=subprocess.PIPE,
                                 stderr=subprocess.DEVNULL, check=True, timeout=8, text=True).stdout.strip()
        proc = subprocess.Popen([exe, *args], env=env, cwd=home, start_new_session=True,
                                stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        try:
            proc.stdin.write(json.dumps(request).encode() + b'\n')
            proc.stdin.flush()
            deadline = time.monotonic() + 15
            buffer = b""
            with selectors.DefaultSelector() as selector:
                selector.register(proc.stdout, selectors.EVENT_READ)
                while time.monotonic() < deadline:
                    if not selector.select(max(0, deadline - time.monotonic())):
                        break
                    chunk = os.read(proc.stdout.fileno(), 65536)
                    if not chunk:
                        break
                    buffer += chunk
                    if len(buffer) > 4 * 1024 * 1024:
                        raise ValueError("protocol frame too large")
                    while b'\n' in buffer:
                        line, buffer = buffer.split(b'\n', 1)
                        if validate(name, json.loads(line)):
                            return version
            raise RuntimeError("expected initialization contract unavailable")
        finally:
            proc.stdin.close()
            try:
                os.killpg(proc.pid, signal.SIGTERM)
                proc.wait(timeout=2)
            except subprocess.TimeoutExpired:
                os.killpg(proc.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            proc.wait()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", action="append", choices=PROBES)
    baselines = json.loads((Path(__file__).resolve().parents[1] / "internal/loom/nativeagent/compatibility.json").read_text())
    failed = False
    for cli in parser.parse_args().cli or PROBES:
        try:
            version = check(cli)
            baseline = baselines["antigravity" if cli == "agy" else cli]
            if baseline not in [word.removeprefix("v") for word in version.split()]:
                raise RuntimeError(f"initialization OK, installed {version}, tested {baseline}; review adapter compatibility")
            print(f"{cli}: {version} — initialization OK", flush=True)
        except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as err:
            print(f"{cli}: {err}", file=sys.stderr)
            failed = True
    sys.exit(1 if failed else 0)
