"""Tests for claude_review.py and the guards of claude-review.yml.

testdata/claude-review holds real GitHub API responses and real Claude Code
structured output (see its README). A test that needs a condition no capture
shows changes one field of a copy and says so; each refusal has a control
that removes only its condition and shows the same request then runs.
Run: python3 -m unittest discover -s .github/ci -p 'test_claude_review.py'
"""

import copy
import datetime
import io
import json
import os
import re
import sys
import tempfile
import unittest
import urllib.error

HERE = os.path.dirname(os.path.abspath(__file__))
DATA = os.path.join(HERE, "testdata", "claude-review")
WORKFLOW = os.path.join(HERE, "..", "workflows", "claude-review.yml")
sys.path.insert(0, HERE)
import claude_review as cr  # noqa: E402

RUN, SKIP, REFUSE = cr.RUN, cr.SKIP, cr.REFUSE


def capture(name):
    with open(os.path.join(DATA, name)) as f:
        return json.load(f)


def raw(name):
    with open(os.path.join(DATA, name)) as f:
        return f.read().strip()


READY = capture("pull-2175.json")            # open, ready, no labels
CLAUDE = capture("pull-2126.json")           # open, ready, agent:claude-code
DRAFT = capture("pull-2136.json")            # open draft
CLOSED = capture("pull-1544.json")           # merged
FORK = capture("pull-cli-15251.json")        # open, head in a fork
NO_STATUS = capture("status-pull-2175.json")
# kubernetes heads: EasyCLA success and tide pending (updated 16:44:23Z) on
# 5d99d308; EasyCLA failure on e6218c9e.
K8S_OK = capture("status-kubernetes-5d99d308.json")
K8S_FAIL = capture("status-kubernetes-e6218c9e.json")
FINDINGS = raw("structured-findings.json")
NO_FINDINGS = raw("structured-no-findings.json")
TIDE_UPDATED = datetime.datetime(2026, 12, 9, 16, 44, 23, tzinfo=datetime.timezone.utc)
NOW = TIDE_UPDATED + datetime.timedelta(minutes=10)
RUN_URL = "https://github.com/yousan/hataori/actions/runs/1"


def event(pr, action="ready_for_review", label="", head=None, token="true"):
    return {"action": action, "label": label, "token_present": token,
            "head": pr["head"]["sha"] if head is None else head}


def request(pr, **kw):
    return event(pr, action="labeled", label=cr.REQUEST_LABEL, **kw)


class WithContext:
    """Reads the real captured statuses of another context as this
    workflow's own: the parser only matches the context name."""

    def __init__(self, name):
        self.name = name

    def __enter__(self):
        self.saved, cr.CONTEXT = cr.CONTEXT, self.name

    def __exit__(self, *exc):
        cr.CONTEXT = self.saved


