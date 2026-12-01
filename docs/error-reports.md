# Error report drafts

Implementation in progress for #1200. Reports are local drafts that a person
reviews before opening a prefilled issue. Hataori sends nothing itself.

The draft is limited to the hataori version, OS and architecture, adapter
name and known CLI version, failed operation and state transition, scrubbed
failure reason, and UTC date. Conversation text, prompts, titles, repository
URLs, paths, environment variables, attachments, chat identifiers, host names
and credentials must never enter it.
