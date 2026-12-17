"""Routes and records the isolated Claude Actions review of a pull request.

.github/workflows/claude-review.yml runs this script from the pull request's
base commit, never from its head, in jobs that hold no Claude credential:

  decide  Decides whether an event may start a Claude review of the exact
          current head. Prints run=, head= and base= to GITHUB_OUTPUT. A run
          writes a pending status on the head, which deduplicates later
          requests for it. A request that must not run on this head fails the
          job with an actionable message and writes no status.
  record  After the review job, rereads the pull request and binds the result
          to the requested head: a success status and a review comment only
          when the review succeeded and the head is still that exact, ready,
          same-repository, non-Claude-authored head. Anything else records a
          failure on the requested head, which never counts as a review.

The status context is the review record. Its states mean:
  pending  a review of this head was requested and is running;
  success  a review of this exact head was delivered (the comment says what);
  failure  no review counts for this head; only a controlled re-request
           (the review:claude-request label) may try again.

No result is classified as quota exhaustion here: a failed run is a failure.
A same-vendor fallback review needs established exhaustion and stays outside
this workflow (docs/development/claude-review.md).

Run: python3 .github/ci/claude_review.py decide|record
Needs GITHUB_API_URL, GITHUB_REPOSITORY, GITHUB_OUTPUT, GH_TOKEN (pull
requests and statuses write), PR_NUMBER and RUN_URL; decide also EVENT_ACTION,
EVENT_LABEL, EVENT_HEAD_SHA and REVIEW_TOKEN_PRESENT; record also
REQUESTED_HEAD, REVIEW_RESULT and STRUCTURED_OUTPUT.
"""

import datetime
import json
import os
import re
import sys
import urllib.error
import urllib.parse
import urllib.request

CONTEXT = "hataori/claude-review"
REQUEST_LABEL = "review:claude-request"
AUTHOR_LABEL = "agent:claude-code"
READY = "ready_for_review"
LABELED = "labeled"
# A pending status older than this belongs to a run that cannot still be
# reviewing (the review job times out well before it): it counts as failed.
PENDING_LIMIT = datetime.timedelta(hours=2)
SHA = re.compile(r"^[0-9a-f]{40}$")
COMMENT_LIMIT = 60000

# The --json-schema the review job passes to Claude. A static test keeps the
# workflow's copy equal to this one.
SCHEMA = {
    "type": "object",
    "additionalProperties": False,
    "required": ["verdict", "summary", "findings"],
    "properties": {
        "verdict": {"type": "string", "enum": ["no-findings", "findings"]},
        "summary": {"type": "string"},
        "findings": {
            "type": "array",
            "items": {
                "type": "object",
                "additionalProperties": False,
                "required": ["severity", "location", "problem"],
                "properties": {
                    "severity": {"type": "string",
                                 "enum": ["blocking", "non-blocking"]},
                    "location": {"type": "string"},
                    "problem": {"type": "string"},
                },
            },
        },
    },
}

RUN, SKIP, REFUSE = "run", "skip", "refuse"


def short(sha):
    return sha[:12]


def same_repository(pr):
    """A head repository that is missing (deleted fork) is not the same."""
    head = (pr.get("head") or {}).get("repo") or {}
    base = (pr.get("base") or {}).get("repo") or {}
    name = head.get("full_name")
    return bool(name) and name.lower() == (base.get("full_name") or "").lower()


def author_label(pr):
    """Returns "exact", "variant" (a case variant, refused) or ""."""
    names = [label.get("name", "") for label in pr.get("labels", [])]
    if AUTHOR_LABEL in names:
        return "exact"
    if any(n.lower() == AUTHOR_LABEL for n in names):
        return "variant"
    return ""


def review_status(combined):
    """Returns this workflow's latest status in a GET .../commits/{sha}/status
    payload, which lists only the newest status of each context, or None."""
    for status in combined.get("statuses", []):
        if status.get("context") == CONTEXT:
            return status
    return None


def parse_time(value):
    return datetime.datetime.strptime(value, "%Y-%m-%dT%H:%M:%SZ").replace(
        tzinfo=datetime.timezone.utc)