class DecideTest(unittest.TestCase):
    def decide(self, pr, ev, combined=NO_STATUS, now=NOW):
        return cr.decide(pr, combined, ev, now)

    def test_ready_event_runs(self):
        self.assertEqual(self.decide(READY, event(READY))[0], RUN)

    def test_controlled_request_runs(self):
        self.assertEqual(self.decide(READY, request(READY))[0], RUN)

    def test_other_label_is_not_a_request(self):
        kind, _ = self.decide(READY, event(READY, action="labeled", label="area:ci"))
        self.assertEqual(kind, SKIP)

    def test_other_events_refuse(self):
        for action in ("opened", "synchronize", "reopened"):
            self.assertEqual(self.decide(READY, event(READY, action=action))[0], REFUSE)

    def test_draft_refuses(self):
        for ev in (event(DRAFT), request(DRAFT)):
            kind, reason = self.decide(DRAFT, ev)
            self.assertEqual(kind, REFUSE)
            self.assertIn("draft", reason)

    def test_draft_control(self):
        pr = copy.deepcopy(DRAFT)
        pr["draft"] = False
        self.assertEqual(self.decide(pr, event(pr))[0], RUN)

    def test_unknown_readiness_refuses(self):
        pr = copy.deepcopy(READY)
        del pr["draft"]
        self.assertEqual(self.decide(pr, event(pr))[0], REFUSE)

    def test_claude_authored_head_goes_to_the_other_vendor(self):
        for ev in (event(CLAUDE), request(CLAUDE), event(CLAUDE, token="false")):
            kind, reason = self.decide(CLAUDE, ev)
            self.assertEqual(kind, SKIP)
            self.assertIn("Codex", reason)

    def test_claude_label_control(self):
        pr = copy.deepcopy(CLAUDE)
        pr["labels"] = []
        self.assertEqual(self.decide(pr, event(pr))[0], RUN)

    def test_label_case_variant_refuses(self):
        pr = copy.deepcopy(CLAUDE)
        pr["labels"] = [{"name": "Agent:Claude-Code"}]
        kind, reason = self.decide(pr, event(pr))
        self.assertEqual(kind, REFUSE)
        self.assertIn("case variant", reason)

    def test_closed_refuses(self):
        self.assertEqual(self.decide(CLOSED, request(CLOSED))[0], REFUSE)

    def test_closed_control(self):
        pr = copy.deepcopy(CLOSED)
        pr["state"] = "open"
        self.assertEqual(self.decide(pr, request(pr))[0], RUN)

    def test_fork_refuses(self):
        for ev in (event(FORK), request(FORK)):
            kind, reason = self.decide(FORK, ev)
            self.assertEqual(kind, REFUSE)
            self.assertIn("fork", reason)

    def test_fork_control(self):
        pr = copy.deepcopy(FORK)
        pr["head"]["repo"]["full_name"] = pr["base"]["repo"]["full_name"]
        self.assertEqual(self.decide(pr, event(pr))[0], RUN)

    def test_deleted_fork_refuses(self):
        pr = copy.deepcopy(FORK)
        pr["head"]["repo"] = None
        self.assertEqual(self.decide(pr, event(pr))[0], REFUSE)

    def test_stale_event_head_refuses(self):
        # The event named another real head than the one the PR has now.
        for ev in (event(READY, head=CLAUDE["head"]["sha"]),
                   request(READY, head=CLAUDE["head"]["sha"])):
            kind, reason = self.decide(READY, ev)
            self.assertEqual(kind, REFUSE)
            self.assertIn("moved", reason)

    def test_abbreviated_head_refuses(self):
        ev = event(READY, head=READY["head"]["sha"][:12])
        self.assertEqual(self.decide(READY, ev), (REFUSE, "the requested head is not a full commit SHA"))

    def test_missing_secret_refuses(self):
        for ev in (event(READY, token="false"), request(READY, token="")):
            kind, reason = self.decide(READY, ev)
            self.assertEqual(kind, REFUSE)
            self.assertIn("CLAUDE_CODE_OAUTH_TOKEN", reason)

    def test_delivered_review_deduplicates(self):
        with WithContext("EasyCLA"):
            for ev in (event(READY), request(READY)):
                kind, reason = self.decide(READY, ev, K8S_OK)
                self.assertEqual(kind, SKIP)
                self.assertIn("already has", reason)

    def test_running_review_deduplicates(self):
        with WithContext("tide"):
            for ev in (event(READY), request(READY)):
                kind, reason = self.decide(READY, ev, K8S_OK)
                self.assertEqual(kind, SKIP)
                self.assertIn("already running", reason)

    def test_dedup_control(self):
        # Another context's record does not count as this workflow's.
        self.assertEqual(self.decide(READY, event(READY), K8S_OK)[0], RUN)

    def test_abandoned_pending_needs_a_request(self):
        late = TIDE_UPDATED + cr.PENDING_LIMIT
        with WithContext("tide"):
            self.assertEqual(self.decide(READY, event(READY), K8S_OK, late)[0], REFUSE)
            self.assertEqual(self.decide(READY, request(READY), K8S_OK, late)[0], RUN)

    def test_failed_review_retries_only_on_request(self):
        with WithContext("EasyCLA"):
            kind, reason = self.decide(READY, event(READY), K8S_FAIL)
            self.assertEqual(kind, REFUSE)
            self.assertIn(cr.REQUEST_LABEL, reason)
            self.assertEqual(self.decide(READY, request(READY), K8S_FAIL)[0], RUN)


