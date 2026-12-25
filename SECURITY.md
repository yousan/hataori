# Security

## Reporting a vulnerability

Report it privately through [GitHub's vulnerability form](https://github.com/yousan/hataori/security/advisories/new). Please do not open a public issue.

Say what an attacker needs to have, what they gain, and how you saw it happen. Fixes go to `main`; older builds are not patched.

## What hataori can do on your machine

hataori runs coding agents as your own user, on orders that arrive from chat. Before you turn it on, know that:

- **An order runs commands.** By default, agent sessions are allowed to use their tools without asking. Anyone who can give orders in a channel can, through the agent, do what your user can do.
- **Who may order is set in the configuration.** Messages from anyone else never reach an agent. Keep the channel private and the list short.
- **Each thread has its own clone, not its own sandbox.** The clone keeps agents out of each other's files. It does not fence them off from the rest of your machine. For that, run hataori as a separate user, in a virtual machine or on a spare computer. Codex threads can also run in Codex's own sandbox (`adapters.codex.sandbox`), which is off by default.
- **The bot token is a key.** Whoever holds it can act as your bot. hataori reads it from a file in `config/`, which only you should be able to read.
- **Text from the internet can carry instructions.** An agent that reads an issue or a web page may be told things by whoever wrote it. Review what comes back before you merge it.