def current_head(pr, head):
    """Why pr is not an open, ready, same-repository pull request at exactly
    head, or "" when it is. Every caller refuses on any reason."""
    if not SHA.match(head or ""):
        return "the requested head is not a full commit SHA"
    if pr.get("state") != "open":
        return "the pull request is not open"
    if not same_repository(pr):
        return ("the head is in a fork: pull requests from forks get no review "
                "credential; review it through another route")
    if pr["head"].get("sha") != head:
        return (f"the head moved from {short(head)} to "
                f"{short(pr['head'].get('sha') or '')}: request a review of the "
                f"current head with the {REQUEST_LABEL} label")
    if not SHA.match((pr.get("base") or {}).get("sha") or ""):
        return "the base is not a full commit SHA"
    if pr.get("draft") is not False:
        return f"the pull request is a draft: mark it ready or add {REQUEST_LABEL} once ready"
    if author_label(pr) == "variant":
        return f"a case variant of {AUTHOR_LABEL} is attached; only the exact name routes"
    return ""


def decide(pr, combined, event, now):
    """Returns (RUN|SKIP|REFUSE, reason) for one pull_request event.

    pr is GET .../pulls/{n}, read after the event; combined is GET
    .../commits/{head}/status for the event's head. event holds action,
    label, head (the payload's head SHA) and token_present.
    """
    action = event["action"]
    if action == LABELED and event["label"] != REQUEST_LABEL:
        return SKIP, f"label {event['label']!r} does not request a review"
    if action not in (READY, LABELED):
        return REFUSE, f"event {action!r} does not request a review"
    reason = current_head(pr, event["head"])
    if reason:
        return REFUSE, reason
    if author_label(pr) == "exact":
        return SKIP, (f"{AUTHOR_LABEL} is attached: the ordinary review of a "
                      "Claude-authored head is the other vendor's (Codex)")
    if event["token_present"] != "true":
        return REFUSE, ("CLAUDE_CODE_OAUTH_TOKEN is not available to this run: "
                        "ask the repository owner; no review ran")
    status = review_status(combined)
    state = status.get("state") if status else None
    if state == "success":
        return SKIP, f"{short(event['head'])} already has a delivered review"
    if state == "pending" and now - parse_time(status["updated_at"]) < PENDING_LIMIT:
        return SKIP, f"a review of {short(event['head'])} is already running"
    if state is not None and action != LABELED:
        return REFUSE, (f"an earlier review of {short(event['head'])} did not "
                        f"succeed: retry only with the {REQUEST_LABEL} label")
    return RUN, f"review {short(event['head'])}"


def review_body(structured):
    """Validates a structured_output string against SCHEMA's shape and
    returns the parsed review, or None when it does not match."""
    try:
        review = json.loads(structured)
    except (TypeError, ValueError):
        return None
    if (not isinstance(review, dict) or set(review) != {"verdict", "summary", "findings"}
            or review["verdict"] not in ("no-findings", "findings")
            or not isinstance(review["summary"], str)
            or not isinstance(review["findings"], list)):
        return None
    for f in review["findings"]:
        if (not isinstance(f, dict) or set(f) != {"severity", "location", "problem"}
                or f["severity"] not in ("blocking", "non-blocking")
                or not isinstance(f["location"], str)
                or not isinstance(f["problem"], str)):
            return None
    if (review["verdict"] == "findings") != bool(review["findings"]):
        return None
    return review


def inert(text):
    """Keeps review text from mentioning people or forging the record marker."""
    return text.replace("@", "@​").replace("<!--", "&lt;!--")


def comment(review, head, run_url):
    lines = [
        f"<!-- {CONTEXT} head={head} -->",
        f"**Independent Claude review** of `{head}` ([run]({run_url}))",
        "",
        "Verdict: " + ("no findings" if review["verdict"] == "no-findings" else "findings"),
        "",
        inert(review["summary"]),
    ]
    if review["findings"]:
        lines.append("")
    for f in review["findings"]:
        location = f["location"].replace("`", "'")
        lines.append(f"- **{f['severity']}** `{inert(location)}`: {inert(f['problem'])}")
    body = "\n".join(lines)
    if len(body) > COMMENT_LIMIT:
        body = body[:COMMENT_LIMIT] + "\n\n(truncated)"
    return body


def record(pr, head, result, structured, run_url):
    """Returns (state, description, comment body or None) for the requested
    head, given the review job's result and its structured_output."""
    reason = current_head(pr, head)
    if not reason and author_label(pr) == "exact":
        reason = f"{AUTHOR_LABEL} was attached during the review"
    if reason:
        return "failure", f"Stale, not counted: {reason}", None
    review = review_body(structured) if result == "success" else None
    if review is None:
        return "failure", (f"No review delivered (job {result}); not quota-classified. "
                           f"Retry with {REQUEST_LABEL}"), None
    return "success", f"Review delivered for {short(head)}", comment(review, head, run_url)


