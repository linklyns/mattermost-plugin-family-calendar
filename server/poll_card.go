package main

// The poll's card, the votes and the lock-in.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
)

const (
	announcementCardKind = "pollresult"

	actionYes      = "yes"
	actionIfNeeded = "maybe"
	actionNo       = "no"

	fieldOption = "option"

	colorPlain = "#8b8d97"
	colorPoll  = "#166de0"
	colorBest  = "#2d9f4a"
)

// The vote buttons' ids are the answer followed by the option's id.
var voteActions = map[string]string{actionYes: answerYes, actionIfNeeded: answerIfNeeded, actionNo: answerNo}

func (poll *Poll) location() *time.Location {
	loc, err := time.LoadLocation(poll.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// names shows people as a list, looking each one up once.
func (p *Plugin) names(cache map[string]string, ids []string) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		if cache[id] == "" {
			cache[id] = safeText(p.displayName(id))
		}
		names[i] = cache[id]
	}
	return strings.Join(names, ", ")
}

func (p *Plugin) pollContent(poll *Poll) CardContent {
	loc := poll.location()
	cache := map[string]string{}
	locked := poll.Status == pollLocked
	closed := !locked && poll.votingClosed(time.Now())
	if poll.Event != nil && poll.Event.Cancelled {
		return cancelledPoll(poll)
	}

	lines := []string{}
	if poll.Description != "" {
		lines = append(lines, safeText(poll.Description))
	}
	if len(poll.MustAttend) > 0 {
		lines = append(lines, "Must attend: "+p.names(cache, poll.MustAttend))
	}
	switch {
	case locked:
		if label := poll.lockedLabel(); label != "" {
			lines = append(lines, ":lock: **Locked in: "+label+"**")
		}
	case closed:
		lines = append(lines, "**Voting closed**")
	case poll.Deadline > 0:
		lines = append(lines, "Vote by "+time.UnixMilli(poll.Deadline).In(loc).Format("Mon, Jan 2 at 3:04 PM"))
	}
	if poll.hasTimes() {
		lines = append(lines, "_"+timesIn(loc)+"_")
	}

	content := CardContent{
		Title: "When works for you? " + safeText(poll.title()),
		Text:  strings.Join(lines, "\n"),
		Color: colorPoll,
	}

	best := poll.best()
	for _, o := range poll.Options {
		section := CardContent{Title: o.label(loc), Color: colorPlain}
		if (locked && o.ID == poll.LockedOption) || (!locked && best[o.ID]) {
			section.Color = colorBest
			section.Title = ":star: " + section.Title
		}

		tally := []string{}
		for _, t := range []struct{ answer, label string }{{answerYes, "Yes"}, {answerIfNeeded, "If needed"}} {
			voters := o.voters(t.answer)
			line := fmt.Sprintf("**%s: %d**", t.label, len(voters))
			if len(voters) > 0 {
				line += " — " + p.names(cache, voters)
			}
			tally = append(tally, line)
		}
		if missing := poll.missing(o); len(missing) > 0 {
			tally = append(tally, "_Still needs "+p.names(cache, missing)+"_")
		}
		section.Text = strings.Join(tally, "\n")

		if !locked {
			section.Buttons = []CardButton{
				{ID: actionYes + o.ID, Label: "Yes", Style: "success"},
				{ID: actionIfNeeded + o.ID, Label: "If needed"},
				{ID: actionNo + o.ID, Label: "No"},
			}
		}
		if closed {
			for i := range section.Buttons {
				section.Buttons[i].Style, section.Buttons[i].Disabled = "default", true
			}
		}
		content.Sections = append(content.Sections, section)
	}
	return content
}

type pollCard struct{ p *Plugin }

// parseVote splits a vote button's id.
func parseVote(action string) (answer, optionID string, ok bool) {
	for prefix, a := range voteActions {
		if id, found := strings.CutPrefix(action, prefix); found && model.IsValidId(id) {
			return a, id, true
		}
	}
	return "", "", false
}

