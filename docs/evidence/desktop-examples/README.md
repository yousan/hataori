# Desktop first launch: example starters (#1332)

Synthetic screenshots of the real `DesktopHome` component, rendered in a headless
browser with a stubbed native bridge. No agent, host, provider, Discord service,
real folder or private image is involved, and all text is made up.

Files are named `<state>-<size>-<language>.png`.

- `empty-*`: first launch. The composer is primary; the working-folder action is
  marked optional; four examples sit below it.
- `retained-*`: a draft the person already wrote. The examples are gone and nothing
  overwrites the text.
- `agent-*`: the request was sent and no supported agent is installed. The only
  explanation appears after that action, and the draft is kept.
- `desktop` is 1100x760; `narrow` is 390x760.

Selecting an example only fills the editable request text. It does not send, start an
agent, connect a service, inspect files, grant access or choose a folder.
