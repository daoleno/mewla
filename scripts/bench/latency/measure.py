"""Measure one isolated Mewla daemon per binary; see run.sh."""

import argparse
import json
import os
import shutil
import signal
import socket
import statistics
import subprocess
import sys
import time
import urllib.request

PRE_TOOL_USE = json.dumps({
    "hook_event_name": "PreToolUse", "session_id": "latency-bench",
    "transcript_path": "/nonexistent", "cwd": "/", "tool_name": "Bash",
    "tool_input": {"command": "true"},
}).encode()


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def pct(values, p):
    values = sorted(values)
    return values[min(len(values) - 1, max(0, round(p / 100 * len(values)) - 1))]


class Daemon:
    def __init__(self, binary, root, fixture):
        self.binary, self.root = binary, root
        self.home = os.path.join(root, "home")
        # Brain's root is $HOME/.mewla/brain whatever -state-dir says, so the
        # state dir is the default one under the scratch HOME.
        self.state = os.path.join(self.home, ".mewla")
        stub = os.path.join(root, "bin")
        for d in (stub, os.path.join(root, "tmp"), os.path.join(root, "run")):
            os.makedirs(d, exist_ok=True)
        # A failing systemd-run keeps Sessions out of the person's own units.
        with open(os.path.join(stub, "systemd-run"), "w") as f:
            f.write("#!/bin/sh\nexit 1\n")
        os.chmod(os.path.join(stub, "systemd-run"), 0o755)
        os.makedirs(self.state, mode=0o700)  # creates HOME too
        open(os.path.join(self.home, ".zshrc"), "w").close()
        shutil.copytree(os.path.join(fixture, "brain"), os.path.join(self.state, "brain"))
        self.port = free_port()
        self.env = {
            "HOME": self.home, "PATH": stub + ":/usr/bin:/bin", "TERM": "dumb",
            "TMPDIR": os.path.join(root, "tmp"), "XDG_RUNTIME_DIR": os.path.join(root, "run"),
            "TMUX_TMPDIR": os.path.join(root, "tmp"), "MEWLA_NO_AUTOUPDATE": "1",
            "MEWLA_BRAIN_HOST_EXECUTOR": "none", "MEWLA_NO_CONFIG_TAKEOVER": "1",
            "MEWLA_TELEMETRY": "off",
        }
        # A dev build embeds no web UI; serve a built one when there is one.
        if os.environ.get("MEWLA_DEV_WEB_UI_DIR"):
            self.env["MEWLA_DEV_WEB_UI_DIR"] = os.environ["MEWLA_DEV_WEB_UI_DIR"]
        self.proc = None

    def start(self):
        log = open(os.path.join(self.root, "daemon.log"), "ab")
        started = time.perf_counter()
        self.proc = subprocess.Popen(
            [self.binary, "serve", "-addr", f"127.0.0.1:{self.port}", "-loopback-only",
             "-state-dir", self.state],
            cwd=self.home, env=self.env, stdout=log, stderr=log, start_new_session=True)
        http_ready = ctl_ready = None
        deadline = started + 120
        while time.perf_counter() < deadline and (http_ready is None or ctl_ready is None):
            if self.proc.poll() is not None:
                raise SystemExit(f"daemon exited {self.proc.returncode}; see {self.root}/daemon.log")
            if http_ready is None:
                try:
                    urllib.request.urlopen(f"http://127.0.0.1:{self.port}/health", timeout=1).read()
                    http_ready = time.perf_counter() - started
                except OSError:
                    pass
            if ctl_ready is None and self.cli(["worker", "list"], ["--json"]).returncode == 0:
                ctl_ready = time.perf_counter() - started
            time.sleep(0.005)
        if http_ready is None or ctl_ready is None:
            raise SystemExit("daemon not ready in 120 s")
        return http_ready * 1000, ctl_ready * 1000

    def stop(self):
        if self.proc and self.proc.poll() is None:
            os.killpg(self.proc.pid, signal.SIGTERM)
            try:
                self.proc.wait(15)
            except subprocess.TimeoutExpired:
                os.killpg(self.proc.pid, signal.SIGKILL)
                self.proc.wait()
        # Anything else started for this state dir (a session host).
        for pid in os.listdir("/proc"):
            if not pid.isdigit():
                continue
            try:
                with open(f"/proc/{pid}/cmdline", "rb") as f:
                    if self.state.encode() in f.read():
                        os.kill(int(pid), signal.SIGKILL)
            except OSError:
                pass

    def cli(self, words, rest=(), stdin=None):
        """Runs mewla <words> -state-dir <state> <rest>."""
        cmd = [self.binary, *words]
        if words != ["version"]:
            cmd += ["-state-dir", self.state]
        return subprocess.run(cmd + list(rest), env=self.env, input=stdin, capture_output=True)

    def settle(self, limit=180, at_least=15):
        """Waits until the daemon used under 10% of a core for three seconds,
        and at least at_least seconds: the progress judge's first pass runs
        on its 10 s tick."""
        hz = os.sysconf("SC_CLK_TCK")
        started = time.perf_counter()
        quiet = 0
        ticks = self.cpu_ticks()
        while time.perf_counter() - started < limit and (quiet < 3 or time.perf_counter() - started < at_least):
            time.sleep(1)
            now = self.cpu_ticks()
            quiet = quiet + 1 if (now - ticks) / hz < 0.1 else 0
            ticks = now
        return (time.perf_counter() - started) * 1000

    def cpu_ticks(self):
        with open(f"/proc/{self.proc.pid}/stat") as f:
            fields = f.read().rsplit(")", 1)[1].split()
        return int(fields[11]) + int(fields[12])

    def rss_mb(self):
        with open(f"/proc/{self.proc.pid}/status") as f:
            for line in f:
                if line.startswith("VmRSS:"):
                    return int(line.split()[1]) / 1024
        return 0.0


