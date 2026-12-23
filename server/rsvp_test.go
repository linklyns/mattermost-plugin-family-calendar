package main

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type memoryRSVPs struct {
	households []*Household
	rsvps      map[string][]RSVP // by event and occurrence
	members    map[string]string // attendee status by event and user
	cards      []*EventCard
}

func newMemoryRSVPs() *memoryRSVPs {
	return &memoryRSVPs{rsvps: map[string][]RSVP{}, members: map[string]string{}}
}

func (m *memoryRSVPs) Households() ([]*Household, error) { return m.households, nil }

func (m *memoryRSVPs) HouseholdOf(userID string) (*Household, error) {
	return householdWith(m.households, userID), nil
}

func (m *memoryRSVPs) SaveHousehold(h *Household) error {
	m.households = slices.DeleteFunc(m.households, func(o *Household) bool { return o.ID == h.ID })
	if len(h.Members) > 0 {
		m.households = append(m.households, h)
	}
	return nil
}

func (m *memoryRSVPs) RSVPs(eventID, occurrence string) ([]RSVP, error) {
	return slices.Clone(m.rsvps[eventID+"|"+occurrence]), nil
}

func (m *memoryRSVPs) SaveRSVP(eventID, occurrence string, r RSVP) error {
	key := eventID + "|" + occurrence
	m.rsvps[key] = append(slices.DeleteFunc(m.rsvps[key], func(o RSVP) bool { return o.Party == r.Party }), r)
	return nil
}

func (m *memoryRSVPs) LastRSVP(party string) (*RSVP, error) {
	var last *RSVP
	for _, list := range m.rsvps {
		for _, r := range list {
			if r.Party == party && (last == nil || r.Updated > last.Updated) {
				last = &r
			}
		}
	}
	return last, nil
}

func (m *memoryRSVPs) SetMemberStatus(eventID, userID, status string) error {
	m.members[eventID+"|"+userID] = status
	return nil
}

func (m *memoryRSVPs) MoveOccurrence(eventID, from, to string) error {
	if answers, ok := m.rsvps[eventID+"|"+from]; ok {
		m.rsvps[eventID+"|"+to] = answers
		delete(m.rsvps, eventID+"|"+from)
	}
	for _, c := range m.cards {
		if c.EventID == eventID && c.Occurrence == from {
			c.Occurrence = to
		}
	}
	return nil
}

func (m *memoryRSVPs) CreateEventCard(c *EventCard) error { m.cards = append(m.cards, c); return nil }

func (m *memoryRSVPs) EventCard(id string) (*EventCard, error) {
	for _, c := range m.cards {
		if c.ID == id {
			return c, nil
		}
	}
	return nil, sql.ErrNoRows
}

func (m *memoryRSVPs) EventCards(eventID string) ([]*EventCard, error) {
	found := []*EventCard{}
	for _, c := range m.cards {
		if c.EventID == eventID {
			found = append(found, c)
		}
	}
	return found, nil
}

func going(party string, adults, kids int) RSVP {
	return RSVP{Party: party, Status: rsvpGoing, Adults: adults, Kids: kids}
}

func TestHeadcount(t *testing.T) {
	maybe := RSVP{Party: "u:dana", Status: rsvpMaybe, Adults: 1, Kids: 2}
	cant := RSVP{Party: "h:jones", Status: rsvpNo, Adults: 4, Kids: 4}

	count := headcount([]RSVP{going("h:smith", 2, 3), going("u:carol", 1, 0), maybe, cant}, nil)
	assert.Equal(t, 3, count.Adults)
	assert.Equal(t, 3, count.Kids)
	assert.Equal(t, 6, count.Total())
	assert.Equal(t, 3, count.MaybeTotal(), "maybes are counted apart")
	assert.Len(t, count.No, 1, "and those who can't add nothing")

	t.Run("a person's own answer is dropped once their household answers", func(t *testing.T) {
		of := map[string]string{"bob": "smith", "amy": "smith"}
		count := headcount([]RSVP{going("u:bob", 1, 0), going("h:smith", 2, 1)}, of)
		assert.Equal(t, 3, count.Total())
		assert.Len(t, count.Going, 1)
	})
	t.Run("it still counts while the household hasn't answered", func(t *testing.T) {
		assert.Equal(t, 1, headcount([]RSVP{going("u:bob", 1, 0)}, map[string]string{"bob": "smith"}).Total())
	})
	t.Run("nobody", func(t *testing.T) {
		assert.Zero(t, headcount(nil, nil).Total())
	})
}

