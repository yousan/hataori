# Scoped worker target

`scopes[].supervisor.workers` is a non-negative integer target for the number
of ordinary worker threads running a turn in that scope. It defaults to zero;
zero disables capacity wakes. Each scope keeps its own target, and a scope
without a supervisor section still has no supervisor.

The configuration cut in #1364 only parses, validates and stores the target.
It does not send wakes, start workers or change admission limits. Wake delivery
and budget/recovery integration remain in #1361; completing this cut does not
complete parent #1255 or its actual-service and operator acceptance gates.