func (c *pollCard) HandleAction(userID string, card *Card, action, _ string) (string, error) {
	p := c.p
	p.cardLock.Lock()
	defer p.cardLock.Unlock()

	poll, err := p.pollDB().Get(card.RefID)
	if err != nil {
		return "", err
	}
	if poll.Status != pollOpen {
		return "This poll is already locked in.", nil
	}
	// Cards posted before the organizer card still have a Lock in button.
	if action == "lockin" {
		p.redrawCard(pollCardKind, poll.ID, p.pollContent(poll))
		return "Locking in has moved to your direct message with the calendar bot. Use `/family poll manage`.", nil
	}

	answer, optionID, ok := parseVote(action)
	option := poll.option(optionID)
	if !ok || option == nil {
		return "", fmt.Errorf("unknown poll action %q", action)
	}
	if poll.votingClosed(time.Now()) {
		return "Voting on this poll has closed.", nil
	}
	if err := p.pollDB().SetVote(optionID, userID, answer); err != nil {
		return "", err
	}
	option.Votes[userID] = answer
	if err := p.UpdateCard(card, p.pollContent(poll)); err != nil {
		return "", err
	}
	p.redrawCard(pollOrgCardKind, poll.ID, p.pollOrganizerContent(poll))
	return "", nil
}

func (c *pollCard) HandleDialog(string, *Card, string, map[string]interface{}) (map[string]string, error) {
	return nil, errors.New("the poll card has no dialog")
}

// lockPoll turns one option into a calendar event and announces it.
func (p *Plugin) lockPoll(userID, pollID, optionID string, announce bool) (map[string]string, error) {
	p.cardLock.Lock()
	defer p.cardLock.Unlock()

	poll, err := p.pollDB().Get(pollID)
	if err != nil {
		return nil, err
	}
	if userID != poll.CreatorID {
		return map[string]string{fieldOption: "Only the person who made the poll can lock it in."}, nil
	}
	option := poll.option(optionID)
	if option == nil {
		return map[string]string{fieldOption: "Pick a date."}, nil
	}
	// Claim the poll first, so that two submissions can't make two events.
	claimed, err := p.pollDB().Transition(poll.ID, pollOpen, pollLocking)
	if err != nil {
		return nil, err
	}
	if !claimed {
		return map[string]string{fieldOption: "This poll is already locked in."}, nil
	}

	event, err := p.pollEvent(poll, option)
	if err == nil {
		err = p.createEvent(userID, event)
	}
	if err != nil {
		if _, undo := p.pollDB().Transition(poll.ID, pollLocking, pollOpen); undo != nil {
			p.API.LogError("can't reopen a poll", "error", undo.Error())
		}
		var appErr *model.AppError
		if errors.As(err, &appErr) {
			return map[string]string{fieldOption: appErr.Message}, nil
		}
		return nil, err
	}

	if err := p.pollDB().SetLocked(poll.ID, option.ID, event.Id); err != nil {
		return nil, err
	}
	poll.Status, poll.LockedOption, poll.EventID = pollLocked, option.ID, event.Id

	// The event exists now, so failing to post about it must not look like a failure.
	p.redrawPoll(poll)
	if announce {
		if _, err := p.postEventCard(userID, poll.ChannelID, event, ""); err != nil {
			p.API.LogError("can't announce a locked poll", "error", err.Error())
		}
	}
	return nil, nil
}

