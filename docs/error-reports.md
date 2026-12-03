# Sending failure reports

Implementation in progress for #1517. No tracker destination ships with hataori.
An empty destination preserves the existing private draft offer and command.

The configured tracker receives only explicitly selected draft fields and the
summary returned by the existing scrubbed-summary function. Thread identities,
links, raw events and conversation text are never serialized into a tracker
request. The owner chooses once, always, or do not send. Durable claims precede
summary and network calls; ambiguous delivery is never replayed after restart.

This feature depends on the readable-summary change in #1415 / #1418. That
change lands first; its owner retains the scrubber implementation.
