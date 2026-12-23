package main

import (
	"database/sql/driver"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/plugin/plugintest"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// testEnv is a plugin with a mocked API and database, acting as one signed-in user.
type testEnv struct {
	p   *Plugin
	api *plugintest.API
	db  sqlmock.Sqlmock
}

func newTestEnv(t *testing.T, userID string, teams, channels []string) *testEnv {
	t.Helper()

	api := &plugintest.API{}
	for _, method := range []string{"LogDebug", "LogInfo", "LogWarn", "LogError"} {
		args := []interface{}{}
		for i := 0; i < 13; i++ {
			args = append(args, mock.Anything)
			api.On(method, args...).Return().Maybe()
		}
	}
	api.On("GetSession", "session").Return(&model.Session{UserId: userID}, nil).Maybe()
	api.On("GetUser", mock.Anything).Return(&model.User{
		Id:       userID,
		Timezone: map[string]string{"useAutomaticTimezone": "false", "manualTimezone": "UTC"},
	}, nil).Maybe()

	userTeams := []*model.Team{}
	for _, id := range teams {
		userTeams = append(userTeams, &model.Team{Id: id})
	}
	api.On("GetTeamsForUser", userID).Return(userTeams, nil).Maybe()

	db, dbMock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	dbMock.MatchExpectationsInOrder(false)

	if channels != nil {
		rows := sqlmock.NewRows([]string{"channelid"})
		for _, id := range channels {
			rows.AddRow(id)
		}
		dbMock.ExpectQuery("SELECT ChannelId FROM ChannelMembers").WillReturnRows(rows)
	}

	p := &Plugin{MattermostPlugin: plugin.MattermostPlugin{API: api}, DB: sqlx.NewDb(db, "sqlmock")}
	p.router = p.InitAPI()

	return &testEnv{p: p, api: api, db: dbMock}
}

func (e *testEnv) do(method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.p.ServeHTTP(&plugin.Context{SessionId: "session"}, w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

var eventColumns = []string{
	"id", "title", "description", "dt_start", "dt_end", "created", "updated", "owner", "channel",
	"recurrent", "recurrence", "color", "team", "visibility", "alert", "alert_time",
}

type testEvent struct {
	id, owner, team, channel string
	visibility               EventVisibility
	start, end               time.Time
}

func (ev testEvent) row() []driver.Value {
	var channel driver.Value
	if ev.channel != "" {
		channel = ev.channel
	}
	if ev.start.IsZero() {
		ev.start = time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)
		ev.end = ev.start.Add(time.Hour)
	}
	return []driver.Value{
		ev.id, "title", "", ev.start, ev.end, ev.start, ev.start, ev.owner, channel,
		false, "", "#000000", ev.team, string(ev.visibility), "", nil,
	}
}

func eventRows(events ...testEvent) *sqlmock.Rows {
	rows := sqlmock.NewRows(eventColumns)
	for _, ev := range events {
		rows.AddRow(ev.row()...)
	}
	return rows
}

// expectEvent mocks loading one event and its attendees.
func (e *testEnv) expectEvent(ev testEvent, attendees ...string) {
	e.db.ExpectQuery("FROM calendar_events").WillReturnRows(eventRows(ev))
	members := sqlmock.NewRows([]string{"member"})
	for _, m := range attendees {
		members.AddRow(m)
	}
	e.db.ExpectQuery("FROM calendar_members WHERE").WillReturnRows(members)
}

// expectWrites mocks every statement an update or delete runs, so that a handler which
// skips its permission check succeeds and fails the test.
func (e *testEnv) expectWrites() {
	// Saving an event reads the answers already given, to keep them.
	e.db.ExpectQuery("SELECT member, status FROM calendar_members").
		WillReturnRows(sqlmock.NewRows([]string{"member", "status"}))
	ok := func() *sqlmock.Rows { return sqlmock.NewRows([]string{"id"}) }
	e.db.ExpectBegin()
	e.db.ExpectQuery("UPDATE calendar_events").WillReturnRows(ok())
	e.db.ExpectQuery("DELETE FROM calendar_members").WillReturnRows(ok())
	e.db.ExpectCommit()
	e.db.ExpectQuery("DELETE FROM calendar_events").WillReturnRows(ok())
}

func requireStatus(t *testing.T, want int, w *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, want, w.Code, "response: %s", w.Body.String())
}
