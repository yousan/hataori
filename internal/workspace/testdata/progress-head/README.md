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
echo fixture | git -C sha1 hash-object -w --stdin
```

Each command ran as the observation runs it: with only `PATH=/dev/null`,
`GIT_EXEC_PATH=/dev/null`, `LC_ALL=C`,
`GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_ATTR_NOSYSTEM=1`,
`GIT_DIR=<repository>/.git`, `GIT_OPTIONAL_LOCKS=0`, `GIT_NO_LAZY_FETCH=1`,
`GIT_NO_REPLACE_OBJECTS=1` and `GIT_TERMINAL_PROMPT=0` set, and with
`-c core.fsmonitor=false -c core.hooksPath=/dev/null -c protocol.allow=never`.
The observation also sets an empty `GIT_ALLOW_PROTOCOL`, which refuses every
transport and does not change these outputs.

| File | Command | Exit |
| --- | --- | --- |
| `show-ref-sha1-git-2.43.0.txt` | `git -C sha1 show-ref --verify --hash HEAD` | 0 |
| `show-ref-sha256-git-2.43.0.txt` | `git -C sha256 show-ref --verify --hash HEAD` | 0 |
| `cat-file-commit-git-2.43.0.txt` | `git -C sha1 cat-file -t <the ID above>` | 0 |
| `cat-file-blob-git-2.43.0.txt` | `git -C sha1 cat-file -t <the fixture blob's ID>` | 0 |
| `symbolic-ref-unborn-git-2.43.0.txt` | `git -C unborn symbolic-ref --quiet HEAD` | 0 |

`git show-ref --verify --quiet HEAD` prints nothing; it exits 0 in `sha1` and
1 in `unborn`. `git config --name-only --get-regexp
'^(extensions\.partialclone|remote\.(.*\.)?(promisor|partialclonefilter))$'`
prints nothing and exits 1 in all three;
the observation reads only its exit code and whether it printed anything.

When a git release prints something else, add its capture next to these.
