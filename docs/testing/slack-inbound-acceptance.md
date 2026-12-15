# Slack inbound provenance and conversation acceptance

This is the documentation-only preparation for
[#2484](https://github.com/yousan/hataori/issues/2484), part of
[#1273](https://github.com/yousan/hataori/issues/1273) (under
[#342](https://github.com/yousan/hataori/issues/342) and
[#337](https://github.com/yousan/hataori/issues/337)). **Every acceptance
observation below is NOT RUN.** The wire decoder that would turn a captured
Slack event into a `surface.Inbound` is **NOT IMPLEMENTED** on the inspected
revision. This document adds no fixture, test, runtime code, configuration or
workflow, and it does not enable, complete or accept #1273, #342 or #341.

## Inspected revision and sources

Paths, symbols, capture files and test selectors were checked against merged
main **`215269334d8a4ceddb08d47ab16748641340004b`** on 2026-12-14. Relative links
refer to that revision; recheck them at the commit an eventual run tests.
Open issue and pull request text supplies requirements and ownership, not
implemented behavior.

| Ref | Source | What it contributes |
| --- | --- | --- |
| S1 | [Overview section 5.2](../design/overview.md#52-chat-front-end-and-surface-driver) | Front end drops its own posts, bot accounts' posts and service messages without comparing ids with a list; the core alone authorizes; a call is never inferred from a name in the text |
| S2 | [Overview section 8, Slack](../design/overview.md#after-phase-1) | A thread is the replies to one `ts`; captured webhook events carry `subtype=bot_message` and `bot_id` without `app_id` or `user`; own webhook `bot_id` differs from the Web API bot |
| S3 | [#337 decision 4](https://github.com/yousan/hataori/issues/337#issuecomment-6999844275) | Other-app incoming webhook is a `Webhook` author accepted only when its id is under a person; other apps' ordinary bots are dropped; every post of hataori's own app is dropped |
| S4 | [#342 acceptance criteria](https://github.com/yousan/hataori/issues/342) | Captured shapes and expected `Inbound`: person in channel/thread, DM, webhook, other-app bot, own post, edit, delete, thread broadcast, service message; URL/mention/`&<>` text |
| S5 | [#1273 acceptance criteria](https://github.com/yousan/hataori/issues/1273) | Shapes map to the stated `Inbound` or drop; typed text; settled other-app webhook identity; capture-backed tests that fail on self/drop or thread changes |
| S6 | [inbound_author.go](../../internal/surface/slack/inbound_author.go) `classifyInboundAuthor` | Classifies **already verified, normalized** provenance; refuses own app/bot ids and unproven or contradictory flags; an incoming webhook requires an `AppID` |
| S7 | [inbound_address.go](../../internal/surface/slack/inbound_address.go) `projectInboundAddress` | Projects normalized facts onto `surface.Inbound`; binds a root to its workspace/channel; refuses a reply that is its own root; suppresses edits/deletes |
| S8 | [Capture ledger](../../internal/surface/slack/testdata/README.md) and [captures](../../internal/surface/slack/testdata/captures/) | Merged partial #341 wire evidence; per-run placeholder mapping, so ids and times are never compared across runs |
| S9 | [Front end](../../internal/chat/frontend.go) `Message`, `handle`, `followUp` | Drops `Service`, and `Bot` authors in channels and threads; passes `Webhook` to the core as `control.Caller.Webhook` |
| S10 | [Core](../../internal/core/core.go) `Core.As`, `api.check` | Resolves `From` (`slack:<id>`) to a person; an unresolved id is a guest; the one authorization check |
| S11 | [surface.go](../../internal/surface/surface.go) `Inbound`, `Author` | Fields a decoder must fill: `Ref`, `Author`, `Text`, `Direct`, `Service`, `Call`, `RejectedCall`, `OthersOnly`, `OwnMentions` |

`classifyInboundAuthor` and `projectInboundAddress` are unexported normalized
helpers. They receive facts somebody else has already established; neither
reads a Slack payload, authenticates a workspace or decides authorization.
Passing their tests is **not** evidence that any captured payload decodes.

## Holds, prerequisites and ownership

Recorded as they stand on the inspected revision; this document changes none
of them.

- **#341 is open and partial.** The merged captures are one run per scenario
  set in fresh private channels of an existing workspace, an operator-approved
  adaptation recorded in the [ledger](../../internal/surface/slack/testdata/README.md#still-missing-do-not-mark-341-complete).
  Separate **other-app ordinary-bot** evidence and public-channel captures are
  missing. Capture acceptance and the workspace/evidence decisions remain with
  #341's maintainer; this document claims no new capture.
- **#337 decision 4** is settled policy (S3). How a decoder establishes "the id
  the captures show" for a webhook author is **not** settled by any merged code:
  see the webhook gap below.
- **#1272** (identity check, ACK before delivery, reconnect, duplicate event
  delivery) is an open prerequisite of #1273's integration. Its preparation is
  [#2483](https://github.com/yousan/hataori/issues/2483). Retry envelopes such as
  `person-2026-11-28/00054`, `00056` and `00059` (one `event_id`,
  `retry_attempt` 0/1/2) belong to that boundary, not to this matrix.
- **PR [#1783](https://github.com/yousan/hataori/pull/1783)** (draft, for
  [#1776](https://github.com/yousan/hataori/issues/1776)) owns the normalized
  composition of author and address facts in `inbound_message*.go`, including
  foreign/unknown workspace, self, bot, service and mutation refusal. It is not
  merged; nothing below relies on it as implemented, and this document does not
  touch its files.
- **#2403** ([matrix](slack-local-first-use-matrix.md)) remains the local
  first-use end-to-end matrix. This document covers only provenance and
  conversation projection of single inbound messages.

## Matrix: captured shapes to expected Inbound

Ids are the scrubbed placeholders of the named run. `W` is the run's
`team_id`; `OWN` is the bot identity returned by that run's `auth.test` and
own `chat.postMessage` (`app_id`/`bot_id`/`user`). Compare ids **within one run
only**. "Drop" means no `surface.Inbound` reaches the sink. The proof boundary
column says what exists today; no row has a decoder result.

| Row | Shape | Captured files (`testdata/captures/…`) | Wire facts in the capture | Expected author / address / drop | Proof boundary on the inspected revision |
| --- | --- | --- | --- | --- | --- |
| M1 | Person in channel | `person-2026-11-28/00009-envelope.json` | no `subtype`, `user=U0000000023`, no `bot_id`/`app_id`, `channel_type=group`, no `thread_ts` | `Person` `U0000000023`; `Conv{Channel: C0000000005}`; `Ref.ID=1000000070.324339`; `Direct=false` | Normalized helper only (S6 `human`, S7 channel post); decoder NOT IMPLEMENTED |
| M2 | Person thread reply | `person-2026-11-28/00012-envelope.json` | as M1, `thread_ts=1000000000.527729` (root `00006-person-root.json`, posted by OWN) | `Person` `U0000000023`; `Conv{C0000000005, Thread: 1000000000.527729}`; `Ref.ID=1000000109.100059` | Normalized helper only (S7 reply with bound root); decoder NOT IMPLEMENTED |
| M3 | Direct message | `person-2026-11-28/00028-envelope.json` | `channel_type=im`, channel `D0000000007`, `user=U0000000023` | `Person` `U0000000023`; `Conv{D0000000007}`; `Direct=true`; `Call=false` (a DM is never a call, S11) | `Direct` passes through S7 unchanged; deriving it from `channel_type` NOT IMPLEMENTED |
| M4 | Other-app incoming webhook | `person-2026-11-28/00040-envelope.json` (channel), `00044-envelope.json` (thread); `webhooks-2026-11-28/00011-envelope.json`, `00015-envelope.json` | `subtype=bot_message`, `bot_id=B0000000004`, **no `app_id`, no `user`** | `Webhook`, id per S3, accepted by the core only when `slack:<id>` is under a person; thread row binds `Thread` to its `thread_ts` | **Gap W1** below: S6 refuses a webhook without `AppID`, and no captured field supplies one. Identity derivation NOT IMPLEMENTED |
| M5 | Other-app ordinary bot | **MISSING** (ledger: "Separate other-app bot-account evidence is also missing") | — | `Bot`; dropped by the driver (S3) and, if it ever reaches the front end, by S9 | S6 `external_bot` on invented normalized facts only; no wire evidence |
| M6a | Own app, Web API post (channel, thread) | `bot-2026-11-28/00008-envelope.json`, `00017-envelope.json`; `person-2026-11-28/00007-envelope.json`; `webhooks-2026-11-28/00008-envelope.json`; `formats-2026-11-28/00007-envelope.json` | no `subtype`, `user`, `bot_id=B0000000002`, `app_id=A0000000001` equal to that run's OWN | Drop as own | S6 `own_app_bot`, `own_bot`; decoder NOT IMPLEMENTED |
| M6b | Own app, incoming webhook | `person-2026-11-28/00048-envelope.json`; `webhooks-2026-11-28/00019-envelope.json` | `subtype=bot_message`, `bot_id=B0000000003` (≠ OWN `B0000000002`), **no `app_id`** | Drop as own (S3: every post of hataori's own app) | **Gap W2** below: neither configured own id appears; S6 refuses it only because `AppID` is empty, not because it is recognized as own |
| M6c | Own app, file share | `bot-2026-11-28/00160-envelope.json` | `subtype=file_share`, OWN `bot_id`/`app_id`, thread reply | Drop as own | Same as M6a; files are out of #1273 scope |
| M6d | Own app, edit / delete | `bot-2026-11-28/00026-envelope.json` (and 00067–00155 update loop), `00042-envelope.json`; `person-2026-11-28/00021-envelope.json` | `message_changed` with `message.bot_id` OWN; `message_deleted` with `previous_message.bot_id` OWN, no top-level author | Drop (own and mutation) | S7 mutation suppression; decoder NOT IMPLEMENTED |
| M7 | Person edit / delete | `person-2026-11-28/00015-envelope.json`, `00018-envelope.json` | `message_changed` (`hidden=true`, `message.ts=1000000109.100059`, `previous_message`); `message_deleted` (`deleted_ts=1000000109.100059`) | Drop; the original reply M2 is not delivered again or replaced | S7 `TestInboundAddressSuppressesMutations`; decoder NOT IMPLEMENTED |
| M8 | Service message (join, rename) | **MISSING**: no captured service subtype in any run (subtypes present: `bot_message`, `file_share`, `message_changed`, `message_deleted`, `thread_broadcast`) | — | `Service=true`; dropped by S9 (`Message`/`handle`) | S7 passes `Service` through; which wire subtypes are service messages NOT DETERMINED |
| M9 | Thread broadcast | `person-2026-11-28/00023-envelope.json`, followed by `00026-envelope.json` | `subtype=thread_broadcast`, `thread_ts=1000000000.527729`, `root` object; then `message_changed` whose `message.subtype=thread_broadcast` for the same `ts=1000000180.267269` | Exactly **one** `Inbound`: `Person` `U0000000023`, `Conv{C0000000005, Thread: 1000000000.527729}`, `Ref.ID=1000000180.267269`; `00026` dropped | S7 projects a broadcast with a bound root; single delivery across the follow-up mutation NOT IMPLEMENTED |
| M10 | Root read back in catch-up | `bot-2026-11-28/00030-replies-1.json`, `00031-replies-2.json` | `conversations.replies` returns the root with `thread_ts == ts` (`1000000002.464549`) | Never a reply inside its own thread | S7 own-root refusal; classifying the root as a channel post is the decoder's (#2383), NOT IMPLEMENTED |

### Gaps the matrix exposes

- **W1, other-app webhook identity.** S3 says a webhook author is accepted "with
  the id the captures show for it". The captures show a `bot_id` and no
  `app_id`. S6 classifies `IncomingWebhook` only with a non-empty `AppID`
  (`TestClassifyInboundAuthor/webhook_missing_app` refuses). A decoder therefore
  needs an authenticated source for that `AppID`, or a change to what the helper
  requires; neither exists. Which id becomes `Author.ID` (`bot_id` or an app
  id) is #1273's to settle within S3; this document does not choose.
- **W2, own-app webhook.** The own webhook's `bot_id` is neither the configured
  `bot_id` nor accompanied by `app_id`. Excluding it today rests on refusing
  unproven provenance. If W1 is solved by deriving an `AppID` for webhook
  `bot_id`s, the same derivation must make M6b equal to the own `AppID`, or it
  would be accepted as another app's webhook. Checks X2 and X3 must both pass.

## Text conversion trace

Only one captured message exercises URL, mention and escaped characters:
`person-2026-11-28/00009-envelope.json`. No decoding path exists for any of them
on the inspected revision (S7 takes `Text` as "already decoded").

| Element | Captured `event.text` | Captured `blocks` (rich text) | Intended `Inbound.Text` | Decoding path |
| --- | --- | --- | --- | --- |
| Prefix | `[hataori test] URL ` | `text` element, same | `[hataori test] URL ` | NOT IMPLEMENTED |
| URL | `<https://example.invalid/redacted-url-5>` | `link` element, `url` same | `https://example.invalid/redacted-url-5` (S4: `repo:<url>` reads as the URL) | NOT IMPLEMENTED; labelled `<url\|label>` form **MISSING** from captures |
| Mention | `<@U0000000023>` | `user` element, `user_id=U0000000023` | NOT DETERMINED: S4 asks for the text "as the person typed it", the captures do not record the typed display form, and S6 never derives an identity from names or text. The user id must be preserved exactly; it is the operator's own id, not the bot's (`U0000000024`), so `Call=false` and no `OwnMentions` | NOT IMPLEMENTED; an own-bot mention is **MISSING** from captures |
| Escapes | `  &amp; &lt; &gt;` (two spaces) | `text` `  & < >` | `  & < >`, spacing unchanged | NOT IMPLEMENTED |
| Code | ``\n```code``` `` | `rich_text_preformatted` `code` | ``\n```code``` `` kept as typed; a mention inside it would not be a call (S1) | NOT IMPLEMENTED |

Identity and thread association are unaffected by text decoding: `Author.ID`,
`Ref.ID` and `Conv` come from the fields in the matrix, never from `text`.

## Binary checks

Each check names its source, the existing focused check (normalized facts,
already merged) and the future integration observation (captured payload
through the real decoder). The focused check is **not** a substitute for the
integration observation. Existing selectors were listed and run on the
inspected revision with
`GOMAXPROCS=4 go test ./internal/surface/slack/ -count=1 -run '<selector>' -v`;
that confirms they exist and pass, nothing more.

### Driver classification (inside `internal/surface/slack`)

| Check | Source | Existing focused selector | Future integration observation: PASS when… / FAIL when… |
| --- | --- | --- | --- |
| X1 own Web API post dropped | S3, S6 | `^TestClassifyInboundAuthor$/^(own_app_bot\|own_bot)$` | M6a and M6c each yield zero `Inbound`s / any one is delivered |
| X2 own webhook dropped | S3, S2 | `^TestClassifyInboundAuthor$/^(own_app_webhook\|own_bot_webhook)$` (normalized only; see W2) | M6b yields zero `Inbound`s **together with** X4 passing / M6b is delivered, or is dropped only because M4 is also dropped |
| X3 other-app bot dropped | S3 | `^TestClassifyInboundAuthor$/^external_bot$` | M5 yields zero `Inbound`s / it is delivered; NOT RUN while M5 is MISSING |
| X4 other-app webhook classified | S3, S5 | `^TestClassifyInboundAuthor$/^external_webhook$` | M4 yields one `Webhook` `Inbound` per message with the settled id / it is dropped, or classified `Person`/`Bot` |
| X5 mutations dropped | S4, S7 | `^TestInboundAddressSuppressesMutations$` | M6d and M7 yield zero `Inbound`s and M2 is not re-delivered / any mutation produces input |
| X6 broadcast delivered once | S4 | `^TestInboundAddressProjection$/^kind=3/direct=false/service=false$` | M9 yields exactly one `Inbound` in thread `1000000000.527729` / zero, two, or one in the channel only |
| X7 foreign workspace refused | S7, #1783 | `^TestInboundAddressRefusesIncompleteOrAmbiguousFacts$/^kind=(2\|3)/foreign_workspace$` (root binding only) | An event whose `team_id` differs from the configured workspace yields no `Inbound` / it is delivered. Capture **MISSING**: every run has one `team_id` and `is_ext_shared_channel=false`; Enterprise Grid and shared channels are out of phase (#337) |
| X8 ambiguous provenance refused | S6, S7 | `^TestClassifyInboundAuthor$/^(author_without_provenance\|human_and_bot\|webhook_missing_app)$`, `^TestInboundAddressRefusesAuthorWithoutIdentity$` | A payload whose fields do not prove exactly one author kind yields no `Inbound` and never falls back to `Person` / it is delivered. Wire shapes for this are **MISSING**; derived negative inputs must be documented mutations of a named capture, not invented payloads |
| X9 self-root refused | S7, #2383 | `^TestInboundAddressRefusesReplyThatIsItsOwnRoot$/^kind=(2\|3)/own_root$` | M10's root yields no reply `Inbound` in its own thread / it does |
| X10 exact identity kept | S5, S7 | `^TestInboundAddressRefusesReplyThatIsItsOwnRoot$/^kind=(2\|3)/different_root$` | M1–M3, M9 match the matrix's `Author.ID`, `Ref.ID`, `Conv`, `Direct` exactly / any differs |
| X11 typed text | S4 | none | M1's `Text` equals the intended column, mention form once determined / any byte differs |

### Core permission (outside the driver)

The driver's classification grants nothing (S1, S6). Whether a classified
message reaches an agent is decided by `Core.As` and `api.check` (S10), reached
through the front end (S9). Driver tests must not assert these, and core tests
must not decode Slack.

| Check | Source | Future observation: PASS when… / FAIL when… |
| --- | --- | --- |
| P1 webhook under a person | S3, S10 | M4's `slack:<id>` configured under an allowed person starts or follows up as that person / it is refused |
| P2 webhook not under a person | S3, S10 | The same message with no `people` entry is refused by the core (guest) / it reaches an agent |
| P3 person not listed | S10 | M1 with `slack:U0000000023` absent from `people` starts nothing / it starts work |
| P4 no driver list | S1 | Removing the person entry changes P1/P3 without any driver change / the driver also filters by id |

## Revision-bound record

Fill one record per run, bound to one tested commit. Every field starts empty;
every result starts **NOT RUN**. A prerequisite that is still missing keeps its
row NOT RUN with the reason. Use PASS, FAIL or NOT RUN only.

- Tested commit / merge base:
- Go version, OS:
- Decoder entry point and test selector:
- Capture commit and files used:
- Configured own `team_id`, `app_id`, `bot_id` (placeholders of the run):
- Settled webhook identity source (W1) and own-webhook rule (W2):
- Mention rendering decision (text trace):
- Negative control: mutation applied, observed failure, restored PASS:
- Evidence location:

| Row / check | Expected | Actual | Evidence | Result |
| --- | --- | --- | --- | --- |
| M1 / X10 | Person, channel, exact ids | | | NOT RUN |
| M2 / X10 | Person, thread `1000000000.527729` | | | NOT RUN |
| M3 / X10 | Person, `Direct=true` | | | NOT RUN |
| M4 / X4 | One `Webhook` each, settled id | | | NOT RUN |
| M5 / X3 | Dropped | | | NOT RUN (capture MISSING) |
| M6a, M6c / X1 | Dropped | | | NOT RUN |
| M6b / X2 | Dropped, with X4 PASS | | | NOT RUN |
| M6d, M7 / X5 | Dropped | | | NOT RUN |
| M8 | `Service=true`, dropped by front end | | | NOT RUN (capture MISSING) |
| M9 / X6 | Exactly one thread `Inbound` | | | NOT RUN |
| M10 / X9 | No self-root reply | | | NOT RUN |
| X7 | Foreign workspace refused | | | NOT RUN (capture MISSING) |
| X8 | Ambiguous provenance refused | | | NOT RUN |
| X11 | Typed text | | | NOT RUN |
| P1–P4 | Core decides | | | NOT RUN |

## Delivery boundary

This file is the whole change for #2484. It was checked by following every
relative link and capture path above on the inspected revision and by running
only the listed focused selectors; no live acceptance, Slack account, bot,
credential or capture run was used or is authorized. The original criteria of
#1273, #342 and #341, their recorded maintainer decisions, current owners
(#1272, PR #1783), authority/provider reviews, merge-result and actual-main
gates remain. Preparing this document neither enables the Slack driver nor
proves acceptance; the parent estimates exclude it.
