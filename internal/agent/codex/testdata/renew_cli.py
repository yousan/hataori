#!/usr/bin/env python3
"""A stand-in for the Codex CLI in the tests of a confined launch's login
renewal (#2197). It answers --version, login status and app-server from the
real captures: login status from 0.163.0/login_status/notes.json, app-server
by replaying 0.163.0/login_status/wire.jsonl (initialize, initialized,
account/read). It never runs a real CLI and holds no credentials.

Next to the login directory ($CODEX_HOME/..):
  fixture-mode            "refresh" (default): an account/read that asks for a
                          refresh rewrites auth.json, as the CLI does;
                          "fail": it ends with status 1 and answers nothing;
                          "stale": it answers and leaves auth.json as it is;
                          "hang": it never answers, and leaves a child that
                          holds its output open until its input closes
  fixture-refreshes       one line per account/read that asked for a refresh
  fixture-requests.jsonl  every line app-server was sent
"""
import json
import os
import sys
import time

here = os.path.dirname(os.path.abspath(__file__))
capture = os.path.join(here, "0.163.0", "login_status")
login = os.environ["CODEX_HOME"]
fixture = os.path.dirname(os.path.abspath(login))


def mode():
    try:
        with open(os.path.join(fixture, "fixture-mode")) as f:
            return f.read().strip() or "refresh"
    except FileNotFoundError:
        return "refresh"


def app_server():
    with open(os.path.join(capture, "wire.jsonl")) as f:
        rows = [json.loads(l) for l in f if l.strip()]
    ids = {}
    for row in rows:
        msg = row["msg"]
        if row["dir"] == "send":
            line = sys.stdin.readline()
            if not line:
                return 0
            with open(os.path.join(fixture, "fixture-requests.jsonl"), "a") as log:
                log.write(line)
            sent = json.loads(line)
            if "id" in msg:
                ids[msg["id"]] = sent.get("id")
            if sent.get("method") == "account/read" and sent.get("params", {}).get("refreshToken"):
                with open(os.path.join(fixture, "fixture-refreshes"), "a") as r:
                    r.write("refresh\n")
                m = mode()
                if m == "fail":
                    return 1
                if m == "hang":
                    if os.fork() == 0:
                        sys.stdin.read()
                        os._exit(0)
                    time.sleep(3600)
                if m != "stale":
                    auth = os.path.join(login, "auth.json")
                    with open(auth + ".tmp", "w") as a:
                        a.write("synthetic-refreshed-auth")
                    os.replace(auth + ".tmp", auth)
        else:
            if "id" in msg and "method" not in msg:
                msg = dict(msg, id=ids.get(msg["id"], msg["id"]))
            sys.stdout.write(json.dumps(msg) + "\n")
            sys.stdout.flush()
    sys.stdin.read()  # until hataori closes its input
    return 0


def main():
    args = sys.argv[1:]
    if args == ["--version"]:
        print("codex-cli 0.173.0")
        return 0
    if args == ["login", "status"]:
        with open(os.path.join(capture, "notes.json")) as f:
            notes = json.load(f)
        sys.stdout.write(notes["stdout"])
        sys.stderr.write(notes["stderr"])
        return notes["exit_code"]
    if args == ["app-server"]:
        return app_server()
    return 2


sys.exit(main())
