"""Checks the concurrency groups of the workflows that run on train/** pushes.

A newer push to a train/** branch must cancel the older runs of that same
branch (#2884), while main pushes, pull requests, tags and manual runs keep
their groups. The test evaluates each workflow's real `concurrency` block with
a small evaluator for the subset of GitHub Actions expressions those blocks
use, for a series of simulated events.

Run: python3 -m unittest discover -s .github/ci -p 'test_workflow_concurrency.py'
"""

import os
import re
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
WORKFLOWS = os.path.join(HERE, "..", "workflows")

# Workflows on train/** whose main push runs already cancel each other (#1687).
MAIN_CANCELS = {"ci.yml", "desktop.yml", "desktop-first-turn.yml"}


class Expr:
    """Evaluates ==, !=, !, &&, ||, parentheses, string and number literals,
    context paths and the functions format and startsWith, as GitHub does:
    && and || return an operand, comparisons ignore string case."""

    TOKEN = re.compile(r"\s*(?:(\|\||&&|==|!=|!|\(|\)|,)|'((?:[^']|'')*)'|(\d+)|([A-Za-z_][\w.-]*))")

    def __init__(self, text, ctx):
        self.tokens, pos = [], 0
        text = text.strip()
        while pos < len(text):
            m = self.TOKEN.match(text, pos)
            if not m:
                raise ValueError(f"cannot parse {text[pos:]!r}")
            op, s, n, name = m.groups()
            if op:
                self.tokens.append(("op", op))
            elif s is not None:
                self.tokens.append(("str", s.replace("''", "'")))
            elif n:
                self.tokens.append(("num", int(n)))
            else:
                self.tokens.append(("name", name))
            pos = m.end()
        self.i, self.ctx = 0, ctx

    def value(self):
        v = self.or_()
        if self.i != len(self.tokens):
            raise ValueError(f"trailing tokens {self.tokens[self.i:]}")
        return v

    def peek(self, op):
        return self.i < len(self.tokens) and self.tokens[self.i] == ("op", op)

    def take(self, op):
        if not self.peek(op):
            raise ValueError(f"expected {op} at {self.tokens[self.i:]}")
        self.i += 1

    def or_(self):
        v = self.and_()
        while self.peek("||"):
            self.i += 1
            w = self.and_()
            v = v if v else w
        return v

    def and_(self):
        v = self.cmp()
        while self.peek("&&"):
            self.i += 1
            w = self.cmp()
            v = w if v else v
        return v

    def cmp(self):
        v = self.unary()
        for op in ("==", "!="):
            if self.peek(op):
                self.i += 1
                w = self.unary()
                a = v.lower() if isinstance(v, str) else v
                b = w.lower() if isinstance(w, str) else w
                return (a == b) == (op == "==")
        return v

    def unary(self):
        if self.peek("!"):
            self.i += 1
            return not self.unary()
        return self.primary()

    def primary(self):
        kind, tok = self.tokens[self.i]
        self.i += 1
        if (kind, tok) == ("op", "("):
            v = self.or_()
            self.take(")")
            return v
        if kind in ("str", "num"):
            return tok
        if kind != "name":
            raise ValueError(f"unexpected {tok}")
        if self.peek("("):
            self.i += 1
            args = [self.or_()]
            while self.peek(","):
                self.i += 1
                args.append(self.or_())
            self.take(")")
            if tok == "format":
                return re.sub(r"\{(\d+)\}", lambda m: str(args[1 + int(m.group(1))]), args[0])
            if tok == "startsWith":
                return str(args[0]).lower().startswith(str(args[1]).lower())
            raise ValueError(f"unknown function {tok}")
        v = self.ctx
        for part in tok.split("."):
            v = v.get(part) if isinstance(v, dict) else None
        return v


def render(template, ctx):
    """Replaces each ${{ }} in a workflow value; a whole-value expression keeps its type."""
    one = r"\$\{\{((?:(?!\}\}).)*)\}\}"
    m = re.fullmatch(one, template)
    if m:
        return Expr(m.group(1), ctx).value()
    return re.sub(one, lambda m: str(Expr(m.group(1), ctx).value()), template)