// newEventCardEnv has alice's card for event1, a dinner that happens once.
func newEventCardEnv(t *testing.T) (*signupEnv, *memoryRSVPs, *EventCard) {
	env := newSignupEnv(t)
	env.signups.events["event1"].End = eventStart.Add(2 * time.Hour)
	site := "http://chat.example"
	config := &model.Config{}
	config.ServiceSettings.SiteURL = &site
	env.api.On("GetConfig").Return(config).Maybe()
	rsvps := env.p.rsvps.(*memoryRSVPs)
	card := &EventCard{ID: "evc", EventID: "event1", ChannelID: "chan1", CreatedBy: "alice", Title: "Dinner"}
	require.NoError(t, rsvps.CreateEventCard(card))
	return env, rsvps, card
}

func TestRSVPCountsByHousehold(t *testing.T) {
	env, rsvps, card := newEventCardEnv(t)
	rsvps.households = []*Household{{ID: "smith", Name: "Smiths", Members: []string{"bob", "carol"}}}
	kind := &rsvpCard{env.p}
	posted := &Card{RefID: card.ID, ChannelID: "chan1"}
	draw := func() CardContent {
		content, err := env.p.eventContent(card, "")
		require.NoError(t, err)
		return content
	}

	reply, err := kind.HandleAction("bob", posted, actionGoing, "trigger")
	require.NoError(t, err)
	assert.Contains(t, reply, "2 adults", "a household starts with its members")
	assert.Contains(t, draw().Text, "**Going: 2** (2 adults)")
	assert.Contains(t, draw().Text, "- Smiths — 2 adults")

	problems, err := kind.HandleDialog("carol", posted, actionCount, map[string]interface{}{fieldAdults: "2", fieldKids: "3"})
	require.NoError(t, err)
	require.Empty(t, problems)
	assert.Contains(t, draw().Text, "**Going: 5** (2 adults, 3 kids)", "carol changes the same household's answer")

	_, err = kind.HandleAction("alice", posted, actionMaybe, "trigger")
	require.NoError(t, err)
	assert.Contains(t, draw().Text, "**Going: 5**")
	assert.Contains(t, draw().Text, "**Maybe: 1**")

	_, err = kind.HandleAction("bob", posted, actionCant, "trigger")
	require.NoError(t, err)
	assert.Contains(t, draw().Text, "**Going: 0**")
	assert.Contains(t, draw().Text, "**Can't:**")
	assert.Equal(t, rsvpNo, rsvps.members["event1|bob"], "the answer is kept on the attendee")

	for _, bad := range []map[string]interface{}{{fieldAdults: "-1"}, {fieldAdults: "0", fieldKids: "0"}, {fieldKids: "lots"}} {
		problems, err = kind.HandleDialog("bob", posted, actionCount, bad)
		require.NoError(t, err)
		assert.NotEmpty(t, problems, "%v", bad)
	}
	reply, err = kind.HandleAction("mallory", posted, actionGoing, "trigger")
	require.NoError(t, err)
	assert.Contains(t, reply, "can't answer")
}

