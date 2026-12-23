package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const testSecret = "0123456789abcdef0123456789abcdef"

var testCard = Card{ID: "card1", PostID: "post1", ChannelID: "chan1", Kind: demoCardKind, RefID: "ref1"}

// cardEnv is a test environment with a key-value store held in memory.
type cardEnv struct {
	*testEnv
	kv map[string][]byte
}

func newCardEnv(t *testing.T, userID string) *cardEnv {
	env := &cardEnv{testEnv: newTestEnv(t, userID, []string{"team1"}, nil), kv: map[string][]byte{}}
	env.p.BotId = "bot"
	env.kv[actionSecretKey] = []byte(testSecret)
	env.api.On("KVGet", mock.Anything).Return(func(key string) []byte { return env.kv[key] }, nil).Maybe()
	env.api.On("KVSet", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		env.kv[args.String(0)] = args.Get(1).([]byte)
	}).Return(nil).Maybe()
	return env
}

func (e *cardEnv) expectCard(member bool) {
	e.db.ExpectQuery("FROM family_cards").WillReturnRows(
		sqlmock.NewRows([]string{"id", "post_id", "channel_id", "kind", "ref_id"}).
			AddRow(testCard.ID, testCard.PostID, testCard.ChannelID, testCard.Kind, testCard.RefID))
	e.api.On("HasPermissionToChannel", mock.Anything, testCard.ChannelID, model.PermissionReadChannel).Return(member).Maybe()
}

// expectRedraw captures the post a card is redrawn into.
func (e *cardEnv) expectRedraw() **model.Post {
	updated := new(*model.Post)
	e.api.On("GetPost", testCard.PostID).Return(&model.Post{Id: testCard.PostID, ChannelId: testCard.ChannelID, UserId: "bot"}, nil)
	e.api.On("UpdatePost", mock.Anything).Run(func(args mock.Arguments) {
		*updated = args.Get(0).(*model.Post)
	}).Return(&model.Post{}, nil)
	e.db.ExpectExec("UPDATE family_cards").WillReturnResult(sqlmock.NewResult(0, 1))
	return updated
}

// send posts JSON as Mattermost does: the header names the signed-in user.
func (e *cardEnv) send(t *testing.T, path, headerUser string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(raw)))
	if headerUser != "" {
		r.Header.Set(userIDHeader, headerUser)
	}
	w := httptest.NewRecorder()
	e.p.ServeHTTP(&plugin.Context{SessionId: "session"}, w, r)
	return w
}

func (e *cardEnv) action(t *testing.T, userID, action string) model.PostActionIntegrationRequest {
	t.Helper()
	signature, err := e.p.sign(contextAction, testCard.ID, action)
	require.NoError(t, err)
	return model.PostActionIntegrationRequest{
		UserId: userID, PostId: testCard.PostID, ChannelId: testCard.ChannelID, TriggerId: "trigger",
		Context: map[string]interface{}{contextCardID: testCard.ID, contextAction: action, contextSignature: signature},
	}
}

func attachmentOf(t *testing.T, post *model.Post) *model.MessageAttachment {
	t.Helper()
	require.NotNil(t, post, "the card was not redrawn")
	attachments := post.Attachments()
	require.Len(t, attachments, 1)
	return attachments[0]
}

func TestPostActionRejectsImpersonationAndForgery(t *testing.T) {
	for name, tc := range map[string]struct {
		header string
		change func(*model.PostActionIntegrationRequest)
		member bool
		want   int
	}{
		"not signed in":           {"", nil, true, http.StatusUnauthorized},
		"body names someone else": {"mallory", nil, true, http.StatusForbidden},
		"forged signature": {"bob", func(r *model.PostActionIntegrationRequest) {
			r.Context[contextSignature] = "forged"
		}, true, http.StatusForbidden},
		"signature of another button": {"bob", func(r *model.PostActionIntegrationRequest) {
			r.Context[contextAction] = demoLeave
		}, true, http.StatusForbidden},
		"wrong post":              {"bob", func(r *model.PostActionIntegrationRequest) { r.PostId = "other" }, true, http.StatusForbidden},
		"cannot read the channel": {"bob", nil, false, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			env := newCardEnv(t, "bob")
			env.expectCard(tc.member)
			request := env.action(t, "bob", demoJoin)
			if tc.change != nil {
				tc.change(&request)
			}

			requireStatus(t, tc.want, env.send(t, actionPath, tc.header, request))
			env.api.AssertNotCalled(t, "UpdatePost", mock.Anything)
			assert.NotContains(t, env.kv, "demo_ref1")
		})
	}
}

