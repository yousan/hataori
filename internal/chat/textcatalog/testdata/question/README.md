# Question and approval wrappers

Issue #1760 is a data-only cut of #1736. `inventory.json` records the merged
source, function and exact source expression for every row, plus exclusions.
The catalog contains display text only, never action tokens or reason codes.

`examples.json` contains per-row and composed English/Japanese examples.
Each recipe substitutes already formatted values once, including template-like
text, newlines, Unicode and action tokens. Joins preserve existing formatting.
Proposal examples cover start/research/send/deferred, answering an open question,
metadata present/absent, every known result and empty/unknown fallbacks.

English proposal examples also run against copies of the two pure producer
functions. The tests compare their AST bodies with the real source before using
them as oracles. These copies are tests only, independent of the loader and chat
runtime. Refresh the inventory and fixtures explicitly if producer wording changes.
Other wrappers are pinned by exact function-local source expressions and goldens.

Deferred `run` only acknowledges queue registration, with delivery unconfirmed.
There is no delivered deferred-proposal wrapper in the inspected source. Normal
`send`/`run` uses the existing sent wrapper. No runtime integration, platform or
real-service proof, authority behavior change, or parent completion is claimed.