func TestRepeatingEventsCountEachDate(t *testing.T) {
	env, rsvps, card := newEventCardEnv(t)
	env.signups.events["event1"].Recurrence = "RRULE:FREQ=WEEKLY"
	card.Occurrence = "2027-01-17"
	next := &EventCard{ID: "evc2", EventID: "event1", ChannelID: "chan1", CreatedBy: "alice", Occurrence: "2027-01-24"}
	require.NoError(t, rsvps.CreateEventCard(next))

	_, err := env.p.answer("bob", card, func(r *RSVP) { r.Status, r.Kids = rsvpGoing, 2 })
	require.NoError(t, err)
	content, err := env.p.eventContent(next, "")
	require.NoError(t, err)
	assert.Contains(t, content.Text, "Sun, Jan 24")
	assert.Contains(t, content.Text, "**Going: 0**")
	assert.Empty(t, rsvps.members, "attendees are per event, not per date")

	r, err := env.p.currentRSVP("bob", next)
	require.NoError(t, err)
	assert.Equal(t, 2, r.Kids, "last time's numbers are offered again")
}

func TestHouseholds(t *testing.T) {
	env, rsvps, _ := newEventCardEnv(t)
	env.api.On("GetUser", "robot").Return(&model.User{Id: "robot", IsBot: true}, nil)

	problems, err := env.p.saveHousehold("bob", "Smiths", []string{"carol"})
	require.NoError(t, err)
	assert.Contains(t, problems[fieldMembers], "yourself")
	problems, err = env.p.saveHousehold("bob", "Smiths", []string{"bob", "carol"})
	require.NoError(t, err)
	require.Empty(t, problems)

	problems, err = env.p.saveHousehold("alice", "Others", []string{"alice", "carol"})
	require.NoError(t, err)
	assert.Contains(t, problems[fieldMembers], "already in Smiths")
	problems, err = env.p.saveHousehold("alice", "Others", []string{"alice", "robot"})
	require.NoError(t, err)
	assert.NotEmpty(t, problems[fieldMembers])

	problems, err = env.p.saveHousehold("carol", "", []string{})
	require.NoError(t, err)
	require.Empty(t, problems)
	assert.Empty(t, rsvps.households, "taking everyone out deletes it")
}

func TestCalendarLinks(t *testing.T) {
	env, _, card := newEventCardEnv(t)
	env.signups.events["event1"].Title = "Dinner (at ours)"
	content, err := env.p.eventContent(card, "")
	require.NoError(t, err)
	assert.Contains(t, content.Text, "[Add to Google Calendar](https://calendar.google.com/calendar/render?action=TEMPLATE&dates=20270110T170000Z%2F20270110T190000Z")
	assert.Contains(t, content.Text, "text=Dinner+%28at+ours%29")

	signature, err := env.p.sign(contextICS, card.ID)
	require.NoError(t, err)
	get := func(id, sig string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, icsPath+"/"+id+"?s="+url.QueryEscape(sig), nil)
		env.p.ServeHTTP(&plugin.Context{}, w, r) // no login
		return w
	}
	w := get(card.ID, signature)
	requireStatus(t, http.StatusOK, w)
	assert.Contains(t, w.Body.String(), "DTSTART:20270110T170000Z")
	requireStatus(t, http.StatusNotFound, get(card.ID, "forged"))
	requireStatus(t, http.StatusNotFound, get("other", signature))

	o := &eventOccurrence{Event: &Event{Title: "Day"}, Start: time.Date(2027, 1, 9, 0, 0, 0, 0, time.UTC)}
	o.End = o.Start.Add(24*time.Hour - time.Minute)
	assert.Contains(t, googleCalendarURL(o), "dates=20270109%2F20270110")
	assert.Contains(t, occurrenceICS(o), "DTSTART;VALUE=DATE:20270109")
}

