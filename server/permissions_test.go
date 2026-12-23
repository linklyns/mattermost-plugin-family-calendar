package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSingleEventVisibility(t *testing.T) {
	private := testEvent{id: "ev", owner: "owner", team: "team1", visibility: VisibilityPrivate}
	channel := testEvent{id: "ev", owner: "owner", team: "team1", channel: "chan1", visibility: VisibilityChannel}
	team := testEvent{id: "ev", owner: "owner", team: "team1", visibility: VisibilityTeam}

	for name, tc := range map[string]struct {
		event     testEvent
		user      string
		teams     []string
		channels  []string
		attendees []string
		want      int
	}{
		"private: owner":              {private, "owner", nil, []string{}, nil, http.StatusOK},
		"private: attendee":           {private, "bob", nil, []string{}, []string{"bob"}, http.StatusOK},
		"private: teammate":           {private, "bob", []string{"team1"}, []string{}, nil, http.StatusNotFound},
		"channel: member":             {channel, "bob", nil, []string{"chan1"}, nil, http.StatusOK},
		"channel: non-member":         {channel, "bob", []string{"team1"}, []string{}, nil, http.StatusNotFound},
		"channel: non-member invited": {channel, "bob", nil, []string{}, []string{"bob"}, http.StatusOK},
		"team: outsider invited":      {team, "carol", []string{"team2"}, []string{}, []string{"carol"}, http.StatusOK},
		"team: member":                {team, "bob", []string{"team1"}, []string{}, nil, http.StatusOK},
		"team: outsider":              {team, "carol", []string{"team2"}, []string{}, nil, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t, tc.user, tc.teams, tc.channels)
			env.expectEvent(tc.event, tc.attendees...)

			requireStatus(t, tc.want, env.do(http.MethodGet, "/events/ev", ""))
		})
	}
}

func TestOnlyOwnerCanChangeEvent(t *testing.T) {
	private := testEvent{id: "ev", owner: "owner", team: "team1", visibility: VisibilityPrivate}
	body := `{"id":"ev","title":"changed","start":"2027-01-05T12:00:00Z","end":"2027-01-05T13:00:00Z","visibility":"private","team":"team1"}`

	for name, tc := range map[string]struct {
		method    string
		user      string
		attendees []string
		want      int
	}{
		"stranger updates": {http.MethodPut, "carol", nil, http.StatusNotFound},
		"attendee updates": {http.MethodPut, "bob", []string{"bob"}, http.StatusForbidden},
		"owner updates":    {http.MethodPut, "owner", nil, http.StatusOK},
		"stranger deletes": {http.MethodDelete, "carol", nil, http.StatusNotFound},
		"attendee deletes": {http.MethodDelete, "bob", []string{"bob"}, http.StatusForbidden},
		"owner deletes":    {http.MethodDelete, "owner", nil, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t, tc.user, []string{"team1"}, []string{})
			env.expectEvent(private, tc.attendees...)
			env.expectWrites()

			path := "/events/ev"
			if tc.method == http.MethodPut {
				path = "/events"
			}
			requireStatus(t, tc.want, env.do(tc.method, path, body))
		})
	}
}

func TestCalDAVGetEnforcesVisibility(t *testing.T) {
	const token = "0123456789012345678901234567890123456789012345678901234567890123"
	env := newTestEnv(t, "carol", []string{"team2"}, []string{})
	env.db.ExpectQuery("FROM calendar_ical_tokens").WillReturnRows(
		sqlmock.NewRows([]string{"token", "user_id"}).AddRow(token, "carol"))
	env.db.ExpectExec("UPDATE calendar_ical_tokens").WillReturnResult(sqlmock.NewResult(0, 1))
	env.expectEvent(testEvent{id: "ev", owner: "owner", team: "team1", visibility: VisibilityPrivate})

	w := env.do(http.MethodGet, "/caldav/"+token+"/calendar/ev.ics", "")

	requireStatus(t, http.StatusNotFound, w)
	assert.NotContains(t, w.Body.String(), "VEVENT")
}

func TestCreateEventRequiresMembership(t *testing.T) {
	for name, body := range map[string]string{
		"channel the user is not in": `{"title":"t","start":"2027-01-05T12:00:00Z","end":"2027-01-05T13:00:00Z","visibility":"channel","channel":"elsewhere","team":"team1"}`,
		"team the user is not in":    `{"title":"t","start":"2027-01-05T12:00:00Z","end":"2027-01-05T13:00:00Z","visibility":"team","team":"elsewhere"}`,
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t, "bob", []string{"team1"}, []string{"chan1"})
			env.db.ExpectQuery("INSERT INTO calendar_events").WillReturnRows(sqlmock.NewRows([]string{"id"}))

			requireStatus(t, http.StatusForbidden, env.do(http.MethodPost, "/events", body))
		})
	}
}

// Family invites: listing someone as an attendee lets them read a channel or team
// event they would not otherwise see, in the event list and the calendar feed too.
func TestAttendeesSeeEventsInLists(t *testing.T) {
	channel := testEvent{id: "ev-chan", owner: "owner", team: "team1", channel: "chan1", visibility: VisibilityChannel}
	team := testEvent{id: "ev-team", owner: "owner", team: "team1", visibility: VisibilityTeam}
	other := testEvent{id: "ev-other", owner: "owner", team: "team1", visibility: VisibilityTeam}

	for name, list := range map[string]func(p *Plugin) ([]Event, *model.AppError){
		"event list": func(p *Plugin) ([]Event, *model.AppError) {
			start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
			return p.GetUserEventsUTC("guest", time.UTC, start, start.AddDate(0, 1, 0))
		},
		"calendar feed": func(p *Plugin) ([]Event, *model.AppError) {
			start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
			return p.GetUserEventsForICalUTC("guest", time.UTC, start, start.AddDate(0, 1, 0))
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t, "guest", []string{"team2"}, []string{})
			env.db.ExpectQuery("FROM calendar_events ce").WillReturnRows(eventRows(channel, team, other))
			env.db.ExpectQuery("SELECT event FROM calendar_members").
				WillReturnRows(sqlmock.NewRows([]string{"event"}).AddRow("ev-chan").AddRow("ev-team"))

			events, appErr := list(env.p)
			require.Nil(t, appErr)

			ids := []string{}
			for _, event := range events {
				ids = append(ids, event.Id)
			}
			assert.ElementsMatch(t, []string{"ev-chan", "ev-team"}, ids)
		})
	}
}
