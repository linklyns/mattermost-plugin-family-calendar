package main

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// memorySignups stands in for the database. Get hands back the stored sheet itself, so
// what the rules change is what is stored; the writes add and remove claims.
type memorySignups struct {
	anyEvent *Event // returned for ids that aren't listed
	sheets   map[string]*Sheet
	events   map[string]*Event
	swaps    map[string]*Swap
}

func (m *memorySignups) CreateSheet(sheet *Sheet) error { m.sheets[sheet.ID] = sheet; return nil }

func (m *memorySignups) Get(id string) (*Sheet, error) {
	if sheet, ok := m.sheets[id]; ok {
		return sheet, nil
	}
	return nil, sql.ErrNoRows
}

func (m *memorySignups) MoveSheet(sheetID, occurrence string) error {
	m.sheets[sheetID].Occurrence = occurrence
	return nil
}

func (m *memorySignups) SheetsForEvent(eventID string) ([]string, error) {
	ids := []string{}
	for id, s := range m.sheets {
		if s.EventID == eventID {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (m *memorySignups) SheetForEvent(eventID, occurrence string) (string, error) {
	for id, s := range m.sheets {
		if s.EventID == eventID && s.Occurrence == occurrence {
			return id, nil
		}
	}
	return "", nil
}

func (m *memorySignups) SheetsByCreator(userID, channelID string) ([]string, error) {
	ids := []string{}
	for id, s := range m.sheets {
		if s.CreatedBy == userID && s.ChannelID == channelID {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (m *memorySignups) Event(id string) (*Event, error) {
	if e, ok := m.events[id]; ok {
		return e, nil
	}
	if m.anyEvent != nil {
		return m.anyEvent, nil
	}
	return nil, EventNotFound
}

func (m *memorySignups) OwnedEvents(string, time.Time) ([]Event, error) { return nil, nil }

// The rules already put the claim on the sheet.
func (m *memorySignups) InsertClaim(*Claim) error { return nil }
func (m *memorySignups) UpdateClaim(*Claim) error { return nil }
func (m *memorySignups) DeleteClaim(string) error { return nil }

func (m *memorySignups) SheetsToRemind() ([]string, error) {
	ids := []string{}
	for id := range m.sheets {
		ids = append(ids, id)
	}
	return ids, nil
}

func (m *memorySignups) MarkReminded(claimID string) (bool, error) {
	for _, s := range m.sheets {
		if _, c := s.claim(claimID); c != nil {
			mine := !c.Reminded
			c.Reminded = true
			return mine, nil
		}
	}
	return false, nil
}

func (m *memorySignups) CreateSwap(w *Swap) error { m.swaps[w.ID] = w; return nil }

func (m *memorySignups) GetSwap(id string) (*Swap, error) {
	if w, ok := m.swaps[id]; ok {
		return w, nil
	}
	return nil, sql.ErrNoRows
}

func (m *memorySignups) ResolveSwap(id, status string) (bool, error) {
	if m.swaps[id].Status != swapPending {
		return false, nil
	}
	m.swaps[id].Status = status
	return true, nil
}

type signupEnv struct {
	*pollEnv
	signups *memorySignups
	sheet   *Sheet
}

var eventStart = time.Date(2027, 1, 10, 17, 0, 0, 0, time.UTC)

// newSignupEnv has alice's sheet with a one-pie slot and a two-salad slot.
func newSignupEnv(t *testing.T) *signupEnv {
	env := &signupEnv{pollEnv: newPollEnv(t, "alice"), signups: &memorySignups{
		sheets: map[string]*Sheet{}, events: map[string]*Event{}, swaps: map[string]*Swap{},
	}}
	env.p.signups = env.signups
	env.sheet = &Sheet{
		ID: "sheet1", EventID: "event1", ChannelID: "chan1", CreatedBy: "alice", ReminderHours: 48,
		EventTitle: "Dinner", EventStart: eventStart,
		Slots: []*Slot{
			{ID: "pie", Category: "Desserts", Label: "Pie", Needed: 1},
			{ID: "salad", Category: "Sides", Label: "Salad", Needed: 2, Sort: 1},
		},
	}
	env.signups.sheets[env.sheet.ID] = env.sheet
	env.signups.events["event1"] = &Event{Id: "event1", Owner: "alice", Title: "Dinner", Start: eventStart, Visibility: VisibilityPrivate}
	for _, user := range []string{"alice", "bob", "carol"} {
		env.api.On("GetChannelMember", "chan1", user).Return(&model.ChannelMember{}, nil).Maybe()
		env.api.On("GetDirectChannel", user, "bot").Return(&model.Channel{Id: "dm-" + user}, nil).Maybe()
	}
	env.api.On("GetChannelMember", "chan1", "mallory").Return(nil, &model.AppError{StatusCode: 404}).Maybe()
	env.api.On("HasPermissionToChannel", mock.Anything, "chan1", mock.Anything).Return(true).Maybe()
	// The sheet's cards aren't posted here, so redraws find nothing to do.
	for range 20 {
		env.noCard()
	}
	return env
}

// expectCards allows for that many cards to be recorded.
func (e *signupEnv) expectCards(n int) {
	for range n {
		e.db.ExpectExec("INSERT INTO family_cards").WillReturnResult(sqlmock.NewResult(0, 1))
	}
}

func (e *signupEnv) claim(t *testing.T, user, slot string, qty int, at time.Time) *Claim {
	t.Helper()
	claim, err := e.p.claimSlot(user, e.sheet.ID, claimInput{SlotID: slot, Qty: qty, Note: user + "'s", IfShort: shortWait}, at)
	require.NoError(t, err)
	return claim
}

func (e *signupEnv) messagesTo(user string) []string {
	messages := []string{}
	for _, post := range e.posts {
		if post.ChannelId == "dm-"+user {
			messages = append(messages, post.Message)
		}
	}
	return messages
}

var weekBefore = eventStart.Add(-7 * 24 * time.Hour)

func TestClaimsFillThenWaitlist(t *testing.T) {
	env := newSignupEnv(t)
	assert.False(t, env.claim(t, "bob", "salad", 1, weekBefore).Waitlisted)
	assert.True(t, env.claim(t, "carol", "salad", 2, weekBefore).Waitlisted, "two don't fit in one space")
	assert.False(t, env.claim(t, "alice", "salad", 1, weekBefore).Waitlisted, "one still does")
	assert.True(t, env.claim(t, "bob", "salad", 1, weekBefore).Waitlisted)
	assert.Equal(t, 2, env.sheet.slot("salad").taken())

	for _, bad := range []claimInput{{SlotID: "salad", Qty: 3}, {SlotID: "salad", Qty: 0}, {SlotID: "nope", Qty: 1}} {
		_, err := env.p.claimSlot("bob", env.sheet.ID, bad, weekBefore)
		var rule ruleError
		assert.ErrorAs(t, err, &rule, "%+v", bad)
	}
	_, err := env.p.claimSlot("mallory", env.sheet.ID, claimInput{SlotID: "pie", Qty: 1}, weekBefore)
	assert.Error(t, err, "not in the channel")
	assert.Empty(t, env.sheet.slot("pie").Claims)
}

func TestDroppingPromotesTheFirstWhoFits(t *testing.T) {
	env := newSignupEnv(t)
	first := env.claim(t, "bob", "pie", 1, weekBefore)
	second := env.claim(t, "carol", "pie", 1, weekBefore.Add(time.Minute))
	third := env.claim(t, "alice", "pie", 1, weekBefore.Add(2*time.Minute))

	assert.Error(t, env.p.dropClaim("carol", env.sheet.ID, first.ID, weekBefore), "someone else's claim")
	require.NoError(t, env.p.dropClaim("bob", env.sheet.ID, first.ID, weekBefore))
	assert.False(t, second.Waitlisted)
	assert.True(t, third.Waitlisted)
	require.Len(t, env.messagesTo("carol"), 1)
	assert.Contains(t, env.messagesTo("carol")[0], "off the waitlist")
	assert.Empty(t, env.messagesTo("alice"))
}

func TestPromotionPassesOverAClaimThatIsTooBig(t *testing.T) {
	env := newSignupEnv(t)
	one := env.claim(t, "bob", "salad", 1, weekBefore)
	env.claim(t, "alice", "salad", 1, weekBefore)
	big := env.claim(t, "carol", "salad", 2, weekBefore.Add(time.Minute))
	small := env.claim(t, "carol", "salad", 1, weekBefore.Add(2*time.Minute))

	require.NoError(t, env.p.dropClaim("bob", env.sheet.ID, one.ID, weekBefore))
	assert.True(t, big.Waitlisted)
	assert.False(t, small.Waitlisted)
}

func TestChangingAClaim(t *testing.T) {
	env := newSignupEnv(t)
	mine := env.claim(t, "bob", "salad", 2, weekBefore)
	waiting := env.claim(t, "carol", "salad", 1, weekBefore)

	require.NoError(t, env.p.changeClaim("bob", env.sheet.ID, mine.ID, claimInput{Qty: 1}, weekBefore))
	assert.Equal(t, 1, mine.Qty)
	assert.Equal(t, "bob's", mine.Note, "empty keeps the note")
	assert.False(t, waiting.Waitlisted, "the freed space goes to the waitlist")

	assert.Error(t, env.p.changeClaim("bob", env.sheet.ID, mine.ID, claimInput{Qty: 2}, weekBefore), "no room")
	require.NoError(t, env.p.changeClaim("bob", env.sheet.ID, mine.ID, claimInput{Note: "-", OnBehalf: "Grandma"}, weekBefore))
	assert.Empty(t, mine.Note)
	assert.Equal(t, "Grandma", mine.OnBehalf)
}

func TestSwap(t *testing.T) {
	setUp := func(t *testing.T) (*signupEnv, *Claim, *Claim) {
		env := newSignupEnv(t)
		mine := env.claim(t, "bob", "pie", 1, weekBefore)
		theirs := env.claim(t, "carol", "salad", 2, weekBefore)
		for range 3 {
			env.db.ExpectExec("INSERT INTO family_cards").WillReturnResult(sqlmock.NewResult(0, 1))
		}
		return env, mine, theirs
	}
	only := func(env *signupEnv) *Swap {
		for _, w := range env.signups.swaps {
			return w
		}
		return nil
	}

	t.Run("accepting trades the people and leaves the counts", func(t *testing.T) {
		env, mine, theirs := setUp(t)
		require.NoError(t, env.p.requestSwap("bob", env.sheet.ID, mine.ID, theirs.ID))
		require.Len(t, env.posts, 1)
		assert.Equal(t, "dm-carol", env.posts[0].ChannelId)
		assert.Equal(t, "bob", mine.UserID, "nothing moves until they agree")

		swap := only(env)
		_, _, _, err := env.p.answerSwap("bob", swap.ID, true, weekBefore)
		assert.Error(t, err, "only the person asked can answer")

		_, _, _, err = env.p.answerSwap("carol", swap.ID, true, weekBefore)
		require.NoError(t, err)
		assert.Equal(t, "carol", mine.UserID)
		assert.Equal(t, "bob", theirs.UserID)
		assert.Empty(t, mine.Note)
		assert.Equal(t, 1, env.sheet.slot("pie").taken())
		assert.Equal(t, 2, env.sheet.slot("salad").taken())
		assert.Contains(t, env.messagesTo("bob")[0], "Salad ×2")

		_, _, _, err = env.p.answerSwap("carol", swap.ID, true, weekBefore)
		assert.Error(t, err, "it can't be accepted twice")
		assert.Equal(t, "carol", mine.UserID)
	})

	t.Run("declining changes nothing", func(t *testing.T) {
		env, mine, theirs := setUp(t)
		require.NoError(t, env.p.requestSwap("bob", env.sheet.ID, mine.ID, theirs.ID))
		_, _, _, err := env.p.answerSwap("carol", only(env).ID, false, weekBefore)
		require.NoError(t, err)
		assert.Equal(t, "bob", mine.UserID)
		assert.Contains(t, env.messagesTo("bob")[0], "Nothing changed")
	})

	t.Run("a claim that changed in the meantime calls it off", func(t *testing.T) {
		env, mine, theirs := setUp(t)
		require.NoError(t, env.p.requestSwap("bob", env.sheet.ID, mine.ID, theirs.ID))
		require.NoError(t, env.p.changeClaim("carol", env.sheet.ID, theirs.ID, claimInput{Qty: 1}, weekBefore))
		_, _, outcome, err := env.p.answerSwap("carol", only(env).ID, true, weekBefore)
		require.NoError(t, err)
		assert.Contains(t, outcome, "off")
		assert.Equal(t, "bob", mine.UserID)
	})

	t.Run("what can't be offered", func(t *testing.T) {
		env, mine, theirs := setUp(t)
		waiting := env.claim(t, "alice", "pie", 1, weekBefore)
		assert.Error(t, env.p.requestSwap("carol", env.sheet.ID, mine.ID, theirs.ID), "not their claim to give")
		assert.Error(t, env.p.requestSwap("bob", env.sheet.ID, mine.ID, waiting.ID), "same slot and waitlisted")
		assert.Error(t, env.p.requestSwap("alice", env.sheet.ID, waiting.ID, theirs.ID), "waitlisted")
		assert.Error(t, env.p.requestSwap("bob", env.sheet.ID, mine.ID, mine.ID), "their own")
		assert.Empty(t, env.signups.swaps)
	})
}

func TestSheetReminders(t *testing.T) {
	env := newSignupEnv(t)
	env.claim(t, "bob", "salad", 1, weekBefore)
	env.claim(t, "bob", "pie", 1, weekBefore)
	env.claim(t, "carol", "pie", 1, weekBefore) // waitlisted

	env.p.sendSignupReminders(eventStart.Add(-49 * time.Hour))
	assert.Empty(t, env.posts)
	env.p.sendSignupReminders(eventStart.Add(-47 * time.Hour))
	env.p.sendSignupReminders(eventStart.Add(-46 * time.Hour))

	require.Len(t, env.messagesTo("bob"), 1, "one message for all of bob's things")
	assert.Contains(t, env.messagesTo("bob")[0], "Pie ×1")
	assert.Contains(t, env.messagesTo("bob")[0], "Salad ×1")
	assert.Empty(t, env.messagesTo("carol"))

	late := env.claim(t, "alice", "salad", 1, eventStart.Add(-time.Hour))
	assert.True(t, late.Reminded, "someone signing up now doesn't need reminding")
}

func TestOrganizerActions(t *testing.T) {
	env := newSignupEnv(t)
	env.claim(t, "bob", "salad", 1, weekBefore)
	env.claim(t, "bob", "pie", 1, weekBefore)
	_, err := env.p.claimSlot("carol", env.sheet.ID,
		claimInput{SlotID: "pie", Qty: 1, Note: "=HYPERLINK(\"x\")", OnBehalf: "Gran"}, weekBefore)
	require.NoError(t, err)

	shared := env.p.sheetContent(env.sheet)
	names := []string{}
	for _, b := range shared.Buttons {
		names = append(names, b.Label)
	}
	assert.Equal(t, []string{"Claim", "My claims", "Swap"}, names, "nothing only the organizer may use")

	card := &Card{RefID: env.sheet.ID}
	for _, action := range []string{actionMessage, actionExport} {
		reply, err := (&sheetOrganizerCard{env.p}).HandleAction("bob", card, action, "trigger")
		require.NoError(t, err)
		assert.Contains(t, reply, "Only")
	}

	env.p.messageEveryone(env.sheet, "Bring chairs @channel")
	require.Len(t, env.messagesTo("bob"), 1, "once each")
	require.Len(t, env.messagesTo("carol"), 1)
	assert.NotContains(t, env.messagesTo("bob")[0], "@channel")

	data, err := env.p.sheetCSV(env.sheet)
	require.NoError(t, err)
	csv := string(data)
	assert.Contains(t, csv, "Desserts,Pie,1,bob,,1,bob's,signed up")
	assert.Contains(t, csv, "Gran")
	assert.Contains(t, csv, "waitlist")
	assert.Contains(t, csv, "'=HYPERLINK", "typed text must not run as a formula")
}

func TestCreatingASheet(t *testing.T) {
	env := newSignupEnv(t)
	_, err := env.p.createSheet("alice", "chan1", "event1", "", "sunday", "")
	assert.ErrorContains(t, err, "already has")

	env.signups.events["event2"] = &Event{Id: "event2", Owner: "alice", Title: "Camp", Start: eventStart}
	_, err = env.p.createSheet("bob", "chan1", "event2", "", "camp", "")
	assert.ErrorContains(t, err, "Only the person who made the event")
	_, err = env.p.createSheet("alice", "chan1", "event2", "", templateNone, "  ")
	assert.ErrorContains(t, err, "at least one slot")

	env.db.ExpectExec("INSERT INTO family_cards").WillReturnResult(sqlmock.NewResult(0, 1))
	env.db.ExpectExec("INSERT INTO family_cards").WillReturnResult(sqlmock.NewResult(0, 1))
	sheet, err := env.p.createSheet("alice", "chan1", "event2", "", "camp", "Jobs: Bring chairs x4")
	require.NoError(t, err)
	last := sheet.Slots[len(sheet.Slots)-1]
	assert.Equal(t, "Bring chairs", last.Label)
	assert.Equal(t, 4, last.Needed)
	require.Len(t, env.posts, 2)
	assert.Equal(t, "chan1", env.posts[0].ChannelId)
	assert.Equal(t, "dm-alice", env.posts[1].ChannelId)
}

func TestTemplatesAndSlotLines(t *testing.T) {
	for _, template := range sheetTemplates {
		slots, err := buildSlots(template.ID, "")
		require.NoError(t, err, template.Name)
		assert.NotEmpty(t, slots, template.Name)
	}
	slots, err := parseSlots("Sides: Salad x2\n\nChairs ×3\nIce")
	require.NoError(t, err)
	got := []string{}
	for _, s := range slots {
		got = append(got, strings.Join([]string{s.Category, s.Label, strings.Repeat("|", s.Needed)}, "/"))
	}
	assert.True(t, slices.Equal(got, []string{"Sides/Salad/||", "Other/Chairs/|||", "Other/Ice/|"}), got)
	for _, bad := range []string{"Salad x0", "Salad x500", "Sides:", strings.Repeat("Slot\n", 31)} {
		_, err := buildSlots(templateNone, bad)
		assert.Error(t, err, bad)
	}
}

func TestClaimThroughTheDialog(t *testing.T) {
	env := newSignupEnv(t)
	var whispered string
	env.api.On("SendEphemeralPost", "bob", mock.Anything).Run(func(args mock.Arguments) {
		whispered = args.Get(1).(*model.Post).Message
	}).Return(&model.Post{})
	card := &Card{RefID: env.sheet.ID, ChannelID: "chan1"}
	kind := &sheetCard{env.p}

	problems, err := kind.HandleDialog("bob", card, actionClaim, map[string]interface{}{fieldSlot: "pie", fieldQty: "lots"})
	require.NoError(t, err)
	assert.NotEmpty(t, problems[fieldQty])

	submission := map[string]interface{}{fieldSlot: "pie", fieldQty: "", fieldFor: "Gran"}
	_, err = kind.HandleDialog("bob", card, actionClaim, submission)
	require.NoError(t, err)
	assert.Empty(t, whispered)
	_, err = kind.HandleDialog("bob", card, actionClaim, submission)
	require.NoError(t, err)
	assert.Contains(t, whispered, "waitlist")
	require.Len(t, env.sheet.slot("pie").Claims, 2)
	assert.Equal(t, "Gran", env.sheet.slot("pie").Claims[0].OnBehalf)
}