// pollEvent is the calendar event for an option. Those who can come are its attendees.
func (p *Plugin) pollEvent(poll *Poll, option *PollOption) (*Event, error) {
	channel, appErr := p.API.GetChannel(poll.ChannelID)
	if appErr != nil {
		return nil, appErr
	}
	color := DefaultColor
	event := &Event{
		Title:       poll.Title,
		Description: poll.Description,
		Channel:     &poll.ChannelID,
		Visibility:  VisibilityChannel,
		Color:       &color,
		Attendees:   append(option.voters(answerYes), option.voters(answerIfNeeded)...),
	}

	if option.Date != "" {
		day, err := time.ParseInLocation(time.DateOnly, option.Date, poll.location())
		if err != nil {
			return nil, err
		}
		event.Start, event.End = day.UTC(), day.AddDate(0, 0, 1).Add(-time.Minute).UTC()
	} else {
		event.Start, event.End = time.UnixMilli(option.Start).UTC(), time.UnixMilli(option.End).UTC()
	}

	// A direct or group message has no team or channel list to be visible to.
	if channel.Type == model.ChannelTypeDirect || channel.Type == model.ChannelTypeGroup {
		event.Visibility = VisibilityPrivate
		members, appErr := p.API.GetChannelMembers(channel.Id, 0, 100)
		if appErr != nil {
			return nil, appErr
		}
		for _, m := range members {
			if m.UserId != p.BotId && !slices.Contains(event.Attendees, m.UserId) {
				event.Attendees = append(event.Attendees, m.UserId)
			}
		}
	}
	return event, nil
}

// title follows the event once there is one.
func (poll *Poll) title() string {
	if poll.Event != nil {
		return poll.Event.Title
	}
	return poll.Title
}

// lockedLabel is when the event is: as it stands now if known, else as locked in.
func (poll *Poll) lockedLabel() string {
	o := poll.option(poll.LockedOption)
	if poll.Event == nil {
		if o == nil {
			return ""
		}
		return o.label(poll.location())
	}
	loc := poll.location()
	start, end := poll.Event.Start.In(loc), poll.Event.End.In(loc)
	if allDay(start, end) {
		return start.Format("Mon, Jan 2")
	}
	return (&PollOption{Start: start.UnixMilli(), End: end.UnixMilli()}).label(loc)
}

func cancelledPoll(poll *Poll) CardContent {
	return CardContent{Title: "Cancelled: " + safeText(poll.title()), Text: "**Cancelled**", Color: colorPlain}
}

// oldAnnouncement redraws an announcement posted before event cards existed.
func (p *Plugin) oldAnnouncement(poll *Poll) CardContent {
	if poll.Event != nil && poll.Event.Cancelled {
		return cancelledPoll(poll)
	}
	return CardContent{
		Title: ":tada: " + safeText(poll.title()) + " is set",
		Text:  "**" + poll.lockedLabel() + "**\nIt's on the calendar.\n_" + timesIn(poll.location()) + "_",
		Color: colorBest,
	}
}

type announcementCard struct{ p *Plugin }

// Announcements posted before this had an "Add sign-up sheet" button.
func (a *announcementCard) HandleAction(string, *Card, string, string) (string, error) {
	return "Use `/family signup` to add a sign-up sheet.", nil
}

func (a *announcementCard) HandleDialog(string, *Card, string, map[string]interface{}) (map[string]string, error) {
	return nil, errors.New("the announcement has no dialog")
}

// closePolls redraws polls whose deadline has passed.
func (p *Plugin) closePolls(now time.Time) {
	defer p.recoverPanic("closing polls", nil)

	ids, err := p.pollDB().DueClosures(now.UnixMilli())
	if err != nil {
		p.API.LogError("can't look for polls to close", "error", err.Error())
		return
	}
	for _, id := range ids {
		func() {
			p.cardLock.Lock()
			defer p.cardLock.Unlock()
			if mine, err := p.pollDB().MarkClosedShown(id); err != nil || !mine {
				return
			}
			poll, err := p.pollDB().Get(id)
			if err != nil {
				p.API.LogError("can't close a poll", "error", err.Error())
				return
			}
			p.redrawPoll(poll)
		}()
	}
}

func (poll *Poll) hasTimes() bool {
	return poll.Deadline > 0 || slices.ContainsFunc(poll.Options, func(o *PollOption) bool { return o.Date == "" })
}
