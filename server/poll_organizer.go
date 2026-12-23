package main

// The organizer card. A channel post looks the same to everyone, so what only the
// creator may do lives on a card in the creator's direct message with the bot.

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	pollOrgCardKind = "pollorg"

	actionClose    = "close"
	actionNewSheet = "newsheet"
	actionLockOne  = "lock" // followed by the option's id

	fieldAnnounce = "announce"
)

// postPrivateCard puts a card in one person's direct message with the bot, replacing
// any earlier card for the same thing.
func (p *Plugin) postPrivateCard(userID, kind, refID string, content CardContent) error {
	dm, appErr := p.API.GetDirectChannel(userID, p.BotId)
	if appErr != nil {
		return appErr
	}
	old, err := p.cardByRef(kind, refID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := p.CreateCard(dm.Id, kind, refID, content); err != nil {
		return err
	}
	if old != nil {
		if err := p.removeCard(old); err != nil {
			p.API.LogWarn("can't remove a replaced card", "error", err.Error())
		}
	}
	return nil
}

// redrawCard brings the card for something up to date, if it has one.
func (p *Plugin) redrawCard(kind, refID string, content CardContent) {
	card, err := p.cardByRef(kind, refID)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err == nil {
		err = p.UpdateCard(card, content)
	}
	if err != nil {
		p.API.LogError("can't redraw a card", "kind", kind, "error", err.Error())
	}
}

// redrawPoll updates both the shared card and the organizer's.
func (p *Plugin) redrawPoll(poll *Poll) {
	p.redrawCard(pollCardKind, poll.ID, p.pollContent(poll))
	p.redrawCard(pollOrgCardKind, poll.ID, p.pollOrganizerContent(poll))
}

func (p *Plugin) pollOrganizerContent(poll *Poll) CardContent {
	loc := poll.location()
	cache := map[string]string{}
	if poll.Event != nil && poll.Event.Cancelled {
		return cancelledPoll(poll)
	}

	lines := []string{"Only you can see this.", timesIn(loc)}
	switch {
	case poll.Status == pollLocked:
		if label := poll.lockedLabel(); label != "" {
			lines = append(lines, ":lock: Locked in: **"+label+"**")
		}
	case poll.votingClosed(time.Now()):
		lines = append(lines, "**Voting closed.** Pick a date to lock in.")
	}
	if poll.Status != pollLocked {
		leaders := []string{}
		best := poll.best()
		for _, o := range poll.Options {
			if best[o.ID] {
				leaders = append(leaders, o.label(loc))
			}
		}
		if len(leaders) == 0 {
			lines = append(lines, "No leader yet.")
		} else {
			lines = append(lines, "Leading: **"+strings.Join(leaders, "** and **")+"**")
		}
	}
	counts := []string{}
	for _, o := range poll.Options {
		line := fmt.Sprintf("- %s — yes %d, if needed %d, no %d", o.label(loc),
			len(o.voters(answerYes)), len(o.voters(answerIfNeeded)), len(o.voters(answerNo)))
		if missing := poll.missing(o); len(missing) > 0 {
			line += " (still needs " + p.names(cache, missing) + ")"
		}
		counts = append(counts, line)
	}
	lines = append(lines, strings.Join(counts, "\n"))

	content := CardContent{Title: "Your poll: " + safeText(poll.title()), Text: strings.Join(lines, "\n"), Color: colorPoll}
	if poll.Status == pollLocked {
		content.Buttons = []CardButton{{ID: actionNewSheet, Label: "Add sign-up sheet", Style: "primary"}}
		return content
	}
	for _, o := range poll.ranked() {
		content.Buttons = append(content.Buttons, CardButton{ID: actionLockOne + o.ID, Label: "Lock in " + o.label(loc)})
	}
	if !poll.votingClosed(time.Now()) {
		content.Buttons = append(content.Buttons, CardButton{ID: actionClose, Label: "Close poll", Style: "danger"})
	}
	return content
}

type pollOrganizerCard struct{ p *Plugin }

func (c *pollOrganizerCard) HandleAction(userID string, card *Card, action, triggerID string) (string, error) {
	p := c.p
	p.cardLock.Lock()
	defer p.cardLock.Unlock()

	poll, err := p.pollDB().Get(card.RefID)
	if err != nil {
		return "", err
	}
	if userID != poll.CreatorID {
		return "Only the person who made the poll can do that.", nil
	}

	if action == actionNewSheet {
		if poll.EventID == "" {
			return "Use `/family signup` to add a sheet to this event.", nil
		}
		return "", p.openDialog(userID, triggerID, card, sheetDialog(actionNewSheet, nil))
	}
	if poll.Status != pollOpen {
		return "This poll is already locked in.", nil
	}
	if action == actionClose {
		now := time.Now().UnixMilli()
		if err := p.pollDB().Close(poll.ID, now); err != nil {
			return "", err
		}
		poll.Deadline, poll.ClosedShown = now, true
		p.redrawPoll(poll)
		return "", nil
	}
	optionID, found := strings.CutPrefix(action, actionLockOne)
	option := poll.option(optionID)
	if !found || option == nil {
		return "", fmt.Errorf("unknown organizer action %q", action)
	}
	// Ask first: locking in puts an event on the calendar and can't be taken back here.
	return "", p.openDialog(userID, triggerID, card, model.Dialog{
		CallbackId:       action,
		Title:            "Lock in this date?",
		SubmitLabel:      "Lock in",
		IntroductionText: "**" + option.label(poll.location()) + "** will go on the calendar.",
		Elements: []model.DialogElement{{
			Name: fieldAnnounce, DisplayName: "Announce in the channel", Type: "bool",
			Placeholder: "Post an announcement", Default: "true", Optional: true,
		}},
	})
}

func (c *pollOrganizerCard) HandleDialog(userID string, card *Card, callbackID string, submission map[string]interface{}) (map[string]string, error) {
	p := c.p
	if optionID, found := strings.CutPrefix(callbackID, actionLockOne); found {
		announce, sent := submission[fieldAnnounce].(bool)
		problems, err := p.lockPoll(userID, card.RefID, optionID, announce || !sent)
		if len(problems) > 0 {
			return nil, dialogMessage(problems[fieldOption])
		}
		return nil, err
	}
	if callbackID == actionNewSheet {
		poll, err := p.pollDB().Get(card.RefID)
		if err != nil {
			return nil, err
		}
		if userID != poll.CreatorID || poll.EventID == "" {
			return nil, dialogMessage("You can't add a sheet to this poll.")
		}
		return p.submitSheet(userID, poll.ChannelID, poll.EventID, submission)
	}
	return nil, fmt.Errorf("unknown organizer form %q", callbackID)
}