func TestOccurrences(t *testing.T) {
	denver, err := time.LoadLocation("America/Denver")
	require.NoError(t, err)
	first := time.Date(2027, 3, 7, 17, 0, 0, 0, denver) // the week before clocks change

	start, ok := occurrenceStart(first.UTC(), "RRULE:FREQ=WEEKLY", denver, "2027-03-21")
	require.True(t, ok)
	assert.Equal(t, 17, start.Hour(), "5 PM stays 5 PM")
	_, ok = occurrenceStart(first, "RRULE:FREQ=WEEKLY", denver, "2027-03-22")
	assert.False(t, ok)
	_, ok = occurrenceStart(first, "RRULE:FREQ=WEEKLY;COUNT=2", denver, "2027-03-21")
	assert.False(t, ok, "the series has ended")

	next := nextOccurrences(first, "RRULE:FREQ=WEEKLY", denver, first, 2)
	require.Len(t, next, 2)
	assert.Equal(t, "2027-03-14", next[0].Format(dateKey))
}

func TestSheetsPerOccurrence(t *testing.T) {
	env := newSignupEnv(t)
	event := env.signups.events["event1"]
	event.Recurrence = "RRULE:FREQ=WEEKLY"
	env.sheet.Occurrence, env.sheet.Recurrence, env.sheet.SeriesStart = "2027-01-10", event.Recurrence, eventStart
	env.expectCards(4)

	next, err := env.p.nextSheet("alice", env.sheet)
	require.NoError(t, err)
	assert.Equal(t, "2027-01-17", next.Occurrence)
	require.Len(t, next.Slots, 2)
	assert.NotEqual(t, env.sheet.Slots[0].ID, next.Slots[0].ID)
	assert.Contains(t, env.p.sheetContent(next).Title, "Sun, Jan 17")
	_, err = env.p.nextSheet("alice", env.sheet)
	assert.ErrorContains(t, err, "already has")

	loaded, err := env.p.loadSheet(next.ID)
	require.NoError(t, err)
	assert.Equal(t, eventStart.Add(7*24*time.Hour), loaded.EventStart.UTC(), "reminders follow the date")

	labels := []string{}
	for _, b := range env.p.sheetOrganizerContent(next).Buttons {
		labels = append(labels, b.Label)
	}
	assert.Contains(t, labels, "Add sign-up sheet for next occurrence")
}

func TestCardsFollowTheEvent(t *testing.T) {
	env := newSignupEnv(t)
	claim := env.claim(t, "bob", "salad", 1, weekBefore)
	claim.Reminded = true

	event := env.signups.events["event1"]
	event.Title, event.Start = "Supper", time.Now().Add(30*24*time.Hour)
	env.sheet.EventTitle, env.sheet.EventStart = event.Title, event.Start // what the database would return
	env.p.eventChanged("event1", nil)
	assert.False(t, claim.Reminded, "moved well ahead, so remind again")
	assert.Contains(t, env.p.sheetContent(env.sheet).Title, "Supper")

	env.p.eventChanged("event1", event)
	content := env.p.sheetContent(env.sheet)
	assert.Contains(t, content.Title, "Cancelled")
	assert.Empty(t, content.Buttons)
	assert.Empty(t, env.p.sheetOrganizerContent(env.sheet).Buttons)

	env.poll.Status, env.poll.EventID = pollLocked, "event1"
	env.poll.Event = &eventState{Title: "Supper", Cancelled: true}
	for _, c := range []CardContent{env.p.pollContent(env.poll), env.p.pollOrganizerContent(env.poll)} {
		assert.Equal(t, "Cancelled: Supper", c.Title)
		assert.Empty(t, c.Buttons)
		assert.Empty(t, c.Sections)
	}

	delete(env.signups.events, "event1")
	card := &EventCard{ID: "evc", EventID: "event1", Title: "Dinner"}
	drawn, err := env.p.eventContent(card, "")
	require.NoError(t, err)
	assert.Equal(t, "Cancelled: Dinner", drawn.Title)
	assert.Empty(t, drawn.Buttons)
}

