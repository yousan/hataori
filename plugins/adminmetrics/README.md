# Admin metrics plugin

Implementation work for #1238 under #1204. The historical first-pass, inventory
and revised design remain intact. The maintainer's 2026-12-02 decision authorizes
plugin-local host collection and history; it does not expand the usage/quota
sections or grant access to production resources.

This subtree owns the selectable resource source and builtin collector. Runtime,
dashboard mounting and the public view contract belong to #1239/SAME179. The
shared data payload is being coordinated in that issue. No new listener, private
dashboard path or unmerged runtime operation is introduced here. Prometheus is
the ordered successor #1240; SNMP and quota expansion are excluded.

Tests and sample evidence use synthetic fixtures, temporary directories and fake
clocks. Do not run the collector against a production host to validate this PR.
