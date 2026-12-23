package main

import (
	"database/sql/driver"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gorilla/mux"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func scheduleResponse(t *testing.T, body []byte) GetScheduleResponse {
	t.Helper()
	var response struct {
		Data GetScheduleResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	return response.Data
}

const scheduleDay = "start=2027-02-02T00:00:00&end=2027-02-03T00:00:00&slot_time=30"

func TestScheduleHidesUsersWithoutSharedTeam(t *testing.T) {
	env := newTestEnv(t, "carol", []string{"team2"}, []string{})
	env.api.On("GetTeamsForUser", "alice").Return([]*model.Team{{Id: "team1"}}, nil).Maybe()
	env.db.ExpectQuery("FROM calendar_events").WillReturnRows(eventRows(testEvent{
		id: "ev", owner: "alice", visibility: VisibilityPrivate,
		start: time.Date(2027, 2, 2, 9, 0, 0, 0, time.UTC), end: time.Date(2027, 2, 2, 10, 0, 0, 0, time.UTC),
	}))

	w := env.do(http.MethodGet, "/schedule?users=alice&"+scheduleDay, "")

	requireStatus(t, http.StatusOK, w)
	assert.NotContains(t, scheduleResponse(t, w.Body.Bytes()).Users, "alice")
}

func TestScheduleLimits(t *testing.T) {
	for name, query := range map[string]string{
		"too many users": "users=" + strings.Repeat("u,", 50) + "u2&" + scheduleDay,
		"range too long": "users=bob&start=2027-01-01T00:00:00&end=2027-03-01T00:00:00",
		"range reversed": "users=bob&start=2027-01-02T00:00:00&end=2027-01-01T00:00:00",
		"unreadable":     "users=bob&start=nope&end=2027-01-01T00:00:00",
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t, "bob", []string{"team1"}, []string{})

			requireStatus(t, http.StatusBadRequest, env.do(http.MethodGet, "/schedule?"+query, ""))
		})
	}
}

func TestScheduleEventsCrossingMidnight(t *testing.T) {
	for name, tc := range map[string]struct {
		start, end time.Time
		busy, free []string
	}{
		"runs past the end of the day": {
			start: time.Date(2027, 2, 2, 23, 0, 0, 0, time.UTC), end: time.Date(2027, 2, 3, 1, 0, 0, 0, time.UTC),
			busy: []string{"23:00", "23:45"}, free: []string{"00:00", "12:00"},
		},
		"started the previous evening": {
			start: time.Date(2027, 2, 1, 23, 0, 0, 0, time.UTC), end: time.Date(2027, 2, 2, 1, 0, 0, 0, time.UTC),
			busy: []string{"00:00", "00:45"}, free: []string{"01:00", "23:00"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t, "bob", []string{"team1"}, []string{})
			env.db.ExpectQuery("FROM calendar_events").WillReturnRows(eventRows(testEvent{
				id: "ev", owner: "bob", visibility: VisibilityPrivate, start: tc.start, end: tc.end,
			}))

			w := env.do(http.MethodGet, "/schedule?users=bob&"+scheduleDay, "")

			requireStatus(t, http.StatusOK, w)
			available := scheduleResponse(t, w.Body.Bytes()).AvailableTimes
			for _, slot := range tc.busy {
				assert.NotContains(t, available, slot)
			}
			for _, slot := range tc.free {
				assert.Contains(t, available, slot)
			}
		})
	}
}

func TestHandlerPanicIsRecovered(t *testing.T) {
	env := newTestEnv(t, "bob", nil, nil)
	// InitAPI ends with a catch-all route, so use a router of our own.
	env.p.router = mux.NewRouter()
	env.p.router.HandleFunc("/boom", func(http.ResponseWriter, *http.Request) { panic("boom") })

	var code int
	require.NotPanics(t, func() { code = env.do(http.MethodGet, "/boom", "").Code })
	assert.Equal(t, http.StatusInternalServerError, code)
}

func TestBackgroundJobPanicIsRecovered(t *testing.T) {
	env := newTestEnv(t, "bob", nil, nil)
	env.p.DB = nil // any use of it panics
	job := &Background{plugin: env.p}

	require.NotPanics(t, func() { job.process(time.Now()) })
}

