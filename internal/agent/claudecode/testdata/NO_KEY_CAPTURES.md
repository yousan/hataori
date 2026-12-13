# No-key capture preparation (#2332)

This tooling prepares command-hook and home-folder observations for #855.
It does not collect real evidence as part of ordinary tests, establish parser
acceptance, or complete #855. The home-folder variant is never answered;
unknown text receives no key.

The dedicated collector and its offline harness are described here as they
are implemented. Do not use `TestLiveTrustFiles` for these observations:
that older collector can send codec-proposed input.
