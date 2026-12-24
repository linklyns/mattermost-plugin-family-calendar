# Family Calendar (Mattermost plugin)

Fork of [dmitrijkir/mattermost-plugin-calendar](https://github.com/dmitrijkir/mattermost-plugin-calendar).
Plugin id `com.lincolnlyons.familycalendar`, Go module `github.com/linklyns/mattermost-plugin-family-calendar`.

## Goal

A family calendar plugin for my parents' self-hosted Mattermost (Team Edition, PostgreSQL). It adds:

- date polls ("when works?")
- SignUpGenius-style sign-up sheets: dish slots with quantities, waitlist, swap, sign up on someone's behalf
- RSVP with households
- portion check
- gap nudges
- a duplicate-dish guard
- "copy last year"

## Mobile first

Most family members use the Mattermost **mobile** app, which can't show webapp plugin UI. Every family action
(vote, claim, RSVP) must work through **bot posts with interactive buttons and interactive dialogs**.
The web calendar page is a bonus.

## Production (never use APIs from later versions)

- Mattermost **Team Edition 11.7 ESR**, pinned to **11.7.17**. It stays on the ESR track, not 12.x.
- PostgreSQL 18 with pgvector.
- Team `the-parentals`. The channel `calendaring` is synced with Google.
- **Never use an API, hook, model field, webapp registry call or dialog/message feature added after
  11.7.** `go.mod` pins `server/public` v0.3.1 (the 11.7 release) in both modules; don't upgrade it.
  `min_server_version` is 11.7.0 and the dev stack runs 11.7.17.
- 11.7 limits dialog titles and field labels to **24 characters** (newer servers allow more).
  `server/dialogs_test.go` checks every dialog against these limits.
- The bundle holds Linux builds only, and must stay well under 100 MB (about 18 MB now).

## Architecture rules

- **Service layer.** All poll, sign-up, RSVP and event logic lives in functions that take the acting
  user's id and plain values, and that HTTP handlers, slash commands, button actions and dialogs all
  call. Handlers only parse requests and format replies. Permission checks belong in the service.
  This is so a future Family AI plugin (`com.lincolnlyons.familyai`) can call the same functions.
  - That plugin will use plugin-to-plugin HTTP endpoints (`API.PluginHTTP`). Such an endpoint must
    require `Mattermost-Plugin-ID` to be `com.lincolnlyons.familyai` (the server strips that header
    from outside requests), take the person being acted for explicitly, and leave the permission
    check to the service. This is the one exception to "the acting user is the header" below.
  - Not there yet: none of those endpoints exist, and event create, update and delete still live in
    the HTTP handlers (`event.go`) and separately in CalDAV (`caldav.go`). Move them into a service
    before adding to them.
- **Never depend on the Mattermost Agents plugin** (`mattermost-ai`): its tool calls need a license.

## Architecture (already in place)

- Go server with a gorilla/mux REST API (`server/api.go`)
- Its own SQL tables through sqlx/squirrel, with morph migrations in `server/migrations/{postgres,mysql}`
- A bot account (`server/plugin.go`)
- A background ticker (`server/background.go`)
- A React webapp registered with `registerProduct('/calendar')` (`webapp/src/index.tsx`)

## Pull requests

Pull requests ALWAYS target `linklyns/mattermost-plugin-family-calendar`, never the upstream
`dmitrijkir` repository. Run `gh repo set-default linklyns/mattermost-plugin-family-calendar` once per
clone, and pass `--repo linklyns/mattermost-plugin-family-calendar --base main` to every
`gh pr create`.

## Interaction layer

- `/family` is the family command (`server/family_command.go`).
- Family actions are bot "cards": create with `CreateCard`, redraw with `UpdateCard`
  (`server/cards.go`, table `family_cards`). Never post a second card for a change.
- Button taps and dialogs arrive in `server/interactions.go`. To add a kind of card, implement
  `cardKind` and register it in `cardKinds` (`server/demo_card.go` is the example). Open dialogs with
  `openDialog`.
- The acting user is the `Mattermost-User-Id` header, never an id from the request body. Cards check
  that the user can read the channel; each feature checks anything more it needs.
- Show anything a person typed with `safeText`.
- **Every dialog needs at least one element, because the mobile app refuses empty dialogs** ("No
  values to submit"), though the web app allows them. A confirmation gets a real field, such as
  "Announce in the channel". `showDialog` refuses an empty one, and `server/dialogs_test.go` builds
  every dialog: add new ones there.

### No buttons on ephemeral posts

The mobile app removes an ephemeral ("only visible to you") post when its body is tapped, so a
button there is easy to lose along with the whole message, and a button's reply arrives as yet
another ephemeral post. Never put buttons or menus on one. Link to the card by permalink
(`https://<site>/<team>/pl/<post_id>`, see `eventCardLink`), or post a card in the person's direct
message with the bot (`postPrivateCard`).

### Shared cards only show buttons everyone can use

A channel post looks the same to everyone, and the mobile app can't render per-user post
components. So a shared card never has a creator-only button. Such actions go on a private
**organizer card** in the creator's direct message with the bot (`postPrivateCard`), which is
redrawn along with the shared card. Post it when the thing is created, offer
`/family <thing> manage` to post it again, and check the creator in the handler anyway. This applies
to every creator-only action: locking in, closing a poll, adding a sheet, Message everyone,
Export CSV, and whatever comes next.

## Date polls

- `/family poll` (dialog) and "New poll" on the web calendar both go through `createPoll`
  (`server/poll_create.go`). Tables: `family_polls`, `family_poll_options`, `family_poll_votes`.
- Ranking (`server/poll.go`): yes is 2, "if needed" 1. Dates a must-attend person hasn't said yes or
  "if needed" to rank last.
- Times are read and shown in the creator's time zone, which the cards name. At the deadline (or
  Close poll) the background job greys out the vote buttons.
- Only the creator can lock in, from the organizer card (`server/poll_organizer.go`). The event is
  saved with `createEvent`, the same code the web form uses.
- One day before the deadline, channel members who haven't voted get a direct message
  (`server/poll_remind.go`). Polls made with under a day to go send none.

## Sign-up sheets

- Made from a locked poll's organizer card, `/family signup` or the web event form, all through
  `createSheet`. Only the event's owner can. An event has one sheet; a repeating event has one per
  occurrence (`occurrence_date`, `server/occurrence.go`), and its organizer card adds the next one.
- Rules are in `server/signup.go`, saving and messages in `server/signup_actions.go`, templates in
  `server/signup_templates.go`. Tables: `family_signup_sheets`, `_slots`, `_claims`, `_swaps`.
- A claim that doesn't fit whole is offered what's left ("Only 2 left. Take 2?") or the waitlist.
  Freed space goes to the longest-waiting claim that fits.
- A swap trades the people on two claims (with "for someone else" names); slots and quantities
  stay, and notes are cleared.
- Each claim is reminded once, `reminder_hours` (48) before the event. Claims made after that
  point are reminded on the morning of the event (8 AM, or an hour before an earlier start).
- `questions` is stored empty; nothing uses it yet.

## Event cards, RSVP and households

- Posted by a lock-in with "Announce in the channel", or by `/family event` (owner only). One card
  is about one occurrence (`family_event_cards`). Code: `server/rsvp.go`; counting:
  `server/headcount.go`.
- Going / Maybe / Can't / How many? Answers are per party (a household, or a person without one) and
  per occurrence (`family_rsvps`), which is where head counts come from. For an event that happens
  once, the tapper's `calendar_members.status` is set too; going or maybe makes them an attendee, so
  they can read the event.
- Attendee `status` is `going`, `maybe`, `no` or empty (invited). `no` gets no reminders.
- `/family household` creates or changes your own household (`family_households`,
  `_household_members`). A person is in at most one.
- Cards link to Google Calendar's template URL and to `/ics/{cardID}`, which needs no login and is
  protected by a signature (`server/calendar_links.go`).

`/family calendar [week|month]` (`server/agenda.go`) is the phone's calendar: a private agenda
where each title is a permalink to the event's card. It uses a card in a channel the person belongs
to, or else posts them their own in the bot's direct message while building the list (reused after
that), which stops showing details if they lose access to the event.