def load(name):
    with open(os.path.join(WORKFLOWS, name)) as f:
        text = f.read()
    title = re.search(r"^name:\s*(.+)$", text, re.M).group(1).strip()
    block = re.search(r"^concurrency:\n((?:[ ]+.*\n)+)", text, re.M).group(1)
    group = re.search(r"^\s+group:\s*(.+)$", block, re.M).group(1).strip()
    cancel = re.search(r"^\s+cancel-in-progress:\s*(.+)$", block, re.M).group(1).strip()
    return text, title, group, cancel


def runs_on_train_push(text):
    """Whether the workflow's on.push.branches lists train/**."""
    on = re.search(r"^on:\n((?:(?:[ ]+.*)?\n)+)", text, re.M).group(1)
    push = re.search(r"^  push:\n((?:(?:    .*)?\n)*)", on, re.M)
    return bool(push) and re.search(r"branches:.*'train/\*\*'", push.group(1)) is not None


def event(title, name, ref, run_id, pr=None):
    ev = {"pull_request": {"number": pr}} if pr else {}
    return {"github": {"workflow": title, "event_name": name, "ref": ref,
                       "run_id": run_id, "event": ev}}


class WorkflowConcurrency(unittest.TestCase):
    def setUp(self):
        self.train = sorted(n for n in os.listdir(WORKFLOWS) if n.endswith(".yml")
                            and runs_on_train_push(load_text(n)))

    def concurrency(self, name, ctx):
        _, _, group, cancel = load(name)
        return render(group, ctx), bool(render(cancel, ctx))

    def test_the_train_workflows_are_found(self):
        self.assertEqual(self.train, ["ci.yml", "desktop-first-turn.yml", "desktop.yml", "tmux.yml"])

    def test_newer_train_push_cancels_the_older_one_on_its_ref(self):
        for name in self.train:
            title = load(name)[1]
            with self.subTest(name):
                older = self.concurrency(name, event(title, "push", "refs/heads/train/a-1", 101))
                newer = self.concurrency(name, event(title, "push", "refs/heads/train/a-1", 102))
                self.assertEqual(older[0], newer[0])
                self.assertTrue(newer[1], "cancel-in-progress is false on a train push")

    def test_other_train_refs_never_cancel_each_other(self):
        for name in self.train:
            title = load(name)[1]
            with self.subTest(name):
                a = self.concurrency(name, event(title, "push", "refs/heads/train/a-1", 101))
                b = self.concurrency(name, event(title, "push", "refs/heads/train/a-2", 102))
                c = self.concurrency(name, event(title, "push", "refs/heads/train/a-1/x", 103))
                self.assertEqual(len({a[0], b[0], c[0]}), 3)

    def test_pull_request_groups_are_unchanged(self):
        for name in self.train:
            title = load(name)[1]
            with self.subTest(name):
                got = self.concurrency(name, event(title, "pull_request", "refs/pull/7/merge", 101, pr=7))
                self.assertEqual(got, (f"{title}-pr-7", True))

    def test_main_push_groups_are_unchanged(self):
        for name in self.train:
            title = load(name)[1]
            with self.subTest(name):
                got = self.concurrency(name, event(title, "push", "refs/heads/main", 101))
                want = (f"{title}-main", True) if name in MAIN_CANCELS else (f"{title}-run-101", False)
                self.assertEqual(got, want)

    def test_tags_and_manual_runs_keep_one_group_per_run(self):
        for name in self.train:
            title = load(name)[1]
            with self.subTest(name):
                for ev, ref in (("push", "refs/tags/v1.2.3"), ("workflow_dispatch", "refs/heads/train/a-1"),
                                ("push", "refs/heads/feature/train/x")):
                    self.assertEqual(self.concurrency(name, event(title, ev, ref, 101)),
                                     (f"{title}-run-101", False))


def load_text(name):
    with open(os.path.join(WORKFLOWS, name)) as f:
        return f.read()


if __name__ == "__main__":
    unittest.main()
