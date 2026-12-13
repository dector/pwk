"""Run the experimental PWK server and its foreground TUI together."""

import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import sys
import time
from urllib.error import URLError
from urllib.request import build_opener, ProxyHandler

ROOT = Path(__file__).resolve().parents[1]
ADDRESS = ("127.0.0.1", 10790)
HEALTH_URL = f"http://{ADDRESS[0]}:{ADDRESS[1]}/health"
LOG = ROOT / ".pwk/moejs/server.log"


def wait_for_server(server):
    http = build_opener(ProxyHandler({}))
    deadline = time.monotonic() + 120  # The first run may compile the Go host.
    while time.monotonic() < deadline:
        if server.poll() is not None:
            raise RuntimeError(f"server:2 exited (status {server.returncode})")
        try:
            with http.open(HEALTH_URL, timeout=1) as response:
                if json.load(response) == {"status": "ok"}:
                    return
        except (URLError, OSError, ValueError):
            pass
        time.sleep(0.2)
    raise RuntimeError("server:2 did not become ready within 120 seconds")


def stop_server(server):
    # ror and go run both have descendants. Signal the entire group we started,
    # not the foreground TUI or a server from another terminal.
    try:
        os.killpg(server.pid, signal.SIGTERM)
    except ProcessLookupError:
        pass
    try:
        server.wait(timeout=10)
    except subprocess.TimeoutExpired:
        try:
            os.killpg(server.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        server.wait()


def run():
    try:
        with socket.create_connection(ADDRESS, timeout=0.5):
            print("next: port 10790 is already in use; stop that server or run ror ui:2", file=sys.stderr)
            return 1
    except ConnectionRefusedError:
        pass

    LOG.parent.mkdir(parents=True, exist_ok=True)
    print(f"Starting server:2. Log: {LOG.relative_to(ROOT)}", file=sys.stderr, flush=True)
    with LOG.open("w") as log:
        server = subprocess.Popen(["ror", "server:2"], cwd=ROOT, stdin=subprocess.DEVNULL,
                                  stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
        try:
            wait_for_server(server)
            result = subprocess.run(["ror", "ui:2"], cwd=ROOT)
            return result.returncode if result.returncode >= 0 else 128 - result.returncode
        finally:
            stop_server(server)


def terminate(signum, _frame):
    raise SystemExit(128 + signum)


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, terminate)
    try:
        sys.exit(run())
    except KeyboardInterrupt:
        sys.exit(130)
    except (OSError, RuntimeError) as error:
        print(f"next: {error}. Server log: {LOG.relative_to(ROOT)}", file=sys.stderr)
        sys.exit(1)
