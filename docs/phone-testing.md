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
   still needs alice. The card has no Lock in button.
8. On the phone as `bob`, open your direct message with **calendar**. The organizer card shows the
   counts and has a Lock in button per date, plus **Close poll**.
9. Tap a **Lock in** button. The form has **Announce in the channel**, switched on. Submit it; the
   announcement appears in Town Square.

**Reminder** (optional): make another poll with "Vote by" set to tomorrow, two or three minutes
later than the time now. After that many minutes, people who haven't voted get a direct message
from **calendar**.

## Sign-up sheets

Still as `bob`, after locking in a poll:

1. On your organizer card, tap **Add sign-up sheet**, keep **Sunday dinner**, add the line
   `Jobs: Bring chairs x2`, and post. The sheet appears in Town Square, and a second organizer card
   in your direct message.
2. Tap **Claim**, pick **Dessert**, add a note. Check the dialog is usable on your phone.
3. As `alice` on your computer, claim **Dessert** too. alice is told they are on the waitlist.
4. As `bob`, tap **My claims**, choose **Drop it**. alice moves off the waitlist and gets a message.
5. As `bob`, claim **Drinks** for someone else (put a name in that box). As `alice`, tap **Swap**,
   give up Dessert for Drinks. `bob` gets a request in the direct message: tap **Accept**.
6. On your organizer card, tap **Message everyone**, then **Export CSV**, and open the file.
7. Send `/family signup manage` in Town Square. The organizer card is posted again.
8. Send `/family signup` to add a sheet to another of your events.
9. On the web calendar, open the event: the sign-ups are under the description.

**Reminder** (optional): make a poll with one date 48 hours and a few minutes from now, lock it in,
add a sheet and claim something. A few minutes later you get the reminder.

## RSVP and households

As `bob` on the phone, in Town Square:

1. Send `/family household`. Name it, pick yourself and `dana`, and save. Check the people picker
   works on your phone.
2. Make a poll with one date and lock it in with **Announce in the channel** on. The card in Town
   Square asks who is coming.
3. Tap **Going**. It says `Going: 2` (your household).
4. Tap **How many?**, enter 2 adults and 3 kids, save. The total is 5.
5. As `alice` on your computer, tap **Maybe**. It is counted on its own line.
6. Tap **Can't**, then **Going** again: your numbers are remembered.
7. Tap **Add to Google Calendar**. Google's form opens with the title and time filled in.
8. Tap **Download .ics**. The phone's browser opens it and offers to add it to your calendar. This
   works only if the address in the link is one your phone can reach (A or B above).
9. Send `/family event` and pick an event you made: a second kind of start for the same card.

## Calendar on the phone

1. In Town Square, send `/family calendar`. Only you see the list, grouped by day, with head counts
   and what is still needed.
2. Tap an event's title. It should jump to its card inside the app, and the RSVP buttons work there.
   An event with no card in your channels gets one in your direct message with **calendar**.
3. Go back and send `/family calendar month`. (Tapping the list anywhere but a link dismisses it;
   that's how the app treats private messages.)

## Sheet from the web form

On the web calendar, start a new event, pick a channel, tap **Add sign-up sheet** (the channel is
already filled in), and Save. The sheet appears in that channel.

## When an event changes

1. On the web calendar, as the owner, rename and move the event you locked in. The sheet, poll,
   organizer and event cards change within a few seconds.
2. Delete it. The cards say **Cancelled** and have no buttons.

## Repeating events and partial claims

1. On the web calendar, make a weekly event. In chat, `/family signup` lists its next dates; add a
   sheet to the first. The card names the date.
2. On your organizer card, tap **Add sign-up sheet for next occurrence**.
3. Add a slot needing 3 (or use one). Claim 1, then as someone else claim 3 of it. You are asked
   **Only 2 left. Take 2?** Choose, then submit again.

A claim made less than 48 hours ahead is reminded at 8 AM on the day.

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