## Keeping cards current

Anything that saves, moves or deletes an event must call `eventChanged` (`server/event_sync.go`),
and `seriesMoved` first for an update. It redraws sheet, poll, organizer and event cards. Deleted
events show "Cancelled" with no buttons.

## Conventions

- New tables are prefixed `family_`.
- Every feature gets Go tests.
- The server is Postgres-first (MySQL can be dropped).

## Local development

Needs Go (see `go.mod`), Node 22 (`.nvmrc`) with npm, golangci-lint 2.x, and Docker.

| Command | What it does |
|---|---|
| `make dev-up-lan` | Same, but reachable from a phone on your network (see `docs/phone-testing.md`) |
| `make dev-up` | Starts Mattermost Team Edition and Postgres (`docker-compose.yml`) at http://localhost:8065 |
| `make dist` | Builds the plugin bundle into `dist/` |
| `make dev-install` | Installs and enables the built bundle on the dev server, using local mode |
| `make dev-seed` | Creates the Family team and the test users `alice`, `bob`, `dana` |
| `make dev-down` | Stops the dev server and keeps its data |
| `docker compose down -v` | Stops the dev server and **deletes** its data |
| `go test ./server/...` | Server tests |
| `make test` | Server, build tool and webapp tests |
| `make check-style` | webapp lint and type check, plus golangci-lint |

