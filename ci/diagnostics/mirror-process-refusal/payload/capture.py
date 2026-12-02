"""One fixed Linux invocation; stdout/stderr are filtered in bounded memory."""
import os
from pathlib import Path
import subprocess
import sys

from summary import Collector, validate_summary

SUITE = ["tini", "--", "go", "test", "-p", "1", "-timeout", "30m", "./..."]


def capture(workspace, output):
    # The existing CI command's PID namespace, reaper, user/group drop and
    # complete package invocation are retained. No GOMAXPROCS/GOFLAGS override.
    command = ["sudo", "--preserve-env=HOME,CI", "unshare", "--pid", "--fork", "--mount-proc",
               "setpriv", "--reuid=" + str(os.getuid()), "--regid=" + str(os.getgid()), "--init-groups",
               "env", "PATH=" + os.environ["PATH"], "LD_LIBRARY_PATH=" + os.environ.get("LD_LIBRARY_PATH", ""), *SUITE]
    env = {name: os.environ[name] for name in
           ("PATH", "HOME", "CI", "LANG", "LC_ALL", "TZ", "TERM", "LD_LIBRARY_PATH") if name in os.environ}
    collector = Collector()
    process = subprocess.Popen(command, cwd=workspace, env=env, stdin=subprocess.DEVNULL,
                               stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    while True:
        chunk = os.read(process.stdout.fileno(), 4096)
        if not chunk:
            break
        collector.feed(chunk)
    code = process.wait()
    value = collector.finish(code)
    if not validate_summary(value):
        return 2
    output.mkdir(mode=0o700, exist_ok=False)
    with (output / "summary.txt").open("xb") as stream:
        stream.write(value)
    print("DIAG1180 summary-written")
    if b"capture=incomplete" in value:
        return 2
    return 0 if code == 0 else 1


def main():
    try:
        if len(sys.argv) != 1 or sys.platform != "linux":
            return 2
        root = Path(__file__).resolve(strict=True).parent.parent
        return capture(root / "baseline", root / "output")
    except BaseException:
        print("DIAG1180 capture-incomplete")
        return 2


if __name__ == "__main__":
    sys.exit(main())