def timed(fn, runs):
    out = []
    for _ in range(runs):
        started = time.perf_counter()
        result = fn()
        out.append((time.perf_counter() - started) * 1000)
        if getattr(result, "returncode", 0) != 0:
            raise SystemExit(f"command failed: {result.stderr[-400:]!r}")
    return out


def measure(binary, root, fixture, runs, idle):
    d = Daemon(binary, root, fixture)
    rows = {}
    try:
        http_ms, ctl_ms = d.start()
        rows["cold start → /health"] = [http_ms]
        rows["cold start → control socket"] = [ctl_ms]
        # A start does background work after it answers (projections, progress
        # notes); measure the waits on a settled daemon and report how long
        # settling took.
        rows["start → settled (≥15 s, then CPU < 10% for 3 s)"] = [d.settle() + ctl_ms]
        # Warm what a first call builds once (memory index, timeline cache).
        d.cli(["memory", "search"], ["release"])
        d.cli(["brain", "context"], ["--json"])
        for label, words, rest in [
            ("mewla version (exec floor)", ["version"], []),
            ("mewla worker list", ["worker", "list"], ["--json"]),
            ("mewla brain work list", ["brain", "work", "list"], ["--json"]),
            ("mewla brain context", ["brain", "context"], ["--json"]),
            ("mewla memory search release", ["memory", "search"], ["release"]),
            ("mewla memory search 'the'", ["memory", "search"], ["the"]),
        ]:
            rows[label] = timed(lambda: d.cli(words, rest), runs)
        rows["agent-event hook (PreToolUse)"] = timed(
            lambda: d.cli(["agent-event"], ["claude"], stdin=PRE_TOOL_USE), runs)
        if "MEWLA_DEV_WEB_UI_DIR" in d.env:
            rows["web UI GET / (index)"] = timed(
                lambda: urllib.request.urlopen(f"http://127.0.0.1:{d.port}/", timeout=10).read(), runs)
        time.sleep(2)
        ticks = d.cpu_ticks()
        time.sleep(idle)
        hz = os.sysconf("SC_CLK_TCK")
        rows["idle CPU % of a core"] = [100 * (d.cpu_ticks() - ticks) / hz / idle]
        rows["idle RSS MB"] = [d.rss_mb()]
        d.stop()
        http_ms, ctl_ms = d.start()
        rows["restart → control socket"] = [ctl_ms]
    finally:
        d.stop()
    return rows


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--scratch", required=True)
    ap.add_argument("--fixture", required=True)
    ap.add_argument("--runs", type=int, default=25)
    ap.add_argument("--idle", type=int, default=20)
    ap.add_argument("binaries", nargs="+")
    a = ap.parse_args()
    results = []
    for index, binary in enumerate(a.binaries):
        print(f"measuring {binary}…", file=sys.stderr)
        results.append(measure(os.path.abspath(binary), os.path.join(a.scratch, f"d{index}"),
                               a.fixture, a.runs, a.idle))
    labels = [label for label in results[0] if all(label in r for r in results)]
    names = [os.path.basename(b) for b in a.binaries]
    header = f"{'path':34}" + "".join(f"{n[:22]:>24}" for n in names)
    print(header)
    print("-" * len(header))
    for label in labels:
        cells = []
        for r in results:
            v = r[label]
            cells.append(f"{v[0]:.1f}" if len(v) == 1 else f"{pct(v, 50):.1f} / {pct(v, 95):.1f}")
        print(f"{label:34}" + "".join(f"{c:>24}" for c in cells))
    print("(ms unless noted; p50 / p95 over", a.runs, "runs)")
    out = os.environ.get("MEWLA_LATENCY_OUT")
    if out:
        with open(out, "w") as f:
            json.dump({"binaries": a.binaries, "results": results}, f, indent=1)


if __name__ == "__main__":
    main()
