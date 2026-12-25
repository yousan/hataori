"""Runs site/install.sh against a file server on this machine.

The server has the layout of GitHub's release downloads. The archives hold a
small script in hataori's place; .github/ci/try-install.sh installs the real
ones.

Run: python3 -m unittest discover -s .github/ci -p 'test_install.py'
"""

import hashlib
import http.server
import io
import os
from pathlib import Path
import shutil
import socketserver
import subprocess
import tarfile
import tempfile
import threading
import unittest

INSTALLER = Path(__file__).resolve().parents[2] / "site" / "install.sh"
GUIDE = "https://github.com/yousan/hataori#getting-started"
PLATFORMS = ("linux_amd64", "linux_arm64", "darwin_amd64", "darwin_arm64")
# Every command the installer runs, for a PATH that lacks one of them.
TOOLS = ("awk", "cat", "chmod", "cp", "curl", "cut", "gzip", "mkdir", "mktemp", "mv", "rm",
         "sh", "sha256sum", "shasum", "tar", "uname")


class Server(socketserver.ThreadingTCPServer):
    # Not an HTTPServer, which looks up this machine's name when it starts:
    # that can take many seconds on macOS.
    daemon_threads = True

    def __init__(self, root):
        self.requests = requests = []

        class Handler(http.server.SimpleHTTPRequestHandler):
            def __init__(self, *args):
                super().__init__(*args, directory=str(root))

            def log_message(self, *args):
                requests.append(self.path)

        super().__init__(("127.0.0.1", 0), Handler)


class InstallTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.base = Path(directory.name)
        self.www, self.home, self.tmp, self.tools = (
            self.base / name for name in ("www", "home", "tmp", "tools"))
        for path in (self.www, self.home, self.tmp, self.tools):
            path.mkdir()
        self.server = Server(self.www)
        thread = threading.Thread(target=self.server.serve_forever)
        thread.start()
        self.addCleanup(thread.join)
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        self.binary = self.home / ".local" / "bin" / "hataori"

    def release(self, version, *places):
        """Puts a release at each place, such as latest/download."""
        sums = ""
        files = {}
        for platform in PLATFORMS:
            body = f"#!/bin/sh\necho 'hataori {version} {platform}'\n".encode()
            buffer = io.BytesIO()
            with tarfile.open(fileobj=buffer, mode="w:gz") as archive:
                for name, content, mode in (("hataori", body, 0o755), ("LICENSE", b"MIT\n", 0o644)):
                    info = tarfile.TarInfo(name)
                    info.size, info.mode = len(content), mode
                    archive.addfile(info, io.BytesIO(content))
            name = f"hataori_{platform}.tar.gz"
            files[name] = buffer.getvalue()
            sums += f"{hashlib.sha256(files[name]).hexdigest()}  {name}\n"
        files["SHA256SUMS"] = sums.encode()
        for place in places:
            directory = self.www / place
            directory.mkdir(parents=True)
            for name, content in files.items():
                (directory / name).write_bytes(content)

    def uname(self, system, machine):
        """Makes the installer see another platform."""
        fake = self.tools / "uname"
        fake.write_text(f'#!/bin/sh\ncase $1 in -s) echo "{system}" ;; -m) echo "{machine}" ;; esac\n')
        fake.chmod(0o755)

    def install(self, script=None, **env):
        """Runs the installer as `curl ... | sh` does: from standard input."""
        return subprocess.run(
            ["/bin/sh"], input=INSTALLER.read_bytes() if script is None else script,
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=60,
            env={"HOME": str(self.home), "TMPDIR": str(self.tmp),
                 "PATH": f"{self.tools}:{os.environ['PATH']}",
                 "HATAORI_RELEASES_URL": f"http://127.0.0.1:{self.server.server_address[1]}", **env})

    def files(self):
        """Everything under HOME and TMPDIR, directories included."""
        return sorted(str(p.relative_to(self.base)) for d in (self.home, self.tmp) for p in d.rglob("*"))

    def assert_installed(self, result, version, platform, binary=None):
        self.assertEqual(result.returncode, 0, result.stderr)
        got = subprocess.run([str(binary or self.binary)], capture_output=True, text=True, check=True)
        self.assertEqual(got.stdout, f"hataori {version} {platform}\n")
        self.assertIn(f"Installed hataori {version} {platform}\n", result.stdout.decode())
        self.assertIn(GUIDE, result.stdout.decode())

    def assert_refused(self, result, *texts):
        """It failed with one line that has each text, and left no file."""
        self.assertEqual(result.returncode, 1, result.stdout)
        message = result.stderr.decode()
        self.assertEqual(message.count("\n"), 1, message)
        for text in texts:
            self.assertIn(text, message)
        self.assertNotIn("Installed", result.stdout.decode())

    # Success.

    def test_latest_release(self):
        self.release("v1.2.3", "latest/download")
        self.uname("Linux", "x86_64")
        result = self.install()
        self.assert_installed(result, "v1.2.3", "linux_amd64")
        # The binary only: no startup file, nothing left in TMPDIR.
        self.assertEqual(self.files(), ["home/.local", "home/.local/bin", "home/.local/bin/hataori"])
        self.assertIn(f'export PATH="{self.binary.parent}:$PATH"', result.stdout.decode())

    def test_each_platform(self):
        self.release("v1.2.3", "latest/download")
        for system, machine, platform in (
                ("Linux", "x86_64", "linux_amd64"), ("Linux", "aarch64", "linux_arm64"),
                ("Darwin", "x86_64", "darwin_amd64"), ("Darwin", "arm64", "darwin_arm64")):
            with self.subTest(platform):
                self.uname(system, machine)
                self.assert_installed(self.install(), "v1.2.3", platform)

    def test_this_machine(self):
        self.release("v1.2.3", "latest/download")
        self.assertEqual(self.install().returncode, 0)

    def test_replaces_an_older_one(self):
        self.release("v1.2.3", "latest/download")
        self.uname("Linux", "x86_64")
        self.binary.parent.mkdir(parents=True)
        self.binary.write_text("old")
        self.assert_installed(self.install(), "v1.2.3", "linux_amd64")

    def test_chosen_version(self):
        self.release("v2.0.0", "latest/download")
        self.release("v1.2.3", "download/v1.2.3")
        self.uname("Linux", "x86_64")
        for version in ("v1.2.3", "1.2.3"):
            with self.subTest(version):
                self.assert_installed(self.install(HATAORI_VERSION=version), "v1.2.3", "linux_amd64")

    def test_chosen_directory_already_on_path(self):
        self.release("v1.2.3", "latest/download")
        self.uname("Linux", "x86_64")
        directory = self.home / "my tools"
        result = self.install(HATAORI_INSTALL_DIR=str(directory),
                              PATH=f"{self.tools}:{os.environ['PATH']}:{directory}")
        self.assert_installed(result, "v1.2.3", "linux_amd64", directory / "hataori")
        self.assertFalse(self.binary.exists())
        self.assertNotIn("export PATH", result.stdout.decode())

    # Refusals.

    def test_wrong_checksum_leaves_nothing(self):
        self.release("v1.2.3", "latest/download")
        self.uname("Linux", "x86_64")
        with open(self.www / "latest/download/hataori_linux_amd64.tar.gz", "ab") as archive:
            archive.write(b"x")
        self.assert_refused(self.install(), "checksum", "nothing was installed")
        self.assertEqual(self.files(), [])

    def test_wrong_checksum_keeps_the_installed_one(self):
        self.release("v1.2.3", "latest/download")
        self.uname("Linux", "x86_64")
        (self.www / "latest/download/SHA256SUMS").write_text(f"{'0' * 64}  hataori_linux_amd64.tar.gz\n")
        self.binary.parent.mkdir(parents=True)
        self.binary.write_text("old")
        self.assert_refused(self.install(), "checksum")
        self.assertEqual(self.binary.read_text(), "old")

    def test_no_checksum_for_the_archive(self):
        self.release("v1.2.3", "latest/download")
        self.uname("Linux", "x86_64")
        (self.www / "latest/download/SHA256SUMS").write_text("")
        self.assert_refused(self.install(), "checksum")
        self.assertEqual(self.files(), [])

    def test_unsupported_platform(self):
        self.release("v1.2.3", "latest/download")
        for system, machine, *texts in (
                ("FreeBSD", "amd64", "FreeBSD", GUIDE), ("Linux", "riscv64", "riscv64", GUIDE),
                ("MINGW64_NT-10.0", "x86_64", "WSL")):
            with self.subTest(f"{system} {machine}"):
                self.uname(system, machine)
                self.assert_refused(self.install(), *texts)
        self.assertEqual(self.files(), [])
        self.assertEqual(self.server.requests, [])

    def test_no_release(self):
        self.uname("Linux", "x86_64")
        self.assert_refused(self.install(), "no release yet", GUIDE)
        self.assertEqual(self.files(), [])

    def test_no_such_version(self):
        self.release("v1.2.3", "latest/download")
        self.uname("Linux", "x86_64")
        self.assert_refused(self.install(HATAORI_VERSION="v9.9.9"), "no release v9.9.9", "/")
        self.assertEqual(self.files(), [])

    def test_no_curl(self):
        self.release("v1.2.3", "latest/download")
        for tool in TOOLS:
            found = shutil.which(tool)
            if found and tool != "curl":
                (self.tools / tool).symlink_to(found)
        self.assert_refused(self.install(PATH=str(self.tools)), "curl is missing", "install it")
        self.assertEqual(self.files(), [])
        # curl was the only thing missing on that PATH.
        (self.tools / "curl").symlink_to(shutil.which("curl"))
        self.assertEqual(self.install(PATH=str(self.tools)).returncode, 0)

    def test_a_script_cut_off_while_downloading_does_nothing(self):
        self.release("v1.2.3", "latest/download")
        script = INSTALLER.read_bytes()
        last = script.rstrip(b"\n").rfind(b"\n") + 1
        self.assertEqual(script[last:], b'main "$@"\n')
        cuts = [i + 1 for i, c in enumerate(script[:last]) if c == ord("\n")]
        cuts += [i + 20 for i in cuts if i + 20 < last]  # and inside the lines
        cuts += [last + 1, last + 3]  # "m", "mai"
        for cut in cuts:
            self.install(script[:cut])
            self.assertEqual((self.files(), self.server.requests), ([], []), script[:cut][-80:])


if __name__ == "__main__":
    unittest.main()
