package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// memoryPolls is the poll store used in tests.
type memoryPolls map[string]*Poll

func (m memoryPolls) Create(poll *Poll) error { m[poll.ID] = poll; return nil }

func (m memoryPolls) Get(id string) (*Poll, error) {
	if poll, ok := m[id]; ok {
		return poll, nil
	}
	return nil, sql.ErrNoRows
}

func (m memoryPolls) SetVote(optionID, userID, answer string) error {
	for _, poll := range m {
		if o := poll.option(optionID); o != nil {
			o.Votes[userID] = answer
		}
	}
	return nil
}

func (m memoryPolls) Transition(id, from, to string) (bool, error) {
	if m[id].Status != from {
		return false, nil
	}
	m[id].Status = to
	return true, nil
}

func (m memoryPolls) SetLockedOption(id, optionID string) error {
	m[id].Status, m[id].LockedOption = pollLocked, optionID
	return nil
}

func (m memoryPolls) DueReminders(now, until int64) ([]string, error) {
	ids := []string{}
	for id, p := range m {
		if p.Status == pollOpen && !p.Reminded && p.Deadline > now && p.Deadline <= until {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (m memoryPolls) MarkReminded(id string) (bool, error) {
	was := m[id].Reminded
	m[id].Reminded = true
	return !was, nil
}

func option(sort int, votes map[string]string) *PollOption {
	if votes == nil {
		votes = map[string]string{}
	}
	return &PollOption{ID: model.NewId(), Sort: sort, Date: "2027-01-09", Votes: votes}
}

func sorts(options []*PollOption) []int {
	out := []int{}
	for _, o := range options {
		out = append(out, o.Sort)
	}
	return out
}

func TestPollScoring(t *testing.T) {
	poll := &Poll{Options: []*PollOption{
		option(0, map[string]string{"a": answerIfNeeded, "b": answerNo}),                       // 1
		option(1, map[string]string{"a": answerYes, "b": answerYes}),                           // 4
		option(2, map[string]string{"a": answerYes, "b": answerIfNeeded, "c": answerIfNeeded}), // 4
		option(3, map[string]string{"a": answerYes}),                                           // 2
	}}
	assert.Equal(t, []int{1, 2, 3, 0}, sorts(poll.ranked()), "yes is 2, if needed is 1, ties keep their order")
	best := poll.best()
	assert.Len(t, best, 2)
	assert.True(t, best[poll.Options[1].ID] && best[poll.Options[2].ID])

	// c must attend: only option 2 has them, so it leads and the rest rank after it.
	poll.MustAttend = []string{"c"}
	assert.Equal(t, []int{2, 1, 3, 0}, sorts(poll.ranked()))
	assert.Equal(t, map[string]bool{poll.Options[2].ID: true}, poll.best())

	// A must-attend "no" counts as missing however popular the date is.
	poll.Options[1].Votes["c"] = answerNo
	poll.Options[1].Votes["d"] = answerYes
	poll.Options[1].Votes["e"] = answerYes
	assert.Equal(t, 2, poll.ranked()[0].Sort)

	assert.Empty(t, (&Poll{Options: []*PollOption{option(0, map[string]string{"a": answerNo})}}).best())
}

func TestParseWhen(t *testing.T) {
	loc, err := time.LoadLocation("America/Denver")
	require.NoError(t, err)
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, loc)
	at := func(y int, m time.Month, d, h, min int) time.Time { return time.Date(y, m, d, h, min, 0, 0, loc) }

	for text, want := range map[string]when{
		"Sat Jan 9":                 {at(2027, 1, 9, 0, 0), at(2027, 1, 9, 23, 59), true},
		"Saturday, January 9, 2027": {at(2027, 1, 9, 0, 0), at(2027, 1, 9, 23, 59), true},
		"1/10":                      {at(2027, 1, 10, 0, 0), at(2027, 1, 10, 23, 59), true},
		"Dec 24":                    {at(2026, 12, 24, 0, 0), at(2026, 12, 24, 23, 59), true},
		"Jan 10 5pm-8pm":            {at(2027, 1, 10, 17, 0), at(2027, 1, 10, 20, 0), false},
		"jan 10 5-8pm":              {at(2027, 1, 10, 17, 0), at(2027, 1, 10, 20, 0), false},
		"Jan 10 11-1pm":             {at(2027, 1, 10, 11, 0), at(2027, 1, 10, 13, 0), false},
		"Jan 10 at 5:30 pm":         {at(2027, 1, 10, 17, 30), at(2027, 1, 10, 19, 30), false},
		"Jan 10 17:00 to 19:00":     {at(2027, 1, 10, 17, 0), at(2027, 1, 10, 19, 0), false},
		"Jan 10 9pm-1am":            {at(2027, 1, 10, 21, 0), at(2027, 1, 11, 1, 0), false},
	} {
		got, err := parseWhen(text, now, loc)
		require.NoError(t, err, text)
		assert.Equal(t, want, got, text)
	}

	for text, message := range map[string]string{
		"Sat Jan 10":       "is a Sunday, not a Saturday",
		"Feb 30":           "not a real date",
		"Jan 10 2020":      "in the past",
		"Jan 10 5":         "add am or pm",
		"Jan 10 13pm":      "isn't a time",
		"next Saturday":    "write it like",
		"Smarch 3":         "write it like",
		"Jan 10 5pm-later": "write it like",
	} {
		_, err := parseWhen(text, now, loc)
		require.Error(t, err, text)
		assert.Contains(t, err.Error(), message, text)
	}
}

// pollEnv is a poll made by alice in chan1, with its card.
type pollEnv struct {
	*cardEnv
	poll  *Poll
	polls memoryPolls
	posts []*model.Post
}

func newPollEnv(t *testing.T, userID string) *pollEnv {
	env := &pollEnv{cardEnv: newCardEnv(t, userID), polls: memoryPolls{}}
	env.poll = &Poll{
		ID: model.NewId(), ChannelID: testCard.ChannelID, CreatorID: "alice", Title: "Dinner",
		Timezone: "UTC", Status: pollOpen, MustAttend: []string{},
		Options: []*PollOption{option(0, nil), option(1, nil)},
	}
	env.polls[env.poll.ID] = env.poll
	// People are shown by username, which here is their id.
	env.api.ExpectedCalls = slices.DeleteFunc(env.api.ExpectedCalls, func(c *mock.Call) bool { return c.Method == "GetUser" })
	env.p.polls = env.polls
	for _, id := range []string{"alice", "bob", "carol", "mallory", "zed"} {
		env.api.On("GetUser", id).Return(&model.User{
			Id: id, Username: id, Timezone: map[string]string{"useAutomaticTimezone": "false", "manualTimezone": "UTC"},
		}, nil).Maybe()
	}
	env.api.On("CreatePost", mock.Anything).Run(func(args mock.Arguments) {
		env.posts = append(env.posts, args.Get(0).(*model.Post).Clone())
	}).Return(&model.Post{Id: "newpost"}, nil).Maybe()
	return env
}

func (e *pollEnv) expectPollCard(member bool) {
	e.db.ExpectQuery("FROM family_cards").WillReturnRows(
		sqlmock.NewRows([]string{"id", "post_id", "channel_id", "kind", "ref_id"}).
			AddRow(testCard.ID, testCard.PostID, testCard.ChannelID, pollCardKind, e.poll.ID))
	e.api.On("HasPermissionToChannel", mock.Anything, testCard.ChannelID, model.PermissionReadChannel).Return(member).Maybe()
}

// tap presses a button as userID and returns the private reply.
func (e *pollEnv) tap(t *testing.T, userID, action string) string {
	t.Helper()
	w := e.send(t, actionPath, userID, e.action(t, userID, action))
	requireStatus(t, http.StatusOK, w)
	var response model.PostActionIntegrationResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	return response.EphemeralText
}

func TestVotingAndChangingAVote(t *testing.T) {
	env := newPollEnv(t, "bob")
	first := env.poll.Options[0]

	env.expectPollCard(true)
	updated := env.expectRedraw()
	assert.Empty(t, env.tap(t, "bob", actionYes+first.ID))
	assert.Equal(t, answerYes, first.Votes["bob"])
	attachments := (*updated).Attachments()
	require.Len(t, attachments, 3, "the poll and one block per date")
	assert.Contains(t, attachments[1].Text, "**Yes: 1** — bob")
	assert.Contains(t, attachments[1].Title, ":star:")
	assert.NotContains(t, attachments[2].Title, ":star:")

	env.expectPollCard(true)
	env.db.ExpectExec("UPDATE family_cards").WillReturnResult(sqlmock.NewResult(0, 1))
	env.tap(t, "bob", actionIfNeeded+first.ID)
	assert.Equal(t, answerIfNeeded, first.Votes["bob"])
	text := (*updated).Attachments()[1].Text
	assert.Contains(t, text, "**Yes: 0**")
	assert.Contains(t, text, "**If needed: 1** — bob")

	env.expectPollCard(true)
	env.db.ExpectExec("UPDATE family_cards").WillReturnResult(sqlmock.NewResult(0, 1))
	env.tap(t, "bob", actionNo+first.ID)
	assert.Equal(t, answerNo, first.Votes["bob"])
	assert.NotContains(t, (*updated).Attachments()[1].Title, ":star:")
}

func TestPollPermissions(t *testing.T) {
	t.Run("someone who can't read the channel can't vote", func(t *testing.T) {
		env := newPollEnv(t, "carol")
		env.expectPollCard(false)
		w := env.send(t, actionPath, "carol", env.action(t, "carol", actionYes+env.poll.Options[0].ID))
		requireStatus(t, http.StatusForbidden, w)
		assert.Empty(t, env.poll.Options[0].Votes)
	})
	t.Run("only the creator gets the lock-in form", func(t *testing.T) {
		env := newPollEnv(t, "bob")
		env.expectPollCard(true)
		assert.Contains(t, env.tap(t, "bob", actionLock), "Only")
		env.api.AssertNotCalled(t, "OpenInteractiveDialog", mock.Anything)
	})
	t.Run("only the creator can lock in, even with a signed form", func(t *testing.T) {
		env := newPollEnv(t, "bob")
		problems, err := env.p.lockPoll("bob", &Card{RefID: env.poll.ID}, env.poll.Options[0].ID)
		require.NoError(t, err)
		assert.NotEmpty(t, problems)
		assert.Equal(t, pollOpen, env.poll.Status)
	})
	t.Run("no votes after the deadline or the lock", func(t *testing.T) {
		env := newPollEnv(t, "bob")
		env.poll.Deadline = time.Now().Add(-time.Minute).UnixMilli()
		env.expectPollCard(true)
		assert.Contains(t, env.tap(t, "bob", actionYes+env.poll.Options[0].ID), "closed")
		env.poll.Status = pollLocked
		env.expectPollCard(true)
		assert.Contains(t, env.tap(t, "bob", actionYes+env.poll.Options[0].ID), "locked")
		assert.Empty(t, env.poll.Options[0].Votes)
	})
	t.Run("the web form needs channel membership", func(t *testing.T) {
		env := newPollEnv(t, "carol")
		env.api.On("GetChannelMember", "chan1", "carol").Return(nil, &model.AppError{StatusCode: 404})
		w := env.do(http.MethodPost, "/polls", `{"channel_id":"chan1","title":"x","options":"Jan 9 2030"}`)
		requireStatus(t, http.StatusForbidden, w)
		assert.Len(t, env.polls, 1)
	})
	t.Run("a new-poll form only works for who opened it", func(t *testing.T) {
		env := newPollEnv(t, "mallory")
		var opened model.OpenDialogRequest
		env.api.On("OpenInteractiveDialog", mock.Anything).Run(func(args mock.Arguments) {
			opened = args.Get(0).(model.OpenDialogRequest)
		}).Return(nil)
		require.NoError(t, env.p.openForm("bob", "trigger", "chan1", formPoll, pollDialog()))
		w := env.send(t, dialogPath, "mallory", model.SubmitDialogRequest{UserId: "mallory", State: opened.Dialog.State})
		requireStatus(t, http.StatusForbidden, w)
	})
}

func TestCreatePoll(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	input := pollInput{
		Title: "Dinner", Options: "Sat Jan 9\n\nJan 10 5pm-8pm\nJan 9", Deadline: "Jan 6",
		MustAttend: []string{"alice"},
	}

	env := newPollEnv(t, "alice")
	env.api.On("GetChannelMember", "chan1", "alice").Return(&model.ChannelMember{}, nil)
	env.db.ExpectExec("INSERT INTO family_cards").WillReturnResult(sqlmock.NewResult(0, 1))
	poll, problems, err := env.p.createPoll("alice", "chan1", input, now)
	require.NoError(t, err)
	require.Empty(t, problems)
	require.Len(t, poll.Options, 2, "blank and repeated lines are skipped")
	assert.Equal(t, "2027-01-09", poll.Options[0].Date)
	assert.Equal(t, time.Date(2027, 1, 6, 23, 59, 0, 0, time.UTC).UnixMilli(), poll.Deadline)
	assert.False(t, poll.Reminded)

	require.Len(t, env.posts, 1)
	attachments := env.posts[0].Attachments()
	require.Len(t, attachments, 3)
	require.Len(t, attachments[1].Actions, 3)
	ids := []string{}
	for _, a := range attachments {
		for _, action := range a.Actions {
			assert.Regexp(t, `^[A-Za-z0-9]+$`, action.Id)
			assert.NotContains(t, ids, action.Id, "button ids must be unique within a post")
			ids = append(ids, action.Id)
		}
	}

	env.api.On("GetChannelMember", "chan1", "zed").Return(nil, &model.AppError{StatusCode: 404})
	_, problems, err = env.p.createPoll("alice", "chan1",
		pollInput{Options: "someday", Deadline: "Dec 1 2020", MustAttend: []string{"zed"}}, now)
	require.NoError(t, err)
	for _, field := range []string{fieldTitle, fieldOptions, fieldDeadline, fieldMustAttend} {
		assert.NotEmpty(t, problems[field], field)
	}
}

func TestLockInCreatesTheEventAndAnnouncesIt(t *testing.T) {
	env := newPollEnv(t, "alice")
	chosen := env.poll.Options[1]
	chosen.Date, chosen.Start, chosen.End = "", time.Date(2027, 1, 10, 17, 0, 0, 0, time.UTC).UnixMilli(),
		time.Date(2027, 1, 10, 20, 0, 0, 0, time.UTC).UnixMilli()
	chosen.Votes = map[string]string{"alice": answerYes, "bob": answerIfNeeded, "carol": answerNo}

	env.api.On("GetChannel", "chan1").Return(&model.Channel{Id: "chan1", TeamId: "team1", Type: model.ChannelTypeOpen}, nil)
	env.db.ExpectQuery("SELECT ChannelId FROM ChannelMembers").
		WillReturnRows(sqlmock.NewRows([]string{"channelid"}).AddRow("chan1"))
	env.db.ExpectQuery("INSERT INTO calendar_events").
		WithArgs(sqlmock.AnyArg(), "Dinner", "", time.UnixMilli(chosen.Start).UTC(), time.UnixMilli(chosen.End).UTC(),
			sqlmock.AnyArg(), sqlmock.AnyArg(), "alice", "chan1", false, "", DefaultColor, VisibilityChannel, "team1",
			EventAlertNone, nil).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	env.db.ExpectQuery("INSERT INTO calendar_members").
		WithArgs(sqlmock.AnyArg(), "alice", sqlmock.AnyArg(), "bob").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	updated := env.expectRedraw()
	env.db.ExpectExec("INSERT INTO family_cards").WillReturnResult(sqlmock.NewResult(0, 1))

	card := testCard
	card.Kind, card.RefID = pollCardKind, env.poll.ID
	problems, err := env.p.lockPoll("alice", &card, chosen.ID)
	require.NoError(t, err)
	require.Empty(t, problems)
	require.NoError(t, env.db.ExpectationsWereMet())

	assert.Equal(t, pollLocked, env.poll.Status)
	assert.Equal(t, chosen.ID, env.poll.LockedOption)
	for _, a := range (*updated).Attachments() {
		assert.Empty(t, a.Actions, "a locked poll has no buttons")
	}
	require.Len(t, env.posts, 1)
	announcement := env.posts[0].Attachments()[0]
	assert.Contains(t, announcement.Title, "Dinner is set")
	require.Len(t, announcement.Actions, 1)
	assert.Equal(t, "Add sign-up sheet", announcement.Actions[0].Name)

	// A second submission must not make a second event.
	problems, err = env.p.lockPoll("alice", &card, chosen.ID)
	require.NoError(t, err)
	assert.Contains(t, problems[fieldOption], "already")
}

func TestFailedLockInReopensThePoll(t *testing.T) {
	env := newPollEnv(t, "alice")
	env.api.On("GetChannel", "chan1").Return(&model.Channel{Id: "chan1", TeamId: "team1", Type: model.ChannelTypeOpen}, nil)
	// alice has left the channel since making the poll.
	env.db.ExpectQuery("SELECT ChannelId FROM ChannelMembers").WillReturnRows(sqlmock.NewRows([]string{"channelid"}))

	problems, err := env.p.lockPoll("alice", &Card{RefID: env.poll.ID}, env.poll.Options[0].ID)
	require.NoError(t, err)
	assert.Equal(t, Forbidden.Message, problems[fieldOption])
	assert.Equal(t, pollOpen, env.poll.Status)
}

func TestRemindersGoOnceToThoseWhoHaveNotVoted(t *testing.T) {
	env := newPollEnv(t, "alice")
	now := time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)
	env.poll.Deadline = now.Add(23 * time.Hour).UnixMilli()
	env.poll.Options[0].Votes["bob"] = answerNo

	site := "http://chat.example"
	config := &model.Config{}
	config.ServiceSettings.SiteURL = &site
	env.api.On("GetConfig").Return(config)
	env.db.ExpectQuery("FROM family_cards").WillReturnRows(
		sqlmock.NewRows([]string{"id", "post_id", "channel_id", "kind", "ref_id"}).
			AddRow("card1", "post1", "chan1", pollCardKind, env.poll.ID))
	env.api.On("GetChannelMembers", "chan1", 0, membersPerPage).Return(model.ChannelMembers{
		{UserId: "alice"}, {UserId: "bob"}, {UserId: "bot"}, {UserId: "otherbot"}, {UserId: "gone"},
	}, nil)
	env.api.On("GetUser", "otherbot").Return(&model.User{Id: "otherbot", IsBot: true}, nil)
	env.api.On("GetUser", "gone").Return(&model.User{Id: "gone", DeleteAt: 1}, nil)
	env.api.On("GetDirectChannel", "alice", "bot").Return(&model.Channel{Id: "dm-alice"}, nil)

	env.p.sendPollReminders(now.Add(-2 * time.Hour)) // still more than a day away
	assert.Empty(t, env.posts)
	env.p.sendPollReminders(now)
	env.p.sendPollReminders(now.Add(time.Minute))

	require.Len(t, env.posts, 1)
	assert.Equal(t, "dm-alice", env.posts[0].ChannelId)
	assert.Contains(t, env.posts[0].Message, "http://chat.example/_redirect/pl/post1")
}

func TestSetVoteReplacesTheEarlierAnswer(t *testing.T) {
	env := newTestEnv(t, "bob", nil, nil)
	env.db.MatchExpectationsInOrder(true)
	env.db.ExpectBegin()
	env.db.ExpectExec("DELETE FROM family_poll_votes").WithArgs("opt", "bob").WillReturnResult(sqlmock.NewResult(0, 1))
	env.db.ExpectExec("INSERT INTO family_poll_votes").WithArgs("opt", "bob", answerNo, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	env.db.ExpectCommit()

	require.NoError(t, env.p.pollDB().SetVote("opt", "bob", answerNo))
	require.NoError(t, env.db.ExpectationsWereMet())
}
