# Unverified CLI notice catalog inventory

Issue: #1726, part of #1643. This is data and independent tests only; the
runner and message delivery do not use the catalog yet.

## Source

- Inspected commit: `d27bc14e912b6235038aea1919c30ddace669d7d`.
- File: `internal/runner/version_notice.go`.
- Function: `(*Runner).sendVersionNotices`.
- Message: the `text := fmt.Sprintf(...)` passed to `r.TellOwner`.
- Catalog ID: `version.confined_launch_refused` (`kind: text`).

The single English source format is:

```text
%s confined launch refused: installed CLI %q; verified CLI %q. Pin the verified executable and apply any adapter command change using your normal operations procedure before closing and reopening the failed thread.
```

| Parameter | Source argument | Preparation before substitution |
| --- | --- | --- |
| `agent` | `o.agent` (`%s`) | Unchanged string, including empty or non-ASCII text |
| `installed` | `o.installed` (`%q`) | `strconv.Quote` once, including the surrounding double quotes |
| `verified` | `o.verified` (`%q`) | `strconv.Quote` once, including the surrounding double quotes |

Both languages use those same already-formatted strings. Templates contain
only field substitutions. A value containing template syntax stays literal;
it is never parsed again. The caller owns quoting, not the catalog.

The Japanese text says the confined launch was refused and retains the
existing instructions to pin the verified executable, apply adapter command
changes through normal operations, and then close and reopen the failed
thread. This is a translation of the recorded notice, not a change to that
procedure or permission to perform it.

## Examples and checks

`examples.json` has synthetic raw inputs and exact English/Japanese outputs
for ordinary versions, empty values, non-ASCII values, quotes/control
characters, and template-like values. These are application-owned text
examples, not CLI/service-output captures. Each expected string has no final
newline, matching the producer.

The tests use the standard library only. They read the producer's format
from Go source, without importing or executing runner code, and compare each
English result byte-for-byte with `fmt.Sprintf`. They also check both
languages, parameter identity, exact rendered examples and negative cases
for missing Japanese, a changed placeholder, duplicate IDs, missing declared
parameters and template functions. Neither the loader (#1722) nor sibling
catalog assets are needed.

## Deliberate exclusions

- No button or command description exists in this notice, so button-length
  checks do not apply.
- Runner log messages, outage keys, persistence, retries and `TellOwner`
  behavior are not catalog entries and are unchanged.
- No allowlist, validation, managed update, language configuration, loader,
  shared registration or runtime integration is added.