func TestPostActionRedrawsTheCardInPlace(t *testing.T) {
	env := newCardEnv(t, "bob")
	env.expectCard(true)
	updated := env.expectRedraw()

	requireStatus(t, http.StatusOK, env.send(t, actionPath, "bob", env.action(t, "bob", demoJoin)))

	assert.Equal(t, testCard.PostID, (*updated).Id)
	assert.Equal(t, "I'm in (1)", attachmentOf(t, *updated).Fields[0].Title)
	assert.JSONEq(t, `{"in":["bob"],"note":""}`, string(env.kv["demo_ref1"]))
	env.api.AssertNotCalled(t, "CreatePost", mock.Anything)
}

func TestNoteButtonOpensADialogBoundToTheUser(t *testing.T) {
	env := newCardEnv(t, "bob")
	env.expectCard(true)
	var opened model.OpenDialogRequest
	env.api.On("OpenInteractiveDialog", mock.Anything).Run(func(args mock.Arguments) {
		opened = args.Get(0).(model.OpenDialogRequest)
	}).Return(nil)

	requireStatus(t, http.StatusOK, env.send(t, actionPath, "bob", env.action(t, "bob", demoNote)))
	assert.Equal(t, "trigger", opened.TriggerId)
	assert.Equal(t, "/plugins/"+PluginId+dialogPath, opened.URL)

	submit := func(user string, note string) model.SubmitDialogRequest {
		return model.SubmitDialogRequest{
			UserId: user, State: opened.Dialog.State, Submission: map[string]interface{}{demoNote: note},
		}
	}

	// Someone else cannot submit Bob's dialog, under Bob's name or their own.
	env.expectCard(true)
	requireStatus(t, http.StatusForbidden, env.send(t, dialogPath, "mallory", submit("bob", "hi")))
	requireStatus(t, http.StatusForbidden, env.send(t, dialogPath, "mallory", submit("mallory", "hi")))

	w := env.send(t, dialogPath, "bob", submit("bob", "  "))
	requireStatus(t, http.StatusOK, w)
	assert.Contains(t, w.Body.String(), `"errors":{"note":`)

	env.expectCard(true)
	updated := env.expectRedraw()
	requireStatus(t, http.StatusOK, env.send(t, dialogPath, "bob", submit("bob", "bring @all the **pie**")))
	note := attachmentOf(t, *updated).Fields[1].Value
	assert.NotContains(t, note, "@all", "a note must not notify the channel")
	assert.Contains(t, note, `\*\*pie\*\*`)
}

func TestCreateCardPostsAsTheBotAndRecordsIt(t *testing.T) {
	env := newCardEnv(t, "bob")
	var posted *model.Post
	env.api.On("CreatePost", mock.Anything).Run(func(args mock.Arguments) {
		posted = args.Get(0).(*model.Post)
	}).Return(&model.Post{Id: "post9"}, nil)
	env.db.ExpectExec("INSERT INTO family_cards").WillReturnResult(sqlmock.NewResult(0, 1))

	card, err := env.p.CreateCard("chan1", demoCardKind, "ref1", env.p.demoContent(demoState{}))
	require.NoError(t, err)
	assert.Equal(t, "post9", card.PostID)
	assert.Equal(t, "bot", posted.UserId)
	require.NoError(t, env.db.ExpectationsWereMet())

	attachment := attachmentOf(t, posted)
	assert.Len(t, attachment.Fields, 2)
	require.Len(t, attachment.Actions, 3)
	for _, action := range attachment.Actions {
		context := action.Integration.Context
		assert.Equal(t, "/plugins/"+PluginId+actionPath, action.Integration.URL)
		assert.Equal(t, card.ID, context[contextCardID])
		assert.True(t, env.p.validSignature(context[contextSignature].(string), contextAction, card.ID, action.Id))
	}
}

