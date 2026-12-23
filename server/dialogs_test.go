package main

// The mobile app answers "No values to submit" to a dialog without elements, while the
// web app accepts it, so this is easy to miss. These tests build every dialog.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// dialogTitlesInSource finds every model.Dialog written in the plugin.
func dialogTitlesInSource(t *testing.T) []string {
	t.Helper()
	files, err := os.ReadDir(".")
	require.NoError(t, err)
	titles := []string{}
	for _, file := range files {
		name := file.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		require.NoError(t, err)
		ast.Inspect(parsed, func(node ast.Node) bool {
			literal, ok := node.(*ast.CompositeLit)
			if !ok {
				return true
			}
			kind, ok := literal.Type.(*ast.SelectorExpr)
			if !ok || kind.Sel.Name != "Dialog" {
				return true
			}
			title := ""
			for _, element := range literal.Elts {
				pair, ok := element.(*ast.KeyValueExpr)
				if !ok || pair.Key.(*ast.Ident).Name != "Title" {
					continue
				}
				value, ok := pair.Value.(*ast.BasicLit)
				require.True(t, ok, "%s: write a dialog's title as a plain string", name)
				title, err = strconv.Unquote(value.Value)
				require.NoError(t, err)
			}
			require.NotEmpty(t, title, "%s: a dialog has no title", name)
			titles = append(titles, title)
			return true
		})
	}
	return titles
}

func TestEveryDialogHasAnElement(t *testing.T) {
	env := newSignupEnv(t)
	opened := map[string]model.Dialog{}
	env.api.On("OpenInteractiveDialog", mock.Anything).Run(func(args mock.Arguments) {
		dialog := args.Get(0).(model.OpenDialogRequest).Dialog
		opened[dialog.Title] = dialog
	}).Return(nil)

	show := func(kind cardKind, userID, refID, action string) {
		t.Helper()
		reply, err := kind.HandleAction(userID, &Card{ID: "card", RefID: refID, ChannelID: "chan1"}, action, "trigger")
		require.NoError(t, err)
		require.Empty(t, reply, "%s opened no dialog", action)
	}

	// Forms opened by a command
	require.NoError(t, env.p.openForm("alice", "trigger", "chan1", formPoll, pollDialog()))
	require.NoError(t, env.p.openForm("alice", "trigger", "chan1", formSheet,
		sheetDialog(formSheet, []*model.PostActionOptions{{Text: "Dinner", Value: "event1"}})))

	require.NoError(t, env.p.openForm("alice", "trigger", "chan1", formEvent,
		eventDialog([]*model.PostActionOptions{{Text: "Dinner", Value: "event1|"}})))
	require.NoError(t, env.p.openForm("alice", "trigger", "chan1", formHousehold, householdDialog("", []string{"alice"})))

	// The event card's head count
	require.NoError(t, env.p.rsvpDB().CreateEventCard(&EventCard{ID: "evc", EventID: "event1", ChannelID: "chan1"}))
	show(&rsvpCard{env.p}, "alice", "evc", actionCount)

	// The demo card
	show(&demoCard{env.p}, "alice", "demo", demoNote)

	// The sheet and its organizer card
	env.claim(t, "alice", "salad", 1, time.Now())
	env.claim(t, "bob", "pie", 1, time.Now())
	for _, action := range []string{actionClaim, actionMine, actionSwap} {
		show(&sheetCard{env.p}, "alice", env.sheet.ID, action)
	}
	show(&sheetOrganizerCard{env.p}, "alice", env.sheet.ID, actionMessage)

	// The poll organizer card, before and after locking in
	show(&pollOrganizerCard{env.p}, "alice", env.poll.ID, actionLockOne+env.poll.Options[0].ID)
	lock := opened["Lock in this date?"]
	require.Len(t, lock.Elements, 1)
	assert.Equal(t, "true", lock.Elements[0].Default, "announcing is the default")
	env.poll.Status, env.poll.EventID = pollLocked, "event1"
	show(&pollOrganizerCard{env.p}, "alice", env.poll.ID, actionNewSheet)

	// The production server's limits, which newer servers have since raised.
	for title, dialog := range opened {
		assert.NoError(t, dialog.IsValid(), title)
	}

	// sheetDialog is also used without an event list, from the organizer card.
	assert.NotEmpty(t, sheetDialog(actionNewSheet, nil).Elements)

	for _, title := range dialogTitlesInSource(t) {
		dialog, ok := opened[title]
		if assert.True(t, ok, "the dialog %q isn't built by this test: add it", title) {
			assert.NotEmpty(t, dialog.Elements, title)
		}
	}
}

func TestAnEmptyDialogIsNeverShown(t *testing.T) {
	env := newTestEnv(t, "alice", nil, nil)
	require.Error(t, env.p.showDialog("trigger", model.Dialog{Title: "Sure?"}))
	env.api.AssertNotCalled(t, "OpenInteractiveDialog", mock.Anything)
}

func TestLockInCanSkipTheAnnouncement(t *testing.T) {
	env := newPollEnv(t, "alice")
	env.api.On("GetChannel", "chan1").Return(&model.Channel{Id: "chan1", TeamId: "team1", Type: model.ChannelTypeOpen}, nil)
	env.db.ExpectQuery("SELECT ChannelId FROM ChannelMembers").
		WillReturnRows(sqlmock.NewRows([]string{"channelid"}).AddRow("chan1"))
	env.db.ExpectQuery("INSERT INTO calendar_events").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	env.noCard() // the poll card
	env.noCard() // the organizer card

	_, err := (&pollOrganizerCard{env.p}).HandleDialog("alice", &Card{RefID: env.poll.ID},
		actionLockOne+env.poll.Options[0].ID, map[string]interface{}{fieldAnnounce: false})
	require.NoError(t, err)
	assert.Equal(t, pollLocked, env.poll.Status)
	assert.Empty(t, env.posts, "nothing is announced")
}