- Plugin uploads and local mode are enabled. Run mmctl with
  `docker compose exec mattermost mmctl --local <command>`.
- Server logs: `docker compose logs -f mattermost`.
- The database password is in `.env`, created by `make dev-up` and not committed.
- Postgres is not published to the host. Use `docker compose exec postgres psql -U mmuser mattermost`.
- The Mattermost image is amd64 only; on Apple silicon it runs under emulation.
- First run: `make dev-up`, `make dev-seed`, `make dist`, `make dev-install`.

## Access rules

Keep these when adding endpoints (`server/access.go`):

- Only the owner can update or delete an event. The owner can always read it.
- Anyone listed as an attendee can read it, even from outside its channel or team (family invites).
- Otherwise others can read a channel event if they are in the channel, and a team event if they are
  in the team.
- An event someone may not see answers 404; one they may see but not change answers 403.
- Free/busy times are returned only for users who share a team with the requester.
- Every HTTP handler and background job recovers from panics (`server/recover.go`).

## Known problems

Phase 1 (2026-12-23) fixed the problems found in upstream during setup. Still open:

- Reminders are plain text with no buttons, so nothing can be done from them on mobile.
- `/family mine` is a stub.
- Moving a repeating event keeps sheets and answers by their place in the series (third stays
  third). A date that no longer exists and has no counterpart shows "Cancelled".
- A household rename or member change shows on a card at its next answer.
- `/family demo` is a test command; remove it once a real card exists.
- The webapp is built on `mattermost-redux` 5.33, which is no longer maintained. It brings in
  dependencies with known vulnerabilities (`npm audit --omit=dev`: 2 critical, 1 high, 5 moderate)
  and one fetched from GitHub over git. Checked 2026-12-23: none of the vulnerable code is in
  `webapp/dist/main.js` (only `form-data`'s two-line browser stub), so they affect installs and
  builds, not the people using the plugin.
- On a first visit to `/calendar`, "New event" opens with both times at 00:00. Picking a time slot
  on the calendar fills them in.
- The webapp has almost no tests (only the manifest), so check UI changes by hand.
- `build/` still uses the starter template's module path.

Test accounts on the local server (`alice`, `bob`, `dana`) and their password are noted in
`dev-accounts.local`, which is not committed.