func TestCreateCardRemovesThePostItCannotRecord(t *testing.T) {
	env := newCardEnv(t, "bob")
	env.api.On("CreatePost", mock.Anything).Return(&model.Post{Id: "post9"}, nil)
	env.api.On("DeletePost", "post9").Return(nil).Once()
	env.db.ExpectExec("INSERT INTO family_cards").WillReturnError(assert.AnError)

	_, err := env.p.CreateCard("chan1", demoCardKind, "ref1", env.p.demoContent(demoState{}))
	assert.Error(t, err)
	env.api.AssertExpectations(t)
}

func TestActionSecretIsCreatedOnce(t *testing.T) {
	env := newCardEnv(t, "bob")
	delete(env.kv, actionSecretKey)
	env.api.On("KVCompareAndSet", actionSecretKey, mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		env.kv[actionSecretKey] = args.Get(2).([]byte)
	}).Return(true, nil).Once()

	first, err := env.p.sign("a")
	require.NoError(t, err)
	second, err := env.p.sign("a")
	require.NoError(t, err)
	assert.Equal(t, first, second)
	assert.Len(t, env.kv[actionSecretKey], 32)
}

func TestFamilyCommand(t *testing.T) {
	run := func(env *testEnv, text string) *model.CommandResponse {
		response, appErr := env.p.ExecuteCommand(&plugin.Context{}, &model.CommandArgs{Command: text, UserId: "bob"})
		require.Nil(t, appErr)
		assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
		return response
	}

	env := newTestEnv(t, "bob", nil, nil)
	for _, text := range []string{"/family", "/family help", "/family nonsense"} {
		assert.Contains(t, run(env, text).Text, "/family upcoming", text)
	}
	for _, stub := range []string{"poll", "signup", "mine"} {
		assert.Contains(t, run(env, "/family "+stub).Text, "coming soon")
	}

	menu := createFamilyCommand().AutocompleteData
	require.NoError(t, menu.IsValid())
	names := []string{}
	for _, sub := range menu.SubCommands {
		names = append(names, sub.Trigger)
	}
	assert.Subset(t, names, []string{"help", "poll", "signup", "upcoming", "mine"})
}

func TestUpcomingListsVisibleEventsInTheNextTwoWeeks(t *testing.T) {
	now := time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)
	event := func(id, owner string, visibility EventVisibility, start time.Time) testEvent {
		return testEvent{id: id, owner: owner, team: "team1", visibility: visibility, start: start, end: start.Add(2 * time.Hour)}
	}
	env := newTestEnv(t, "bob", []string{"team2"}, []string{})
	rows := sqlmock.NewRows(eventColumns)
	for title, ev := range map[string]testEvent{
		"Under way":     event("1", "bob", VisibilityPrivate, now.Add(-time.Hour)),
		"Next week":     event("2", "bob", VisibilityPrivate, now.AddDate(0, 0, 7)),
		"Already over":  event("3", "bob", VisibilityPrivate, now.AddDate(0, 0, -1)),
		"Too far off":   event("4", "bob", VisibilityPrivate, now.AddDate(0, 0, 15)),
		"Not your team": event("5", "owner", VisibilityTeam, now.AddDate(0, 0, 1)),
	} {
		row := ev.row()
		row[1] = title
		rows.AddRow(row...)
	}
	env.db.ExpectQuery("FROM calendar_events ce").WillReturnRows(rows)

	response, appErr := env.p.executeUpcoming("bob", now)
	require.Nil(t, appErr)
	assert.Equal(t, model.CommandResponseTypeEphemeral, response.ResponseType)
	assert.Equal(t, "#### Next 14 days\n\n**Tuesday, Jan 5**\n- 11:00 AM — Under way\n\n**Tuesday, Jan 12**\n- 12:00 PM — Next week\n", response.Text)
}
