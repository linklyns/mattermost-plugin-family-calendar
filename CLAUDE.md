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

## Architecture (already in place)

- Go server with a gorilla/mux REST API (`server/api.go`)
- Its own SQL tables through sqlx/squirrel, with morph migrations in `server/migrations/{postgres,mysql}`
- A bot account (`server/plugin.go`)
- A background ticker (`server/background.go`)
- A React webapp registered with `registerProduct('/calendar')` (`webapp/src/index.tsx`)

## Conventions

- New tables are prefixed `family_`.
- Every feature gets Go tests.
- The server is Postgres-first (MySQL can be dropped).

## Local development

Needs Go, Node with npm, and Docker.

| Command | What it does |
|---|---|
| `make dev-up` | Starts Mattermost Team Edition and Postgres (`docker-compose.yml`) at http://localhost:8065 |
| `make dist` | Builds the plugin bundle into `dist/` |
| `make dev-install` | Installs and enables the built bundle on the dev server, using local mode |
| `make dev-down` | Stops the dev server and keeps its data |
| `docker compose down -v` | Stops the dev server and **deletes** its data |
| `go test ./server/...` | Server tests |

- Plugin uploads and local mode are enabled. Run mmctl with
  `docker compose exec mattermost mmctl --local <command>`.
- Server logs: `docker compose logs -f mattermost`.
- The database password is in `.env`, created by `make dev-up` and not committed.
- Postgres is not published to the host. Use `docker compose exec postgres psql -U mmuser mattermost`.
- The Mattermost image is amd64 only; on Apple silicon it runs under emulation.
- First run: open http://localhost:8065 and create the first account (it becomes system admin).

## Known problems inherited from upstream

Found on 2026-12-23 against Mattermost 11.11, not yet fixed:

- Any logged-in user can read, edit or delete any event by id, private ones included, and can read
  anyone's busy times (`server/event.go`, `server/schedule.go`).
- `GET /schedule` panics on an event that runs past midnight, which takes the whole plugin down until
  Mattermost restarts it.
- Opening `/calendar` directly (or reloading it) saves events with a blank team. A "Team" event with a
  blank team is hidden from everyone, its creator included.
- The first settings save replies with zeros although the values are stored.
- Reminders are plain text with no buttons; `/cal help` posts nothing.
- `npm test`, `npm run lint` and `npm run check-types` (in `webapp/`) fail, so `make test` and
  `make check-style` do too.
- `npm install` (run by `make dist`) rewrites `webapp/package-lock.json`. Don't commit that by accident.

Test accounts on the local server (`alice`, `bob`, `carol`) and their password are noted in
`dev-accounts.local`, which is not committed.