func TestPartialClaims(t *testing.T) {
	env := newSignupEnv(t)
	env.claim(t, "bob", "salad", 1, weekBefore)
	ask := claimInput{SlotID: "salad", Qty: 2}

	_, err := env.p.claimSlot("carol", env.sheet.ID, ask, weekBefore)
	assert.EqualError(t, err, "Only 1 left. Take 1?")
	assert.Len(t, env.sheet.slot("salad").Claims, 1, "nothing is saved until they choose")

	problems, err := (&sheetCard{env.p}).HandleDialog("carol", &Card{RefID: env.sheet.ID}, actionClaim,
		map[string]interface{}{fieldSlot: "salad", fieldQty: "2"})
	require.NoError(t, err)
	assert.Contains(t, problems[fieldIfShort], "Only 1 left")

	ask.IfShort = shortWait
	claim, err := env.p.claimSlot("carol", env.sheet.ID, ask, weekBefore)
	require.NoError(t, err)
	assert.True(t, claim.Waitlisted)

	ask.IfShort = shortTake
	claim, err = env.p.claimSlot("alice", env.sheet.ID, ask, weekBefore)
	require.NoError(t, err)
	assert.False(t, claim.Waitlisted)
	assert.Equal(t, 1, claim.Qty)

	claim, err = env.p.claimSlot("bob", env.sheet.ID, claimInput{SlotID: "salad", Qty: 2}, weekBefore)
	require.NoError(t, err)
	assert.True(t, claim.Waitlisted, "a full slot goes straight to the waitlist")
}

func TestLateClaimsAreRemindedThatMorning(t *testing.T) {
	env := newSignupEnv(t) // the event is at 17:00 UTC; times are alice's, in UTC
	dayBefore := eventStart.Add(-24 * time.Hour)
	morning := time.Date(2027, 1, 10, 8, 0, 0, 0, time.UTC)

	late := env.claim(t, "bob", "salad", 1, dayBefore)
	env.p.sendSignupReminders(dayBefore.Add(time.Minute))
	env.p.sendSignupReminders(morning.Add(-time.Minute))
	assert.Empty(t, env.messagesTo("bob"))
	env.p.sendSignupReminders(morning)
	env.p.sendSignupReminders(morning.Add(time.Hour))
	assert.Len(t, env.messagesTo("bob"), 1)
	assert.True(t, late.Late)

	after := env.claim(t, "carol", "salad", 1, morning.Add(time.Hour))
	assert.True(t, after.Reminded, "claimed after the morning: they've just seen it")

	env.sheet.EventStart = time.Date(2027, 1, 10, 7, 0, 0, 0, time.UTC)
	assert.Equal(t, env.sheet.EventStart.Add(-time.Hour), env.sheet.morning(time.UTC), "an early event is reminded before it")
}

func TestMovingASeriesKeepsSheetsAndAnswers(t *testing.T) {
	env, rsvps, card := newEventCardEnv(t)
	event := env.signups.events["event1"] // Sunday, January 10
	event.Recurrence = "RRULE:FREQ=WEEKLY"
	env.sheet.Occurrence = "2027-01-17"
	card.Occurrence = "2027-01-17"
	require.NoError(t, rsvps.SaveRSVP("event1", "2027-01-17", going("u:bob", 1, 2)))

	moved := *event
	moved.Start, moved.End = event.Start.Add(24*time.Hour), event.End.Add(24*time.Hour) // Mondays
	env.p.seriesMoved(event, &moved)

	assert.Equal(t, "2027-01-18", env.sheet.Occurrence, "the second date is still the second date")
	assert.Equal(t, "2027-01-18", card.Occurrence)
	answers, err := rsvps.RSVPs("event1", "2027-01-18")
	require.NoError(t, err)
	assert.Len(t, answers, 1)

	later := moved
	later.Start = moved.Start.Add(7 * 24 * time.Hour) // the first date is dropped
	env.p.seriesMoved(&moved, &later)
	assert.Equal(t, "2027-01-18", card.Occurrence, "a date the series still has stays put")
}
