# Astra confined supervisor follow-up (#1198)

This follow-up admits explicitly configured Astra model/effort only after
repeating the installed CLI confinement proof from #1088 in disposable
fixtures. The verified CLI version, Direct tool catalog, isolated state,
empty native environments and scope-bound authority remain required.
Ordinary worker defaults and later model-control stages are outside this change.

Implementation and acceptance evidence are pending. No production configuration,
service, worker or data is used. Independent Codex implementation and separate
confinement/authority reviews, mandatory Claude review, full final-head CI and
exact actual-main merge CI remain required before completion.
