"""Chooses the commit a main push run diffs against to decide what to run.

A main push cancels the still-running runs of earlier main pushes of the same
workflow. Diffing from github.event.before would then skip the suites for the
commits whose runs were cancelled whenever the newest push changes only docs.
Instead, diff from the head of the newest earlier main push run of this
workflow that succeeded: a successful run proves its head's code, either by
running the suites or because its own range had no code change from an
earlier successful run. Cancelled, failed and other unsuccessful runs prove
nothing, so they are passed over.

Prints base=<sha> to GITHUB_OUTPUT, or base= (empty) when no such run is an
ancestor of this run's head or the API cannot be read: callers then run
everything.

Run: python3 .github/ci/main_diff_base.py
Needs GITHUB_API_URL, GITHUB_REPOSITORY, GITHUB_RUN_ID, GITHUB_SHA,
GITHUB_OUTPUT and GH_TOKEN with actions: read and contents: read.
"""

import json
import os
import sys
import urllib.request

PER_PAGE = 100


def newest_success(runs, current):
    """Returns the newest run in the runs payload that can serve as a base.

    runs is a GET .../actions/workflows/{id}/runs payload, newest first;
    current is the GET .../actions/runs/{id} payload of this run. The base
    must be a successful main push run of the same workflow created before
    this one, so a rerun of an old run does not compare against later runs.
    """
    for run in runs.get("workflow_runs", []):
        if (run.get("workflow_id") == current["workflow_id"]
                and run.get("head_branch") == "main"
                and run.get("event") == "push"
                and run.get("status") == "completed"
                and run.get("conclusion") == "success"
                and run.get("id") != current["id"]
                and run.get("created_at", "") < current["created_at"]):
            return run
    return None


def is_ancestor(compare):
    """Reads a GET .../compare/{base}...{head} payload: is base in head's history?"""
    return compare.get("status") in ("ahead", "identical")


def choose(get, repo, run_id, head_sha):
    """Returns (base sha or "", reason). get(path) returns the decoded JSON."""
    current = get(f"/repos/{repo}/actions/runs/{run_id}")
    runs = get(f"/repos/{repo}/actions/workflows/{current['workflow_id']}/runs"
               f"?branch=main&event=push&status=success&exclude_pull_requests=true"
               f"&per_page={PER_PAGE}")
    run = newest_success(runs, current)
    if run is None:
        return "", f"no successful earlier main push run in the newest {PER_PAGE}"
    base = run["head_sha"]
    if not is_ancestor(get(f"/repos/{repo}/compare/{base}...{head_sha}?per_page=1")):
        return "", f"run {run['id']} head {base} is not an ancestor of {head_sha}"
    return base, f"run {run['id']} succeeded on {base}"


def github_get(api, token):
    def get(path):
        req = urllib.request.Request(api + path, headers={
            "Accept": "application/vnd.github+json",
            "Authorization": f"Bearer {token}",
            "X-GitHub-Api-Version": "2022-11-28",
        })
        with urllib.request.urlopen(req, timeout=30) as resp:
            return json.load(resp)
    return get


def main(env=os.environ, get=None, stdout=sys.stdout):
    get = get or github_get(env["GITHUB_API_URL"], env["GH_TOKEN"])
    try:
        base, reason = choose(get, env["GITHUB_REPOSITORY"], env["GITHUB_RUN_ID"],
                              env["GITHUB_SHA"])
    except Exception as e:  # Any doubt runs everything.
        base, reason = "", f"cannot read the runs ({e})"
    if base:
        print(f"Diff base: {base} ({reason})", file=stdout)
    else:
        print(f"::warning::No proven main diff base, running everything: {reason}",
              file=stdout)
    with open(env["GITHUB_OUTPUT"], "a") as out:
        out.write(f"base={base}\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