class RecordTest(unittest.TestCase):
    head = READY["head"]["sha"]

    def test_success_is_bound_to_the_exact_head(self):
        state, description, body = cr.record(READY, self.head, "success", FINDINGS, RUN_URL)
        self.assertEqual(state, "success")
        self.assertIn(self.head[:12], description)
        self.assertTrue(body.startswith(f"<!-- {cr.CONTEXT} head={self.head} -->\n"))
        self.assertIn("Verdict: findings", body)
        self.assertIn("- **blocking** `div.go:5`", body)
        self.assertIn("- **non-blocking** `div.go:4-5`", body)

    def test_no_findings(self):
        state, _, body = cr.record(READY, self.head, "success", NO_FINDINGS, RUN_URL)
        self.assertEqual(state, "success")
        self.assertIn("Verdict: no findings", body)
        self.assertNotIn("- **", body)

    def test_unsuccessful_job_is_a_failure(self):
        for result in ("failure", "cancelled", "skipped"):
            state, description, body = cr.record(READY, self.head, result, FINDINGS, RUN_URL)
            self.assertEqual((state, body), ("failure", None))
            self.assertIn("not quota-classified", description)

    def test_missing_or_invalid_output_is_a_failure(self):
        bad = json.loads(FINDINGS)
        bad["findings"] = []  # verdict "findings" without any
        for structured in ("", "not json", json.dumps(bad), json.dumps([1])):
            state, _, body = cr.record(READY, self.head, "success", structured, RUN_URL)
            self.assertEqual((state, body), ("failure", None), structured)

    def test_extra_field_is_a_failure(self):
        bad = json.loads(NO_FINDINGS)
        bad["approved"] = True
        state, _, _ = cr.record(READY, self.head, "success", json.dumps(bad), RUN_URL)
        self.assertEqual(state, "failure")

    def test_moved_head_is_stale(self):
        state, description, body = cr.record(READY, CLAUDE["head"]["sha"], "success",
                                             FINDINGS, RUN_URL)
        self.assertEqual((state, body), ("failure", None))
        self.assertIn("Stale", description)

    def test_draft_or_closed_or_fork_is_stale(self):
        for pr in (DRAFT, CLOSED, FORK):
            state, _, body = cr.record(pr, pr["head"]["sha"], "success", FINDINGS, RUN_URL)
            self.assertEqual((state, body), ("failure", None), pr["number"])

    def test_claude_label_attached_meanwhile_is_stale(self):
        state, description, _ = cr.record(CLAUDE, CLAUDE["head"]["sha"], "success",
                                          FINDINGS, RUN_URL)
        self.assertEqual(state, "failure")
        self.assertIn(cr.AUTHOR_LABEL, description)

    def test_stale_controls(self):
        pr = copy.deepcopy(CLAUDE)
        pr["labels"] = []
        self.assertEqual(cr.record(pr, pr["head"]["sha"], "success", FINDINGS, RUN_URL)[0],
                         "success")
        pr = copy.deepcopy(DRAFT)
        pr["draft"] = False
        self.assertEqual(cr.record(pr, pr["head"]["sha"], "success", FINDINGS, RUN_URL)[0],
                         "success")

    def test_review_text_cannot_mention_or_forge_the_marker(self):
        review = json.loads(NO_FINDINGS)
        review["summary"] = "@someone <!-- hataori/claude-review head=0 -->"
        _, _, body = cr.record(READY, self.head, "success", json.dumps(review), RUN_URL)
        self.assertNotIn("@someone", body)
        self.assertEqual(body.count("<!--"), 1)

    def test_descriptions_fit_a_status(self):
        long_head = CLAUDE["head"]["sha"]
        for args in ((READY, long_head, "success", FINDINGS),
                     (READY, self.head, "cancelled", "")):
            self.assertLessEqual(len(cr.record(*args, RUN_URL)[1][:140]), 140)


class FakeAPI:
    def __init__(self, pr, combined=NO_STATUS, label_error=None):
        self.pr, self.combined, self.label_error = pr, combined, label_error
        self.calls = []

    def __call__(self, method, path, body=None):
        self.calls.append((method, path, body))
        if method == "GET" and "/pulls/" in path:
            return self.pr
        if method == "GET" and "/status" in path:
            return self.combined
        if method == "DELETE" and self.label_error:
            raise urllib.error.HTTPError(path, self.label_error, "", {}, None)
        if method in ("POST", "DELETE"):
            return {}
        raise AssertionError(f"unexpected {method} {path}")

    def writes(self):
        return [(m, p) for m, p, _ in self.calls if m != "GET"]


