# progress-head captures

Real output of the git commands that `progress_head.go` parses, captured with
git 2.43.0 on Linux from disposable repositories. Each file holds the
command's standard output byte for byte.

The repositories were made with fixed identities and dates, so the object IDs
are reproducible:

```sh
export GIT_AUTHOR_NAME=fixture GIT_AUTHOR_EMAIL=fixture@example.invalid \
  GIT_COMMITTER_NAME=fixture GIT_COMMITTER_EMAIL=fixture@example.invalid \
  GIT_AUTHOR_DATE=2026-01-01T00:00:00Z GIT_COMMITTER_DATE=2026-01-01T00:00:00Z
git init -q -b main sha1 && git -C sha1 commit -q --allow-empty -m fixture
git init -q -b main --object-format=sha256 sha256 && git -C sha256 commit -q --allow-empty -m fixture
git init -q -b main unborn
```

Each command ran as the observation runs it: with only `PATH`, `LC_ALL=C`,
`GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_OPTIONAL_LOCKS=0`
and `GIT_CEILING_DIRECTORIES` set, and with
`-c core.fsmonitor=false -c core.hooksPath=/dev/null -c protocol.allow=never`.

| File | Command | Exit |
| --- | --- | --- |
| `rev-parse-sha1-git-2.43.0.txt` | `git -C sha1 rev-parse --verify --quiet --end-of-options HEAD` | 0 |
| `rev-parse-sha256-git-2.43.0.txt` | `git -C sha256 rev-parse --verify --quiet --end-of-options HEAD` | 0 |
| `rev-parse-unborn-git-2.43.0.txt` | `git -C unborn rev-parse --verify --quiet --end-of-options HEAD` | 1 |
| `symbolic-ref-unborn-git-2.43.0.txt` | `git -C unborn symbolic-ref --quiet HEAD` | 0 |

When a git release prints something else, add its capture next to these.
