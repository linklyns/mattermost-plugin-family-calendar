package main

// The demo card proves the interaction layer on a phone: buttons that redraw the card
// and one that opens a dialog. It is also the pattern for real features.

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	demoCardKind = "demo"
	maxDemoNote  = 200

	demoJoin  = "join"
	demoLeave = "leave"
	demoNote  = "note"
)

type demoState struct {
	In   []string `json:"in"` // user ids
	Note string   `json:"note"`
}

type demoCard struct{ p *Plugin }

func (d *demoCard) HandleAction(userID string, card *Card, action, triggerID string) (string, error) {
	switch action {
	case demoJoin:
		return "", d.change(card, func(s *demoState) {
			if !slices.Contains(s.In, userID) {
				s.In = append(s.In, userID)
			}
		})
	case demoLeave:
		return "", d.change(card, func(s *demoState) {
			s.In = slices.DeleteFunc(s.In, func(id string) bool { return id == userID })
		})
	case demoNote:
		return "", d.p.openDialog(userID, triggerID, card, model.Dialog{
			Title:       "Add a note",
			SubmitLabel: "Save",
			Elements: []model.DialogElement{{
				DisplayName: "Note",
				Name:        demoNote,
				Type:        "text",
				MaxLength:   maxDemoNote,
			}},
		})
	default:
		return "", fmt.Errorf("unknown demo action %q", action)
	}
}

func (d *demoCard) HandleDialog(userID string, card *Card, _ string, submission map[string]interface{}) (map[string]string, error) {
	note, _ := submission[demoNote].(string)
	note = strings.TrimSpace(note)
	if note == "" || utf8.RuneCountInString(note) > maxDemoNote {
		return map[string]string{demoNote: fmt.Sprintf("Write between 1 and %d characters.", maxDemoNote)}, nil
	}
	name := d.p.displayName(userID)
	return nil, d.change(card, func(s *demoState) { s.Note = name + ": " + note })
}

// change edits the card's state and redraws it. The lock keeps two taps at once from
// losing one of them.
func (d *demoCard) change(card *Card, edit func(*demoState)) error {
	d.p.cardLock.Lock()
	defer d.p.cardLock.Unlock()

	key := "demo_" + card.RefID
	stored, appErr := d.p.API.KVGet(key)
	if appErr != nil {
		return appErr
	}
	var state demoState
	if stored != nil {
		if err := json.Unmarshal(stored, &state); err != nil {
			return err
		}
	}
	edit(&state)
	updated, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if appErr := d.p.API.KVSet(key, updated); appErr != nil {
		return appErr
	}
	return d.p.UpdateCard(card, d.p.demoContent(state))
}

func (p *Plugin) demoContent(state demoState) CardContent {
	names := make([]string, len(state.In))
	for i, id := range state.In {
		names[i] = safeText(p.displayName(id))
	}
	who := "Nobody yet"
	if len(names) > 0 {
		who = strings.Join(names, ", ")
	}
	note := "-"
	if state.Note != "" {
		note = safeText(state.Note)
	}
	return CardContent{
		Title: "Family demo card",
		Text:  "Tap a button. This card changes for everyone.",
		Color: "#166de0",
		Fields: []CardField{
			{Title: fmt.Sprintf("I'm in (%d)", len(names)), Value: who},
			{Title: "Latest note", Value: note},
		},
		Buttons: []CardButton{
			{ID: demoJoin, Label: "I'm in", Style: "primary"},
			{ID: demoLeave, Label: "I'm out"},
			{ID: demoNote, Label: "Add a note"},
		},
	}
}

// displayName is a person's first name, or their username.
func (p *Plugin) displayName(userID string) string {
	user, appErr := p.API.GetUser(userID)
	if appErr != nil {
		return "Someone"
	}
	if user.FirstName != "" {
		return user.FirstName
	}
	return user.Username
}

var markdownEscaper = strings.NewReplacer(
	"\\", "\\\\", "`", "\\`", "*", "\\*", "_", "\\_", "~", "\\~", "[", "\\[", "]", "\\]",
	"#", "\\#", "|", "\\|", "<", "\\<", ">", "\\>", "\n", " ", "\r", " ",
	// A zero-width space stops @all and @channel from notifying anyone.
	"@", "@\u200b",
)

// safeText shows what someone typed as plain text in a bot post.
func safeText(s string) string { return markdownEscaper.Replace(s) }
