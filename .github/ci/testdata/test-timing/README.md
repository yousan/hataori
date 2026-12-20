# Captured `go test -json`

Real output of Go 1.27.4 for `test_test_timing.py`. The sources are in `src/`,
stored as `.txt` so that no Go command builds them. They are a module
`example.com/m` with packages `a`, `b`, `c`, `d`, `e` and `f`. Every file was captured
with `TZ=UTC`, `-trimpath` and no environment beyond the module:

- `pass-fail.jsonl`: `go test -json -count=1 -trimpath ./a ./b`
- `cached.jsonl`: `go test -json -trimpath ./b`, run a second time
- `timeout.jsonl`: `go test -json -count=1 -trimpath -timeout 1s ./c`
- `buildfail.jsonl`: `go test -json -count=1 -trimpath ./d`
- `vetfail.jsonl`: `go test -json -count=1 -trimpath ./e`, whose vet check fails:
  build diagnostics arrive as JSON events too, so stdout holds nothing else
- `subtests.jsonl`: `go test -json -count=1 -trimpath ./f`: one test whose
  subtests pass, and one that passes while one of its subtests skips

When Go's output changes, add the new capture next to these.