func createdTeam(t *testing.T, env *testEnv, body string) (int, string) {
	t.Helper()
	env.db.ExpectQuery("INSERT INTO calendar_events").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	w := env.do(http.MethodPost, "/events", body)
	var response struct {
		Data Event `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	return w.Code, response.Data.Team
}

func TestCreateEventFillsBlankTeam(t *testing.T) {
	const times = `"title":"t","start":"2027-01-05T12:00:00Z","end":"2027-01-05T13:00:00Z"`

	t.Run("from the channel", func(t *testing.T) {
		env := newTestEnv(t, "bob", []string{"team1", "team2"}, []string{"chan1"})
		env.api.On("GetChannel", "chan1").Return(&model.Channel{Id: "chan1", TeamId: "team2"}, nil)

		code, team := createdTeam(t, env, `{`+times+`,"visibility":"channel","channel":"chan1","team":""}`)

		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, "team2", team)
	})

	t.Run("from the user's only team", func(t *testing.T) {
		env := newTestEnv(t, "bob", []string{"team1"}, []string{})

		code, team := createdTeam(t, env, `{`+times+`,"visibility":"team","team":""}`)

		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, "team1", team)
	})

	t.Run("from the channel viewed last", func(t *testing.T) {
		env := newTestEnv(t, "bob", []string{"team1", "team2"}, []string{})
		env.db.ExpectQuery("LastViewedAt").WillReturnRows(sqlmock.NewRows([]string{"teamid"}).AddRow("team2"))

		code, team := createdTeam(t, env, `{`+times+`,"visibility":"team","team":""}`)

		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, "team2", team)
	})

	t.Run("team visibility without any team is rejected", func(t *testing.T) {
		env := newTestEnv(t, "bob", nil, []string{})

		code, _ := createdTeam(t, env, `{`+times+`,"visibility":"team","team":""}`)

		assert.Equal(t, http.StatusBadRequest, code)
	})
}

func TestUpdateEventKeepsTeamWhenBlank(t *testing.T) {
	env := newTestEnv(t, "owner", []string{"team1"}, []string{})
	env.expectEvent(testEvent{id: "ev", owner: "owner", team: "team1", visibility: VisibilityTeam})
	env.expectWrites()

	w := env.do(http.MethodPut, "/events",
		`{"id":"ev","title":"t","start":"2027-01-05T12:00:00Z","end":"2027-01-05T13:00:00Z","visibility":"team","team":""}`)

	requireStatus(t, http.StatusOK, w)
	assert.Contains(t, w.Body.String(), `"team":"team1"`)
}

func TestFirstSettingsSaveReturnsSavedValues(t *testing.T) {
	env := newTestEnv(t, "bob", nil, nil)
	env.db.ExpectQuery("FROM calendar_settings").WillReturnRows(sqlmock.NewRows([]string{"first_day_of_week"}))
	env.db.ExpectQuery("INSERT INTO calendar_settings").WillReturnRows(sqlmock.NewRows([]string{"owner"}))

	w := env.do(http.MethodPut, "/settings", `{"isOpenCalendarLeftBar":true,"firstDayOfWeek":3,"hideNonWorkingDays":true}`)

	requireStatus(t, http.StatusOK, w)
	assert.JSONEq(t, `{"data":{"isOpenCalendarLeftBar":true,"firstDayOfWeek":3,"hideNonWorkingDays":true}}`, w.Body.String())
}

func TestCalHelp(t *testing.T) {
	env := newTestEnv(t, "bob", nil, nil)

	response, appErr := env.p.ExecuteCommand(&plugin.Context{}, &model.CommandArgs{Command: "/cal help", UserId: "bob"})

	require.Nil(t, appErr)
	assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
	for _, command := range []string{"`/cal`", "`/cal week`", "`/cal help`"} {
		assert.Contains(t, response.Text, command)
	}
}

func TestCalListsReadableTimes(t *testing.T) {
	env := newTestEnv(t, "bob", nil, []string{})
	now := time.Now().UTC()
	start := time.Date(now.Year(), now.Month(), now.Day(), 15, 5, 0, 0, time.UTC)
	row := testEvent{id: "ev", owner: "bob", visibility: VisibilityPrivate, start: start, end: start.Add(time.Hour)}.row()
	env.db.ExpectQuery("FROM calendar_events").WillReturnRows(sqlmock.NewRows(eventColumns).AddRow([]driver.Value(row)...))
	env.api.On("GetDirectChannel", "bob", "").Return(&model.Channel{Id: "dm"}, nil)
	var message string
	env.api.On("CreatePost", mock.Anything).Run(func(args mock.Arguments) {
		message = args.Get(0).(*model.Post).Message
	}).Return(&model.Post{}, nil)

	_, appErr := env.p.ExecuteCommand(&plugin.Context{}, &model.CommandArgs{Command: "/cal", UserId: "bob"})

	require.Nil(t, appErr)
	assert.Contains(t, message, "| "+start.Format("Mon Jan 2")+", 3:05 PM | title | - |")
	assert.NotContains(t, message, "empty")
}
