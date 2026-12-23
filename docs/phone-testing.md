# Testing the demo card on a phone

You need the Mattermost app (iOS or Android) and the local server built and installed:

```bash
make dev-up
make dist
make dev-install
```

Pick **one** way to let the phone reach the server.

## A. Same Wi-Fi (nothing leaves your network)

```bash
make dev-up-lan
```

It prints the address to use, such as `http://192.168.1.20:8065`. Others on the same network can
reach the server too while it runs like this, so don't do it on public Wi-Fi. If macOS asks whether
to allow incoming connections for Docker, allow it. A VPN on either device usually blocks this.

## B. ngrok (works from anywhere, and over HTTPS)

Use this if A doesn't connect. It puts your dev server on the public internet until you stop ngrok.

First time only: `brew install ngrok`, then make a free account and run the `ngrok config add-authtoken` line it shows you.

```bash
ngrok http 8065
```

In a second terminal, give Mattermost the address ngrok printed:

```bash
MM_SITEURL=https://YOUR-NAME.ngrok-free.app docker compose up -d --wait
```

## Then, on the phone

1. Open the Mattermost app and choose to add a server.
2. Server URL: the address from A or B. Display name: anything.
3. Log in as `bob`. The password is in `dev-accounts.local` on your computer.
4. Open the **Family** team, then the **Town Square** channel.
5. Type `/family` and check that the list of subcommands appears.
6. Send `/family demo`. A card from the **calendar** bot appears.
7. Tap **I'm in**. The same card now says `I'm in (1)` and names you. No new message is posted.
8. Tap **Add a note**, type something, tap **Save**. The note appears on the card.
9. Tap **I'm out**. The count goes back to 0.
10. Send `/family upcoming`. You get a list that only you can see.

To see that the card updates for other people, keep it open on your computer at
http://localhost:8065 (or the ngrok address) logged in as `alice`, and tap on the phone.
Under A, the browser on your computer must use the printed address, not `localhost`.

## Date polls

Still on the phone as `bob`, in Town Square:

1. Send `/family poll`. A form opens.
2. Title `Sunday dinner`. Dates, one per line:
   ```
   Sat Jan 9
   Jan 10 5pm-8pm
   ```
   (In 2027, Jan 10 is a Sunday. Writing `Sat Jan 10` is refused and says why.)
3. Vote by: a date and time a few days ahead, such as `Jan 6 8pm`.
4. Must attend: pick `alice`. Check that the picker lets you choose people on your phone.
5. Tap **Post poll**. The card shows one block per date.
6. Tap **Yes**, then **If needed**, then **No** on a date. The counts change in place.
7. On your computer as `alice`, tap **Yes** on one date. It gets the star, and the other says it
   still needs alice.
8. As `alice`, tap **Lock in**. You are told only bob can, because bob made the poll.
9. On the phone as `bob`, tap **Lock in**, keep the suggested date and confirm. The buttons go away
   and an announcement appears with **Add sign-up sheet** (which says it's coming soon).
10. Open the web calendar and check the event is on that date.

**Reminder** (optional): make another poll with "Vote by" set to tomorrow, two or three minutes
later than the time now. After that many minutes, people who haven't voted get a direct message
from **calendar**.

## Afterwards

Stop ngrok with Ctrl-C if you used it, then make the server local-only again:

```bash
make dev-up
```

## If something fails

- **Can't connect:** open the server URL in the phone's browser first. If that fails, the problem is
  the network, not the app.
- **A button does nothing:** run `docker compose logs -f mattermost` and tap again.
- **`/family` is unknown:** run `make dist` and `make dev-install` again.
