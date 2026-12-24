package main

import (
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

var agendaColumns = []string{"id", "title", "dt_start", "dt_end", "created", "updated", "owner", "channel", "recurrent", "recurrence", "color", "description", "team", "visibility", "alert", "alert_time"}

// newAgendaEnv has one event the calendar query returns: alice's dinner, with a sheet.
func newAgendaEnv(t *testing.T) (*signupEnv, *memoryRSVPs, time.Time) {
	env, rsvps, _ := newEventCardEnv(t)
	channel := "chan1"
	env.signups.events["event1"].Visibility, env.signups.events["event1"].Channel = VisibilityChannel, &channel
	env.api.On("GetUser", "bob").Return(&model.User{Id: "bob", Timezone: map[string]string{"manualTimezone": "UTC"}}, nil)
	env.api.On("GetUser", mock.Anything).Return(&model.User{Id: "alice", Username: "alice"}, nil).Maybe()
	env.api.On("GetTeamsForUser", mock.Anything).Return([]*model.Team{{Id: "team1"}}, nil).Maybe()
	env.api.On("GetChannelsForTeamForUser", "team1", mock.Anything, false).Return([]*model.Channel{{Id: "chan1"}}, nil).Maybe()
	// bob's channels, read from the database each time access is checked.
	env.db.MatchExpectationsInOrder(false)
	for range 3 {
		env.db.ExpectQuery("FROM ChannelMembers").WillReturnRows(sqlmock.NewRows([]string{"ChannelId"}).AddRow("chan1"))
	}
	return env, rsvps, eventStart.Add(-48 * time.Hour)
}

func TestAgendaRange(t *testing.T) {
	env, _, now := newAgendaEnv(t)
	response := env.p.executeAgenda(&model.CommandArgs{UserId: "bob"}, "year", now)
	assert.Contains(t, response.Text, "/family calendar week")
}

func TestAgendaDetail(t *testing.T) {
	env, rsvps, _ := newAgendaEnv(t)
	require.NoError(t, rsvps.SaveRSVP("event1", "", going("u:alice", 2, 1)))
	entry := agendaEntry{event: env.signups.events["event1"]}

	detail, err := env.p.agendaDetail("bob", entry, map[string]string{})
	require.NoError(t, err)
	assert.Contains(t, detail, "Going 3")
	assert.Contains(t, detail, "Still needed: ")

	for _, slot := range env.sheet.Slots {
		slot.Needed = 0
	}
	detail, err = env.p.agendaDetail("bob", entry, map[string]string{})
	require.NoError(t, err)
	assert.Contains(t, detail, "Sign-ups: full")

	env.sheet.ChannelID = "secret"
	env.api.On("HasPermissionToChannel", "mallory", "secret", mock.Anything).Return(false)
	detail, err = env.p.agendaDetail("mallory", entry, map[string]string{})
	require.NoError(t, err)
	assert.NotContains(t, detail, "Sign-ups", "the sheet belongs to its channel")
}

func TestEventCardLink(t *testing.T) {
	env, rsvps, _ := newAgendaEnv(t)
	team := &model.Team{Id: "team1", Name: "family"}
	env.api.On("GetTeam", "team1").Return(team, nil)
	env.api.On("GetChannel", "chan1").Return(&model.Channel{Id: "chan1", TeamId: "team1"}, nil)
	env.api.On("GetChannel", "dm-carol").Return(&model.Channel{Id: "dm-carol"}, nil)
	env.api.On("GetPost", "post1").Return(&model.Post{Id: "post1", ChannelId: "chan1"}, nil)
	event := env.signups.events["event1"]
	// Use up the environment's "there is no card" answers first.
	for range 20 {
		_, err := env.p.cardByRef(eventCardKind, "none")
		require.Error(t, err)
	}
	env.db.ExpectQuery("FROM family_cards").WillReturnRows(
		sqlmock.NewRows([]string{"id", "post_id", "channel_id", "kind", "ref_id"}).AddRow("c1", "post1", "chan1", eventCardKind, "evc"))

	link, err := env.p.eventCardLink("bob", "chan1", "team1", event, "")
	require.NoError(t, err)
	assert.Equal(t, "http://chat.example/family/pl/post1", link)
	assert.Len(t, rsvps.cards, 1, "an existing card is linked, not copied")

	// carol is not in the card's channel, so gets a copy from the bot.
	event.Visibility, event.Attendees = VisibilityPrivate, []string{"carol"}
	env.api.On("GetChannelMember", "chan2", "carol").Return(nil, &model.AppError{StatusCode: 404}).Maybe()
	rsvps.cards[0].ChannelID = "chan2"
	env.expectCards(1)
	link, err = env.p.eventCardLink("carol", "chan1", "team1", event, "")
	require.NoError(t, err)
	require.Len(t, rsvps.cards, 2)
	assert.Equal(t, "dm-carol", rsvps.cards[1].ChannelID)
	require.NotEmpty(t, env.posts)
	assert.Equal(t, "http://chat.example/family/pl/newpost", link)

	env.api.On("GetTeamsForUser", "mallory").Return([]*model.Team{}, nil).Maybe()
	link, err = env.p.eventCardLink("mallory", "chan1", "team1", event, "")
	require.NoError(t, err)
	assert.Empty(t, link, "no link to an event they may not see")
}

func TestPrivateCardFollowsAccess(t *testing.T) {
	env, rsvps, _ := newAgendaEnv(t)
	card := &EventCard{ID: "mine", EventID: "event1", ChannelID: "chan1", CreatedBy: "bob", Title: "Dinner"}
	require.NoError(t, rsvps.CreateEventCard(card))
	event := env.signups.events["event1"]
	event.Visibility, event.Attendees = VisibilityPrivate, []string{"bob"}
	content, err := env.p.eventContent(card, "")
	require.NoError(t, err)
	assert.NotEmpty(t, content.Buttons)

	event.Attendees = nil
	content, err = env.p.eventContent(card, "")
	require.NoError(t, err)
	assert.Empty(t, content.Buttons)
	assert.NotContains(t, content.Title, "Dinner")
	_, err = env.p.answer("bob", card, func(r *RSVP) { r.Status = rsvpGoing })
	assert.ErrorContains(t, err, "no longer shared")
}

func TestAgendaListsEventsByDay(t *testing.T) {
	env, rsvps, now := newAgendaEnv(t)
	require.NoError(t, rsvps.SaveRSVP("event1", "", going("u:alice", 2, 0)))
	env.db.ExpectQuery("FROM calendar_events").WillReturnRows(sqlmock.NewRows(agendaColumns).AddRow(
		"event1", "Dinner", eventStart, eventStart.Add(2*time.Hour), now, now, "alice", "chan1", false, "", nil, "", "team1",
		VisibilityChannel, "", nil))
	// Anything else the calendar query reads comes back empty.
	env.db.ExpectQuery("FROM calendar_events").WillReturnRows(sqlmock.NewRows(agendaColumns))

	team := &model.Team{Id: "team1", Name: "family"}
	env.api.On("GetTeam", "team1").Return(team, nil)
	env.api.On("GetChannel", "dm-bob").Return(&model.Channel{Id: "dm-bob"}, nil)
	env.expectCards(1)

	response := env.p.executeAgenda(&model.CommandArgs{UserId: "bob", ChannelId: "chan1", TeamId: "team1"}, "", now)

	assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
	assert.Contains(t, response.Text, "Next 7 days")
	assert.Empty(t, response.Attachments, "a private post must have no buttons")
	require.NotEmpty(t, env.posts)
	assert.Contains(t, response.Text, "##### Sunday, Jan 10\n**5:00 PM – 7:00 PM** "+
		"[Dinner](http://chat.example/family/pl/newpost)\nGoing 2\nStill needed: ")
}