class MainTest(unittest.TestCase):
    def run_main(self, command, api, **env):
        with tempfile.NamedTemporaryFile("r", suffix=".out") as out:
            base = {"GITHUB_REPOSITORY": "yousan/hataori", "PR_NUMBER": str(api.pr["number"]),
                    "RUN_URL": RUN_URL, "GITHUB_OUTPUT": out.name}
            base.update(env)
            stdout = io.StringIO()
            code = cr.main(["claude_review.py", command], base, api, NOW, stdout)
            return code, dict(line.split("=", 1) for line in out.read().split()), stdout.getvalue()

    def decide_env(self, pr, **kw):
        ev = event(pr, **kw)
        return {"EVENT_ACTION": ev["action"], "EVENT_LABEL": ev["label"],
                "EVENT_HEAD_SHA": ev["head"], "REVIEW_TOKEN_PRESENT": ev["token_present"]}

    def test_run_writes_pending_and_outputs(self):
        api = FakeAPI(READY)
        code, outputs, _ = self.run_main("decide", api, **self.decide_env(READY))
        self.assertEqual(code, 0)
        head = READY["head"]["sha"]
        self.assertEqual(outputs, {"run": "true", "head": head, "base": READY["base"]["sha"]})
        self.assertEqual(api.writes(), [("POST", f"/repos/yousan/hataori/statuses/{head}")])
        self.assertEqual(api.calls[-1][2]["state"], "pending")
        self.assertEqual(api.calls[-1][2]["context"], "hataori/claude-review")

    def test_request_label_is_consumed(self):
        api = FakeAPI(READY)
        env = self.decide_env(READY, action="labeled", label=cr.REQUEST_LABEL)
        self.run_main("decide", api, **env)
        self.assertEqual(api.writes()[0],
                         ("DELETE", "/repos/yousan/hataori/issues/2175/labels/review%3Aclaude-request"))

    def test_refusal_fails_without_a_record(self):
        api = FakeAPI(DRAFT)
        code, outputs, stdout = self.run_main("decide", api, **self.decide_env(DRAFT))
        self.assertEqual(code, 1)
        self.assertEqual(outputs, {"run": "false", "head": "", "base": ""})
        self.assertEqual(api.writes(), [])
        self.assertIn("::error::No Claude review", stdout)

    def test_fork_request_label_cannot_be_removed(self):
        api = FakeAPI(FORK, label_error=403)
        env = self.decide_env(FORK, action="labeled", label=cr.REQUEST_LABEL)
        env["GITHUB_REPOSITORY"] = "cli/cli"
        code, outputs, _ = self.run_main("decide", api, **env)
        self.assertEqual((code, outputs["run"]), (1, "false"))

    def test_skip_succeeds_without_a_record(self):
        api = FakeAPI(CLAUDE)
        code, outputs, _ = self.run_main("decide", api, **self.decide_env(CLAUDE))
        self.assertEqual((code, outputs["run"], api.writes()), (0, "false", []))

    def test_record_posts_then_marks_success(self):
        api = FakeAPI(READY)
        head = READY["head"]["sha"]
        code, _, _ = self.run_main("record", api, REQUESTED_HEAD=head,
                                   REVIEW_RESULT="success", STRUCTURED_OUTPUT=FINDINGS)
        self.assertEqual(code, 0)
        self.assertEqual(api.writes(), [("POST", "/repos/yousan/hataori/issues/2175/comments"),
                                        ("POST", f"/repos/yousan/hataori/statuses/{head}")])
        self.assertEqual(api.calls[-1][2]["state"], "success")

    def test_record_failure_has_no_comment(self):
        api = FakeAPI(READY)
        head = READY["head"]["sha"]
        code, _, _ = self.run_main("record", api, REQUESTED_HEAD=head,
                                   REVIEW_RESULT="failure", STRUCTURED_OUTPUT="")
        self.assertEqual(code, 1)
        self.assertEqual(api.writes(), [("POST", f"/repos/yousan/hataori/statuses/{head}")])
        self.assertEqual(api.calls[-1][2]["state"], "failure")


def jobs(text):
    """Splits the workflow into {job name: its text} by indentation."""
    body = text.split("\njobs:\n", 1)[1]
    return {m.group(1): m.group(2) for m in
            re.finditer(r"^  ([\w-]+):\n((?:    .*\n|\s*\n)*)", body, re.M)}