def github(api, token):
    def call(method, path, body=None):
        data = None if body is None else json.dumps(body).encode()
        req = urllib.request.Request(api + path, data=data, method=method, headers={
            "Accept": "application/vnd.github+json",
            "Authorization": f"Bearer {token}",
            "X-GitHub-Api-Version": "2022-11-28",
        })
        with urllib.request.urlopen(req, timeout=30) as resp:
            raw = resp.read()
            return json.loads(raw) if raw else None
    return call


def set_status(call, repo, head, state, description, run_url):
    call("POST", f"/repos/{repo}/statuses/{head}", {
        "state": state, "context": CONTEXT, "target_url": run_url,
        "description": description[:140],
    })


def consume_request_label(call, repo, number):
    """Removes the request label so that adding it again is a new request."""
    name = urllib.parse.quote(REQUEST_LABEL, safe="")
    try:
        call("DELETE", f"/repos/{repo}/issues/{number}/labels/{name}")
    except urllib.error.HTTPError as e:
        # 404: already removed. 403: a fork's run gets a read-only token; the
        # decision refuses forks anyway.
        if e.code not in (403, 404):
            raise


def main(argv=sys.argv, env=os.environ, call=None, now=None, stdout=sys.stdout):
    if len(argv) != 2 or argv[1] not in ("decide", "record"):
        print("usage: claude_review.py decide|record", file=sys.stderr)
        return 2
    call = call or github(env["GITHUB_API_URL"], env["GH_TOKEN"])
    now = now or datetime.datetime.now(datetime.timezone.utc)
    repo, number, run_url = env["GITHUB_REPOSITORY"], env["PR_NUMBER"], env["RUN_URL"]
    if not number.isdigit():
        print("::error::PR_NUMBER is not a number", file=stdout)
        return 1
    if argv[1] == "decide":
        return run_decide(call, env, repo, number, run_url, now, stdout)
    return run_record(call, env, repo, number, run_url, stdout)


def run_decide(call, env, repo, number, run_url, now, stdout):
    event = {"action": env["EVENT_ACTION"], "label": env.get("EVENT_LABEL", ""),
             "head": env["EVENT_HEAD_SHA"], "token_present": env["REVIEW_TOKEN_PRESENT"]}
    if event["action"] == LABELED and event["label"] == REQUEST_LABEL:
        consume_request_label(call, repo, number)
    pr = call("GET", f"/repos/{repo}/pulls/{number}")
    combined = {}
    if SHA.match(event["head"]):
        combined = call("GET", f"/repos/{repo}/commits/{event['head']}/status?per_page=100")
    kind, reason = decide(pr, combined, event, now)
    run = kind == RUN
    if run:
        set_status(call, repo, event["head"], "pending",
                   f"Review requested for {short(event['head'])}", run_url)
    with open(env["GITHUB_OUTPUT"], "a") as out:
        out.write(f"run={'true' if run else 'false'}\n")
        out.write(f"head={event['head'] if run else ''}\n")
        out.write(f"base={pr['base']['sha'] if run else ''}\n")
    if kind == REFUSE:
        print(f"::error::No Claude review: {reason}", file=stdout)
        return 1
    print(f"{'Running' if run else 'Skipped'}: {reason}", file=stdout)
    return 0


def run_record(call, env, repo, number, run_url, stdout):
    head = env["REQUESTED_HEAD"]
    if not SHA.match(head):
        print("::error::REQUESTED_HEAD is not a full commit SHA", file=stdout)
        return 1
    pr = call("GET", f"/repos/{repo}/pulls/{number}")
    state, description, body = record(pr, head, env["REVIEW_RESULT"],
                                      env.get("STRUCTURED_OUTPUT", ""), run_url)
    if body is not None:
        call("POST", f"/repos/{repo}/issues/{number}/comments", {"body": body})
    set_status(call, repo, head, state, description, run_url)
    if state != "success":
        print(f"::error::{description}", file=stdout)
        return 1
    print(description, file=stdout)
    return 0


if __name__ == "__main__":
    sys.exit(main())
