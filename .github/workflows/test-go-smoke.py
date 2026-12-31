"""Exercise the race-test runner without compiling any Go code."""

import os
from pathlib import Path
import signal
import shutil
import subprocess
import tempfile
import time
import unittest


RUNNER = Path(__file__).with_name("test-go.sh").resolve()
FAKE_TOOL = r"""#!/usr/bin/env python3
import os
from pathlib import Path
import re
import shutil
import signal
import sys
import tempfile
import time

tool = Path(sys.argv[0]).name
args = sys.argv[1:]
scenario = os.environ["SCENARIO"]


def ready(value):
    Path("ready").write_text(str(value))


if tool == "nproc":
    print(os.environ["CPUS"])
elif tool == "pkill":
    print("unsupported test stub")
elif tool == "mktemp":
    path = tempfile.mkdtemp()
    ready(path)
    time.sleep(0.4)
    print(path)
elif tool == "setsid":
    ready("before-session")
    time.sleep(10)
elif tool == "go":
    if args == ["test", "-race", "-count=1", "./..."]:
        print("stock race suite")
    elif args == ["version"]:
        print("go version mock")
    elif args == ["env", "GOROOT"]:
        print("/nonexistent")
    elif args[0] == "list":
        if scenario == "cancel-setup":
            ready(os.getpid())
            time.sleep(10)
        if scenario == "failed-list":
            sys.exit(7)
        print("mock/cmd/lawgate")
        if args[-1] == "./...":
            print("mock/other")
    elif "-c" in args:
        if scenario == "failed-build":
            sys.exit(6)
        shutil.copy2(__file__, args[args.index("-o") + 1])
    elif args == ["test", "-race", "-count=1", "mock/other"]:
        if scenario == "failed-other":
            print("other packages failed")
            sys.exit(8)
        print("ok mock/other")
    else:
        sys.exit("unexpected go arguments: " + str(args))
elif tool == "lawgate.test":
    if Path.cwd() != Path(os.environ["EXPECTED_CMD_DIR"]):
        sys.exit("unexpected test directory: " + str(Path.cwd()))
    tests = ["TestReplay", "TestMutation", "TestRemaining"]
    if "-test.list" in args:
        if scenario != "empty":
            print(*tests, sep="\n")
        sys.exit(0)
    pattern = args[args.index("-test.run") + 1]
    for name in tests:
        if not re.fullmatch(pattern, name):
            continue
        if scenario == "missing" and name == "TestRemaining":
            continue
        print("=== RUN   " + name, flush=True)
        if name == "TestReplay" and scenario in {"orphan", "cancel-tests"}:
            pid = os.fork()
            if pid == 0:
                os.setpgid(0, 0)
                signal.signal(signal.SIGTERM, signal.SIG_IGN)
                ready(os.getpid())
                time.sleep(10)
                os._exit(0)
            while not Path("ready").exists():
                time.sleep(0.01)
            if scenario == "orphan":
                sys.exit(7)
            time.sleep(10)
        print("--- PASS: " + name)
"""


class RunnerTest(unittest.TestCase):
    def run_case(self, scenario, cpus="8", interrupt=None, missing_tool=None):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            (root / "cmd/lawgate").mkdir(parents=True)
            decoy = root / "decoy"
            (decoy / "cmd/lawgate").mkdir(parents=True)
            scratch = root / "scratch"
            scratch.mkdir()
            tools = ["go", "nproc"]
            if scenario == "cancel-allocation":
                tools.append("mktemp")
            elif scenario == "cancel-launch":
                tools.append("setsid")
            elif scenario == "unsupported":
                tools.append("pkill")
            for tool in tools:
                target = root / tool
                target.write_text(FAKE_TOOL)
                target.chmod(0o700)

            tool_path = f"{root}:{os.environ['PATH']}"
            if missing_tool is not None:
                for tool in ("setsid", "ps", "pgrep", "pkill", "python3"):
                    if tool != missing_tool:
                        (root / tool).symlink_to(shutil.which(tool))
                tool_path = str(root)
            env = dict(
                os.environ,
                PATH=tool_path,
                TMPDIR="scratch" if scenario == "relative-tmpdir" else str(scratch),
                SCENARIO=scenario,
                CPUS=cpus,
                CDPATH=str(decoy),
                EXPECTED_CMD_DIR=str(root / "cmd/lawgate"),
            )
            proc = subprocess.Popen(
                [shutil.which("env"), "--default-signal=HUP,INT,TERM", shutil.which("bash"), RUNNER],
                cwd=root, env=env, start_new_session=True,
                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
            )
            marker = root / ("cmd/lawgate/ready" if scenario in {"orphan", "cancel-tests"} else "ready")
            try:
                if interrupt is not None:
                    deadline = time.monotonic() + 4
                    while (not marker.exists() or not marker.stat().st_size):
                        if proc.poll() is not None or time.monotonic() >= deadline:
                            self.fail(f"{scenario}: runner never reached the signal gate")
                        time.sleep(0.01)
                    proc.send_signal(interrupt)
                output, _ = proc.communicate(timeout=6)
                self.assertEqual(list(scratch.iterdir()), [], output)
                if scenario in {"orphan", "cancel-tests", "cancel-setup"}:
                    pid = int(marker.read_text())
                    stat = Path(f"/proc/{pid}/stat")
                    # A killed adopted descendant may briefly remain as a zombie.
                    try:
                        state = stat.read_text().split(") ", 1)[1][0]
                    except FileNotFoundError:
                        state = "Z"
                    self.assertEqual(state, "Z", output)
                return proc.returncode, output
            finally:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.communicate(timeout=4)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.stdout.close()
                        proc.wait(timeout=4)

    def test_stock_coverage(self):
        for scenario, cpus in (("stock", "4"), ("stock", "invalid"), ("unsupported", "8")):
            with self.subTest(scenario=scenario, cpus=cpus):
                status, output = self.run_case(scenario, cpus)
                self.assertEqual(status, 0, output)
                self.assertIn("stock race suite", output)
                self.assertNotIn("Running sharded", output)

    def test_missing_session_tool_uses_stock_suite(self):
        for tool in ("setsid", "ps"):
            with self.subTest(tool=tool):
                status, output = self.run_case("stock", missing_tool=tool)
                self.assertEqual(status, 0, output)
                self.assertIn("stock race suite", output)

    def test_sharded_coverage_and_failures(self):
        for scenario, expected in (
            ("shards", 0), ("relative-tmpdir", 0), ("failed-list", 7), ("failed-build", 6),
            ("empty", 1), ("missing", 1), ("failed-other", 1), ("orphan", 1),
        ):
            with self.subTest(scenario=scenario):
                status, output = self.run_case(scenario)
                self.assertEqual(status, expected, output)
                if scenario in {"shards", "relative-tmpdir", "missing", "failed-other", "orphan"}:
                    self.assertIn("=== RUN   TestReplay", output)
                    self.assertIn("=== RUN   TestMutation", output)
                if scenario == "orphan":
                    self.assertIn("replay (exit 7)", output)

    def test_cancellation(self):
        for scenario, sig in (
            ("cancel-allocation", signal.SIGTERM),
            ("cancel-launch", signal.SIGINT),
            ("cancel-setup", signal.SIGHUP),
            ("cancel-tests", signal.SIGTERM),
        ):
            with self.subTest(scenario=scenario):
                status, output = self.run_case(scenario, interrupt=sig)
                self.assertEqual(status, 128 + sig, output)
                if scenario == "cancel-tests":
                    self.assertIn("=== RUN   TestReplay", output)


if __name__ == "__main__":
    unittest.main()