def workflow_problems(text):
    """Returns the guards claude-review.yml no longer keeps."""
    problems = []
    trigger = text.split("\non:\n", 1)[1].split("\npermissions:", 1)[0]
    if trigger.strip() != "pull_request:\n    types: [ready_for_review, labeled]":
        problems.append("triggers other than pull_request ready_for_review/labeled")
    for bad in ("pull_request_target", "issue_comment", "workflow_run"):
        if bad in text:
            problems.append(f"mentions {bad}")
    if "\npermissions: {}\n" not in text:
        problems.append("workflow permissions are not empty")
    for use in re.findall(r"^\s*(?:- )?uses: (\S+)", text, re.M):
        if not re.search(r"@[0-9a-f]{40}$", use):
            problems.append(f"unpinned {use}")
    j = jobs(text)
    if set(j) != {"decide", "review", "record"}:
        return problems + [f"jobs are {sorted(j)}"]
    secret_lines = [line.strip() for line in text.splitlines() if "secrets." in line]
    if secret_lines != ["REVIEW_TOKEN_PRESENT: ${{ secrets.CLAUDE_CODE_OAUTH_TOKEN != '' }}",
                        "claude_code_oauth_token: ${{ secrets.CLAUDE_CODE_OAUTH_TOKEN }}"]:
        problems.append(f"secret references are {secret_lines}")
    if "claude_code_oauth_token" not in j["review"]:
        problems.append("the credential is not in the review job")
    for name in ("decide", "record"):
        if "ref: ${{ github.event.pull_request.base.sha }}" not in j[name]:
            problems.append(f"{name} does not run the base commit's script")
        if "anthropics/" in j[name]:
            problems.append(f"{name} runs Claude")
    for name, job in j.items():
        if "persist-credentials: false" not in job:
            problems.append(f"{name} keeps the checkout credential")
    review = j["review"]
    perms = review.split("permissions:\n", 1)[1].split("outputs:", 1)[0]
    if perms.split() != ["contents:", "read", "pull-requests:", "read"]:
        problems.append("the review job's token is not read-only")
    if "needs.decide.outputs.run == 'true'" not in review:
        problems.append("the review does not wait for the decision")
    for arg in ("--tools Read,Grep,Glob", "--permission-mode dontAsk",
                "--setting-sources user", "--strict-mcp-config",
                "--disallowedTools 'Read(./.git/**),Grep(./.git/**),Glob(./.git/**)'",
                'allow_fork_prs: "false"', "find . -path ./.git -prune -o -type l -print0 | xargs -0 -r rm -f --"):
        if not re.search(rf"^\s*{re.escape(arg)}$", review, re.M):
            problems.append(f"review lacks the line {arg}")
    for flag in ("allowed_non_write_users", "allowed_bots", "Bash", "Write", "Edit",
                 "WebFetch", "show_full_output", "pull_request.title", "pull_request.body"):
        if flag in review:
            problems.append(f"review uses {flag}")
    schema = re.search(r"--json-schema '(.*)'", review)
    if not schema or json.loads(schema.group(1)) != cr.SCHEMA:
        problems.append("the review schema differs from claude_review.SCHEMA")
    if "always() && needs.decide.outputs.run == 'true'" not in j["record"]:
        problems.append("a pending record could be left without a result")
    return problems


class WorkflowTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        with open(WORKFLOW) as f:
            cls.text = f.read()

    def test_guards_hold(self):
        self.assertEqual(workflow_problems(self.text), [])

    def mutated(self, old, new):
        self.assertIn(old, self.text)
        return workflow_problems(self.text.replace(old, new, 1))

    def test_guard_removal_controls(self):
        cases = [
            ("types: [ready_for_review, labeled]", "types: [ready_for_review, labeled, synchronize]"),
            ("  pull_request:\n", "  pull_request_target:\n"),
            ("permissions: {}", "permissions: write-all"),
            ("anthropics/claude-code-action@d305b0f28abc435c6c13fb5a49abec683fbfc74f",
             "anthropics/claude-code-action@v1"),
            ("          GH_TOKEN: ${{ github.token }}\n          PR_NUMBER",
             "          GH_TOKEN: ${{ secrets.CLAUDE_CODE_OAUTH_TOKEN }}\n          PR_NUMBER"),
            ("      contents: read\n      pull-requests: read",
             "      contents: read\n      pull-requests: write"),
            ("ref: ${{ github.event.pull_request.base.sha }}\n          persist-credentials: false\n          sparse-checkout: .github/ci\n      - id: decide",
             "ref: ${{ github.event.pull_request.head.sha }}\n          persist-credentials: false\n          sparse-checkout: .github/ci\n      - id: decide"),
            ("--tools Read,Grep,Glob", "--tools Read,Grep,Glob,Bash"),
            ("--permission-mode dontAsk", "--permission-mode auto"),
            ("--setting-sources user", "--setting-sources user,project"),
            ("allow_fork_prs: \"false\"", "allow_fork_prs: \"true\""),
            ("find . -path ./.git -prune -o -type l -print0 | xargs -0 -r rm -f --\n", ""),
            ('"enum":["blocking","non-blocking"]', '"enum":["blocking","non-blocking","nit"]'),
            ("if: always() && needs.decide.outputs.run == 'true'",
             "if: needs.decide.outputs.run == 'true'"),
        ]
        for old, new in cases:
            with self.subTest(old=old):
                self.assertNotEqual(self.mutated(old, new), [])

    def test_job_level_filter_matches_the_script(self):
        decide = jobs(self.text)["decide"]
        self.assertIn(f"github.event.label.name == '{cr.REQUEST_LABEL}'", decide)
        self.assertIn(f"'{cr.AUTHOR_LABEL}'", decide)


if __name__ == "__main__":
    unittest.main()
